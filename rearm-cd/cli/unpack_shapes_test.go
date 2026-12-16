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

// TPF-359 mutation round: the unpacking of an archive, entry by entry. Names
// of every shape, each kind of header by itself, the modes, a repeated name,
// a damaged archive; a refusal is one error line with its reason and a fixed
// error with nothing of the archive in it.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// rawTar builds a gzip archive from hand-made headers, so that a flag byte
// or a name that the tar writer would not write can be tested.
func rawTar(t *testing.T, headers ...[]byte) []byte {
	t.Helper()
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	for _, h := range headers {
		gz.Write(h)
	}
	gz.Write(make([]byte, 1024))
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}

// rawHeader is one ustar header block followed by the padded data.
func rawHeader(name string, flag byte, data string, mode int64) []byte {
	block := make([]byte, 512)
	copy(block[0:100], name)
	copy(block[100:108], fmt.Sprintf("%07o", mode))
	copy(block[108:116], "0000000")
	copy(block[116:124], "0000000")
	copy(block[124:136], fmt.Sprintf("%011o", len(data)))
	copy(block[136:148], "00000000000")
	block[156] = flag
	copy(block[257:263], "ustar\x00")
	copy(block[263:265], "00")
	for i := 148; i < 156; i++ {
		block[i] = ' '
	}
	sum := 0
	for _, b := range block {
		sum += int(b)
	}
	copy(block[148:156], fmt.Sprintf("%06o\x00 ", sum))
	out := append(block, data...)
	if pad := len(data) % 512; pad != 0 {
		out = append(out, make([]byte, 512-pad)...)
	}
	return out
}

// dirTreeOf lists what is below dir: a path for a file, a path with a slash for a directory.
func dirTreeOf(t *testing.T, dir string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		if e.IsDir() {
			rel += "/"
		}
		found = append(found, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(found)
	return found
}

const fixedRefusal = "the value does not pass the rule CHART_ARCHIVE"

func TestEveryShapeOfEntryNameThatStaysInTheChartIsUnpacked(t *testing.T) {
	long := strings.Repeat("a", 255)
	for name, c := range map[string]struct {
		entry string
		want  []string
	}{
		"a leading dot":            {"./shop/a", []string{"shop/", "shop/a"}},
		"a double slash":           {"shop//b", []string{"shop/", "shop/b"}},
		"a dot part":               {"shop/./c", []string{"shop/", "shop/c"}},
		"deep parents":             {"shop/d/e/f", []string{"shop/", "shop/d/", "shop/d/e/", "shop/d/e/f"}},
		"dots at the start":        {"shop/..hidden", []string{"shop/", "shop/..hidden"}},
		"three dots":               {"shop/.../x", []string{"shop/", "shop/.../", "shop/.../x"}},
		"dots inside":              {"shop/a..b", []string{"shop/", "shop/a..b"}},
		"non-ascii":                {"shop/sp ace/\xc3\xa9.yaml", []string{"shop/", "shop/sp ace/", "shop/sp ace/\xc3\xa9.yaml"}},
		"plus and equals":          {"shop/Name+Plus=Eq.v1", []string{"shop/", "shop/Name+Plus=Eq.v1"}},
		"a backslash":              {"shop/a\\b", []string{"shop/", "shop/a\\b"}},
		"the longest name":         {"shop/" + long, []string{"shop/", "shop/" + long}},
		"the shortest name":        {"shop/a", []string{"shop/", "shop/a"}},
		"a directory with a slash": {"shop/x/", []string{"shop/", "shop/x/"}},
		"the chart itself":         {"shop/", []string{"shop/"}},
		"the dot entry":            {"./", []string{"shop/"}},
		"the bare dot":             {".", []string{"shop/"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir, d := storedIn(t, buildArchive(t, tarEntry{name: c.entry, body: "x"}))
			if strings.HasSuffix(c.entry, "/") || c.entry == "." {
				dir, d = storedIn(t, buildArchive(t, tarEntry{name: c.entry, typeflag: tar.TypeDir}))
			}
			if err := d.unpackChartArchive("shop"); err != nil {
				t.Fatal(err)
			}
			got := dirTreeOf(t, dir)
			want := append([]string{"shop.tgz"}, c.want...)
			sort.Strings(want)
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Errorf("below the directory: %q, want %q", got, want)
			}
		})
	}
}

func TestEveryShapeOfEntryNameThatLeavesTheChartRefusesTheArchive(t *testing.T) {
	for name, c := range map[string]struct {
		entry  string
		reason string
	}{
		"an absolute name":        {"/shop/a", "an entry name that is not allowed"},
		"a dot dot in the middle": {"shop/../shop/a", "an entry name with a .. part"},
		"a dot dot at the end":    {"shop/a/..", "an entry name with a .. part"},
		"only dot dot":            {"..", "an entry name with a .. part"},
		"a leading dot dot":       {"../shop/a", "an entry name with a .. part"},
		"two levels up":           {"shop/a/../../x", "an entry name with a .. part"},
		"the chart as a file":     {"shop", "a file where the chart directory belongs"},
		"the chart with a dot":    {"shop/.", "a file where the chart directory belongs"},
		"capitals":                {"Shop/a", "an entry outside the chart directory"},
		"a longer first part":     {"shop2/a", "an entry outside the chart directory"},
		"a shorter first part":    {"sho/a", "an entry outside the chart directory"},
		"the chart as a prefix":   {"shopx/a", "an entry outside the chart directory"},
		"the chart below":         {"x/shop/a", "an entry outside the chart directory"},
		"another name after dot":  {"./x/a", "an entry outside the chart directory"},
		"a backslash separator":   {"shop\\a", "an entry outside the chart directory"},
		"a name too long":         {"shop/" + strings.Repeat("a", 256), ""},
	} {
		t.Run(name, func(t *testing.T) {
			logs := observeLog(t)
			dir, d := storedIn(t, buildArchive(t, tarEntry{name: "shop/Chart.yaml", body: "x"}, tarEntry{name: c.entry, body: "evil"}))
			err := d.unpackChartArchive("shop")
			if err == nil || err.Error() != fixedRefusal {
				t.Errorf("the error is %v, want %q", err, fixedRefusal)
			}
			if got := dirTreeOf(t, dir); strings.Join(got, "|") != "shop.tgz" {
				t.Errorf("below the directory: %q", got)
			}
			lines := logs.FilterMessage("A chart archive was refused").All()
			if len(lines) != 1 || lines[0].Level.String() != "error" {
				t.Fatalf("the log has %d lines of the refusal", len(lines))
			}
			fields := lines[0].ContextMap()
			if fields["rule"] != "CHART_ARCHIVE" {
				t.Errorf("rule is %v", fields["rule"])
			}
			if c.reason != "" && fields["reason"] != c.reason {
				t.Errorf("reason is %q, want %q", fields["reason"], c.reason)
			}
			if c.reason == "" && !strings.Contains(fmt.Sprint(fields["reason"]), "file name too long") {
				t.Errorf("reason is %q", fields["reason"])
			}
		})
	}
}

func TestEveryKindOfEntryThatIsNotAFileOrADirectoryRefusesTheWholeArchive(t *testing.T) {
	for kind, flag := range map[string]byte{
		"a symbolic link": '2', "a hard link": '1', "a character device": '3', "a block device": '4',
		"a fifo": '6', "a contiguous file": '7', "a directory listing": 'D',
		"a volume header": 'V', "a multi-volume file": 'M', "a name record": 'N', "an unknown flag": 'Z',
	} {
		t.Run(kind, func(t *testing.T) {
			logs := observeLog(t)
			archive := rawTar(t, rawHeader("shop/Chart.yaml", '0', "x", 0644), rawHeader("shop/odd", flag, "", 0644), rawHeader("shop/later", '0', "y", 0644))
			dir, d := storedIn(t, archive)
			err := d.unpackChartArchive("shop")
			if err == nil || err.Error() != fixedRefusal {
				t.Errorf("the error is %v, want %q", err, fixedRefusal)
			}
			if got := dirTreeOf(t, dir); strings.Join(got, "|") != "shop.tgz" {
				t.Errorf("below the directory: %q", got)
			}
			lines := logs.FilterMessage("A chart archive was refused").All()
			if len(lines) != 1 {
				t.Fatalf("the log has %d lines of the refusal", len(lines))
			}
			want := fmt.Sprintf("an entry of a kind that is not allowed (%c)", flag)
			if got := lines[0].ContextMap()["reason"]; got != want {
				t.Errorf("reason is %q, want %q", got, want)
			}
		})
	}
}

// A kind that is not allowed is refused before its name is looked at.
func TestTheKindOfAnEntryIsChosenBeforeItsName(t *testing.T) {
	logs := observeLog(t)
	_, d := storedIn(t, rawTar(t, rawHeader("/elsewhere/odd", '2', "", 0644)))
	if err := d.unpackChartArchive("shop"); err == nil {
		t.Fatal("accepted")
	}
	lines := logs.FilterMessage("A chart archive was refused").All()
	if len(lines) != 1 || lines[0].ContextMap()["reason"] != "an entry of a kind that is not allowed (2)" {
		t.Errorf("the log: %v", lines)
	}
}

// Old archives mark a file with a zero flag; a name that ends in a slash is a directory.
func TestAnEntryWithTheOldZeroFlagIsAFileOrADirectory(t *testing.T) {
	dir, d := storedIn(t, rawTar(t,
		rawHeader("shop/Chart.yaml", 0, "name: shop\n", 0644),
		rawHeader("shop/old/", 0, "", 0755),
		rawHeader("shop/old/f", 0, "z", 0755)))
	if err := d.unpackChartArchive("shop"); err != nil {
		t.Fatal(err)
	}
	got := dirTreeOf(t, dir)
	want := "shop.tgz|shop/|shop/Chart.yaml|shop/old/|shop/old/f"
	if strings.Join(got, "|") != want {
		t.Errorf("below the directory: %q", got)
	}
	if got := readFile(t, dir+"shop/old/f"); got != "z" {
		t.Errorf("the file holds %q", got)
	}
}

// Whatever the archive says about modes, files are 0600 and directories 0700,
// the parents made on the way included.
func TestTheModesOfTheArchiveAreNotUsed(t *testing.T) {
	for _, mode := range []int64{0, 0777, 04755, 01777, 0400} {
		t.Run(fmt.Sprintf("%o", mode), func(t *testing.T) {
			dir, d := storedIn(t, buildArchive(t,
				tarEntry{name: "shop/sub/", typeflag: tar.TypeDir, mode: mode},
				tarEntry{name: "shop/sub/f", body: "x", mode: mode},
				tarEntry{name: "shop/deep/er/g", body: "y", mode: mode}))
			if err := d.unpackChartArchive("shop"); err != nil {
				t.Fatal(err)
			}
			for _, sub := range []string{"shop", "shop/sub", "shop/deep", "shop/deep/er"} {
				info, err := os.Lstat(dir + sub)
				if err != nil || !info.IsDir() || info.Mode() != fs.ModeDir|0700 {
					t.Errorf("%s: %v %v, want a directory of 0700", sub, info, err)
				}
			}
			for _, file := range []string{"shop/sub/f", "shop/deep/er/g"} {
				info, err := os.Lstat(dir + file)
				if err != nil || info.Mode() != 0600 {
					t.Errorf("%s: %v %v, want a file of 0600", file, info, err)
				}
			}
		})
	}
}

// The same name twice: the later entry is the file.
func TestALaterEntryOfTheSameNameReplacesTheEarlierOne(t *testing.T) {
	dir, d := storedIn(t, buildArchive(t, tarEntry{name: "shop/a", body: "first, and longer"}, tarEntry{name: "shop/a", body: "second"}))
	if err := d.unpackChartArchive("shop"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dir+"shop/a"); got != "second" {
		t.Errorf("the file holds %q", got)
	}
}

// A file where a parent belongs, and a directory where a file is, refuse the archive.
func TestAFileAndADirectoryOfTheSameNameRefuseTheArchive(t *testing.T) {
	for name, entries := range map[string][]tarEntry{
		"a file below a file":       {{name: "shop/a", body: "x"}, {name: "shop/a/b", body: "y"}},
		"a directory over a file":   {{name: "shop/a", body: "x"}, {name: "shop/a/", typeflag: tar.TypeDir}},
		"a file over a full folder": {{name: "shop/a/b", body: "y"}, {name: "shop/a", body: "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir, d := storedIn(t, buildArchive(t, entries...))
			err := d.unpackChartArchive("shop")
			if err == nil || err.Error() != fixedRefusal {
				t.Errorf("the error is %v, want %q", err, fixedRefusal)
			}
			if got := dirTreeOf(t, dir); strings.Join(got, "|") != "shop.tgz" {
				t.Errorf("below the directory: %q", got)
			}
		})
	}
}

// A damaged archive is refused, and the chart directory that was there, the
// stored archive and what is known of the directory stay as they were
// (TPF-343: the archive is unpacked beside and swapped in only when it passed).
func TestADamagedArchiveRefusesAndLeavesWhatWasThere(t *testing.T) {
	good := goodArchive(t, "shop")
	for name, archive := range map[string][]byte{
		"not gzip":           []byte("this is not an archive at all"),
		"empty":              {},
		"cut in the middle":  good[:len(good)/2],
		"cut before the end": good[:len(good)-30],
		"a damaged tar":      rawTar(t, bytes.Repeat([]byte{0xff}, 512)),
	} {
		t.Run(name, func(t *testing.T) {
			logs := observeLog(t)
			dir, d := storedIn(t, archive)
			if err := os.MkdirAll(dir+"shop/old", 0700); err != nil {
				t.Fatal(err)
			}
			d.markChartUnpacked("shop")
			err := d.unpackChartArchive("shop")
			if err == nil || err.Error() != fixedRefusal {
				t.Errorf("the error is %v, want %q", err, fixedRefusal)
			}
			if got := dirTreeOf(t, dir); strings.Join(got, "|") != "shop.tgz|shop/|shop/old/" {
				t.Errorf("below the directory: %q", got)
			}
			if lines := logs.FilterMessage("A chart archive was refused").All(); len(lines) != 1 {
				t.Errorf("the log has %d lines of the refusal", len(lines))
			}
			if !d.chartDirectoryUsable("shop") {
				t.Error("the chart directory as it was is not usable")
			}
			// A link put in it by hand is seen.
			if err := os.Symlink("/etc", dir+"shop/Chart.yaml"); err != nil {
				t.Fatal(err)
			}
			if d.chartDirectoryUsable("shop") {
				t.Error("a chart directory with a link is usable")
			}
		})
	}
}
