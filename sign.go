package main

import (
	"bytes"
	"compress/gzip"
	"crypto"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"github.com/dottedmag/must"
)

func readKey(r io.Reader) *openpgp.Entity {
	keys := must.OK1(openpgp.ReadArmoredKeyRing(r))
	require(len(keys) == 1, "expected one OpenPGP key")
	return keys[0]
}

func signingKey() *openpgp.Entity {
	secret := os.Getenv("APT_SIGNING_KEY")
	must.OK(os.Unsetenv("APT_SIGNING_KEY"))
	key := readKey(strings.NewReader(secret))
	data, err := os.ReadFile("build/previous.asc")
	if !os.IsNotExist(err) {
		must.OK(err)
		previous := readKey(bytes.NewReader(data))
		require(bytes.Equal(previous.PrimaryKey.Fingerprint, key.PrimaryKey.Fingerprint), "signing key does not match the published key")
	}
	return key
}

func writeSite(file string, data []byte) {
	must.OK(os.WriteFile(site+"/"+file, data, 0644))
}

func aptIndex(releases []release) []byte {
	cmd := command("apt-ftparchive", "packages", "pool")
	cmd.Dir = site
	index := must.OK1(cmd.Output())
	writeSite("Packages", index)
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	must.OK1(gz.Write(index))
	must.OK(gz.Close())
	writeSite("Packages.gz", compressed.Bytes())

	cmd = command("apt-ftparchive", "release", ".")
	cmd.Dir = site
	data := append([]byte(packageSet(releases)+"\n"), must.OK1(cmd.Output())...)
	writeSite("Release", data)
	return data
}

func sign() {
	key := signingKey()
	signer, ok := key.SigningKey(time.Now())
	require(ok && signer.PrivateKey != nil && !signer.PrivateKey.Encrypted, "APT_SIGNING_KEY needs a valid unencrypted signing key")
	var releases []release
	readJSON("build/selected.json", &releases)
	data := aptIndex(releases)

	var public, inline, detached bytes.Buffer
	pub := must.OK1(armor.Encode(&public, openpgp.PublicKeyType, nil))
	must.OK(key.Serialize(pub))
	must.OK(pub.Close())
	writeSite("key.asc", public.Bytes())

	config := &packet.Config{DefaultHash: crypto.SHA256}
	clear := must.OK1(clearsign.Encode(&inline, signer.PrivateKey, config))
	must.OK1(clear.Write(data))
	must.OK(clear.Close())
	writeSite("InRelease", inline.Bytes())
	must.OK(openpgp.ArmoredDetachSign(&detached, key, bytes.NewReader(data), config))
	writeSite("Release.gpg", detached.Bytes())
	indexHTML(releases, fmt.Sprintf("%X", key.PrimaryKey.Fingerprint))
}

func indexHTML(releases []release, fingerprint string) {
	var page bytes.Buffer
	fmt.Fprintf(&page, `<!doctype html>
<html lang="en"><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>dottedmag-deb</title>
<h1>Debian packages for amd64 and arm64</h1>
<pre>deb [signed-by=/etc/apt/keyrings/dottedmag-deb.asc] %s ./</pre>
<p><a href="https://github.com/%s/releases">All releases</a>
 · <a href="key.asc">Signing key</a> <code>%s</code>
 · <a href="Packages">Package checksums</a></p>
`, siteURL, os.Getenv("GITHUB_REPOSITORY"), fingerprint)
	for _, r := range releases {
		fmt.Fprintf(&page, "<h2>%s</h2>\n<pre>apt install %s</pre>\n<p>%s", packages[r.Name].title, r.Name, r.Version)
		for _, arch := range packages[r.Name].arches {
			fmt.Fprintf(&page, " <a href=\"pool/%s\">%s</a>", r.filename(arch), arch)
		}
		fmt.Fprintln(&page, "</p>")
	}
	fmt.Fprintln(&page, "</html>")
	writeSite("index.html", page.Bytes())
}
