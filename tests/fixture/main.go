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
		assets = append(assets, map[string]any{"id": id, "name": filepath.Base(file), "state": "uploaded", "size": len(data), "digest": fmt.Sprintf("sha256:%x", sha256.Sum256(data))})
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
	case "repos/mochi-mqtt/server/releases?per_page=100&page=1":
		os.Stdout.Write(read("mochi"))
	case "repos/perses/perses/releases?per_page=100&page=1":
		os.Stdout.Write(read("perses"))
	case "repos/prometheus/alertmanager/releases?per_page=100&page=1":
		os.Stdout.Write(read("alertmanager"))
	case "repos/influxdata/telegraf/releases?per_page=100&page=1":
		os.Stdout.Write(read("telegraf"))
	case "repos/VictoriaMetrics/VictoriaMetrics/releases?per_page=100&page=1":
		os.Stdout.Write(read("victoria"))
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
			name := filepath.Base(url)
			if name == "LICENSE" {
				os.Stdout.Write(read(strings.TrimPrefix(url, "https://raw.githubusercontent.com/")))
				return
			}
			var prefix string
			switch {
			case strings.HasPrefix(name, "perses_"):
				prefix = "https://github.com/perses/perses/releases/download/v" + strings.Split(name, "_")[1] + "/"
			case strings.HasPrefix(name, "alertmanager-"):
				v := strings.Split(strings.TrimPrefix(name, "alertmanager-"), ".linux-")[0]
				prefix = "https://github.com/prometheus/alertmanager/releases/download/v" + v + "/"
			case strings.HasPrefix(name, "telegraf-"):
				prefix = "https://dl.influxdata.com/telegraf/releases/"
			case strings.HasPrefix(name, "victoria-metrics-"), strings.HasPrefix(name, "vmutils-"):
				_, v, _ := strings.Cut(name, "-v")
				prefix = "https://github.com/VictoriaMetrics/VictoriaMetrics/releases/download/v" + strings.TrimSuffix(v, ".tar.gz") + "/"
			}
			if prefix == "" || url != prefix+name || args[len(args)-3] != "-o" {
				panic(args)
			}
			appendLine("downloads", name)
			must.OK(os.Link(name, args[len(args)-2]))
		}
	case "go":
		switch args[0] {
		case "install":
			const module = "github.com/mochi-mqtt/server/v2"
			v, ok := strings.CutPrefix(args[len(args)-1], module+"/cmd/docker@v")
			if !ok || os.Getenv("GOOS") != "linux" || os.Getenv("CGO_ENABLED") != "0" || os.Getenv("GOBIN") != "" {
				panic(args)
			}
			arch := os.Getenv("GOARCH")
			dir := os.Getenv("GOPATH") + "/bin"
			if arch != runtime.GOARCH {
				dir += "/linux_" + arch
			}
			must.OK(os.MkdirAll(dir, 0755))
			must.OK(os.WriteFile(dir+"/docker", read("broker-"+v+"-"+arch), 0755))
			src := os.Getenv("GOMODCACHE") + "/" + module + "@v" + v
			must.OK(os.MkdirAll(src, 0755))
			write(src+"/LICENSE.md", []byte("Mochi "+v))
			appendLine("brokers", v+" "+arch)
		case "version":
			if filepath.Base(args[2]) == "mochi-mqtt" {
				fmt.Printf("%s: go%s\n", args[2], os.Getenv("FIXTURE_GO"))
			}
			if filepath.Base(args[2]) != "caddy" {
				os.Stdout.Write(read(args[2]))
				return
			}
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
		appendLine("builds", core+"+cloudflare"+dns+"+go"+os.Getenv("FIXTURE_GO")+"-1 "+arch)
		write("compiled", []byte(core+" "+dns+" "+arch))
		for _, module := range []string{"caddyserver/caddy/v2@v" + core, "caddy-dns/cloudflare@v" + dns} {
			dir := "modules/github.com/" + module
			must.OK(os.MkdirAll(dir, 0755))
			write(dir+"/LICENSE", []byte(module))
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
		default:
			panic(args)
		}
	default:
		panic(args)
	}
}
