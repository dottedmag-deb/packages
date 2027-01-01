package main

import (
	"fmt"
	"os"
	"strconv"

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

func assemble(v string) {
	releases := published()
	must.OK(os.MkdirAll("build", 0755))
	must.OK(os.Mkdir(site, 0755))
	must.OK(os.Mkdir(site+"/pool", 0755))
	if len(releases) > 0 {
		download(releases[0].KeyID, "build/previous.asc")
	}
	if v != "" && !contains(releases, v) {
		require(packageVersion.MatchString(v), "invalid package version %q", v)
		r := release{Version: v, Packages: make(map[string]asset)}
		for _, arch := range architectures {
			file := filename(v, arch)
			path := "build/" + file
			got := output("dpkg-deb", "--show", "--showformat=${Package}_${Version}_${Architecture}.deb", path)
			require(string(got) == file, "%s: package metadata identifies %s", path, got)
			r.Packages[arch] = asset{Digest: digest(path)}
		}
		releases = append(releases, r)
		fmt.Println("release=" + v)
	}
	selected := topTen(releases)
	for _, r := range selected {
		for arch, a := range r.Packages {
			file := filename(r.Version, arch)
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
}

func createRelease(v string) {
	require(packageVersion.MatchString(v), "invalid package version %q", v)
	args := []string{"release", "create", "deb-" + v, "--target", os.Getenv("GITHUB_SHA"), "--title", v,
		"--notes", "Caddy with Cloudflare DNS for Debian amd64 and arm64", site + "/key.asc"}
	for _, arch := range architectures {
		args = append(args, "build/"+filename(v, arch))
	}
	run(command("gh", args...))
}
