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

// TPF-359 mutation round: why an archive is refused (the reason is logged, the
// error carries only the rule), what each refusal leaves, and the shapes of
// entry names that pass. Each call runs where a panic is a failure.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"strings"
	"syscall"
	"testing"
)

func unpackWith(t *testing.T, archive []byte) (dir string, err error, reason string, logged int) {
	t.Helper()
	logs := observeLog(t)
	dir, d := storedIn(t, archive)
	reportPanic(t, "the unpacking", func() { err = d.unpackChartArchive("shop") })
	lines := logs.FilterMessage("A chart archive was refused").All()
	logged = len(lines)
	if logged > 0 {
		ctx := lines[0].ContextMap()
		reason, _ = ctx["reason"].(string)
		if len(ctx) != 2 || ctx["rule"] != "CHART_ARCHIVE" || lines[0].Level.String() != "error" {
			t.Errorf("the line is %v", lines[0])
		}
	}
	return dir, err, strings.ReplaceAll(reason, dir, "$D/"), logged
}

func TestEveryReasonToRefuseAnArchiveIsLoggedWithItsWholeTextAndTheErrorCarriesOnlyTheRule(t *testing.T) {
	notRoot(t)
	good := tarEntry{name: "shop/Chart.yaml", body: "name: shop\n"}
	for _, c := range []struct {
		name    string
		archive func(t *testing.T) []byte
		prep    func(t *testing.T)
		reason  string
	}{
		{"not gzip", func(t *testing.T) []byte { return []byte("hello, this is no archive at all") }, nil, "gzip: invalid header"},
		{"gzip of something that is no tar", func(t *testing.T) []byte {
			var raw bytes.Buffer
			gz := gzip.NewWriter(&raw)
			gz.Write(bytes.Repeat([]byte("not a tar header "), 100))
			gz.Close()
			return raw.Bytes()
		}, nil, "archive/tar: invalid tar header"},
		{"a cut in a file body", func(t *testing.T) []byte {
			var raw bytes.Buffer
			gz := gzip.NewWriter(&raw)
			gz.Write(rawHeader("shop/Chart.yaml", '0', strings.Repeat("a", 3000), 0644)[:1024])
			gz.Close()
			return raw.Bytes()
		}, nil, "unexpected EOF"},
		{"an entry of a kind that is not allowed", func(t *testing.T) []byte {
			return buildArchive(t, good, tarEntry{name: "shop/ln", typeflag: tar.TypeSymlink, link: "/etc/passwd"})
		}, nil, "an entry of a kind that is not allowed (2)"},
		{"a hard link", func(t *testing.T) []byte {
			return buildArchive(t, good, tarEntry{name: "shop/ln", typeflag: tar.TypeLink, link: "shop/Chart.yaml"})
		}, nil, "an entry of a kind that is not allowed (1)"},
		{"a device", func(t *testing.T) []byte {
			return buildArchive(t, good, tarEntry{name: "shop/dev", typeflag: tar.TypeChar})
		}, nil, "an entry of a kind that is not allowed (3)"},
		{"a pipe in the archive", func(t *testing.T) []byte {
			return buildArchive(t, good, tarEntry{name: "shop/p", typeflag: tar.TypeFifo})
		}, nil, "an entry of a kind that is not allowed (6)"},
		{"an absolute name with a dot dot part", func(t *testing.T) []byte {
			return buildArchive(t, good, tarEntry{name: "/../etc/passwd", body: "x"})
		}, nil, "an entry name that is not allowed"},
		{"an absolute name", func(t *testing.T) []byte { return buildArchive(t, good, tarEntry{name: "/etc/passwd", body: "x"}) }, nil, "an entry name that is not allowed"},
		{"an empty name", func(t *testing.T) []byte {
			return rawTar(t, rawHeader("shop/Chart.yaml", '0', "x", 0644), rawHeader("", '0', "x", 0644))
		}, nil, "an entry name that is not allowed"},
		{"a dot dot part", func(t *testing.T) []byte { return buildArchive(t, good, tarEntry{name: "shop/../x", body: "x"}) }, nil, "an entry name with a .. part"},
		{"a dot dot part at the end", func(t *testing.T) []byte {
			return buildArchive(t, good, tarEntry{name: "shop/a/..", typeflag: tar.TypeDir})
		}, nil, "an entry name with a .. part"},
		{"another chart", func(t *testing.T) []byte { return buildArchive(t, good, tarEntry{name: "other/Chart.yaml", body: "x"}) }, nil, "an entry outside the chart directory"},
		{"a name that begins like the chart", func(t *testing.T) []byte { return buildArchive(t, good, tarEntry{name: "shop2/Chart.yaml", body: "x"}) }, nil, "an entry outside the chart directory"},
		{"the chart name as a file", func(t *testing.T) []byte { return buildArchive(t, tarEntry{name: "shop", body: "x"}) }, nil, "a file where the chart directory belongs"},
		{"a file below a file", func(t *testing.T) []byte {
			return buildArchive(t, good, tarEntry{name: "shop/a", body: "x"}, tarEntry{name: "shop/a/b", body: "y"})
		}, nil, "mkdirat shop/a: file exists"},
		{"a directory over a file", func(t *testing.T) []byte {
			return buildArchive(t, good, tarEntry{name: "shop/a", body: "x"}, tarEntry{name: "shop/a/", typeflag: tar.TypeDir})
		}, nil, "mkdirat shop/a: file exists"},
		{"a file over a directory that holds a file", func(t *testing.T) []byte {
			return buildArchive(t, good, tarEntry{name: "shop/a/b", body: "x"}, tarEntry{name: "shop/a", body: "y"})
		}, nil, "openat shop/a: file exists"},
		{"the archive is not there", func(t *testing.T) []byte { return nil }, nil, "open $D/shop.tgz: no such file or directory"},
	} {
		t.Run(c.name, func(t *testing.T) {
			archive := c.archive(t)
			dir, err, reason, logged := unpackWith(t, archive)
			assertRefused(t, err)
			if err.Error() != "the value does not pass the rule CHART_ARCHIVE" {
				t.Errorf("the error is %q", err.Error())
			}
			if logged != 1 || reason != c.reason {
				t.Errorf("%d lines, reason %q, want 1 and %q", logged, reason, c.reason)
			}
			if _, e := os.Lstat(dir + "shop"); e == nil {
				t.Error("the chart directory is still there")
			}
		})
	}
}

func TestTheReasonsThatNeedALimitAreLoggedWithTheirWholeText(t *testing.T) {
	notRoot(t)
	files := func(n int) []tarEntry {
		var e []tarEntry
		for i := 0; i < n; i++ {
			e = append(e, tarEntry{name: "shop/f" + string(rune('a'+i)), body: "x"})
		}
		return e
	}
	for _, c := range []struct {
		name    string
		bytes   int64
		entries int
		archive []byte
		reason  string
	}{
		{"too many entries", 1 << 30, 3, buildArchive(t, files(4)...), "too many entries"},
		{"the entries at the limit", 1 << 30, 4, buildArchive(t, files(4)...), ""},
		{"headers over the size", 3*512 + 2, 100, buildArchive(t, files(3)...), "the unpacked size is over the limit"},
		{"headers at the size", 3*512 + 3, 100, buildArchive(t, files(3)...), ""},
		{"a body over the size", 512 + 99, 100, buildArchive(t, tarEntry{name: "shop/a", body: strings.Repeat("x", 100)}), "the unpacked size is over the limit"},
		{"a body at the size", 512 + 100, 100, buildArchive(t, tarEntry{name: "shop/a", body: strings.Repeat("x", 100)}), ""},
		{"bodies that add up", 2*512 + 199, 100, buildArchive(t, tarEntry{name: "shop/a", body: strings.Repeat("x", 100)}, tarEntry{name: "shop/b", body: strings.Repeat("y", 100)}), "the unpacked size is over the limit"},
		{"bodies that add up exactly", 2*512 + 200, 100, buildArchive(t, tarEntry{name: "shop/a", body: strings.Repeat("x", 100)}, tarEntry{name: "shop/b", body: strings.Repeat("y", 100)}), ""},
		{"an archive over its size", 1 << 30, 100, nil, "the archive is larger than the limit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			limits(t, c.bytes, c.entries)
			archive := c.archive
			if archive == nil {
				archive = buildArchive(t, files(2)...)
				maxArchiveBytes = int64(len(archive)) - 1
			}
			dir, err, reason, logged := unpackWith(t, archive)
			if c.reason == "" {
				if err != nil || logged != 0 {
					t.Errorf("%v, %d lines", err, logged)
				}
				if _, e := os.Lstat(dir + "shop"); e != nil {
					t.Error("the chart directory is not there")
				}
				return
			}
			assertRefused(t, err)
			if logged != 1 || reason != c.reason {
				t.Errorf("%d lines, reason %q, want 1 and %q", logged, reason, c.reason)
			}
		})
	}
}

func TestAnArchiveOverTheSizeOfTheArchiveIsRefusedByTheStoredSizeAndOneOfTheSizeIsNot(t *testing.T) {
	archive := buildArchive(t, tarEntry{name: "shop/Chart.yaml", body: "x"})
	for _, c := range []struct {
		limit  int64
		reason string
	}{{int64(len(archive)) - 1, "the archive is larger than the limit"}, {int64(len(archive)), ""}, {int64(len(archive)) + 1, ""}} {
		limits(t, 1<<30, 100)
		maxArchiveBytes = c.limit
		_, err, reason, logged := unpackWith(t, archive)
		if c.reason == "" && (err != nil || logged != 0) || c.reason != "" && (err == nil || reason != c.reason || logged != 1) {
			t.Errorf("limit %d: %v %q %d", c.limit, err, reason, logged)
		}
	}
}

func TestAnArchiveThatIsNotARegularFileIsRefusedWithTheTextOfTheCall(t *testing.T) {
	notRoot(t)
	for _, c := range []struct {
		name   string
		make   func(path string)
		reason string
	}{
		{"a directory", func(p string) { os.MkdirAll(p+"/in", 0700) }, "read $D/shop.tgz: is a directory"},
		{"a link to a file", func(p string) { os.WriteFile(p+".real", []byte("x"), 0600); os.Symlink(p+".real", p) }, "open $D/shop.tgz: too many levels of symbolic links"},
		{"a dangling link", func(p string) { os.Symlink(p+".none", p) }, "open $D/shop.tgz: too many levels of symbolic links"},
		{"a pipe", func(p string) { syscall.Mkfifo(p, 0600) }, "open $D/shop.tgz: not a regular file"},
		{"a file that cannot be read", func(p string) {
			os.WriteFile(p, buildArchive(t, tarEntry{name: "shop/a", body: "x"}), 0600)
			os.Chmod(p, 0)
		}, "openat shop.tgz: permission denied"},
	} {
		t.Run(c.name, func(t *testing.T) {
			logs := observeLog(t)
			dir, d := storedIn(t, nil)
			c.make(dir + "shop.tgz")
			var err error
			bounded(t, "the unpacking", dir+"shop.tgz", func() { err = d.unpackChartArchive("shop") })
			assertRefused(t, err)
			lines := logs.FilterMessage("A chart archive was refused").All()
			if len(lines) != 1 || strings.ReplaceAll(lines[0].ContextMap()["reason"].(string), dir, "$D/") != c.reason {
				t.Errorf("the lines are %v, want the reason %q", lines, c.reason)
			}
		})
	}
}

func TestEveryShapeOfNameThatIsNotARefusedOneIsUnpackedAsItIs(t *testing.T) {
	var controls strings.Builder
	for c := byte(1); c < 32; c++ {
		if c != '/' {
			controls.WriteByte(c)
		}
	}
	for _, name := range []string{
		"a b", "a\"b", "a'b", "a\\b", "a;b", "a$b", "a*b", "a?b", "a:b", "a<b", "a>b", "a|b", "a`b", "-rf", "--x", "~x", ".hidden", "..x", "x..", "a..b",
		"caf\xc3\xa9", "\xe2\x82\xac", "\xff\xfe", "A.B-C_D+E=F", strings.Repeat("n", 100), controls.String(), "\x7f", "a\tb", "a\nb",
	} {
		archive := buildArchive(t, tarEntry{name: "shop/Chart.yaml", body: "x"}, tarEntry{name: "shop/" + name, body: "body of " + name})
		dir, err, reason, logged := unpackWith(t, archive)
		if err != nil || logged != 0 {
			t.Errorf("%q: %v %q", name, err, reason)
			continue
		}
		b, rerr := os.ReadFile(dir + "shop/" + name)
		if rerr != nil || string(b) != "body of "+name {
			t.Errorf("%q: %q %v", name, b, rerr)
		}
	}
}

// A regular file whose name ends in a slash is a file, not a directory (the
// tar reader already makes the old zero flag a file or a directory by the name).
func TestARegularEntryWhoseNameEndsInASlashIsAFileAndAnEntryWithTheOldZeroFlagIsByItsName(t *testing.T) {
	archive := rawTar(t,
		rawHeader("shop/Chart.yaml", '0', "x", 0644),
		rawHeader("shop/odd/", '0', "content", 0644),
		rawHeader("shop/olddir/", 0, "", 0755),
		rawHeader("shop/oldfile", 0, "old", 0644),
	)
	dir, err, reason, logged := unpackWith(t, archive)
	if err != nil || logged != 0 {
		t.Fatalf("%v %q", err, reason)
	}
	for p, want := range map[string]string{"shop/odd": "content", "shop/oldfile": "old"} {
		if b, err := os.ReadFile(dir + p); err != nil || string(b) != want {
			t.Errorf("%s: %q %v", p, b, err)
		}
	}
	if info, err := os.Lstat(dir + "shop/olddir"); err != nil || !info.IsDir() {
		t.Errorf("olddir: %v %v", info, err)
	}
}

func TestTheHeadersAloneAreCountedAgainstTheUnpackedSizeAtTheirExactSum(t *testing.T) {
	dirs := buildArchive(t, tarEntry{name: "shop/", typeflag: tar.TypeDir}, tarEntry{name: "shop/a/", typeflag: tar.TypeDir}, tarEntry{name: "shop/b/", typeflag: tar.TypeDir})
	for _, c := range []struct {
		limit  int64
		reason string
	}{{3*512 - 1, "the unpacked size is over the limit"}, {3 * 512, ""}, {3*512 + 1, ""}} {
		limits(t, c.limit, 100)
		_, err, reason, logged := unpackWith(t, dirs)
		if c.reason == "" && (err != nil || logged != 0) || c.reason != "" && (err == nil || reason != c.reason || logged != 1) {
			t.Errorf("limit %d: %v %q %d", c.limit, err, reason, logged)
		}
	}
}

// A chart directory this process has unpacked is usable while it holds what
// was unpacked, and not once anything is added (TPF-343: the directory is
// compared with what was unpacked, not walked for links). A refused archive
// leaves the directory, and what is known of it, as it was.
func TestAnUnpackedChartIsComparedWithWhatWasUnpackedAndARefusedArchiveChangesNothing(t *testing.T) {
	notRoot(t)
	resetWalkedCharts()
	good := buildArchive(t, tarEntry{name: "shop/Chart.yaml", body: "name: shop\n"})
	dir, d := storedIn(t, good)
	if err := d.unpackChartArchive("shop"); err != nil {
		t.Fatal(err)
	}
	if !d.chartDirectoryUsable("shop") {
		t.Fatal("a chart this process unpacked is not usable")
	}
	if err := os.Symlink(t.TempDir(), dir+"shop/ln"); err != nil {
		t.Fatal(err)
	}
	if d.chartDirectoryUsable("shop") {
		t.Error("a chart with an added link was usable")
	}
	os.Remove(dir + "shop/ln")
	if !d.chartDirectoryUsable("shop") {
		t.Fatal("the chart as it was unpacked is not usable")
	}
	os.WriteFile(dir+"shop.tgz", []byte("no archive"), 0600)
	if err := d.unpackChartArchive("shop"); err == nil {
		t.Fatal("a refused archive passed")
	}
	if b, err := os.ReadFile(dir + "shop/Chart.yaml"); err != nil || string(b) != "name: shop\n" {
		t.Errorf("the chart directory was changed: %q %v", b, err)
	}
	if !d.chartDirectoryUsable("shop") {
		t.Error("the chart as it was unpacked is not usable after a refused archive")
	}
}

func TestEveryRefusalOfAnArchiveClosesTheStoredArchiveAndTheEntryFile(t *testing.T) {
	notRoot(t)
	good := tarEntry{name: "shop/Chart.yaml", body: "name: shop\n"}
	archives := map[string][]byte{
		"a good one":          buildArchive(t, good),
		"a kind not allowed":  buildArchive(t, good, tarEntry{name: "shop/ln", typeflag: tar.TypeSymlink, link: "/etc/passwd"}),
		"a file below a file": buildArchive(t, good, tarEntry{name: "shop/a", body: "x"}, tarEntry{name: "shop/a/b", body: "y"}),
		"a file over a dir":   buildArchive(t, good, tarEntry{name: "shop/a/b", body: "x"}, tarEntry{name: "shop/a", body: "y"}),
		"a bad name":          buildArchive(t, good, tarEntry{name: "../x", body: "x"}),
		"not an archive":      []byte("hello"),
		"too many entries":    buildArchive(t, good, tarEntry{name: "shop/a", body: "x"}, tarEntry{name: "shop/b", body: "x"}),
	}
	for name, archive := range archives {
		noLeak(t, name, func(int) {
			limits(t, 1<<30, 2)
			_, d := storedIn(t, archive)
			d.unpackChartArchive("shop")
			d.Close()
		})
	}
	big := buildArchive(t, good)
	noLeak(t, "an archive over its size", func(int) {
		limits(t, 1<<30, 100)
		maxArchiveBytes = int64(len(big)) - 1
		_, d := storedIn(t, big)
		d.unpackChartArchive("shop")
		d.Close()
	})
}
