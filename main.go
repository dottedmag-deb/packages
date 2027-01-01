// Command publisher prepares and publishes Debian packages from GitHub Actions.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"log"
	"os"
	"os/exec"

	"github.com/dottedmag/must"
)

const (
	caddy           = "dottedmag-caddy-cloudflare"
	mochi           = "dottedmag-mochi-mqtt"
	perses          = "dottedmag-perses"
	alertmanager    = "dottedmag-alertmanager"
	telegraf        = "dottedmag-telegraf"
	victoriaMetrics = "dottedmag-victoria-metrics"
	vmAlert         = "dottedmag-vmalert"
	site            = "build/site"
	siteURL         = "https://deb.dottedmag.net/"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 2 {
		log.Fatal("usage: publisher plan|build|site|sign|release")
	}
	defer func() {
		if err := recover(); err != nil {
			log.Fatalf("%s: %v", os.Args[1], err)
		}
	}()
	switch os.Args[1] {
	case "plan":
		plan()
	case "build":
		build()
	case "site":
		assemble()
	case "sign":
		sign()
	case "release":
		for _, p := range requested() {
			createRelease(p)
		}
	default:
		log.Fatalf("unknown command %q", os.Args[1])
	}
}

func require(ok bool, format string, args ...any) {
	if !ok {
		panic(fmt.Errorf(format, args...))
	}
}

// Reserve stdout for Actions outputs.
func command(program string, args ...string) *exec.Cmd {
	cmd := exec.Command(program, args...)
	cmd.Stderr = os.Stderr
	return cmd
}

func run(cmd *exec.Cmd) {
	if cmd.Stdout == nil {
		cmd.Stdout = os.Stderr
	}
	if err := cmd.Run(); err != nil {
		panic(fmt.Errorf("%s: %w", cmd, err))
	}
}

func output(program string, args ...string) []byte {
	return must.OK1(command(program, args...).Output())
}

func checksum(path string, h hash.Hash) string {
	file := must.OK1(os.Open(path))
	defer must.Do(file.Close)
	must.OK1(io.Copy(h, file))
	return fmt.Sprintf("%x", h.Sum(nil))
}

func digest(path string) string {
	return "sha256:" + checksum(path, sha256.New())
}

func writeJSON(path string, value any) {
	must.OK(os.WriteFile(path, must.OK1(json.Marshal(value)), 0644))
}

func readJSON(path string, value any) {
	must.OK(json.Unmarshal(must.OK1(os.ReadFile(path)), value))
}
