package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/dottedmag/must"
)

func download(id int64, path string) {
	require(id != 0, "missing release asset for %s", path)
	file := must.OK1(os.Create(path))
	defer must.Do(file.Close)
	url := "repos/" + os.Getenv("GITHUB_REPOSITORY") + "/releases/assets/" + strconv.FormatInt(id, 10)
	cmd := command("gh", "api", url, "-H", "Accept: application/octet-stream")
	cmd.Stdout = file
	run(cmd)
}

func assemble() {
	releases := published()
	must.OK(os.MkdirAll("build", 0755))
	must.OK(os.Mkdir(site, 0755))
	must.OK(os.Mkdir(site+"/pool", 0755))
	if len(releases) > 0 {
		download(releases[0].KeyID, "build/previous.asc")
	}
	var tags []string
	for _, p := range requested() {
		if contains(releases, p) {
			continue
		}
		r := release{packageVersion: p, Packages: make(map[string]asset)}
		for _, arch := range packages[p.Name].arches {
			file := p.filename(arch)
			path := "build/" + file
			got := output("dpkg-deb", "--show", "--showformat=${Package}_${Version}_${Architecture}.deb", path)
			require(string(got) == file, "%s: package metadata identifies %s", path, got)
			r.Packages[arch] = asset{Digest: digest(path), Size: must.OK1(os.Stat(path)).Size()}
		}
		releases = append(releases, r)
		tags = append(tags, p.tag())
	}
	selected := forPages(releases)
	for _, r := range selected {
		for arch, a := range r.Packages {
			file := r.filename(arch)
			path := site + "/pool/" + file
			if a.ID == 0 {
				must.OK(os.Link("build/"+file, path))
			} else {
				download(a.ID, path)
				require(digest(path) == a.Digest, "SHA-256 mismatch for %s", file)
			}
		}
	}
	writeJSON("build/selected.json", selected)
	if len(tags) > 0 {
		fmt.Println("tags=" + strings.Join(tags, " "))
	}
}

func createRelease(p packageVersion) {
	title := packages[p.Name].title
	args := []string{"release", "create", p.tag(), "--target", os.Getenv("GITHUB_SHA"), "--title", title + " " + p.Version,
		"--notes", title + " for Debian " + strings.Join(packages[p.Name].arches, " and "), site + "/key.asc"}
	for _, arch := range packages[p.Name].arches {
		args = append(args, "build/"+p.filename(arch))
	}
	run(command("gh", args...))
}
