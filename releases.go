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

var stable = regexp.MustCompile("^" + triple + "$")
var binaryVersion = regexp.MustCompile(`^(` + triple + `)-1$`)

var both = []string{"amd64", "arm64"}

var packages = map[string]struct {
	prefix, title string
	version       *regexp.Regexp
	arches        []string
}{
	caddy:           {"deb-", "Caddy with Cloudflare DNS", regexp.MustCompile(`^(` + triple + `)\+cloudflare(` + triple + `)\+go(` + triple + `)-1$`), both},
	mochi:           {"deb-mochi-mqtt-", "Mochi MQTT", regexp.MustCompile(`^(` + triple + `)\+go(` + triple + `)-1$`), []string{"arm64"}},
	perses:          {"deb-perses-", "Perses", binaryVersion, []string{"amd64"}},
	alertmanager:    {"deb-alertmanager-", "Prometheus Alertmanager", binaryVersion, []string{"amd64"}},
	telegraf:        {"deb-telegraf-", "Telegraf", binaryVersion, both},
	victoriaMetrics: {"deb-victoria-metrics-", "VictoriaMetrics", binaryVersion, []string{"amd64"}},
	vmAlert:         {"deb-vmalert-", "VictoriaMetrics vmalert", binaryVersion, []string{"amd64"}},
}

type asset struct {
	ID, Size            int64
	Name, State, Digest string
}

type githubRelease struct {
	Tag               string `json:"tag_name"`
	Name              string // Cloudflare tags
	Body              string // Telegraf publishes SHA-256 sums in the release notes.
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

func latest(path string) (string, githubRelease) {
	var best string
	var selected githubRelease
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
			best = v
			selected = r
		}
	}
	require(best != "", "no stable release in %s", path)
	return best, selected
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

type packageVersion struct {
	Name, Version string
}

func (p packageVersion) tag() string { return packages[p.Name].prefix + p.Version }
func (p packageVersion) filename(arch string) string {
	return p.Name + "_" + p.Version + "_" + arch + ".deb"
}

func parseTag(tag string) (packageVersion, bool) {
	for name, pkg := range packages {
		if v, ok := strings.CutPrefix(tag, pkg.prefix); ok && pkg.version.MatchString(v) {
			return packageVersion{name, v}, true
		}
	}
	return packageVersion{}, false
}

func requested() []packageVersion {
	var result []packageVersion
	for _, tag := range strings.Fields(os.Getenv("TAGS")) {
		p, ok := parseTag(tag)
		require(ok, "invalid package tag %q", tag)
		result = append(result, p)
	}
	return result
}

type target struct {
	packageVersion
	Caddy, Cloudflare, Go string
	Upstream              string
	Archives              map[string]string
}

type release struct {
	packageVersion
	KeyID    int64
	Packages map[string]asset
}

// Both jobs read Releases so a retried publish can reuse a completed upload.
func published() []release {
	var releases []release
	for _, r := range githubList(os.Getenv("GITHUB_REPOSITORY") + "/releases") {
		pkg, ok := parseTag(r.Tag)
		if !ok || r.Draft || r.Prerelease {
			continue
		}
		p := release{packageVersion: pkg, Packages: make(map[string]asset)}
		for _, a := range r.Assets {
			if a.State != "uploaded" {
				continue
			}
			if a.Name == "key.asc" {
				p.KeyID = a.ID
			}
			for _, arch := range packages[pkg.Name].arches {
				if a.Name == pkg.filename(arch) {
					require(p.Packages[arch].ID == 0, "multiple %s packages in %s", arch, r.Tag)
					require(a.ID != 0 && a.Size > 0 && a.Digest != "", "missing asset ID, size or digest for %s", a.Name)
					p.Packages[arch] = a
				}
			}
		}
		require(len(p.Packages) == len(packages[pkg.Name].arches), "incomplete release %s", r.Tag)
		releases = append(releases, p)
	}
	return releases
}

func contains(releases []release, p packageVersion) bool {
	return slices.ContainsFunc(releases, func(r release) bool { return r.packageVersion == p })
}

// Leave space for the indexes and signatures under the GitHub Pages 1 GB limit.
const poolBudget = 990_000_000

func forPages(releases []release) []release {
	var selected []release
	var size int64
	for _, name := range []string{caddy, mochi, alertmanager, telegraf, victoriaMetrics, vmAlert, perses} {
		var group []release
		for _, r := range releases {
			if r.Name == name {
				group = append(group, r)
			}
		}
		if len(group) == 0 {
			continue
		}
		// Captures are numeric triples in Debian comparison order.
		pattern := packages[name].version
		newest := slices.MaxFunc(group, func(a, b release) int {
			x := pattern.FindStringSubmatch(a.Version)
			y := pattern.FindStringSubmatch(b.Version)
			for i := 1; i < len(x); i++ {
				if c := version.Compare("go"+x[i], "go"+y[i]); c != 0 {
					return c
				}
			}
			return 0
		})
		selected = append(selected, newest)
		for _, a := range newest.Packages {
			size += a.Size
		}
	}
	require(size <= poolBudget, "latest packages exceed the Pages size limit")
	return selected
}

func packageSet(releases []release) string {
	h := sha256.New()
	for _, r := range releases {
		for _, arch := range packages[r.Name].arches {
			fmt.Fprintf(h, "%s\t%s\n", r.filename(arch), r.Packages[arch].Digest)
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
	const path = "build/targets.json"
	must.OK(os.MkdirAll("build", 0755))
	if err := os.Remove(path); !os.IsNotExist(err) {
		must.OK(err)
	}
	core, _ := latest("caddyserver/caddy/releases")
	dns, _ := latest("caddy-dns/cloudflare/tags")
	broker, _ := latest("mochi-mqtt/server/releases")
	compiler := latestGo()
	releases := published()
	var targets []target
	caddyPkg := packageVersion{caddy, core + "+cloudflare" + dns + "+" + compiler + "-1"}
	buildCaddy := !contains(releases, caddyPkg)
	if buildCaddy {
		targets = append(targets, target{packageVersion: caddyPkg, Caddy: core, Cloudflare: dns, Go: compiler})
	}
	mochiPkg := packageVersion{mochi, broker + "+" + compiler + "-1"}
	buildMochi := !contains(releases, mochiPkg)
	if buildMochi {
		targets = append(targets, target{packageVersion: mochiPkg, Upstream: broker, Go: compiler})
	}
	for _, source := range binarySources {
		v, upstream := latest(source.repo + "/releases")
		for _, name := range source.names {
			p := packageVersion{name, v + "-1"}
			if !contains(releases, p) {
				targets = append(targets, target{packageVersion: p, Upstream: v, Archives: archiveDigests(name, v, upstream)})
			}
		}
	}
	writeJSON(path, targets)
	var tags []string
	for _, t := range targets {
		log.Print("Selected ", t.tag())
		tags = append(tags, t.tag())
	}
	if len(tags) > 0 {
		fmt.Println("tags=" + strings.Join(tags, " "))
	}
	if buildCaddy || buildMochi {
		fmt.Println("go=" + compiler[2:])
	}
	if buildCaddy {
		fmt.Println("xcaddy=true")
	}
	// A previous deployment can be recovered even if the new build fails.
	if len(releases) > 0 && !current(forPages(releases)) {
		fmt.Println("refresh=true")
	}
}
