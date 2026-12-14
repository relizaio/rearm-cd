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

// TPF-359 mutation round: the files of a deployment as the functions of the
// agent use them (values diff, record, last_version, custom values, output
// paths), with the sizes at their limits, the modes under every umask and a
// link or a directory at every name.

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

func TestTheValuesDiffIsReadFromRegularFilesOfAtMost32MiB(t *testing.T) {
	dir, _ := storedIn(t, nil)
	const limit = 32 * 1024 * 1024
	big := func(c byte, n int) []byte { return []byte(strings.Repeat(string(c), n)) }
	for name, c := range map[string]struct {
		prev, next []byte
		want       bool
		errLines   int
	}{
		"equal":                     {[]byte("a: 1\n"), []byte("a: 1\n"), false, 0},
		"one character apart":       {[]byte("a: 1\n"), []byte("a: 2\n"), true, 0},
		"a line feed apart":         {[]byte("a: 1\n"), []byte("a: 1"), true, 0},
		"both empty":                {[]byte{}, []byte{}, false, 0},
		"both at the limit, apart":  {big('a', limit), big('b', limit), true, 0},
		"both at the limit, equal":  {big('a', limit), big('a', limit), false, 0},
		"prev over the limit":       {big('a', limit+1), []byte("a"), true, 1},
		"new over the limit":        {[]byte("a"), big('a', limit+1), true, 1},
		"prev just under the limit": {big('a', limit-1), big('b', limit-1), true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			logs := observeLog(t)
			os.WriteFile(dir+ValuesDiffPrev, c.prev, 0600)
			os.WriteFile(dir+ValuesDiff, c.next, 0600)
			if got := IsValuesDiff(dir); got != c.want {
				t.Errorf("IsValuesDiff is %v, want %v", got, c.want)
			}
			errs := logs.FilterLevelExact(zapcore.ErrorLevel).All()
			if len(errs) != c.errLines {
				t.Fatalf("%d error lines: %v", len(errs), errs)
			}
			if c.errLines == 1 && !strings.HasSuffix(errs[0].Message, ": file is too large") {
				t.Errorf("the error line is %q", errs[0].Message)
			}
		})
	}
}

func TestTheValuesDiffIsADifferenceWhenAFileIsNotThereOrNotARegularFile(t *testing.T) {
	outside := t.TempDir()
	os.WriteFile(outside+"/same", []byte("a: 1\n"), 0600)
	for name, c := range map[string]struct {
		prepare func(dir string)
		want    bool
		errs    int
	}{
		"no previous file":                   {func(dir string) { os.WriteFile(dir+ValuesDiff, []byte("a: 1\n"), 0600) }, true, 0},
		"no previous and no new file":        {func(dir string) {}, true, 0},
		"no new file, a previous one":        {func(dir string) { os.WriteFile(dir+ValuesDiffPrev, []byte("a: 1\n"), 0600) }, true, 1},
		"no new file, an empty previous one": {func(dir string) { os.WriteFile(dir+ValuesDiffPrev, nil, 0600) }, false, 1},
		"a link as the previous file, the same text": {func(dir string) {
			os.Symlink(outside+"/same", dir+ValuesDiffPrev)
			os.WriteFile(dir+ValuesDiff, []byte("a: 1\n"), 0600)
		}, true, 0},
		"a link as the new file, the same text": {func(dir string) {
			os.WriteFile(dir+ValuesDiffPrev, []byte("a: 1\n"), 0600)
			os.Symlink(outside+"/same", dir+ValuesDiff)
		}, true, 1},
		"a directory as the previous file": {func(dir string) {
			os.Mkdir(dir+ValuesDiffPrev, 0700)
			os.WriteFile(dir+ValuesDiff, []byte("a: 1\n"), 0600)
		}, true, 0},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := storedIn(t, nil)
			logs := observeLog(t)
			c.prepare(dir)
			if got := IsValuesDiff(dir); got != c.want {
				t.Errorf("IsValuesDiff is %v, want %v", got, c.want)
			}
			if errs := logs.FilterLevelExact(zapcore.ErrorLevel).All(); len(errs) != c.errs {
				t.Errorf("%d error lines: %v", len(errs), errs)
			}
		})
	}
	// a directory that cannot be opened is a difference, with one error line
	logs := observeLog(t)
	if !IsValuesDiff(t.TempDir() + "/missing/") {
		t.Error("a missing directory is no difference")
	}
	if errs := logs.FilterLevelExact(zapcore.ErrorLevel).All(); len(errs) != 1 {
		t.Errorf("%d error lines: %v", len(errs), errs)
	}
}

func TestThePreviousValuesDiffIsACopyWithTheModeOfTheSource(t *testing.T) {
	for _, mask := range []int{0, 022, 077} {
		for _, mode := range []fs.FileMode{0600, 0644, 0640, 0755} {
			withUmask(t, mask)
			dir, _ := storedIn(t, nil)
			os.WriteFile(dir+ValuesDiff, []byte("image: v1.2.3+b.1\n"), mode)
			os.Chmod(dir+ValuesDiff, mode)
			os.WriteFile(dir+ValuesDiffPrev, []byte("an older and longer previous file\n"), 0600)
			if err := ResolvePreviousDiffFile(dir); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, dir+ValuesDiffPrev); got != "image: v1.2.3+b.1\n" {
				t.Errorf("the copy holds %q", got)
			}
			if info, err := os.Lstat(dir + ValuesDiffPrev); err != nil || info.Mode() != mode {
				t.Errorf("umask %o, mode %v: the copy is %v (%v)", mask, mode, info, err)
			}
		}
	}
}

func TestThePreviousValuesDiffIsTheFixedTextWhenThereIsNoRegularSource(t *testing.T) {
	outside := t.TempDir()
	os.WriteFile(outside+"/diff", []byte("outside\n"), 0600)
	for name, prepare := range map[string]func(dir string){
		"no source":        func(dir string) {},
		"a link":           func(dir string) { os.Symlink(outside+"/diff", dir+ValuesDiff) },
		"a directory":      func(dir string) { os.Mkdir(dir+ValuesDiff, 0700) },
		"a link as target": func(dir string) { os.Symlink(outside+"/diff", dir+ValuesDiffPrev) },
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := storedIn(t, nil)
			prepare(dir)
			if err := ResolvePreviousDiffFile(dir); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, dir+ValuesDiffPrev); got != "no prev values file present yet\n" {
				t.Errorf("the previous file holds %q", got)
			}
			if info, err := os.Lstat(dir + ValuesDiffPrev); err != nil || info.Mode() != 0644 {
				t.Errorf("the previous file is %v (%v), want a file of 0644", info, err)
			}
			if got := readFile(t, outside+"/diff"); got != "outside\n" {
				t.Errorf("what a link pointed to: %q", got)
			}
		})
	}
}

func TestThePreviousValuesDiffFailsWithTheErrorAndOneLine(t *testing.T) {
	logs := observeLog(t)
	base := t.TempDir()
	os.Symlink(t.TempDir(), base+"/ns-a---shop")
	for _, path := range []string{base + "/ns-a---shop/", base + "/missing/"} {
		if err := ResolvePreviousDiffFile(path); err == nil {
			t.Errorf("%s: no error", path)
		}
	}
	lines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(lines) != 2 {
		t.Fatalf("%d error lines", len(lines))
	}
	for _, l := range lines {
		if !strings.HasPrefix(l.Message, "Failed to keep the previous values diff: ") {
			t.Errorf("the line is %q", l.Message)
		}
	}
	// a directory at the target that cannot be removed: nothing to remove, then the copy
	dir, _ := storedIn(t, nil)
	os.MkdirAll(dir+ValuesDiffPrev+"/inner", 0700)
	os.WriteFile(dir+ValuesDiff, []byte("a\n"), 0600)
	if err := ResolvePreviousDiffFile(dir); err != nil {
		t.Errorf("a directory at the target: %v", err)
	}
	if got := readFile(t, dir+ValuesDiffPrev); got != "a\n" {
		t.Errorf("the previous file holds %q", got)
	}
}

func TestLastVersionIsReadUpTo256BytesAndIsNoneOtherwise(t *testing.T) {
	dir, d := storedIn(t, nil)
	for size, want := range map[int]bool{1: true, 255: true, 256: true, 257: false, 300: false} {
		os.WriteFile(dir+LastVersionFile, []byte(strings.Repeat("a", size)), 0600)
		got := readLastVersion(d)
		if want && len(got) != size {
			t.Errorf("%d bytes: read %d bytes", size, len(got))
		}
		if !want && got != "none" {
			t.Errorf("%d bytes: read %q, want none", size, got)
		}
	}
	os.Remove(dir + LastVersionFile)
	if got := readLastVersion(d); got != "none" {
		t.Errorf("no file: %q", got)
	}
	os.Mkdir(dir+LastVersionFile, 0700)
	if got := readLastVersion(d); got != "none" {
		t.Errorf("a directory: %q", got)
	}
}

func TestTheLastVersionIsTheVersionOfTheFileAndNoneForEverythingElse(t *testing.T) {
	outside := t.TempDir()
	os.WriteFile(outside+"/v", []byte("1.2.3\n"), 0600)
	for content, want := range map[string]string{
		"v1.2.3+b.1\n": "v1.2.3+b.1", "1.2.3": "1.2.3", "1.2.3-RC1\n": "1.2.3-RC1", "1.2.3\r\n": "none", "": "none", "not a version": "none",
	} {
		dir, _ := storedIn(t, nil)
		os.WriteFile(dir+LastVersionFile, []byte(content), 0600)
		if got := GetLastHelmVersion(dir); got != want {
			t.Errorf("%q: %q, want %q", content, got, want)
		}
	}
	dir, _ := storedIn(t, nil)
	os.Symlink(outside+"/v", dir+LastVersionFile)
	if got := GetLastHelmVersion(dir); got != "none" {
		t.Errorf("a link: %q", got)
	}
	link := t.TempDir()
	os.Symlink(outside, link+"/ns-a---shop")
	if got := GetLastHelmVersion(link + "/ns-a---shop/"); got != "none" {
		t.Errorf("a link as the directory: %q", got)
	}
	if got := GetLastHelmVersion(link + "/missing/"); got != "none" {
		t.Errorf("a missing directory: %q", got)
	}
}

func TestTheRecordsOfADeploymentAreWrittenAs0644ThroughARenameAndAFailureIsOneLine(t *testing.T) {
	for _, mask := range []int{0, 022, 077} {
		withUmask(t, mask)
		dir, _ := storedIn(t, nil)
		outside := t.TempDir()
		os.WriteFile(outside+"/keep", []byte("k"), 0600)
		os.Symlink(outside+"/keep", dir+RecordedDeloyedData)
		os.Symlink(outside+"/keep", dir+LastVersionFile)
		rd := downloadRd("registry.example.com/charts/" + dlChart)
		RecordDeployedData(dir, rd)
		RecordHelmChartVersion(dir, rd)
		for _, f := range []string{RecordedDeloyedData, LastVersionFile} {
			if info, err := os.Lstat(dir + f); err != nil || info.Mode() != 0644 {
				t.Errorf("umask %o: %s is %v (%v), want a file of 0644", mask, f, info, err)
			}
		}
		if got := readFile(t, dir+LastVersionFile); got != dlVersion+"\n" {
			t.Errorf("last_version holds %q", got)
		}
		if got := readFile(t, dir+RecordedDeloyedData); !strings.Contains(got, `"ArtUri":"registry.example.com/charts/`+dlChart+`"`) || !strings.Contains(got, `"ArtVersion":"`+dlVersion+`"`) {
			t.Errorf("the record holds %q", got)
		}
		if got := readFile(t, outside+"/keep"); got != "k" {
			t.Errorf("what a link pointed to: %q", got)
		}
	}
	logs := observeLog(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	RecordDeployedData(t.TempDir()+"/missing/", rd)
	RecordHelmChartVersion(t.TempDir()+"/missing/", rd)
	lines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(lines) != 2 || !strings.HasPrefix(lines[1].Message, "Failed to record the chart version: ") || strings.HasPrefix(lines[0].Message, "Failed to record") {
		t.Errorf("the error lines are %v", lines)
	}
	// a directory at the name of the record: one error line, the directory stays
	dir, _ := storedIn(t, nil)
	os.MkdirAll(dir+RecordedDeloyedData+"/inner", 0700)
	logs = observeLog(t)
	RecordDeployedData(dir, rd)
	if lines := logs.FilterLevelExact(zapcore.ErrorLevel).All(); len(lines) != 1 || !errors.Is(errors.New(lines[0].Message), errors.ErrUnsupported) && !strings.Contains(lines[0].Message, "is a directory") {
		t.Errorf("the error lines are %v", lines)
	}
	if !exists(dir + RecordedDeloyedData + "/inner") {
		t.Error("the directory went")
	}
}
