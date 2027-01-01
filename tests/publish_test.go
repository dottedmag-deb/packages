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
	pkg    = "dottedmag-caddy-cloudflare"
	site   = "build/site/"
	first  = "2.11.0+cloudflare0.10.0+go1.27.9-1"
	second = "2.11.0+cloudflare0.10.0+go1.27.10-1"
)

func read(path string) string    { return string(must.OK1(os.ReadFile(path))) }
func write(path, text string)    { must.OK(os.WriteFile(path, []byte(text), 0644)) }
func file(v, arch string) string { return pkg + "_" + v + "_" + arch + ".deb" }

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
	write("published", `[{"tag_name":"unrelated"},{"tag_name":"deb-9.0.0+cloudflare0.1.0+go1.27.0-1","draft":true}]`)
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

func assemble(t *testing.T, v string) string {
	must.OK(os.RemoveAll(site))
	t.Setenv("VERSION", v)
	return ok(t, "publisher", "site")
}

func plan(t *testing.T, v string) {
	t.Helper()
	equal(t, ok(t, "publisher", "plan"), "version="+v+"\ngo="+os.Getenv("FIXTURE_GO"))
}

func publish(t *testing.T, v, secret string) {
	t.Helper()
	plan(t, v)
	write("builds", "")
	ok(t, "publisher", "build")
	equal(t, read("builds"), v+" amd64\n"+v+" arm64\n")
	equal(t, assemble(t, v), "release="+v)
	sign(t, secret, "")
	ok(t, "checkapt")
	ok(t, "publisher", "release")
	write("live", read(site+"InRelease"))
	equal(t, ok(t, "publisher", "plan"), "")
}

func checkSite(t *testing.T, count int, oldest string) {
	t.Helper()
	files := must.OK1(filepath.Glob(site + "pool/*.deb"))
	if len(files) != 2*count || !slices.Contains(files, site+"pool/"+file(oldest, "arm64")) {
		t.Fatalf("wrong selection: %v", files)
	}
	var paths []string
	for _, path := range files {
		base := filepath.Base(path)
		v := strings.Split(base, "_")[1]
		ok(t, "dpkg", "--compare-versions", v, "ge", oldest)
		arch := ok(t, "dpkg-deb", "-f", path, "Architecture")
		equal(t, base, file(v, arch))
		if !slices.Contains(files, site+"pool/"+file(v, "amd64")) || !slices.Contains(files, site+"pool/"+file(v, "arm64")) {
			t.Fatalf("incomplete pair for %s", v)
		}
		if read(path) != read("store/deb-"+v+"/"+base) {
			t.Fatalf("changed package %s", v)
		}
		paths = append(paths, "pool/"+base)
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

func checkPackage(t *testing.T, arch string) {
	t.Helper()
	path := site + "pool/" + file(first, arch)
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
	docs := "usr/share/doc/" + pkg + "/"
	want := []string{"DEBIAN/control", "DEBIAN/md5sums", "usr/bin/caddy", docs + "cloudflare.LICENSE", docs + "copyright"}
	if !slices.Equal(files, want) {
		t.Fatalf("%s files: got %v, want %v", arch, files, want)
	}
	equal(t, read(root+"/"+docs+"copyright"), "caddyserver/caddy/v2@v2.11.0")
	equal(t, read(root+"/"+docs+"cloudflare.LICENSE"), "caddy-dns/cloudflare@v0.10.0")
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
	for _, feed := range []string{"caddy", "tags", "go.json"} {
		original := read(feed)
		write(feed, "[]")
		run(t, "no stable", "publisher", "plan")
		write(feed, original)
	}

	publish(t, first, secret)
	checkSite(t, 1, first)
	checkPackage(t, "amd64")
	checkPackage(t, "arm64")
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
	saved := sha256.Sum256([]byte(read(site + "pool/" + file(first, "amd64"))))

	// A fresh runner can recover a failed Pages deployment from Releases.
	must.OK(os.RemoveAll("build"))
	write("live", "stale")
	equal(t, ok(t, "publisher", "plan"), "refresh=true")
	equal(t, assemble(t, first), "")
	sign(t, ok(t, "keygen"), "does not match")
	sign(t, secret, "")
	equal(t, read(site+"key.asc"), read("store/deb-"+first+"/key.asc"))
	ok(t, "checkapt", first)
	old := time.Now().UTC().Add(-29 * 24 * time.Hour).Format(time.RFC1123Z)
	write("live", regexp.MustCompile(`(?m)^Date: .*$`).ReplaceAllString(read(site+"InRelease"), "Date: "+old))
	equal(t, ok(t, "publisher", "plan"), "refresh=true")
	write("live", read(site+"InRelease"))
	write("go.json", strings.Replace(read("go.json"), "1.26.12", "1.26.13", 1))
	equal(t, ok(t, "publisher", "plan"), "")

	// A Go-only upgrade still permits recovery when compilation fails.
	write("go.json", `[{"version":"go1.27.10","stable":true},{"version":"go1.27.9","stable":true}]`)
	write("live", "stale")
	equal(t, ok(t, "publisher", "plan"), "version="+second+"\ngo=1.27.10\nrefresh=true")
	run(t, "expected go1.27.10", "publisher", "build")
	equal(t, assemble(t, ""), "")
	sign(t, secret, "")
	ok(t, "checkapt", first)
	write("live", read(site+"InRelease"))
	t.Setenv("FIXTURE_GO", "1.27.10")
	publish(t, second, secret)
	if !strings.Contains(ok(t, "checkapt"), second) {
		t.Fatal("APT did not select the compiler update")
	}

	write("tags", `[{"name":"v0.10.0"},{"name":"v0.12.0"},{"name":"v0.11.0"}]`)
	publish(t, "2.11.0+cloudflare0.12.0+go1.27.10-1", secret)
	caddyFeed("2.11.0", "2.13.0", "2.12.0")
	publish(t, "2.13.0+cloudflare0.12.0+go1.27.10-1", secret)
	checkSite(t, 4, first)

	// Publish older versions later to make release order differ from Debian order.
	older := []string{"2.9.0+cloudflare0.10.0+go1.27.9-1"}
	for i := 8; i <= 10; i++ {
		older = append(older, fmt.Sprintf("2.10.0+cloudflare0.9.0+go1.27.%d-1", i))
	}
	for i := 1; i <= 4; i++ {
		older = append(older, fmt.Sprintf("2.10.0+cloudflare0.10.0+go1.27.%d-1", i))
	}
	for _, v := range older {
		for _, arch := range []string{"amd64", "arm64"} {
			write("fixture/DEBIAN/control", fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: %s\nDescription: Fixture\nMaintainer: Test <test@example.org>\n", pkg, v, arch))
			ok(t, "dpkg-deb", "--root-owner-group", "--build", "fixture", "build/"+file(v, arch))
		}
		t.Setenv("VERSION", v)
		ok(t, "publisher", "release")
	}
	equal(t, ok(t, "publisher", "plan"), "refresh=true")
	equal(t, assemble(t, ""), "")
	sign(t, secret, "")
	write("live", read(site+"InRelease"))
	checkSite(t, 10, older[2])
	ok(t, "checkapt", older[2])

	caddyFeed("2.14.0", "2.13.0")
	plan(t, "2.14.0+cloudflare0.12.0+go1.27.10-1")
	t.Setenv("WRONG_MODULE", "arm64")
	run(t, "missing Cloudflare module", "publisher", "build")
	t.Setenv("WRONG_MODULE", "")
	caddyFeed("2.14.0", "2.15.0")
	write("tags", `[{"name":"v0.13.0"}]`)
	write("go.json", `[{"version":"go1.28.0","stable":true}]`)
	t.Setenv("FIXTURE_GO", "1.28.0")
	last := "2.15.0+cloudflare0.13.0+go1.28.0-1"
	publish(t, last, secret)
	checkSite(t, 10, older[3])
	if sha256.Sum256([]byte(read(site+"pool/"+file(first, "amd64")))) != saved {
		t.Fatal("first package changed")
	}

	if len(must.OK1(os.ReadDir("store"))) != 13 {
		t.Fatal("expected 13 releases")
	}
	caddyFeed("2.9.0")
	write("tags", `[{"name":"v0.10.0"}]`)
	write("go.json", `[{"version":"go1.27.9","stable":true}]`)
	equal(t, ok(t, "publisher", "plan"), "")

	write(site+"InRelease", strings.Replace(read("live"), "Date: ", "Date: tampered ", 1))
	run(t, "not signed", "checkapt")
	must.OK(os.RemoveAll(site))
	write("store/deb-"+last+"/"+file(last, "arm64"), "corrupt")
	run(t, "SHA-256 mismatch", "publisher", "site")
}
