package main

import (
	"archive/tar"
	"compress/gzip"
	"debug/elf"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dottedmag/must"
)

const (
	amRepo       = "prometheus/alertmanager"
	telegrafRepo = "influxdata/telegraf"
	vmRepo       = "VictoriaMetrics/VictoriaMetrics"
	persesRepo   = "perses/perses"
)

var binarySources = []struct {
	repo  string
	names []string
}{
	{amRepo, []string{alertmanager}},
	{telegrafRepo, []string{telegraf}},
	{vmRepo, []string{victoriaMetrics, vmAlert}},
	{persesRepo, []string{perses}},
}

type binaryArchive struct {
	repo, file, member, command string
}

func layout(name, v, arch string) binaryArchive {
	switch name {
	case alertmanager:
		base := "alertmanager-" + v + ".linux-" + arch
		return binaryArchive{amRepo, base + ".tar.gz", base + "/alertmanager", "cmd/alertmanager"}
	case telegraf:
		base := "telegraf-" + v
		return binaryArchive{telegrafRepo, base + "_linux_" + arch + ".tar.gz", base + "/usr/bin/telegraf", "cmd/telegraf"}
	case victoriaMetrics:
		return binaryArchive{vmRepo, "victoria-metrics-linux-" + arch + "-v" + v + ".tar.gz", "victoria-metrics-prod", "app/victoria-metrics"}
	case vmAlert:
		return binaryArchive{vmRepo, "vmutils-linux-" + arch + "-v" + v + ".tar.gz", "vmalert-prod", "app/vmalert"}
	case perses:
		return binaryArchive{persesRepo, "perses_" + v + "_linux_" + arch + ".tar.gz", "perses", "cmd/perses"}
	default:
		panic("unknown package " + name)
	}
}

func (a binaryArchive) url(v string) string {
	if a.repo == telegrafRepo {
		return "https://dl.influxdata.com/telegraf/releases/" + a.file
	}
	return "https://github.com/" + a.repo + "/releases/download/v" + v + "/" + a.file
}

func archiveDigests(name, v string, upstream githubRelease) map[string]string {
	digests := make(map[string]string)
	for _, arch := range packages[name].arches {
		a := layout(name, v, arch)
		if name == telegraf {
			// Bind the checksum to the exact Linux tarball, never to the .deb or another platform.
			row := regexp.MustCompile(`(?m)` + regexp.QuoteMeta("]("+a.url(v)+")") + `[ \t]*\|[ \t]*([a-f0-9]{64})[ \t]*\r?$`)
			matches := row.FindAllStringSubmatch(upstream.Body, -1)
			require(len(matches) == 1, "expected one SHA-256 for %s", a.file)
			digests[arch] = "sha256:" + matches[0][1]
		} else {
			for _, asset := range upstream.Assets {
				if asset.Name == a.file && asset.State == "uploaded" {
					digests[arch] = asset.Digest
				}
			}
			require(strings.HasPrefix(digests[arch], "sha256:"), "missing archive or SHA-256 for %s", a.file)
		}
	}
	return digests
}

func checkStatic(bin, arch string) {
	f := must.OK1(elf.Open(bin))
	defer must.Do(f.Close)
	machine := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}
	require(f.Class == elf.ELFCLASS64 && f.Machine == machine[arch] && f.Type == elf.ET_EXEC, "expected %s ELF executable for %s", arch, bin)
	for _, p := range f.Progs {
		require(p.Type != elf.PT_INTERP && p.Type != elf.PT_DYNAMIC, "expected static executable for %s", bin)
	}
}

func prepareBinary(t target, tmp, root, docs, arch string) []string {
	a := layout(t.Name, t.Upstream, arch)
	path := tmp + "/" + a.file
	run(command("curl", "-fsSL", "--retry", "3", "-o", path, a.url(t.Upstream)))
	require(digest(path) == t.Archives[arch], "SHA-256 mismatch for %s", a.file)

	exe := "usr/bin/" + filepath.Base(a.command)
	bin := root + "/" + exe
	copyright := docs + "/copyright"
	outputs := map[string]string{a.member: exe}
	if t.Name == alertmanager {
		base := filepath.Dir(a.member)
		outputs[base+"/LICENSE"] = copyright
		outputs[base+"/NOTICE"] = docs + "/NOTICE"
	}
	if t.Name == perses {
		outputs["LICENSE"] = copyright
		must.OK(os.MkdirAll(root+"/usr/share/perses/plugins-archive", 0755))
	}
	unpack(path, root, outputs, t)
	files := slices.Sorted(maps.Values(outputs))
	if t.Name != alertmanager {
		checkStatic(bin, arch)
	}
	if t.Name != alertmanager && t.Name != perses {
		// These archives omit the license. Use the same tag as the binary release.
		license := output("curl", "-fsSL", "--retry", "3", "https://raw.githubusercontent.com/"+a.repo+"/v"+t.Upstream+"/LICENSE")
		require(len(license) > 0, "missing LICENSE for %s", a.file)
		must.OK(os.WriteFile(root+"/"+copyright, license, 0644))
		files = append(files, copyright)
	}
	must.OK(os.Chmod(bin, 0755))
	info := binaryInfo(bin, arch)
	module := "github.com/" + a.repo
	if t.Name == perses {
		// Perses builds a single Go file with the version in the linker flags.
		require(strings.Contains(info, "\tdep\t"+module+"\t") && strings.Contains(info, " -X github.com/prometheus/common/version.Version="+t.Upstream+" "), "expected Perses v%s for %s", t.Upstream, arch)
		return files
	}
	require(strings.Contains(info, "\tpath\t"+module+"/"+a.command+"\n"), "expected %s executable for %s", a.command, arch)
	// VictoriaMetrics reports (devel) even in tagged builds. Its release digest pins the version.
	if a.repo != vmRepo {
		require(strings.Contains(info, "\tmod\t"+module+"\tv"+t.Upstream+"\t"), "expected %s v%s for %s", packages[t.Name].title, t.Upstream, arch)
	}
	return files
}

var pluginArchive = regexp.MustCompile(`^plugins-archive/([A-Za-z0-9]+)-` + triple + `\.tar\.gz$`)

func unpack(path, root string, outputs map[string]string, t target) {
	file := must.OK1(os.Open(path))
	defer must.Do(file.Close)
	gz := must.OK1(gzip.NewReader(file))
	defer must.Do(gz.Close)
	archive := tar.NewReader(gz)
	plugins := map[string]bool{"Prometheus": false, "TimeSeriesChart": false}
	// Only write regular files to known destinations. Plugin versions can
	// change independently of the server version.
	for {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		must.OK(err)
		if t.Name == perses {
			if match := pluginArchive.FindStringSubmatch(h.Name); match != nil {
				seen, wanted := plugins[match[1]]
				if !wanted {
					continue
				}
				require(!seen, "duplicate Perses plugin %s", match[1])
				plugins[match[1]] = true
				outputs[h.Name] = "usr/share/perses/" + h.Name
			}
		}
		dest, ok := outputs[h.Name]
		if !ok {
			require(h.Typeflag == tar.TypeDir || allowedExtra(t, h.Name), "unexpected archive member %s", h.Name)
			continue
		}
		require(h.Typeflag == tar.TypeReg && h.Size > 0, "expected nonempty regular file %s", h.Name)
		out := must.OK1(os.OpenFile(root+"/"+dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644))
		_, err = io.Copy(out, archive)
		must.OK(out.Close())
		must.OK(err)
	}
	if t.Name == perses {
		for name, seen := range plugins {
			require(seen, "missing Perses plugin %s", name)
		}
	}
	for member, dest := range outputs {
		_, err := os.Stat(root + "/" + dest)
		require(err == nil, "missing %s", member)
	}
}

// Keep the known service and configuration files and sibling tools out of the package.
func allowedExtra(t target, member string) bool {
	switch t.Name {
	case alertmanager:
		return true
	case perses:
		switch member {
		case "percli", "CHANGELOG.md", "README.md", "config.yaml":
			return true
		}
	case telegraf:
		path, ok := strings.CutPrefix(member, "telegraf-"+t.Upstream+"/")
		if ok {
			switch path {
			case "etc/telegraf/telegraf.conf", "etc/logrotate.d/telegraf", "usr/lib/telegraf/scripts/telegraf.service", "usr/lib/telegraf/scripts/init.sh":
				return true
			}
		}
	case vmAlert:
		switch member {
		case "vmagent-prod", "vmalert-tool-prod", "vmauth-prod", "vmbackup-prod", "vmrestore-prod", "vmctl-prod":
			return true
		}
	}
	return false
}
