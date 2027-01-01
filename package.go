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

func binaryInfo(bin, arch string) string {
	info := string(output("go", "version", "-m", bin))
	require(strings.Contains(info, "\tbuild\tGOOS=linux\n") && strings.Contains(info, "\tbuild\tGOARCH="+arch+"\n"), "expected linux/%s binary", arch)
	return info
}

func compileCaddy(t target, bin, arch string) {
	cmd := command("xcaddy", "build", "v"+t.Caddy, "--with", "github.com/caddy-dns/cloudflare@v"+t.Cloudflare, "--output", bin)
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	run(cmd)
	info := binaryInfo(bin, arch)
	require(strings.HasPrefix(info, bin+": "+t.Go+"\n"), "expected %s for %s", t.Go, arch)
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

func compileMochi(t target, tmp, bin, copyright, arch string) {
	const module = "github.com/mochi-mqtt/server/v2"
	const broker = module + "/cmd/docker"
	v := "v" + t.Upstream
	cache := strings.TrimSpace(string(output("go", "env", "GOMODCACHE")))
	// go install names this executable docker. Isolate it from the runner's
	// PATH and let Go place cross-compiled binaries in linux_<arch>.
	cmd := command("go", "install", "-trimpath", broker+"@"+v)
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0",
		"GOBIN=", "GOPATH="+tmp, "GOMODCACHE="+cache)
	run(cmd)
	dir := tmp + "/bin"
	if runtime.GOOS != "linux" || runtime.GOARCH != arch {
		dir += "/linux_" + arch
	}
	must.OK(os.Rename(dir+"/docker", bin))
	checkStatic(bin, arch)
	info := binaryInfo(bin, arch)
	require(strings.HasPrefix(info, bin+": "+t.Go+"\n"), "expected %s for %s", t.Go, arch)
	require(strings.Contains(info, "\tpath\t"+broker+"\n") && strings.Contains(info, "\tmod\t"+module+"\t"+v+"\t"), "expected Mochi MQTT %s for %s", v, arch)
	license := must.OK1(os.ReadFile(cache + "/" + module + "@" + v + "/LICENSE.md"))
	require(len(license) > 0, "missing Mochi MQTT license")
	must.OK(os.WriteFile(copyright, license, 0644))
}

func caddyLicenses(t target, docs string) {
	cache := strings.TrimSpace(string(output("go", "env", "GOMODCACHE"))) + "/github.com/"
	for module, file := range map[string]string{
		"caddyserver/caddy/v2@v" + t.Caddy:      "copyright",
		"caddy-dns/cloudflare@v" + t.Cloudflare: "cloudflare.LICENSE",
	} {
		text := must.OK1(os.ReadFile(cache + module + "/LICENSE"))
		must.OK(os.WriteFile(docs+"/"+file, text, 0644))
	}
}

func metadata(t target, root, arch string, files []string, fields string) {
	var sums strings.Builder
	for _, file := range files {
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
Priority: optional
Installed-Size: %s
Depends: ca-certificates
Homepage: https://github.com/%s
%s
`, t.Name, t.Version, arch, owner, owner, size, os.Getenv("GITHUB_REPOSITORY"), fields)
	must.OK(os.WriteFile(root+"/DEBIAN/control", []byte(control), 0644))
}

func build() {
	var targets []target
	readJSON("build/targets.json", &targets)
	for _, t := range targets {
		for _, arch := range packages[t.Name].arches {
			buildDeb(t, arch)
		}
	}
}

func buildDeb(t target, arch string) {
	file := t.filename(arch)
	if _, err := os.Stat("build/" + file); err == nil {
		return
	}
	log.Print("Building ", file)
	tmp := must.OK1(os.MkdirTemp(must.OK1(filepath.Abs("build")), "package-"))
	defer os.RemoveAll(tmp)
	root := tmp + "/root"
	docs := "usr/share/doc/" + t.Name
	must.OK(os.MkdirAll(root+"/usr/bin", 0755))
	must.OK(os.MkdirAll(root+"/"+docs, 0755))
	var files []string
	var fields string
	switch t.Name {
	case caddy:
		compileCaddy(t, root+"/usr/bin/caddy", arch)
		caddyLicenses(t, root+"/"+docs)
		files = []string{"usr/bin/caddy", docs + "/copyright", docs + "/cloudflare.LICENSE"}
		fields = fmt.Sprintf(`Section: httpd
Provides: httpd, caddy (= %s)
Conflicts: caddy
Replaces: caddy
Description: Caddy %s with the Cloudflare DNS provider %s built with %s`, t.Caddy, t.Caddy, t.Cloudflare, t.Go)
	case mochi:
		compileMochi(t, tmp, root+"/usr/bin/mochi-mqtt", root+"/"+docs+"/copyright", arch)
		files = []string{"usr/bin/mochi-mqtt", docs + "/copyright"}
		fields = fmt.Sprintf("Section: net\nDescription: Mochi MQTT broker %s built with %s", t.Upstream, t.Go)
	default:
		files = prepareBinary(t, tmp, root, docs, arch)
		fields = "Section: net\nDescription: " + packages[t.Name].title
		if t.Name == telegraf {
			fields += "\nConflicts: telegraf\nReplaces: telegraf"
		}
	}
	metadata(t, root, arch, files, fields)
	run(command("dpkg-deb", "--root-owner-group", "-Zxz", "--build", root, tmp+"/"+file))
	must.OK(os.Rename(tmp+"/"+file, "build/"+file))
}
