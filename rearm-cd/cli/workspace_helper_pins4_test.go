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

// TPF-359 mutation round: what a pull left, the store step and a write that
// runs out of space.

import (
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

func TestWhatAPullLeftIsLookedAtLevelByLevel(t *testing.T) {
	outside := t.TempDir()
	os.WriteFile(outside+"/real.tgz", []byte("x"), 0600)
	for name, c := range map[string]struct {
		prepare func(t *testing.T, dir string)
		want    string
	}{
		"a good archive": {func(t *testing.T, dir string) {
			os.WriteFile(dir+".pull/pad/out/shop-1.2.3.tgz", []byte("x"), 0600)
		}, "shop-1.2.3.tgz"},
		"a name of every kind of character": {func(t *testing.T, dir string) {
			os.WriteFile(dir+".pull/pad/out/Shop-v1.2.3+b.1=x_y.tgz", []byte("x"), 0600)
		}, "Shop-v1.2.3+b.1=x_y.tgz"},
		"a name that begins with a dot": {func(t *testing.T, dir string) {
			os.WriteFile(dir+".pull/pad/out/.hidden.tgz", []byte("x"), 0600)
		}, ".hidden.tgz"},
		"an empty archive": {func(t *testing.T, dir string) {
			os.WriteFile(dir+".pull/pad/out/a.tgz", nil, 0600)
		}, "a.tgz"},
		"no archive": {func(t *testing.T, dir string) {}, ""},
		"two files": {func(t *testing.T, dir string) {
			os.WriteFile(dir+".pull/pad/out/a.tgz", []byte("x"), 0600)
			os.WriteFile(dir+".pull/pad/out/b.tgz", []byte("x"), 0600)
		}, ""},
		"a file that is not an archive": {func(t *testing.T, dir string) {
			os.WriteFile(dir+".pull/pad/out/a.zip", []byte("x"), 0600)
		}, ""},
		"a file with the ending in capitals": {func(t *testing.T, dir string) {
			os.WriteFile(dir+".pull/pad/out/a.TGZ", []byte("x"), 0600)
		}, ""},
		"a file with a longer ending": {func(t *testing.T, dir string) {
			os.WriteFile(dir+".pull/pad/out/a.tgz.prov", []byte("x"), 0600)
		}, ""},
		"a link to an archive": {func(t *testing.T, dir string) {
			os.Symlink(outside+"/real.tgz", dir+".pull/pad/out/a.tgz")
		}, ""},
		"a directory named like an archive": {func(t *testing.T, dir string) {
			os.Mkdir(dir+".pull/pad/out/a.tgz", 0700)
		}, ""},
		"a pipe named like an archive": {func(t *testing.T, dir string) {
			syscall.Mkfifo(dir+".pull/pad/out/a.tgz", 0600)
		}, ""},
		"a second entry beside out": {func(t *testing.T, dir string) {
			os.WriteFile(dir+".pull/pad/out/a.tgz", []byte("x"), 0600)
			os.WriteFile(dir+".pull/pad/a.tgz", []byte("x"), 0600)
		}, ""},
		"a second entry beside pad": {func(t *testing.T, dir string) {
			os.WriteFile(dir+".pull/pad/out/a.tgz", []byte("x"), 0600)
			os.WriteFile(dir+".pull/a.tgz", []byte("x"), 0600)
		}, ""},
		"out as a file": {func(t *testing.T, dir string) {
			os.RemoveAll(dir + ".pull/pad/out")
			os.WriteFile(dir+".pull/pad/out", []byte("x"), 0600)
		}, ""},
		"out as a link to a directory": {func(t *testing.T, dir string) {
			os.RemoveAll(dir + ".pull/pad/out")
			os.WriteFile(outside+"/x.tgz", []byte("x"), 0600)
			os.Symlink(outside, dir+".pull/pad/out")
		}, ""},
		"pad as a link to a directory": {func(t *testing.T, dir string) {
			os.MkdirAll(outside+"/out", 0700)
			os.WriteFile(outside+"/out/x.tgz", []byte("x"), 0600)
			os.RemoveAll(dir + ".pull/pad")
			os.Symlink(outside, dir+".pull/pad")
		}, ""},
		"pad as a file": {func(t *testing.T, dir string) {
			os.RemoveAll(dir + ".pull/pad")
			os.WriteFile(dir+".pull/pad", []byte("x"), 0600)
		}, ""},
		"another name for pad": {func(t *testing.T, dir string) {
			os.Rename(dir+".pull/pad", dir+".pull/pad2")
		}, ""},
		"another name for out": {func(t *testing.T, dir string) {
			os.Rename(dir+".pull/pad/out", dir+".pull/pad/out2")
			os.WriteFile(dir+".pull/pad/out2/a.tgz", []byte("x"), 0600)
		}, ""},
		"nothing in pad":                    {func(t *testing.T, dir string) { os.RemoveAll(dir + ".pull/pad/out") }, ""},
		"nothing in the download directory": {func(t *testing.T, dir string) { os.RemoveAll(dir + ".pull/pad") }, ""},
		"no download directory":             {func(t *testing.T, dir string) { os.RemoveAll(dir + ".pull") }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir, d := storedIn(t, nil)
			if err := d.freshDownloadDir(); err != nil {
				t.Fatal(err)
			}
			c.prepare(t, dir)
			got, err := d.checkDownload()
			if c.want != "" && (err != nil || got != c.want) {
				t.Errorf("the check gave %q, %v, want %q", got, err, c.want)
			}
			if c.want == "" && (err == nil || err.Error() != fixedRefusal || got != "") {
				t.Errorf("the check gave %q, %v, want the refusal %q", got, err, fixedRefusal)
			}
		})
	}
}

func TestTheStoreStepReplacesTheStoredArchiveAndRemovesEveryOtherArchive(t *testing.T) {
	for _, mask := range []int{0, 022, 077} {
		withUmask(t, mask)
		for _, pulledMode := range []fs.FileMode{0600, 0644, 0666, 0755} {
			dir, d := storedIn(t, []byte("old stored"))
			outside := t.TempDir()
			os.WriteFile(outside+"/keep", []byte("k"), 0600)
			if err := d.freshDownloadDir(); err != nil {
				t.Fatal(err)
			}
			os.WriteFile(dir+".pull/pad/out/Shop-v1.tgz", []byte("pulled"), pulledMode)
			os.Chmod(dir+".pull/pad/out/Shop-v1.tgz", pulledMode)
			for _, other := range []string{"other.tgz", ".hidden.tgz", "A.tgz", "shop.tgz.bak", "values.yaml", "tgz", "shop.TGZ"} {
				os.WriteFile(dir+other, []byte("o"), 0600)
			}
			os.MkdirAll(dir+"dir.tgz/inner", 0700)
			os.WriteFile(dir+"dir.tgz/inner/f", []byte("x"), 0600)
			os.Symlink(outside, dir+"link.tgz")
			os.MkdirAll(dir+"shop/templates", 0700)
			os.WriteFile(dir+"shop/templates/old.tgz", []byte("x"), 0600)
			if err := d.storeDownload("Shop-v1.tgz", "shop"); err != nil {
				t.Fatal(err)
			}
			got := strings.Join(dirTreeOf(t, dir), "|")
			wantTree := "shop.TGZ|shop.tgz|shop.tgz.bak|shop/|shop/templates/|shop/templates/old.tgz|tgz|values.yaml"
			if got != wantTree {
				t.Errorf("umask %o, mode %v: the tree is %q, want %q", mask, pulledMode, got, wantTree)
			}
			if info, err := os.Lstat(dir + "shop.tgz"); err != nil || info.Mode() != 0600 {
				t.Errorf("umask %o, mode %v: the stored archive is %v (%v), want 0600", mask, pulledMode, info, err)
			}
			if got := readFile(t, dir+"shop.tgz"); got != "pulled" {
				t.Errorf("the stored archive holds %q", got)
			}
			if got := readFile(t, outside+"/keep"); got != "k" {
				t.Errorf("what a link pointed to: %q", got)
			}
		}
	}
}

func TestTheStoreStepReplacesAStoredNameThatIsALinkOrADirectory(t *testing.T) {
	for name, make := range map[string]func(t *testing.T, dir, outside string){
		"a link to a file": func(t *testing.T, dir, outside string) { os.Symlink(outside+"/keep", dir+"shop.tgz") },
		"a directory":      func(t *testing.T, dir, outside string) { os.MkdirAll(dir+"shop.tgz/in", 0700) },
		"a link to a directory": func(t *testing.T, dir, outside string) {
			os.Symlink(outside, dir+"shop.tgz")
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, d := storedIn(t, nil)
			outside := t.TempDir()
			os.WriteFile(outside+"/keep", []byte("k"), 0600)
			make(t, dir, outside)
			d.freshDownloadDir()
			os.WriteFile(dir+".pull/pad/out/x.tgz", []byte("pulled"), 0600)
			if err := d.storeDownload("x.tgz", "shop"); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Lstat(dir + "shop.tgz"); err != nil || !info.Mode().IsRegular() {
				t.Errorf("the stored archive is %v (%v)", info, err)
			}
			if got := readFile(t, dir+"shop.tgz"); got != "pulled" {
				t.Errorf("the stored archive holds %q", got)
			}
			if got := readFile(t, outside+"/keep"); got != "k" {
				t.Errorf("what a link pointed to: %q", got)
			}
		})
	}
}

// A store that cannot rename the pulled file touches nothing else.
func TestTheStoreStepThatFailsAtTheRenameRemovesNothing(t *testing.T) {
	dir, d := storedIn(t, []byte("old stored"))
	os.WriteFile(dir+"other.tgz", []byte("o"), 0600)
	d.freshDownloadDir()
	if err := d.storeDownload("missing.tgz", "shop"); err == nil {
		t.Fatal("stored a file that is not there")
	}
	if got := strings.Join(dirTreeOf(t, dir), "|"); got != ".pull/|.pull/pad/|.pull/pad/out/|other.tgz|shop.tgz" {
		t.Errorf("the tree is %q", got)
	}
	if got := readFile(t, dir+"shop.tgz"); got != "old stored" {
		t.Errorf("the stored archive holds %q", got)
	}
}

// A write that runs out of space (the file size limit of the process) in a
// child of the test binary: the error keeps the text of the call, the old
// file stays whole and no temporary file is left.
func TestAWriteThatRunsOutOfSpaceKeepsTheOldFileAndLeavesNoTemporaryFile(t *testing.T) {
	if !inSizeLimitChild(t) {
		return
	}
	if dir := os.Getenv("REARM_TPF359_FSIZE_CHILD"); dir != "" {
		d, err := openDeployment(dir)
		if err != nil {
			os.Stdout.WriteString("RESULT open: " + err.Error() + "\n")
			os.Exit(0)
		}
		syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 10, Max: 10})
		err = d.writeFile("values.yaml", []byte(strings.Repeat("n", 100)), 0600)
		os.Stdout.WriteString("RESULT " + err.Error() + "\n")
		os.Exit(0)
	}
	dir, _ := storedIn(t, nil)
	os.WriteFile(dir+"values.yaml", []byte("old"), 0600)
	cmd := exec.Command(os.Args[0], "-test.run=^TestAWriteThatRunsOutOfSpaceKeepsTheOldFileAndLeavesNoTemporaryFile$", "-test.count=1")
	cmd.Env = append(os.Environ(), "REARM_TPF359_FSIZE_CHILD="+dir)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the child failed: %v", err)
	}
	want := "RESULT open " + dir + "values.yaml: file too large\n"
	if !strings.Contains(string(out), want) {
		t.Errorf("the child said %q, want it to hold %q", out, want)
	}
	if got := readFile(t, dir+"values.yaml"); got != "old" {
		t.Errorf("the file holds %q", got)
	}
	if got := strings.Join(dirTreeOf(t, dir), "|"); got != "values.yaml" {
		t.Errorf("the tree is %q", got)
	}
}
