package main

import (
	"crypto/md5"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dottedmag/must"
)

func checkDeb(path, pkg, version string) {
	for field, want := range map[string]string{"Package": pkg, "Architecture": "amd64", "Version": version} {
		if want == "" {
			continue
		}
		got := strings.TrimSpace(string(output("dpkg-deb", "-f", path, field)))
		require(got == want, "%s: expected %s %s, got %s", path, field, want, got)
	}
}

func compile(t target, root string) {
	bin := root + "/usr/bin/caddy"
	cmd := command("xcaddy", "build", "v"+t.Caddy, "--with", "github.com/caddy-dns/cloudflare@v"+t.Cloudflare, "--output", bin)
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	run(cmd)
	goVersion := strings.TrimSpace(string(output("go", "version", bin)))
	require(goVersion == bin+": "+t.Go, "expected %s, got %s", t.Go, goVersion)
	version := string(output(bin, "version"))
	require(strings.HasPrefix(version, "v"+t.Caddy+" "), "unexpected Caddy version %s", version)
	modules := strings.Split(string(output(bin, "list-modules", "--versions")), "\n")
	require(slices.Contains(modules, "dns.providers.cloudflare v"+t.Cloudflare), "missing Cloudflare module v%s", t.Cloudflare)
	info := strings.Split(string(output(bin, "build-info")), "\n")
	require(slices.Contains(info, "build\tGOARCH=amd64"), "expected amd64 Caddy binary")
	run(command(bin, "validate", "--config", root+"/etc/caddy/Caddyfile"))
}

func metadata(t target, root string) {
	cache := strings.TrimSpace(string(output("go", "env", "GOMODCACHE"))) + "/github.com/"
	docs := root + "/usr/share/doc/" + name
	must.OK(os.MkdirAll(docs, 0755))
	for module, file := range map[string]string{
		"caddyserver/caddy/v2@v" + t.Caddy:      "copyright",
		"caddy-dns/cloudflare@v" + t.Cloudflare: "cloudflare.LICENSE",
	} {
		text := must.OK1(os.ReadFile(cache + module + "/LICENSE"))
		must.OK(os.WriteFile(docs+"/"+file, text, 0644))
	}

	var sums strings.Builder
	must.OK(filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root+"/DEBIAN" {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			fmt.Fprintf(&sums, "%s  %s\n", checksum(path, md5.New()), strings.TrimPrefix(path, root+"/"))
		}
		return nil
	}))
	must.OK(os.WriteFile(root+"/DEBIAN/md5sums", []byte(sums.String()), 0644))
	size := strings.Fields(string(output("du", "-sk", "--exclude=DEBIAN", root)))[0]
	owner := os.Getenv("GITHUB_REPOSITORY_OWNER")
	control := fmt.Sprintf(`Package: %s
Version: %s
Architecture: amd64
Maintainer: %s <%s@users.noreply.github.com>
Section: httpd
Priority: optional
Installed-Size: %s
Depends: ca-certificates, init-system-helpers
Provides: httpd, caddy (= %s)
Conflicts: caddy
Replaces: caddy
Homepage: https://github.com/%s
Description: Caddy %s with the Cloudflare DNS provider %s built with %s
`, name, t.version(), owner, owner, size, t.Caddy, os.Getenv("GITHUB_REPOSITORY"), t.Caddy, t.Cloudflare, t.Go)
	must.OK(os.WriteFile(root+"/DEBIAN/control", []byte(control), 0644))
}

func build() {
	var t *target
	readJSON("build/target.json", &t)
	if t == nil {
		return
	}
	file := filename(t.version())
	if _, err := os.Stat("build/" + file); err == nil {
		return
	}
	log.Print("Building ", file)
	require(t.Digest != "", "missing SHA-256 for %s", t.upstream())
	tmp := must.OK1(os.MkdirTemp(must.OK1(filepath.Abs("build")), "package-"))
	defer os.RemoveAll(tmp)
	base, root := tmp+"/base.deb", tmp+"/root"
	url := "https://github.com/caddyserver/caddy/releases/download/v" + t.Caddy + "/" + t.upstream()
	run(command("curl", "-fsSL", "--retry", "3", "-o", base, url))
	require(digest(base) == t.Digest, "SHA-256 mismatch for %s", t.upstream())
	checkDeb(base, "caddy", "")
	run(command("dpkg-deb", "--raw-extract", base, root))
	compile(*t, root)
	metadata(*t, root)
	run(command("dpkg-deb", "--root-owner-group", "-Zxz", "--build", root, tmp+"/"+file))
	must.OK(os.Rename(tmp+"/"+file, "build/"+file))
}
