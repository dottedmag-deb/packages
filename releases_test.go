package main

import (
	"slices"
	"testing"
)

func sizedRelease(name, v string, size int64) release {
	assets := map[string]asset{"amd64": {Size: size}}
	if name == telegraf {
		assets["amd64"] = asset{Size: size / 2}
		assets["arm64"] = asset{Size: size - size/2}
	}
	return release{packageVersion: packageVersion{name, v}, Packages: assets}
}

func TestPagesLatestOnly(t *testing.T) {
	releases := []release{
		sizedRelease(telegraf, "1.9.9-1", 10_000_000),
		sizedRelease(telegraf, "1.8.0-1", 1_000_000),
		sizedRelease(vmAlert, "1.1.0-1", 40_000_000),
		sizedRelease(telegraf, "1.10.0-1", 500_000_000),
		sizedRelease(victoriaMetrics, "1.2.0-1", 200_000_000),
		sizedRelease(victoriaMetrics, "1.1.0-1", 50_000_000),
		sizedRelease(vmAlert, "1.2.0-1", 200_000_000),
	}
	want := []packageVersion{
		{telegraf, "1.10.0-1"},
		{victoriaMetrics, "1.2.0-1"},
		{vmAlert, "1.2.0-1"},
	}
	for i := 0; i < 2; i++ {
		var got []packageVersion
		for _, r := range forPages(releases) {
			got = append(got, r.packageVersion)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("selected %v, want %v", got, want)
		}
		slices.Reverse(releases)
	}
}

func TestLatestPackagesTooLarge(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected to stop before dropping a latest package")
		}
	}()
	forPages([]release{sizedRelease(telegraf, "1.10.0-1", 900_000_000), sizedRelease(vmAlert, "1.2.0-1", 90_000_001)})
}
