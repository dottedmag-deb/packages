package tests

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/dottedmag/must"
)

// The fixture's go version -m prints these bytes. An extra marker makes
// executable identity observable independently of the checked fields.
func amBinary(v, arch string) string {
	return fmt.Sprintf("payload %s/%s\x00\n\tpath\tgithub.com/prometheus/alertmanager/cmd/alertmanager\n\tmod\tgithub.com/prometheus/alertmanager\tv%s\t\n\tbuild\tGOOS=linux\n\tbuild\tGOARCH=%s\n", v, arch, v, arch)
}

func amFeed(v, fault string) {
	var assets []string
	const arch = "amd64"
	if fault != "missing" {
		base := "alertmanager-" + v + ".linux-" + arch
		name := base + ".tar.gz"
		var data bytes.Buffer
		gz := gzip.NewWriter(&data)
		tw := tar.NewWriter(gz)
		add := func(file, text string) {
			must.OK(tw.WriteHeader(&tar.Header{Name: base + "/" + file, Mode: 0644, Size: int64(len(text))}))
			must.OK1(tw.Write([]byte(text)))
		}
		add("amtool", "other program")
		add("alertmanager.yml", "ignored")
		add("LICENSE", "license "+arch)
		switch fault {
		case "arch":
			add("alertmanager", amBinary(v, "arm64"))
		case "version":
			add("alertmanager", amBinary("0.9.9", arch))
		case "link":
			must.OK(tw.WriteHeader(&tar.Header{Name: base + "/alertmanager", Typeflag: tar.TypeSymlink, Linkname: "amtool"}))
		default:
			add("alertmanager", amBinary(v, arch))
		}
		if fault != "notice" {
			add("NOTICE", "notice "+arch)
		}
		if fault == "extra" {
			add("examples/alertmanager", "unrelated")
		}
		must.OK(tw.Close())
		must.OK(gz.Close())
		assets = append(assets, fmt.Sprintf(`{"name":%q,"state":"uploaded","digest":"sha256:%x"}`, name, sha256.Sum256(data.Bytes())))
		if fault == "digest" {
			data.WriteString("tampered")
		}
		write(name, data.String())
	}
	write("alertmanager", fmt.Sprintf(`[{"tag_name":"v0.9.9"},{"tag_name":"v%s","assets":[%s]},
		{"tag_name":"v0.12.0-rc.1"},{"tag_name":"v0.13.0","draft":true},{"tag_name":"v0.14.0","prerelease":true}]`, v, strings.Join(assets, ",")))
}

func TestAlertmanagerUpdate(t *testing.T) {
	setup(t)
	secret := ok(t, "keygen")
	caddyFeed("2.11.0")
	write("tags", `[{"name":"v0.10.0"}]`)
	write("go.json", `[{"version":"go1.27.9","stable":true}]`)
	amFeed("0.10.0", "")
	publish(t, first, secret)
	write("builds", "")
	must.OK(os.RemoveAll("build"))
	write("live", "stale")
	const tag = "deb-alertmanager-0.11.0-1"
	amFeed("0.11.0", "missing")
	run(t, "missing archive", "publisher", "plan")
	for _, tc := range []struct{ fault, want string }{
		{"digest", "SHA-256 mismatch"},
		{"arch", "expected linux/amd64"},
		{"version", "expected Prometheus Alertmanager v0.11.0"},
		{"link", "expected nonempty regular file"},
		{"notice", "missing alertmanager-0.11.0.linux-amd64/NOTICE"},
	} {
		amFeed("0.11.0", tc.fault)
		equal(t, ok(t, "publisher", "plan"), "tags="+tag+"\nrefresh=true")
		run(t, tc.want, "publisher", "build")
		if _, err := os.Stat("build/" + file(amPkg, "0.11.0-1", "amd64")); !os.IsNotExist(err) {
			t.Fatalf("invalid amd64 package survived %s", tc.fault)
		}
	}
	// A failed build must not displace an archived package on a refresh.
	equal(t, assemble(t, ""), "")
	sign(t, secret, "")
	checkSite(t, first, amFirst, "1.10.0-1", "1.20.0-1", mqFirst, psFirst)
	ok(t, "checkapt")
	write("live", read(site+"InRelease"))
	amFeed("0.11.0", "extra")
	equal(t, ok(t, "publisher", "plan"), "tags="+tag)
	ok(t, "publisher", "build")
	equal(t, read("builds"), "")
	equal(t, assemble(t, "deb-"+first+" "+tag), "tags="+tag)
	sign(t, secret, "")
	if !strings.Contains(ok(t, "checkapt"), "0.11.0-1") {
		t.Fatal("APT missed the new Alertmanager version")
	}
	t.Setenv("TAGS", tag)
	ok(t, "publisher", "release")
	checkSite(t, first, "0.11.0-1", "1.10.0-1", "1.20.0-1", mqFirst, psFirst)
	checkPackage(t, amPkg, "0.11.0-1", "amd64")
	write("live", read(site+"InRelease"))
	write("downloads", "")
	equal(t, ok(t, "publisher", "plan"), "")
	ok(t, "publisher", "build")
	equal(t, read("downloads"), "")
	equal(t, read("builds"), "")
}
