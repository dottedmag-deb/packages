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
	packages := published()
	must.OK(os.MkdirAll("build", 0755))
	must.OK(os.Mkdir(site, 0755))
	must.OK(os.Mkdir(site+"/pool", 0755))
	if len(packages) > 0 {
		download(packages[0].KeyID, "build/previous.asc")
	}
	if v != "" && !contains(packages, v) {
		require(packageVersion.MatchString(v), "invalid package version %q", v)
		path := "build/" + filename(v)
		checkDeb(path, name, v)
		packages = append(packages, deb{Version: v, Digest: digest(path)})
		fmt.Println("release=" + v)
	}
	selected := topTen(packages)
	for _, p := range selected {
		file := filename(p.Version)
		path := site + "/pool/" + file
		if p.AssetID == 0 {
			must.OK(os.Link("build/"+file, path))
		} else {
			download(p.AssetID, path)
			require(digest(path) == p.Digest, "SHA-256 mismatch for %s", file)
		}
	}
	writeJSON("build/selected.json", selected)
}

func release(v string) {
	require(packageVersion.MatchString(v), "invalid package version %q", v)
	run(command("gh", "release", "create", "deb-"+v, "build/"+filename(v), site+"/key.asc",
		"--target", os.Getenv("GITHUB_SHA"), "--title", v, "--notes", "Caddy with Cloudflare DNS for Debian amd64"))
}
