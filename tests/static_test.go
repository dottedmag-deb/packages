package tests

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/dottedmag/must"
)

const (
	tgPkg       = "dottedmag-telegraf"
	vmPkg       = "dottedmag-victoria-metrics"
	vaPkg       = "dottedmag-vmalert"
	firstStatic = "deb-telegraf-1.10.0-1 deb-victoria-metrics-1.20.0-1 deb-vmalert-1.20.0-1"
)

// The publisher reads real ELF headers. The fixture's go version -m prints
// the embedded metadata, including a (devel) module for VictoriaMetrics.
func executable(tool, v, arch, fault string) string {
	var buf bytes.Buffer
	h := elf.Header64{Type: uint16(elf.ET_EXEC), Machine: uint16(elf.EM_X86_64), Version: 1, Ehsize: 64, Phoff: 64, Phentsize: 56, Phnum: 1}
	copy(h.Ident[:], "\x7fELF\x02\x01\x01")
	if arch == "arm64" && fault != "arch" {
		h.Machine = uint16(elf.EM_AARCH64)
	}
	p := elf.Prog64{Type: uint32(elf.PT_LOAD), Flags: uint32(elf.PF_X)}
	if fault == "interpreter" {
		p.Type = uint32(elf.PT_INTERP)
	}
	if fault == "dynamic" {
		p.Type = uint32(elf.PT_DYNAMIC)
	}
	must.OK(binary.Write(&buf, binary.LittleEndian, h))
	must.OK(binary.Write(&buf, binary.LittleEndian, p))
	module, version, cmd := "github.com/VictoriaMetrics/VictoriaMetrics", "(devel)", "app/"+tool
	switch tool {
	case "mochi-mqtt":
		module, version, cmd = "github.com/mochi-mqtt/server/v2", "v"+v, "cmd/docker"
	case "perses":
		if fault == "version" {
			v += "0"
		}
		fmt.Fprintf(&buf, "\n\tpath\tcommand-line-arguments\n\tdep\tgithub.com/perses/perses\t(devel)\t\n\tbuild\t-ldflags=\"-s -X github.com/prometheus/common/version.Version=%s -w\"\n\tbuild\tGOOS=linux\n\tbuild\tGOARCH=%s\n", v, arch)
		return buf.String()
	case "telegraf":
		module, version, cmd = "github.com/influxdata/telegraf", "v"+v, "cmd/telegraf"
	}
	if fault == "tool" {
		cmd = "app/vmagent"
	}
	fmt.Fprintf(&buf, "\n\tpath\t%s/%s\n\tmod\t%s\t%s\t\n\tbuild\tGOOS=linux\n\tbuild\tGOARCH=%s\n", module, cmd, module, version, arch)
	return buf.String()
}

func staticFeed(repo, v, fault string) {
	var body strings.Builder
	var assets []map[string]string
	writeArchive := func(name, member, tool, arch, variant string, extras ...string) string {
		var data bytes.Buffer
		gz := gzip.NewWriter(&data)
		tw := tar.NewWriter(gz)
		add := func(path, text string) {
			must.OK(tw.WriteHeader(&tar.Header{Name: path, Mode: 0755, Size: int64(len(text))}))
			must.OK1(tw.Write([]byte(text)))
		}
		for _, path := range extras {
			add(path, "excluded")
		}
		if tool == "perses" {
			add("LICENSE", "Perses "+v)
			add("plugins-archive/Prometheus-0.59.2.tar.gz", "data "+v)
			switch variant {
			case "link":
				must.OK(tw.WriteHeader(&tar.Header{Name: "plugins-archive/TimeSeriesChart-0.14.2.tar.gz", Typeflag: tar.TypeSymlink, Linkname: "percli"}))
			case "empty":
				add("plugins-archive/TimeSeriesChart-0.14.2.tar.gz", "")
			case "missing":
				// Leave the required chart out.
			default:
				add("plugins-archive/TimeSeriesChart-0.14.2.tar.gz", "chart "+v)
			}
			if variant == "duplicate" {
				add("plugins-archive/Prometheus-0.60.0.tar.gz", "duplicate")
			}
		}
		if variant == "plugins" {
			add("plugins-archive/panel.tar.gz", "plugins")
		}
		add(member, executable(tool, v, arch, variant))
		must.OK(tw.Close())
		must.OK(gz.Close())
		write(name, data.String())
		return fmt.Sprintf("%x", sha256.Sum256(data.Bytes()))
	}
	arches := []string{"amd64"}
	if repo == "influxdata/telegraf" {
		arches = append(arches, "arm64")
	}
	for _, arch := range arches {
		variant := fault
		if repo == "influxdata/telegraf" && arch == "amd64" {
			variant = ""
		}
		if repo == "perses/perses" {
			file := "perses_" + v + "_linux_" + arch + ".tar.gz"
			sum := writeArchive(file, "perses", "perses", arch, variant, "percli", "config.yaml", "plugins-archive/TimeSeriesTable-0.13.2.tar.gz", "plugins-archive/PrometheusExtra-1.0.0.tar.gz")
			assets = append(assets, map[string]string{"name": file, "state": "uploaded", "digest": "sha256:" + sum})
		} else if repo == "influxdata/telegraf" {
			base := "telegraf-" + v
			file := base + "_linux_" + arch + ".tar.gz"
			sum := writeArchive(file, base+"/usr/bin/telegraf", "telegraf", arch, variant, base+"/etc/logrotate.d/telegraf", base+"/etc/telegraf/telegraf.conf")
			if variant == "digest" {
				sum = strings.Repeat("0", 64)
			}
			if variant == "missing" {
				continue
			}
			fmt.Fprintf(&body, "%s | Linux | [%s](https://dl.influxdata.com/telegraf/releases/%s) | %s\r\n", arch, file, file, sum)
		} else {
			suffix := "-linux-" + arch + "-v" + v + ".tar.gz"
			core := "victoria-metrics" + suffix
			utils := "vmutils" + suffix
			a := writeArchive(core, "victoria-metrics-prod", "victoria-metrics", arch, "")
			b := writeArchive(utils, "vmalert-prod", "vmalert", arch, variant, "vmagent-prod", "vmalert-tool-prod")
			for file, sum := range map[string]string{core: a, utils: b} {
				assets = append(assets, map[string]string{"name": file, "state": "uploaded", "digest": "sha256:" + sum})
			}
		}
	}
	if repo != "perses/perses" {
		dir := repo + "/v" + v
		must.OK(os.MkdirAll(dir, 0755))
		write(dir+"/LICENSE", dir)
	}
	feed := map[string]string{"VictoriaMetrics/VictoriaMetrics": "victoria", "influxdata/telegraf": "telegraf", "perses/perses": "perses"}[repo]
	write(feed, string(must.OK1(json.Marshal([]map[string]any{
		{"tag_name": "v0.9.9"}, {"tag_name": "v" + v, "assets": assets, "body": body.String()},
		{"tag_name": "v2.0.0", "prerelease": true}, {"tag_name": "v3.0.0", "draft": true},
	}))))
}

func TestPersesAndMochiUpdates(t *testing.T) {
	setup(t)
	secret := ok(t, "keygen")
	caddyFeed("2.11.0")
	write("tags", `[{"name":"v0.10.0"}]`)
	write("go.json", `[{"version":"go1.27.9","stable":true}]`)
	amFeed("0.10.0", "")
	publish(t, first, secret)
	must.OK(os.RemoveAll("build"))
	write("builds", "")
	write("brokers", "")
	const psTag = "deb-perses-0.56.0-1"
	for _, tc := range []struct{ fault, want string }{
		{"missing", "missing Perses plugin TimeSeriesChart"},
		{"duplicate", "duplicate Perses plugin Prometheus"},
		{"link", "expected nonempty regular file"},
		{"empty", "expected nonempty regular file"},
		{"version", "expected Perses v0.56.0"},
		{"dynamic", "expected static"},
	} {
		staticFeed("perses/perses", "0.56.0", tc.fault)
		equal(t, ok(t, "publisher", "plan"), "tags="+psTag)
		run(t, tc.want, "publisher", "build")
	}
	staticFeed("perses/perses", "0.56.0", "")
	equal(t, ok(t, "publisher", "plan"), "tags="+psTag)
	ok(t, "publisher", "build")
	equal(t, read("brokers"), "")
	equal(t, assemble(t, psTag), "tags="+psTag)
	sign(t, secret, "")
	ok(t, "publisher", "release")
	write("live", read(site+"InRelease"))
	const mq = "2.7.10+go1.27.9-1"
	const tag = "deb-mochi-mqtt-" + mq
	mochiFeed("2.7.10", "tool")
	equal(t, ok(t, "publisher", "plan"), "tags="+tag+"\ngo=1.27.9")
	run(t, "expected Mochi MQTT v2.7.10", "publisher", "build")
	mochiFeed("2.7.10", "")
	t.Setenv("FIXTURE_GO", "1.27.8")
	run(t, "expected go1.27.9", "publisher", "build")
	t.Setenv("FIXTURE_GO", "1.27.9")
	ok(t, "publisher", "build")
	equal(t, read("builds"), "")
	equal(t, assemble(t, tag), "tags="+tag)
	sign(t, secret, "")
	ok(t, "checkapt")
	ok(t, "publisher", "release")
	checkSite(t, first, amFirst, "1.10.0-1", "1.20.0-1", mq, "0.56.0-1")
	checkPackage(t, mqPkg, mq, "arm64")
	checkPackage(t, psPkg, "0.56.0-1", "amd64")
	write("live", read(site+"InRelease"))
	equal(t, ok(t, "publisher", "plan"), "")
}

func TestStaticReleases(t *testing.T) {
	setup(t)
	secret := ok(t, "keygen")
	caddyFeed("2.11.0")
	write("tags", `[{"name":"v0.10.0"}]`)
	write("go.json", `[{"version":"go1.27.9","stable":true}]`)
	amFeed("0.10.0", "")
	publish(t, first, secret)
	must.OK(os.RemoveAll("build"))
	write("builds", "")
	staticFeed("influxdata/telegraf", "1.11.0", "missing")
	run(t, "expected one SHA-256", "publisher", "plan")
	for _, tc := range []struct{ fault, want string }{
		{"digest", "SHA-256 mismatch"}, {"interpreter", "expected static"}, {"dynamic", "expected static"},
		{"arch", "expected arm64 ELF"}, {"plugins", "unexpected archive member"},
	} {
		staticFeed("influxdata/telegraf", "1.11.0", tc.fault)
		equal(t, ok(t, "publisher", "plan"), "tags=deb-telegraf-1.11.0-1")
		run(t, tc.want, "publisher", "build")
	}
	staticFeed("influxdata/telegraf", "1.11.0", "")
	staticFeed("VictoriaMetrics/VictoriaMetrics", "1.21.0", "tool")
	const tags = "deb-telegraf-1.11.0-1 deb-victoria-metrics-1.21.0-1 deb-vmalert-1.21.0-1"
	equal(t, ok(t, "publisher", "plan"), "tags="+tags)
	run(t, "expected app/vmalert", "publisher", "build")
	staticFeed("VictoriaMetrics/VictoriaMetrics", "1.21.0", "")
	equal(t, ok(t, "publisher", "plan"), "tags="+tags)
	ok(t, "publisher", "build")
	equal(t, read("builds"), "")
	equal(t, assemble(t, tags), "tags="+tags)
	sign(t, secret, "")
	ok(t, "checkapt")
	// Simulate an interrupted release after the first two uploads.
	t.Setenv("TAGS", "deb-telegraf-1.11.0-1 deb-victoria-metrics-1.21.0-1")
	ok(t, "publisher", "release")
	equal(t, ok(t, "publisher", "plan"), "tags=deb-vmalert-1.21.0-1\nrefresh=true")
	equal(t, assemble(t, tags), "tags=deb-vmalert-1.21.0-1")
	sign(t, secret, "")
	t.Setenv("TAGS", "deb-vmalert-1.21.0-1")
	ok(t, "publisher", "release")
	checkSite(t, first, amFirst, "1.11.0-1", "1.21.0-1", mqFirst, psFirst)
	write("live", read(site+"InRelease"))
	equal(t, ok(t, "publisher", "plan"), "")
}
