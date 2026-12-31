// Command checkapt downloads each architecture using only the staged site and its public key.
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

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
	pkg := "dottedmag-caddy-cloudflare"
	if len(os.Args) > 1 {
		pkg += "=" + os.Args[1]
	}
	apt("update", "--error-on=any")
	apt("download", pkg)
	files := must.OK1(filepath.Glob(dir + "/*.deb"))
	if len(files) != 1 || !strings.HasSuffix(files[0], "_"+arch+".deb") {
		panic("expected one " + arch + " APT download")
	}
	want := must.OK1(os.ReadFile(site + "/pool/" + filepath.Base(files[0])))
	if !bytes.Equal(must.OK1(os.ReadFile(files[0])), want) {
		panic("APT and direct downloads differ")
	}
}
