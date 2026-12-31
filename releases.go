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
	packageVersion = regexp.MustCompile(`^(` + triple + `)\+cloudflare(` + triple + `)-1\+go(` + triple + `)$`)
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
	Caddy, Cloudflare, Go, Digest string
}

func (t target) version() string {
	return t.Caddy + "+cloudflare" + t.Cloudflare + "-1+" + t.Go
}

func (t target) upstream() string {
	return "caddy_" + t.Caddy + "_linux_amd64.deb"
}

type deb struct {
	Version, Digest string
	AssetID, KeyID  int64
}

func filename(v string) string { return name + "_" + v + "_amd64.deb" }

// Both jobs read Releases so a retried publish can reuse a completed upload.
func published() []deb {
	var packages []deb
	for _, r := range githubList(os.Getenv("GITHUB_REPOSITORY") + "/releases") {
		v, ok := strings.CutPrefix(r.Tag, "deb-")
		if !ok || r.Draft || r.Prerelease || !packageVersion.MatchString(v) {
			continue
		}
		p := deb{Version: v}
		for _, a := range r.Assets {
			if a.State != "uploaded" {
				continue
			}
			switch {
			case a.Name == "key.asc":
				p.KeyID = a.ID
			case strings.HasSuffix(a.Name, ".deb"):
				require(p.AssetID == 0, "multiple packages in %s", r.Tag)
				p.AssetID, p.Digest = a.ID, a.Digest
			}
		}
		require(p.AssetID != 0 && p.Digest != "", "missing package or digest in %s", r.Tag)
		packages = append(packages, p)
	}
	return packages
}

func contains(packages []deb, v string) bool {
	return slices.ContainsFunc(packages, func(p deb) bool { return p.Version == v })
}

func topTen(packages []deb) []deb {
	// All three fields are numeric triples in Debian comparison order.
	slices.SortFunc(packages, func(a, b deb) int {
		x := packageVersion.FindStringSubmatch(a.Version)
		y := packageVersion.FindStringSubmatch(b.Version)
		for i := 1; i <= 3; i++ {
			if c := version.Compare("go"+y[i], "go"+x[i]); c != 0 {
				return c
			}
		}
		return 0
	})
	return packages[:min(10, len(packages))]
}

func packageSet(packages []deb) string {
	h := sha256.New()
	for _, p := range packages {
		fmt.Fprintf(h, "%s\t%s\n", p.Version, p.Digest)
	}
	return fmt.Sprintf("X-Package-Set: %x", h.Sum(nil))
}

func current(packages []deb) bool {
	index, err := command("curl", "-fsSL", "--retry", "2", siteURL+"InRelease").Output()
	if err != nil {
		return false
	}
	lines := strings.Split(string(index), "\n")
	if !slices.Contains(lines, packageSet(packages)) {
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
	t := target{Caddy: caddy, Cloudflare: dns, Go: latestGo()}
	for _, a := range assets {
		if a.Name == t.upstream() {
			t.Digest = a.Digest
		}
	}
	log.Print("Selected ", t.version())
	packages := published()
	if contains(packages, t.version()) {
		writeJSON(path, nil)
	} else {
		writeJSON(path, t)
		fmt.Printf("version=%s\ngo=%s\n", t.version(), t.Go[2:])
	}
	// A previous deployment can be recovered even if the new build fails.
	if len(packages) > 0 && !current(topTen(packages)) {
		fmt.Println("refresh=true")
	}
}
