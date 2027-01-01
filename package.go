package main

import (
	"crypto/md5"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/dottedmag/must"
)

func compile(t target, root, arch string) {
	must.OK(os.MkdirAll(root+"/usr/bin", 0755))
	bin := root + "/usr/bin/caddy"
	cmd := command("xcaddy", "build", "v"+t.Caddy, "--with", "github.com/caddy-dns/cloudflare@v"+t.Cloudflare, "--output", bin)
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	run(cmd)
	info := string(output("go", "version", "-m", bin))
	require(strings.HasPrefix(info, bin+": "+t.Go+"\n"), "expected %s for %s", t.Go, arch)
	require(strings.Contains(info, "\tbuild\tGOOS=linux\n") && strings.Contains(info, "\tbuild\tGOARCH="+arch+"\n"), "expected linux/%s binary", arch)
	require(strings.Contains(info, "\tdep\tgithub.com/caddyserver/caddy/v2\tv"+t.Caddy+"\t"), "expected Caddy v%s", t.Caddy)
	require(strings.Contains(info, "\tdep\tgithub.com/caddy-dns/cloudflare\tv"+t.Cloudflare+"\t"), "missing Cloudflare module v%s", t.Cloudflare)
	if arch != runtime.GOARCH {
		return
	}
	version := string(output(bin, "version"))
	require(strings.HasPrefix(version, "v"+t.Caddy+" "), "unexpected Caddy version %s", version)
	modules := strings.Split(string(output(bin, "list-modules", "--versions")), "\n")
	require(slices.Contains(modules, "dns.providers.cloudflare v"+t.Cloudflare), "missing Cloudflare module v%s", t.Cloudflare)
}

func metadata(t target, root, arch string) {
	cache := strings.TrimSpace(string(output("go", "env", "GOMODCACHE"))) + "/github.com/"
	docs := "usr/share/doc/" + name
	must.OK(os.MkdirAll(root+"/"+docs, 0755))
	for module, file := range map[string]string{
		"caddyserver/caddy/v2@v" + t.Caddy:      "copyright",
		"caddy-dns/cloudflare@v" + t.Cloudflare: "cloudflare.LICENSE",
	} {
		text := must.OK1(os.ReadFile(cache + module + "/LICENSE"))
		must.OK(os.WriteFile(root+"/"+docs+"/"+file, text, 0644))
	}

	var sums strings.Builder
	for _, file := range []string{"usr/bin/caddy", docs + "/copyright", docs + "/cloudflare.LICENSE"} {
		fmt.Fprintf(&sums, "%s  %s\n", checksum(root+"/"+file, md5.New()), file)
	}
	size := strings.Fields(string(output("du", "-sk", root)))[0]
	must.OK(os.Mkdir(root+"/DEBIAN", 0755))
	must.OK(os.WriteFile(root+"/DEBIAN/md5sums", []byte(sums.String()), 0644))
	owner := os.Getenv("GITHUB_REPOSITORY_OWNER")
	control := fmt.Sprintf(`Package: %s
Version: %s
Architecture: %s
Maintainer: %s <%s@users.noreply.github.com>
Section: httpd
Priority: optional
Installed-Size: %s
Depends: ca-certificates
Provides: httpd, caddy (= %s)
Conflicts: caddy
Replaces: caddy
Homepage: https://github.com/%s
Description: Caddy %s with the Cloudflare DNS provider %s built with %s
`, name, t.version(), arch, owner, owner, size, t.Caddy, os.Getenv("GITHUB_REPOSITORY"), t.Caddy, t.Cloudflare, t.Go)
	must.OK(os.WriteFile(root+"/DEBIAN/control", []byte(control), 0644))
}

func build() {
	var t *target
	readJSON("build/target.json", &t)
	if t == nil {
		return
	}
	for _, arch := range architectures {
		buildDeb(*t, arch)
	}
}

func buildDeb(t target, arch string) {
	file := filename(t.version(), arch)
	if _, err := os.Stat("build/" + file); err == nil {
		return
	}
	log.Print("Building ", file)
	tmp := must.OK1(os.MkdirTemp(must.OK1(filepath.Abs("build")), "package-"))
	defer os.RemoveAll(tmp)
	root := tmp + "/root"
	compile(t, root, arch)
	metadata(t, root, arch)
	run(command("dpkg-deb", "--root-owner-group", "-Zxz", "--build", root, tmp+"/"+file))
	must.OK(os.Rename(tmp+"/"+file, "build/"+file))
}
