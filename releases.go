package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/version"
	"log"
	"net/mail"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/dottedmag/must"
)

const triple = `[0-9]+\.[0-9]+\.[0-9]+`

var (
	stable         = regexp.MustCompile("^" + triple + "$")
	packageVersion = regexp.MustCompile(`^(` + triple + `)\+cloudflare(` + triple + `)-2\+go(` + triple + `)$`)
)

type asset struct {
	ID                  int64
	Name, State, Digest string
}

type githubRelease struct {
	Tag               string `json:"tag_name"`
	Name              string // Cloudflare tags
	Draft, Prerelease bool
	Assets            []asset
}

func githubList(path string) []githubRelease {
	const limit = 100
	var all []githubRelease
	for n := 1; ; n++ {
		url := fmt.Sprintf("repos/%s?per_page=%d&page=%d", path, limit, n)
		var page []githubRelease
		must.OK(json.Unmarshal(output("gh", "api", url), &page))
		all = append(all, page...)
		if len(page) < limit {
			return all
		}
	}
}

func latest(path string) (string, []asset) {
	var best string
	var assets []asset
	for _, r := range githubList(path) {
		tag := r.Tag
		if strings.HasSuffix(path, "/tags") {
			tag = r.Name
		}
		v, ok := strings.CutPrefix(tag, "v")
		if !ok || r.Draft || r.Prerelease || !stable.MatchString(v) {
			continue
		}
		if version.Compare("go"+v, "go"+best) > 0 {
			best, assets = v, r.Assets
		}
	}
	require(best != "", "no stable release in %s", path)
	return best, assets
}

func latestGo() string {
	var releases []struct {
		Version string
		Stable  bool
	}
	data := output("curl", "-fsSL", "--retry", "3", "https://go.dev/dl/?mode=json")
	must.OK(json.Unmarshal(data, &releases))
	var best string
	for _, r := range releases {
		v, ok := strings.CutPrefix(r.Version, "go")
		if ok && r.Stable && stable.MatchString(v) && version.Compare(r.Version, best) > 0 {
			best = r.Version
		}
	}
	require(best != "", "no stable Go release")
	return best
}

type target struct {
	Caddy, Cloudflare, Go string
	Digests               map[string]string
}

func (t target) version() string {
	return t.Caddy + "+cloudflare" + t.Cloudflare + "-2+" + t.Go
}

func (t target) upstream(arch string) string {
	return "caddy_" + t.Caddy + "_linux_" + arch + ".deb"
}

type release struct {
	Version  string
	KeyID    int64
	Packages map[string]asset
}

func filename(v, arch string) string { return name + "_" + v + "_" + arch + ".deb" }

// Both jobs read Releases so a retried publish can reuse a completed upload.
func published() []release {
	var releases []release
	for _, r := range githubList(os.Getenv("GITHUB_REPOSITORY") + "/releases") {
		v, ok := strings.CutPrefix(r.Tag, "deb-")
		if !ok || r.Draft || r.Prerelease || !packageVersion.MatchString(v) {
			continue
		}
		p := release{Version: v, Packages: make(map[string]asset)}
		for _, a := range r.Assets {
			if a.State != "uploaded" {
				continue
			}
			if a.Name == "key.asc" {
				p.KeyID = a.ID
			}
			for _, arch := range architectures {
				if strings.HasSuffix(a.Name, "_"+arch+".deb") {
					require(p.Packages[arch].ID == 0, "multiple %s packages in %s", arch, r.Tag)
					require(a.ID != 0 && a.Digest != "", "missing asset ID or digest for %s", a.Name)
					p.Packages[arch] = a
				}
			}
		}
		require(len(p.Packages) == len(architectures), "incomplete release %s", r.Tag)
		releases = append(releases, p)
	}
	return releases
}

func contains(releases []release, v string) bool {
	return slices.ContainsFunc(releases, func(r release) bool { return r.Version == v })
}

func topTen(releases []release) []release {
	// All three fields are numeric triples in Debian comparison order.
	slices.SortFunc(releases, func(a, b release) int {
		x := packageVersion.FindStringSubmatch(a.Version)
		y := packageVersion.FindStringSubmatch(b.Version)
		for i := 1; i <= 3; i++ {
			if c := version.Compare("go"+y[i], "go"+x[i]); c != 0 {
				return c
			}
		}
		return 0
	})
	return releases[:min(10, len(releases))]
}

func packageSet(releases []release) string {
	h := sha256.New()
	for _, r := range releases {
		for _, arch := range architectures {
			fmt.Fprintf(h, "%s\t%s\n", filename(r.Version, arch), r.Packages[arch].Digest)
		}
	}
	return fmt.Sprintf("X-Package-Set: %x", h.Sum(nil))
}

func current(releases []release) bool {
	index, err := command("curl", "-fsSL", "--retry", "2", siteURL+"InRelease").Output()
	if err != nil {
		return false
	}
	lines := strings.Split(string(index), "\n")
	if !slices.Contains(lines, packageSet(releases)) {
		return false
	}
	for _, line := range lines {
		if value, ok := strings.CutPrefix(line, "Date: "); ok {
			date, err := mail.ParseDate(value)
			return err == nil && time.Since(date) < 28*24*time.Hour
		}
	}
	return false
}

func plan() {
	const path = "build/target.json"
	must.OK(os.MkdirAll("build", 0755))
	if err := os.Remove(path); !os.IsNotExist(err) {
		must.OK(err)
	}
	caddy, assets := latest("caddyserver/caddy/releases")
	dns, _ := latest("caddy-dns/cloudflare/tags")
	t := target{Caddy: caddy, Cloudflare: dns, Go: latestGo(), Digests: make(map[string]string)}
	for _, a := range assets {
		for _, arch := range architectures {
			if a.Name == t.upstream(arch) {
				t.Digests[arch] = a.Digest
			}
		}
	}
	log.Print("Selected ", t.version())
	releases := published()
	if contains(releases, t.version()) {
		writeJSON(path, nil)
	} else {
		writeJSON(path, t)
		fmt.Printf("version=%s\ngo=%s\n", t.version(), t.Go[2:])
	}
	// A previous deployment can be recovered even if the new build fails.
	if len(releases) > 0 && !current(topTen(releases)) {
		fmt.Println("refresh=true")
	}
}
