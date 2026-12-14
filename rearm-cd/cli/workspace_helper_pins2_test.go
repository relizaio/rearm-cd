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

// TPF-359 mutation round: reads, digests, removals, the preparation of an
// output path, listings and the walk of a chart directory.

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestAReadTakesARegularFileOfAtMostTheSizeAndNothingElse(t *testing.T) {
	dir, d := storedIn(t, nil)
	for size, ok := range map[int]bool{0: true, 1: true, 9: true, 10: true, 11: false, 12: false} {
		if err := os.WriteFile(dir+"v", []byte(strings.Repeat("a", size)), 0600); err != nil {
			t.Fatal(err)
		}
		data, err := d.readFile("v", 10)
		if ok && (err != nil || len(data) != size) {
			t.Errorf("%d bytes: %d bytes, %v", size, len(data), err)
		}
		if !ok {
			if !errors.Is(err, errTooLarge) || err.Error() != dir+"v: file is too large" {
				t.Errorf("%d bytes: the error is %v", size, err)
			}
			if errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%d bytes: too large reads as absent", size)
			}
		}
	}
	// the limit is the argument, not a figure of the helper
	if err := os.WriteFile(dir+"v", []byte(strings.Repeat("a", 300)), 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := d.readFile("v", 300); err != nil || len(data) != 300 {
		t.Errorf("300 of 300: %d, %v", len(data), err)
	}
}

func TestAReadOfAnythingButARegularFileReadsAsAbsentWithTheTextOfThePlainCall(t *testing.T) {
	dir, d := storedIn(t, nil)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"inside", []byte("inside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir+"link-out"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("inside", dir+"link-in"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+"nothing", dir+"link-dangling"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir+"adir", 0700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(dir+"apipe", 0600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"link-out":      "open " + dir + "link-out: too many levels of symbolic links",
		"link-in":       "open " + dir + "link-in: too many levels of symbolic links",
		"link-dangling": "open " + dir + "link-dangling: too many levels of symbolic links",
		"adir":          "read " + dir + "adir: is a directory",
		"apipe":         "open " + dir + "apipe: not a regular file",
		"missing":       "open " + dir + "missing: no such file or directory",
	} {
		_, err := d.readFile(name, 100)
		if err == nil || err.Error() != want {
			t.Errorf("%s: the error is %v, want %q", name, err, want)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the error is not absent: %v", name, err)
		}
		if d.isRegular(name) {
			t.Errorf("%s: isRegular", name)
		}
		if _, err := d.sha256Of(name); err == nil {
			t.Errorf("%s: a digest was made", name)
		}
	}
	if !d.isRegular("inside") {
		t.Error("a regular file is not regular")
	}
	// the error says what the plain call would say
	var pe *fs.PathError
	_, err := d.readFile("adir", 100)
	if !errors.As(err, &pe) || pe.Op != "read" || pe.Err != syscall.EISDIR {
		t.Errorf("a directory: %#v", err)
	}
	_, err = d.readFile("link-out", 100)
	if !errors.As(err, &pe) || pe.Op != "open" || pe.Err != syscall.ELOOP {
		t.Errorf("a link: %#v", err)
	}
	_, err = d.readFile("apipe", 100)
	if !errors.As(err, &pe) || pe.Op != "open" || pe.Err != errNotRegular {
		t.Errorf("a pipe: %#v", err)
	}
	// a socket reads as absent too
	l, err := net.Listen("unix", dir+"asocket")
	if err != nil {
		t.Skip("no unix sockets: ", err)
	}
	defer l.Close()
	if _, err := d.readFile("asocket", 100); err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a socket: %v", err)
	}
}

func TestAReadThroughALinkAbovePathStaysInTheDirectory(t *testing.T) {
	dir, d := storedIn(t, nil)
	outside := t.TempDir()
	if err := os.WriteFile(outside+"/secret", []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir+"sub"); err != nil {
		t.Fatal(err)
	}
	if data, err := d.readFile("sub/secret", 100); err == nil {
		t.Errorf("read %q through a link in the path", data)
	}
	if err := d.writeFile("sub/new", []byte("x"), 0600); err == nil {
		t.Error("written through a link in the path")
	}
	if exists(outside + "/new") {
		t.Error("a file was made outside")
	}
}

func TestTheDigestIsTheSha256OfTheFile(t *testing.T) {
	dir, d := storedIn(t, nil)
	for content, want := range map[string]string{
		"":    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"abc": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
	} {
		if err := os.WriteFile(dir+"f", []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := d.sha256Of("f"); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", content, got, err, want)
		}
	}
}

func TestARemovalTakesALinkAndNotWhatItPointsToAndSucceedsForAMissingName(t *testing.T) {
	dir, d := storedIn(t, nil)
	outside := t.TempDir()
	if err := os.WriteFile(outside+"/keep", []byte("k"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir+"alink"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir+"full/deep", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"full/deep/f", []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alink", "full", "missing", "missing/deeper"} {
		if err := d.removeAll(name); err != nil {
			t.Errorf("removeAll(%q): %v", name, err)
		}
	}
	if got := dirTreeOf(t, dir); len(got) != 0 {
		t.Errorf("left: %q", got)
	}
	if got := readFile(t, outside+"/keep"); got != "k" {
		t.Errorf("what the link pointed to: %q", got)
	}
}

func TestARemovalThatFailsReturnsTheError(t *testing.T) {
	notRoot(t)
	dir, d := storedIn(t, nil)
	if err := os.MkdirAll(dir+"locked", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"locked/f", []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir+"locked", 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir+"locked", 0700) })
	if err := d.removeAll("locked"); err == nil || !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the error is %v, want a permission error", err)
	}
	if !exists(dir + "locked/f") {
		t.Error("the file went")
	}
}

func TestAnOutputPathIsClearedOfEverythingButARegularFile(t *testing.T) {
	dir, d := storedIn(t, nil)
	outside := t.TempDir()
	if err := os.WriteFile(outside+"/keep", []byte("k"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside+"/keep", dir+"link-file"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir+"link-dir"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+"nothing", dir+"link-dangling"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir+"empty", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir+"full/x", 0700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(dir+"pipe", 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"regular", []byte("mine"), 0640); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Lstat(dir + "regular")
	for _, name := range []string{"link-file", "link-dir", "link-dangling", "empty", "full", "pipe", "missing"} {
		if err := d.clearOutput(name); err != nil {
			t.Errorf("clearOutput(%q): %v", name, err)
		}
		if _, err := os.Lstat(dir + name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is still there (%v)", name, err)
		}
	}
	if err := d.clearOutput("regular"); err != nil {
		t.Fatal(err)
	}
	after, err := os.Lstat(dir + "regular")
	if err != nil || !os.SameFile(before, after) || after.Mode() != 0640 {
		t.Errorf("the regular file was changed: %v %v", after, err)
	}
	if got := readFile(t, dir+"regular"); got != "mine" {
		t.Errorf("the regular file holds %q", got)
	}
	if got := readFile(t, outside+"/keep"); got != "k" {
		t.Errorf("what the link pointed to: %q", got)
	}
	// a name that cannot be looked at, and one that cannot be removed
	if err := d.clearOutput("regular/x"); err == nil {
		t.Error("a name below a file was cleared")
	}
}

func TestAnOutputPathThatCannotBeRemovedIsAnError(t *testing.T) {
	notRoot(t)
	dir, d := storedIn(t, nil)
	if err := os.Symlink("/nonexistent", dir+"link"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	if err := d.clearOutput("link"); err == nil || !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the error is %v, want a permission error", err)
	}
}

func TestTheNamesOfADirectoryAreSortedAndTheArchivesAreTheTgzFilesThatDoNotBeginWithADot(t *testing.T) {
	dir, d := storedIn(t, nil)
	for _, name := range []string{"b.tgz", "a.tgz", "Z.tgz", ".hidden.tgz", ".tgz", "c.tar.gz", "d.TGZ", "e.tgz.bak", "tgz", "last_version", "v1.2.3+b.tgz"} {
		if err := os.WriteFile(dir+name, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(dir+"adir.tgz", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir+"sub", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"sub/inner.tgz", []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	names, err := d.names(".")
	if err != nil {
		t.Fatal(err)
	}
	want := ".hidden.tgz|.tgz|Z.tgz|a.tgz|adir.tgz|b.tgz|c.tar.gz|d.TGZ|e.tgz.bak|last_version|sub|tgz|v1.2.3+b.tgz"
	if strings.Join(names, "|") != want {
		t.Errorf("names: %q", strings.Join(names, "|"))
	}
	if got := strings.Join(d.archiveNames(), "|"); got != "Z.tgz|a.tgz|adir.tgz|b.tgz|v1.2.3+b.tgz" {
		t.Errorf("archives: %q", got)
	}
	if got := strings.Join(chartArchivesNames(dir), "|"); got != "Z.tgz|a.tgz|adir.tgz|b.tgz|v1.2.3+b.tgz" {
		t.Errorf("chartArchives: %q", got)
	}
	if sub, err := d.names("sub"); err != nil || strings.Join(sub, "|") != "inner.tgz" {
		t.Errorf("sub: %q %v", sub, err)
	}
	if _, err := d.names("missing"); err == nil {
		t.Error("a missing directory was listed")
	}
}

func chartArchivesNames(dir string) []string {
	var names []string
	for _, a := range chartArchives(dir) {
		names = append(names, strings.TrimPrefix(a, dir))
	}
	return names
}
