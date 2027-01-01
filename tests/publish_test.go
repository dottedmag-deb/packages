package tests

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dottedmag/must"
)

const (
	pkg      = "dottedmag-caddy-cloudflare"
	mqPkg    = "dottedmag-mochi-mqtt"
	mqFirst  = "2.7.9+go1.27.9-1"
	mqSecond = "2.7.9+go1.27.10-1"
	mqLast   = "2.7.9+go1.28.0-1"
	psPkg    = "dottedmag-perses"
	psFirst  = "0.55.2-1"
	amPkg    = "dottedmag-alertmanager"
	amFirst  = "0.10.0-1"
	site     = "build/site/"
	first    = "2.11.0+cloudflare0.10.0+go1.27.9-1"
	second   = "2.11.0+cloudflare0.10.0+go1.27.10-1"
	last     = "2.15.0+cloudflare0.13.0+go1.28.0-1"
)

func read(path string) string          { return string(must.OK1(os.ReadFile(path))) }
func write(path, text string)          { must.OK(os.WriteFile(path, []byte(text), 0644)) }
func file(name, v, arch string) string { return name + "_" + v + "_" + arch + ".deb" }

func run(t *testing.T, wantFailure string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if (err != nil) != (wantFailure != "") || !strings.Contains(stderr.String(), wantFailure) {
		t.Fatalf("%v: %v\n%s\n%s", args, err, out, &stderr)
	}
	return strings.TrimSpace(string(out))
}

func ok(t *testing.T, args ...string) string {
	t.Helper()
	return run(t, "", args...)
}

func equal(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func setup(t *testing.T) {
	root := t.TempDir()
	must.OK(os.Mkdir(root+"/keys", 0700))
	for _, dir := range []string{"bin", "assets", "store", "fixture/DEBIAN"} {
		must.OK(os.MkdirAll(filepath.Join(root, dir), 0755))
	}
	for name, path := range map[string]string{"publisher": "..", "keygen": "../keygen", "checkapt": "./checkapt", "fixture": "./fixture"} {
		ok(t, "go", "build", "-o", root+"/bin/"+name, path)
	}
	for _, tool := range []string{"xcaddy", "go", "gh", "curl"} {
		must.OK(os.Symlink("fixture", root+"/bin/"+tool))
	}
	old := must.OK1(os.Getwd())
	must.OK(os.Chdir(root))
	t.Cleanup(func() { must.OK(os.Chdir(old)) })
	t.Setenv("PATH", root+"/bin:"+os.Getenv("PATH"))
	t.Setenv("GNUPGHOME", root+"/keys")
	t.Setenv("LC_ALL", "C")
	t.Setenv("GITHUB_REPOSITORY", "example/caddy")
	t.Setenv("GITHUB_REPOSITORY_OWNER", "example")
	t.Setenv("GITHUB_SHA", strings.Repeat("a", 40))
	t.Setenv("FIXTURE_GO", "1.27.9")
	t.Setenv("WRONG_MODULE", "")
	staticFeed("influxdata/telegraf", "1.10.0", "")
	staticFeed("VictoriaMetrics/VictoriaMetrics", "1.20.0", "")
	staticFeed("perses/perses", "0.55.2", "")
	mochiFeed("2.7.9", "")
	write("published", `[{"tag_name":"unrelated"},{"tag_name":"deb-9.0.0+cloudflare0.1.0+go1.27.0-1","draft":true}]`)
}

func mochiFeed(v, fault string) {
	write("mochi", fmt.Sprintf(`[{"tag_name":"v2.7.8"},{"tag_name":"v%s"},{"tag_name":"v2.8.0","prerelease":true}]`, v))
	write("broker-"+v+"-arm64", executable("mochi-mqtt", v, "arm64", fault))
}

func caddyFeed(versions ...string) {
	var releases []string
	for _, v := range versions {
		releases = append(releases, fmt.Sprintf(`{"tag_name":"v%s"}`, v))
	}
	write("caddy", "["+strings.Join(releases, ",")+`,{"tag_name":"v3.0.0-rc.1"},{"tag_name":"v3.1.0","prerelease":true},{"tag_name":"v3.2.0","draft":true}]`)
}

func sign(t *testing.T, secret, wantFailure string) {
	t.Setenv("APT_SIGNING_KEY", secret)
	run(t, wantFailure, "publisher", "sign")
	t.Setenv("APT_SIGNING_KEY", "")
}

func assemble(t *testing.T, tags string) string {
	must.OK(os.RemoveAll(site))
	t.Setenv("TAGS", tags)
	return ok(t, "publisher", "site")
}

func plan(t *testing.T, tags string) {
	t.Helper()
	equal(t, ok(t, "publisher", "plan"), "tags="+tags+"\ngo="+os.Getenv("FIXTURE_GO")+"\nxcaddy=true")
}

func publish(t *testing.T, v, secret string) {
	t.Helper()
	tags := "deb-" + v
	switch v {
	case first:
		tags += " deb-mochi-mqtt-" + mqFirst + " deb-alertmanager-" + amFirst + " " + firstStatic + " deb-perses-" + psFirst
	case second:
		tags += " deb-mochi-mqtt-" + mqSecond
	case last:
		tags += " deb-mochi-mqtt-" + mqLast
	}
	plan(t, tags)
	write("builds", "")
	ok(t, "publisher", "build")
	equal(t, read("builds"), v+" amd64\n"+v+" arm64\n")
	equal(t, assemble(t, tags), "tags="+tags)
	sign(t, secret, "")
	ok(t, "checkapt")
	ok(t, "publisher", "release")
	write("live", read(site+"InRelease"))
	equal(t, ok(t, "publisher", "plan"), "")
}

func expectedArches(name string) []string {
	switch name {
	case pkg, tgPkg:
		return []string{"amd64", "arm64"}
	case mqPkg:
		return []string{"arm64"}
	default:
		return []string{"amd64"}
	}
}

func checkSite(t *testing.T, caddy, alertmanager, telegraf, victoria, mochi, perses string) {
	t.Helper()
	var paths []string
	for name, want := range map[string]struct{ version, prefix string }{
		pkg:   {caddy, "deb-"},
		mqPkg: {mochi, "deb-mochi-mqtt-"},
		psPkg: {perses, "deb-perses-"},
		amPkg: {alertmanager, "deb-alertmanager-"},
		tgPkg: {telegraf, "deb-telegraf-"},
		vmPkg: {victoria, "deb-victoria-metrics-"},
		vaPkg: {victoria, "deb-vmalert-"},
	} {
		stored := must.OK1(filepath.Glob("store/" + want.prefix + want.version + "/*.deb"))
		if len(stored) != len(expectedArches(name)) {
			t.Fatalf("unexpected release files for %s: %v", name, stored)
		}
		for _, arch := range expectedArches(name) {
			base := file(name, want.version, arch)
			path := site + "pool/" + base
			equal(t, ok(t, "dpkg-deb", "-f", path, "Architecture"), arch)
			if read(path) != read("store/"+want.prefix+want.version+"/"+base) {
				t.Fatalf("changed package %s", base)
			}
			paths = append(paths, "pool/"+base)
		}
	}
	slices.Sort(paths)
	files := must.OK1(filepath.Glob(site + "pool/*.deb"))
	if len(paths) != len(files) {
		t.Fatalf("unexpected files: %v", files)
	}
	for filename, pattern := range map[string]string{"Packages": `(?m)^Filename: (pool/.*)$`, "index.html": `href="(pool/[^"]+)"`} {
		var got []string
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(read(site+filename), -1) {
			got = append(got, m[1])
		}
		slices.Sort(got)
		if !slices.Equal(got, paths) {
			t.Fatalf("%s lists %v, want %v", filename, got, paths)
		}
	}
}

func checkPackage(t *testing.T, name, version, arch string) {
	t.Helper()
	path := site + "pool/" + file(name, version, arch)
	equal(t, ok(t, "dpkg-deb", "-f", path, "Depends"), "ca-certificates")
	root := t.TempDir()
	ok(t, "dpkg-deb", "--raw-extract", path, root)
	var files []string
	must.OK(fs.WalkDir(os.DirFS(root), ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	}))
	docs := "usr/share/doc/" + name + "/"
	if name == mqPkg || name == psPkg {
		tool := strings.TrimPrefix(name, "dottedmag-")
		bin := "usr/bin/" + tool
		want := []string{"DEBIAN/control", "DEBIAN/md5sums", bin, docs + "copyright"}
		v, _, _ := strings.Cut(strings.TrimSuffix(version, "-1"), "+")
		license := "Mochi " + v
		if name == psPkg {
			license = "Perses " + v
			const dir = "usr/share/perses/plugins-archive/"
			data, chart := dir+"Prometheus-0.59.2.tar.gz", dir+"TimeSeriesChart-0.14.2.tar.gz"
			want = append(want, data, chart)
			equal(t, read(root+"/"+data), "data "+v)
			equal(t, read(root+"/"+chart), "chart "+v)
		}
		if !slices.Equal(files, want) || must.OK1(os.Stat(root+"/"+bin)).Mode().Perm() != 0755 {
			t.Fatalf("unexpected package contents for %s: %v", name, files)
		}
		equal(t, read(root+"/"+bin), executable(tool, v, arch, ""))
		equal(t, read(root+"/"+docs+"copyright"), license)
		return
	}
	if name == tgPkg || name == vmPkg || name == vaPkg {
		tool := strings.TrimPrefix(name, "dottedmag-")
		want := []string{"DEBIAN/control", "DEBIAN/md5sums", "usr/bin/" + tool, docs + "copyright"}
		if !slices.Equal(files, want) {
			t.Fatalf("%s files: got %v, want %v", path, files, want)
		}
		repo := "VictoriaMetrics/VictoriaMetrics"
		if name == tgPkg {
			repo = "influxdata/telegraf"
			equal(t, ok(t, "dpkg-deb", "-f", path, "Conflicts"), "telegraf")
		}
		v := strings.TrimSuffix(version, "-1")
		bin := root + "/usr/bin/" + tool
		equal(t, read(bin), executable(tool, v, arch, ""))
		if must.OK1(os.Stat(bin)).Mode().Perm() != 0755 {
			t.Fatalf("%s isn't executable", bin)
		}
		equal(t, read(root+"/"+docs+"copyright"), repo+"/v"+v)
		return
	}
	if name == amPkg {
		want := []string{"DEBIAN/control", "DEBIAN/md5sums", "usr/bin/alertmanager", docs + "NOTICE", docs + "copyright"}
		if !slices.Equal(files, want) {
			t.Fatalf("%s files: got %v, want %v", arch, files, want)
		}
		bin := root + "/usr/bin/alertmanager"
		equal(t, read(bin), amBinary(strings.TrimSuffix(version, "-1"), arch))
		if must.OK1(os.Stat(bin)).Mode().Perm() != 0755 {
			t.Fatal("expected an executable Alertmanager")
		}
		equal(t, read(root+"/"+docs+"copyright"), "license "+arch)
		equal(t, read(root+"/"+docs+"NOTICE"), "notice "+arch)
		return
	}
	want := []string{"DEBIAN/control", "DEBIAN/md5sums", "usr/bin/caddy", docs + "cloudflare.LICENSE", docs + "copyright"}
	if !slices.Equal(files, want) {
		t.Fatalf("%s files: got %v, want %v", arch, files, want)
	}
	equal(t, read(root+"/"+docs+"copyright"), "caddyserver/caddy/v2@v2.11.0")
	equal(t, read(root+"/"+docs+"cloudflare.LICENSE"), "caddy-dns/cloudflare@v0.10.0")
}

func archive(t *testing.T, name, v, tag string) {
	t.Helper()
	for _, arch := range expectedArches(name) {
		write("fixture/DEBIAN/control", fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: %s\nDescription: Fixture\nMaintainer: Test <test@example.org>\n", name, v, arch))
		ok(t, "dpkg-deb", "--root-owner-group", "--build", "fixture", "build/"+file(name, v, arch))
	}
	t.Setenv("TAGS", tag)
	ok(t, "publisher", "release")
}

func TestPublishing(t *testing.T) {
	setup(t)
	var fingerprint bytes.Buffer
	gen := exec.Command("keygen")
	gen.Stderr = &fingerprint
	secret := string(must.OK1(gen.Output()))
	if !strings.HasPrefix(secret, "-----BEGIN PGP PRIVATE KEY BLOCK-----\n") || !strings.HasSuffix(secret, "-----END PGP PRIVATE KEY BLOCK-----\n") {
		t.Fatal("expected an armored private key on stdout")
	}
	caddyFeed("2.8.0", "2.11.0", "2.9.0")
	write("tags", `[{"name":"v0.9.0"},{"name":"v0.10.0"},{"name":"v1.0.0-rc.1"}]`)
	write("go.json", `[{"version":"go1.28rc1"},{"version":"go1.27.9","stable":true},{"version":"go1.26.12","stable":true}]`)
	amFeed("0.10.0", "")
	for _, feed := range []string{"caddy", "tags", "go.json", "mochi", "alertmanager", "telegraf", "victoria", "perses"} {
		original := read(feed)
		write(feed, "[]")
		run(t, "no stable", "publisher", "plan")
		write(feed, original)
	}

	publish(t, first, secret)
	checkSite(t, first, amFirst, "1.10.0-1", "1.20.0-1", mqFirst, psFirst)
	if built := must.OK1(filepath.Glob("build/*.deb")); len(built) != 9 {
		t.Fatalf("unexpected builds: %v", built)
	}
	for name, version := range map[string]string{pkg: first, mqPkg: mqFirst, psPkg: psFirst, amPkg: amFirst, tgPkg: "1.10.0-1", vmPkg: "1.20.0-1", vaPkg: "1.20.0-1"} {
		for _, arch := range expectedArches(name) {
			checkPackage(t, name, version, arch)
		}
	}
	info := ok(t, "gpg", "--batch", "--with-colons", "--show-keys", site+"key.asc")
	match := regexp.MustCompile(`(?m)^pub:[^:]*:4096:1:.*\nfpr:::::::::([0-9A-F]+):`).FindStringSubmatch(info)
	if match == nil {
		t.Fatal("expected an RSA-4096 public key and fingerprint")
	}
	if fingerprint.String() != "Fingerprint: "+match[1]+"\n" {
		t.Fatal("expected the public fingerprint on stderr")
	}
	ok(t, "gpg", "--batch", "--import", site+"key.asc")
	ok(t, "gpg", "--batch", "--verify", site+"Release.gpg", site+"Release")
	saved := sha256.Sum256([]byte(read(site + "pool/" + file(pkg, first, "amd64"))))

	// A fresh runner can recover a failed Pages deployment from Releases.
	must.OK(os.RemoveAll("build"))
	write("live", "stale")
	equal(t, ok(t, "publisher", "plan"), "refresh=true")
	equal(t, assemble(t, "deb-"+first), "")
	sign(t, ok(t, "keygen"), "does not match")
	sign(t, secret, "")
	equal(t, read(site+"key.asc"), read("store/deb-"+first+"/key.asc"))
	ok(t, "checkapt")
	old := time.Now().UTC().Add(-29 * 24 * time.Hour).Format(time.RFC1123Z)
	write("live", regexp.MustCompile(`(?m)^Date: .*$`).ReplaceAllString(read(site+"InRelease"), "Date: "+old))
	equal(t, ok(t, "publisher", "plan"), "refresh=true")
	write("live", read(site+"InRelease"))
	write("go.json", strings.Replace(read("go.json"), "1.26.12", "1.26.13", 1))
	equal(t, ok(t, "publisher", "plan"), "")

	// A Go-only upgrade still permits recovery when compilation fails.
	write("go.json", `[{"version":"go1.27.10","stable":true},{"version":"go1.27.9","stable":true}]`)
	write("live", "stale")
	equal(t, ok(t, "publisher", "plan"), "tags=deb-"+second+" deb-mochi-mqtt-"+mqSecond+"\ngo=1.27.10\nxcaddy=true\nrefresh=true")
	run(t, "expected go1.27.10", "publisher", "build")
	equal(t, assemble(t, ""), "")
	sign(t, secret, "")
	ok(t, "checkapt")
	write("live", read(site+"InRelease"))
	t.Setenv("FIXTURE_GO", "1.27.10")
	publish(t, second, secret)
	if !strings.Contains(ok(t, "checkapt"), second) {
		t.Fatal("APT did not select the compiler update")
	}

	write("tags", `[{"name":"v0.10.0"},{"name":"v0.12.0"},{"name":"v0.11.0"}]`)
	publish(t, "2.11.0+cloudflare0.12.0+go1.27.10-1", secret)
	caddyFeed("2.11.0", "2.13.0", "2.12.0")
	const current = "2.13.0+cloudflare0.12.0+go1.27.10-1"
	publish(t, current, secret)
	checkSite(t, current, amFirst, "1.10.0-1", "1.20.0-1", mqSecond, psFirst)

	// Adding older releases leaves a current site alone. A later refresh
	// must also select the highest versions, independent of upload order.
	const oldCaddy = "2.9.0+cloudflare0.10.0+go1.27.9-1"
	archive(t, pkg, oldCaddy, "deb-"+oldCaddy)
	archive(t, amPkg, "0.9.11-1", "deb-alertmanager-0.9.11-1")
	equal(t, ok(t, "publisher", "plan"), "")
	write("live", "stale")
	equal(t, ok(t, "publisher", "plan"), "refresh=true")
	equal(t, assemble(t, ""), "")
	sign(t, secret, "")
	write("live", read(site+"InRelease"))
	checkSite(t, current, amFirst, "1.10.0-1", "1.20.0-1", mqSecond, psFirst)
	ok(t, "checkapt")

	caddyFeed("2.14.0", "2.13.0")
	plan(t, "deb-2.14.0+cloudflare0.12.0+go1.27.10-1")
	t.Setenv("WRONG_MODULE", "arm64")
	run(t, "missing Cloudflare module", "publisher", "build")
	t.Setenv("WRONG_MODULE", "")
	caddyFeed("2.14.0", "2.15.0")
	write("tags", `[{"name":"v0.13.0"}]`)
	write("go.json", `[{"version":"go1.28.0","stable":true}]`)
	t.Setenv("FIXTURE_GO", "1.28.0")
	publish(t, last, secret)
	checkSite(t, last, amFirst, "1.10.0-1", "1.20.0-1", mqLast, psFirst)
	if sha256.Sum256([]byte(read("store/deb-"+first+"/"+file(pkg, first, "amd64")))) != saved {
		t.Fatal("first package changed")
	}

	if len(must.OK1(os.ReadDir("store"))) != 15 {
		t.Fatal("expected 6 Caddy, 3 Mochi, 2 Alertmanager and 4 other releases")
	}
	caddyFeed("2.9.0")
	write("tags", `[{"name":"v0.10.0"}]`)
	write("go.json", `[{"version":"go1.27.9","stable":true}]`)
	equal(t, ok(t, "publisher", "plan"), "")

	write(site+"InRelease", strings.Replace(read("live"), "Date: ", "Date: tampered ", 1))
	run(t, "not signed", "checkapt")
	must.OK(os.RemoveAll(site))
	write("store/deb-"+last+"/"+file(pkg, last, "arm64"), "corrupt")
	run(t, "SHA-256 mismatch", "publisher", "site")
}
