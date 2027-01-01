// Command checkapt checks APT's selection against the staged packages for both architectures.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/dottedmag/must"
)

func main() {
	for _, arch := range []string{"amd64", "arm64"} {
		check(arch)
	}
}

func check(arch string) {
	site := must.OK1(filepath.Abs("build/site"))
	dir := must.OK1(os.MkdirTemp("", "apt-client-"))
	defer os.RemoveAll(dir)
	must.OK(os.MkdirAll(dir+"/lists/partial", 0755))
	must.OK(os.Mkdir(dir+"/empty", 0755))
	source := fmt.Sprintf("deb [signed-by=%s/key.asc] file:%s ./\n", site, site)
	must.OK(os.WriteFile(dir+"/sources.list", []byte(source), 0644))
	conf := fmt.Sprintf(`Dir::Etc::parts "%[1]s/empty";
Dir::Etc::main "/dev/null";
Dir::Etc::sourcelist "%[1]s/sources.list";
Dir::Etc::sourceparts "%[1]s/empty";
Dir::State::lists "%[1]s/lists";
Dir::State::status "/dev/null";
Dir::Cache "%[1]s";
APT::Architecture "%[2]s";
`, dir, arch)
	must.OK(os.WriteFile(dir+"/apt.conf", []byte(conf), 0644))
	apt := func(args ...string) {
		cmd := exec.Command("apt-get", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "APT_CONFIG="+dir+"/apt.conf")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		must.OK(cmd.Run())
	}
	var selected []struct {
		Name, Version string
		Packages      map[string]struct{}
	}
	must.OK(json.Unmarshal(must.OK1(os.ReadFile("build/selected.json")), &selected))
	if len(selected) == 0 {
		panic("no packages selected")
	}
	apt("update", "--error-on=any")
	seen := make(map[string]bool)
	for _, p := range selected {
		if seen[p.Name] {
			panic("multiple versions selected for " + p.Name)
		}
		seen[p.Name] = true
		if _, ok := p.Packages[arch]; !ok {
			continue
		}
		apt("download", p.Name)
		file := p.Name + "_" + p.Version + "_" + arch + ".deb"
		direct := must.OK1(os.ReadFile(site + "/pool/" + file))
		if !bytes.Equal(must.OK1(os.ReadFile(dir+"/"+file)), direct) {
			panic("APT and direct downloads differ for " + file)
		}
	}
}
