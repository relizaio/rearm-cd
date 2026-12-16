/*
The MIT License (MIT)

Copyright (c) 2022-2023 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

// TPF-359: the archive is unpacked in Go, into the chart's own directory.
// Tests T-3780 to T-3785 (the unpacking), T-3792 and T-3794. Archives are built
// in the test with archive/tar and compress/gzip, and unpacked into temporary
// directories only.

import (
	"archive/tar"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// storedIn makes a deployment directory with the stored archive shop.tgz.
func storedIn(t *testing.T, archive []byte) (string, *deploymentDir) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "ns-a---shop") + "/"
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if archive != nil {
		if err := os.WriteFile(dir+"shop.tgz", archive, 0600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := openDeployment(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return dir, d
}

func limits(t *testing.T, bytes int64, entries int) {
	t.Helper()
	origBytes, origEntries, origArchive := maxUnpackedBytes, maxArchiveEntries, maxArchiveBytes
	maxUnpackedBytes, maxArchiveEntries = bytes, entries
	t.Cleanup(func() { maxUnpackedBytes, maxArchiveEntries, maxArchiveBytes = origBytes, origEntries, origArchive })
}

func assertRefused(t *testing.T, err error) {
	t.Helper()
	var ruleErr *RuleError
	if !errors.As(err, &ruleErr) || ruleErr.Rule != RuleChartArchive {
		t.Fatalf("the error is %v, want the rule CHART_ARCHIVE", err)
	}
}

// T-3780
func TestAGoodArchiveIsUnpackedWithItsContentAndFixedModes(t *testing.T) {
	archive := buildArchive(t,
		tarEntry{name: "pax_global_header", typeflag: tar.TypeXGlobalHeader},
		tarEntry{name: "./", typeflag: tar.TypeDir},
		tarEntry{name: "./shop/", typeflag: tar.TypeDir, mode: 0777},
		tarEntry{name: "./shop/Chart.yaml", body: "name: shop\n", mode: 0755},
		tarEntry{name: "shop/templates/", typeflag: tar.TypeDir},
		tarEntry{name: "shop/templates/a.yaml", body: "kind: A\n"},
		tarEntry{name: "shop/values.yaml", body: ""},
	)
	dir, d := storedIn(t, archive)
	if err := d.unpackChartArchive("shop"); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{"shop/Chart.yaml": "name: shop\n", "shop/templates/a.yaml": "kind: A\n", "shop/values.yaml": ""} {
		if got := readFile(t, dir+file); got != content {
			t.Errorf("%s is %q", file, got)
		}
		if info, _ := os.Lstat(dir + file); info.Mode() != 0600 {
			t.Errorf("%s has the mode %v, want 0600", file, info.Mode())
		}
	}
	for _, sub := range []string{"shop", "shop/templates"} {
		if info, err := os.Lstat(dir + sub); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
			t.Errorf("%s: %v %v, want a directory of 0700", sub, info, err)
		}
	}
}

// T-3781
func TestAnArchiveCanOnlyWriteBelowTheChartDirectory(t *testing.T) {
	for name, entries := range map[string][]tarEntry{
		"a record":     {{name: "shop/Chart.yaml", body: "x"}, {name: "last_version", body: "evil"}},
		"another path": {{name: "shop/Chart.yaml", body: "x"}, {name: "other/x", body: "evil"}},
		"a prefix":     {{name: "shop2/Chart.yaml", body: "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir, d := storedIn(t, buildArchive(t, entries...))
			if err := os.WriteFile(dir+"last_version", []byte("1.2.2\n"), 0600); err != nil {
				t.Fatal(err)
			}
			assertRefused(t, d.unpackChartArchive("shop"))
			if got := readFile(t, dir+"last_version"); got != "1.2.2\n" {
				t.Errorf("last_version is %q", got)
			}
			for _, absent := range []string{"other", "shop", "shop2"} {
				if exists(dir + absent) {
					t.Errorf("%s exists", absent)
				}
			}
		})
	}
}

// T-3782
func TestAnArchiveWithALinkOrASpecialFileIsRefusedAsAWhole(t *testing.T) {
	for name, entry := range map[string]tarEntry{
		"a symbolic link": {name: "shop/link", typeflag: tar.TypeSymlink, link: "/etc/passwd"},
		"a hard link":     {name: "shop/hard", typeflag: tar.TypeLink, link: "shop/Chart.yaml"},
		"a pipe":          {name: "shop/pipe", typeflag: tar.TypeFifo},
		"a device":        {name: "shop/dev", typeflag: tar.TypeChar},
	} {
		t.Run(name, func(t *testing.T) {
			dir, d := storedIn(t, buildArchive(t, tarEntry{name: "shop/Chart.yaml", body: "x"}, entry))
			assertRefused(t, d.unpackChartArchive("shop"))
			if exists(dir + "shop") {
				t.Error("the chart directory is there")
			}
		})
	}
}

// T-3783
func TestAnArchiveWithAnAbsoluteNameOrADotDotPartIsRefused(t *testing.T) {
	for name, entryName := range map[string]string{"absolute": "/tmp/x", "a dot dot part": "shop/../x", "a leading dot dot": "../shop/x"} {
		t.Run(name, func(t *testing.T) {
			dir, d := storedIn(t, buildArchive(t, tarEntry{name: "shop/Chart.yaml", body: "x"}, tarEntry{name: entryName, body: "evil"}))
			assertRefused(t, d.unpackChartArchive("shop"))
			if exists(dir+"shop") || exists(dir+"x") || exists(filepath.Join(dir, "..", "x")) {
				t.Error("something was written")
			}
		})
	}
}

// T-3784: the size limit, and every entry counts 512 bytes.
func TestTheUnpackedSizeIsLimitedAndEveryEntryCountsItsHeader(t *testing.T) {
	t.Run("content", func(t *testing.T) {
		limits(t, 1024, 10000)
		dir, d := storedIn(t, buildArchive(t, tarEntry{name: "shop/zeros", body: string(make([]byte, 2048))}))
		assertRefused(t, d.unpackChartArchive("shop"))
		if exists(dir + "shop") {
			t.Error("the chart directory is there")
		}
	})
	files := func(n int) []tarEntry {
		var entries []tarEntry
		for i := 0; i < n; i++ {
			entries = append(entries, tarEntry{name: "shop/f" + strconv.Itoa(i)})
		}
		return entries
	}
	t.Run("four empty files", func(t *testing.T) {
		limits(t, 2048, 10000)
		dir, d := storedIn(t, buildArchive(t, files(4)...))
		if err := d.unpackChartArchive("shop"); err != nil {
			t.Fatal(err)
		}
		if !exists(dir + "shop/f3") {
			t.Error("not unpacked")
		}
	})
	t.Run("five empty files", func(t *testing.T) {
		limits(t, 2048, 10000)
		dir, d := storedIn(t, buildArchive(t, files(5)...))
		assertRefused(t, d.unpackChartArchive("shop"))
		if exists(dir + "shop") {
			t.Error("the chart directory is there")
		}
	})
}

// T-3794: the entry limit, on both sides.
func TestTheNumberOfEntriesIsLimited(t *testing.T) {
	files := func(n int) []tarEntry {
		var entries []tarEntry
		for i := 0; i < n; i++ {
			entries = append(entries, tarEntry{name: "shop/f" + strconv.Itoa(i)})
		}
		return entries
	}
	limits(t, 100*1024*1024, 5)
	dir, d := storedIn(t, buildArchive(t, files(5)...))
	if err := d.unpackChartArchive("shop"); err != nil {
		t.Fatal(err)
	}
	if !exists(dir + "shop/f4") {
		t.Error("five entries were not unpacked")
	}
	dir, d = storedIn(t, buildArchive(t, files(6)...))
	assertRefused(t, d.unpackChartArchive("shop"))
	if exists(dir + "shop") {
		t.Error("six entries left a chart directory")
	}
}

// T-3792: the unpacking reads the stored archive by its name, as a regular file only.
func TestTheUnpackingReadsTheStoredArchiveByItsNameAsARegularFile(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		dir, d := storedIn(t, nil)
		assertRefused(t, d.unpackChartArchive("shop"))
		if exists(dir + "shop") {
			t.Error("unpacked")
		}
	})
	t.Run("a link to a good archive outside", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "outside.tgz")
		if err := os.WriteFile(outside, goodArchive(t, "shop"), 0600); err != nil {
			t.Fatal(err)
		}
		dir, d := storedIn(t, nil)
		if err := os.Symlink(outside, dir+"shop.tgz"); err != nil {
			t.Fatal(err)
		}
		assertRefused(t, d.unpackChartArchive("shop"))
		if exists(dir + "shop") {
			t.Error("the link was followed")
		}
	})
	t.Run("a second archive beside it", func(t *testing.T) {
		dir, d := storedIn(t, goodArchive(t, "shop"))
		if err := os.WriteFile(dir+"other.tgz", goodArchive(t, "other"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := d.unpackChartArchive("shop"); err != nil {
			t.Fatal(err)
		}
		if !exists(dir+"shop/Chart.yaml") || exists(dir+"other") {
			t.Error("unpacked from the wrong archive")
		}
	})
	t.Run("larger than the limit", func(t *testing.T) {
		dir, d := storedIn(t, goodArchive(t, "shop"))
		maxArchiveBytes = 10
		t.Cleanup(func() { maxArchiveBytes = 32 * 1024 * 1024 })
		assertRefused(t, d.unpackChartArchive("shop"))
		if exists(dir + "shop") {
			t.Error("unpacked")
		}
	})
}
