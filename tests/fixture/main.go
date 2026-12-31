// Command fixture stands in for network and compiler commands on the test PATH.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dottedmag/must"
)

func read(path string) []byte        { return must.OK1(os.ReadFile(path)) }
func write(path string, data []byte) { must.OK(os.WriteFile(path, data, 0644)) }

func appendLine(file, line string) {
	f := must.OK1(os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644))
	defer must.Do(f.Close)
	must.OK1(fmt.Fprintln(f, line))
}

func create(tag string, files []string) {
	dir := "store/" + tag
	must.OK(os.Mkdir(dir, 0755))
	var assets []map[string]any
	for _, file := range files {
		id := len(must.OK1(os.ReadDir("assets"))) + 1
		data := read(file)
		path := dir + "/" + filepath.Base(file)
		write(path, data)
		must.OK(os.Link(path, fmt.Sprintf("assets/%d", id)))
		assets = append(assets, map[string]any{"id": id, "name": filepath.Base(file), "state": "uploaded", "digest": fmt.Sprintf("sha256:%x", sha256.Sum256(data))})
	}
	var published []json.RawMessage
	must.OK(json.Unmarshal(read("published"), &published))
	item := must.OK1(json.Marshal(map[string]any{"tag_name": tag, "assets": assets}))
	write("published", must.OK1(json.Marshal(append(published, item))))
}

func github(args []string) {
	if args[0] == "release" && args[1] == "create" && args[3] == "--target" && args[4] == os.Getenv("GITHUB_SHA") {
		create(args[2], args[9:])
		return
	}
	switch args[1] {
	case "repos/caddyserver/caddy/releases?per_page=100&page=1":
		os.Stdout.Write(read("caddy"))
	case "repos/caddy-dns/cloudflare/tags?per_page=100&page=1":
		os.Stdout.Write(read("tags"))
	case "repos/example/caddy/releases?per_page=100&page=1":
		// The package releases are on the second page.
		fmt.Printf("[%s{}]\n", strings.Repeat(`{"tag_name":"unrelated"},`, 99))
	case "repos/example/caddy/releases?per_page=100&page=2":
		fmt.Println(string(read("published")))
	default:
		id, ok := strings.CutPrefix(args[1], "repos/example/caddy/releases/assets/")
		if !ok || args[3] != "Accept: application/octet-stream" {
			panic(args)
		}
		os.Stdout.Write(read("assets/" + id))
	}
}

func main() {
	args := os.Args[1:]
	switch filepath.Base(os.Args[0]) {
	case "gh":
		github(args)
	case "curl":
		switch url := args[len(args)-1]; url {
		case "https://go.dev/dl/?mode=json":
			os.Stdout.Write(read("go.json"))
		case "https://deb.dottedmag.net/InRelease":
			os.Stdout.Write(read("live"))
		default:
			_, file, ok := strings.Cut(url, "_linux_")
			if !ok || args[3] != "-o" {
				panic(args)
			}
			write(args[4], read("upstream_"+file))
		}
	case "go":
		switch args[0] {
		case "version":
			v := strings.Fields(string(read("compiled")))
			if os.Getenv("WRONG_MODULE") == v[2] {
				v[1] = "0.0.0"
			}
			fmt.Printf("%s: go%s\n", args[2], os.Getenv("FIXTURE_GO"))
			fmt.Printf("\tdep\tgithub.com/caddyserver/caddy/v2\tv%s\thash\n", v[0])
			fmt.Printf("\tdep\tgithub.com/caddy-dns/cloudflare\tv%s\thash\n", v[1])
			fmt.Printf("\tbuild\tGOOS=linux\n\tbuild\tGOARCH=%s\n", v[2])
		case "env":
			fmt.Println(must.OK1(filepath.Abs("modules")))
		default:
			panic(args)
		}
	case "xcaddy":
		core := strings.TrimPrefix(args[1], "v")
		dns := strings.TrimPrefix(args[3], "github.com/caddy-dns/cloudflare@v")
		arch := os.Getenv("GOARCH")
		appendLine("builds", core+"+cloudflare"+dns+"-2+go"+os.Getenv("FIXTURE_GO")+" "+arch)
		write("compiled", []byte(core+" "+dns+" "+arch))
		for _, module := range []string{"caddyserver/caddy/v2@v" + core, "caddy-dns/cloudflare@v" + dns} {
			dir := "modules/github.com/" + module
			must.OK(os.MkdirAll(dir, 0755))
			write(dir+"/LICENSE", []byte("license"))
		}
		must.OK(os.Link(must.OK1(os.Executable()), args[5]))
	case "caddy":
		v := strings.Fields(string(read("compiled")))
		if v[2] != runtime.GOARCH {
			panic("attempted to execute a foreign binary")
		}
		switch args[0] {
		case "version":
			fmt.Println("v" + v[0] + " hash")
		case "list-modules":
			fmt.Println("dns.providers.cloudflare v" + v[1])
		case "validate":
			must.OK1(os.Stat(args[2]))
		default:
			panic(args)
		}
	default:
		panic(args)
	}
}
