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

// TPF-359 mutation round: the look at a download, the fresh download
// directory and the store step, over every state the directories can be in.
// A size limit of ten bytes stands for the 32 MiB (the figure itself is tested
// with real sizes elsewhere).

import (
	"os"
	"strings"
	"syscall"
	"testing"
)

const refusedChartArchive = "the value does not pass the rule CHART_ARCHIVE"

func pullDir(dd string) string { return dd + "/.pull/pad/out" }

func TestWhatAPullLeftIsAcceptedOnlyAsOneRegularArchiveOfAtMostTheLimitInEveryState(t *testing.T) {
	notRoot(t)
	old := maxArchiveBytes
	maxArchiveBytes = 10
	t.Cleanup(func() { maxArchiveBytes = old })
	mk := func(p, data string) {
		os.MkdirAll(p[:strings.LastIndex(p, "/")], 0700)
		os.WriteFile(p, []byte(data), 0600)
	}
	for _, c := range []struct {
		name  string
		build func(dd, o string)
		want  string // the name of the archive, or "" for a refusal
	}{
		{"a good archive", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "12345") }, "a.tgz"},
		{"an archive of the limit", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1234567890") }, "a.tgz"},
		{"an archive one byte under the limit", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "123456789") }, "a.tgz"},
		{"an archive one byte over the limit", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "12345678901") }, ""},
		{"an empty archive", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "") }, "a.tgz"},
		{"a name of every kind of character", func(dd, o string) { mk(pullDir(dd)+"/My.Chart-2_v1.2.3+b.1=x.tgz", "1") }, "My.Chart-2_v1.2.3+b.1=x.tgz"},
		{"a name that is only the ending", func(dd, o string) { mk(pullDir(dd)+"/.tgz", "1") }, ".tgz"},
		{"an ending in capitals", func(dd, o string) { mk(pullDir(dd)+"/a.TGZ", "1") }, ""},
		{"another ending", func(dd, o string) { mk(pullDir(dd)+"/a.zip", "1") }, ""},
		{"the letters of the ending without the dot", func(dd, o string) { mk(pullDir(dd)+"/ctgz", "1") }, ""},
		{"a name that is only the letters of the ending", func(dd, o string) { mk(pullDir(dd)+"/tgz", "1") }, ""},
		{"a version before the ending without the dot", func(dd, o string) { mk(pullDir(dd)+"/c-1.0.0tgz", "1") }, ""},
		{"a longer ending", func(dd, o string) { mk(pullDir(dd)+"/a.tgz.x", "1") }, ""},
		{"two archives", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); mk(pullDir(dd)+"/b.tgz", "1") }, ""},
		{"an archive and another file", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); mk(pullDir(dd)+"/b.txt", "1") }, ""},
		{"nothing", func(dd, o string) { os.MkdirAll(pullDir(dd), 0700) }, ""},
		{"no out directory", func(dd, o string) { os.MkdirAll(dd+"/.pull/pad", 0700) }, ""},
		{"no pull directory", func(dd, o string) {}, ""},
		{"an extra entry beside pad", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); mk(dd+"/.pull/x", "1") }, ""},
		{"an extra entry beside out", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); mk(dd+"/.pull/pad/x", "1") }, ""},
		{"another name for pad", func(dd, o string) { mk(dd+"/.pull/other/out/a.tgz", "1") }, ""},
		{"another name for out", func(dd, o string) { mk(dd+"/.pull/pad/other/a.tgz", "1") }, ""},
		{"a file for pad", func(dd, o string) { mk(dd+"/.pull/pad", "1") }, ""},
		{"a file for out", func(dd, o string) { mk(dd+"/.pull/pad/out", "1") }, ""},
		{"a link for pad", func(dd, o string) {
			mk(o+"/out/a.tgz", "1")
			os.MkdirAll(dd+"/.pull", 0700)
			os.Symlink(o, dd+"/.pull/pad")
		}, ""},
		{"a link for out", func(dd, o string) {
			mk(o+"/a.tgz", "1")
			os.MkdirAll(dd+"/.pull/pad", 0700)
			os.Symlink(o, dd+"/.pull/pad/out")
		}, ""},
		{"a link for the pull directory", func(dd, o string) { mk(o+"/pad/out/a.tgz", "1"); os.Symlink(o, dd+"/.pull") }, ""},
		{"a link to a file for the archive", func(dd, o string) {
			mk(o+"/target", "1")
			os.MkdirAll(pullDir(dd), 0700)
			os.Symlink(o+"/target", pullDir(dd)+"/a.tgz")
		}, ""},
		{"a link to a file inside for the archive", func(dd, o string) {
			mk(dd+"/real.tgz", "1")
			os.MkdirAll(pullDir(dd), 0700)
			os.Symlink("../../../real.tgz", pullDir(dd)+"/a.tgz")
		}, ""},
		{"a link to a file of the pull directory for the archive", func(dd, o string) {
			mk(dd+"/.pull/real", "1")
			os.MkdirAll(pullDir(dd), 0700)
			os.Symlink("../../real", pullDir(dd)+"/a.tgz")
		}, ""},
		{"a link to a directory inside for out", func(dd, o string) {
			mk(dd+"/rd/a.tgz", "1")
			os.MkdirAll(dd+"/.pull/pad", 0700)
			os.Symlink("../../rd", dd+"/.pull/pad/out")
		}, ""},
		{"a link to a directory inside for pad", func(dd, o string) {
			mk(dd+"/rp/out/a.tgz", "1")
			os.MkdirAll(dd+"/.pull", 0700)
			os.Symlink("../rp", dd+"/.pull/pad")
		}, ""},
		{"a directory for the archive", func(dd, o string) { os.MkdirAll(pullDir(dd)+"/a.tgz", 0700) }, ""},
		{"a pipe for the archive", func(dd, o string) { os.MkdirAll(pullDir(dd), 0700); syscall.Mkfifo(pullDir(dd)+"/a.tgz", 0600) }, ""},
		{"a pipe for out", func(dd, o string) { os.MkdirAll(dd+"/.pull/pad", 0700); syscall.Mkfifo(pullDir(dd), 0600) }, ""},
		{"a pipe for pad", func(dd, o string) { os.MkdirAll(dd+"/.pull", 0700); syscall.Mkfifo(dd+"/.pull/pad", 0600) }, ""},
		{"pad that takes no new entry", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); os.Chmod(dd+"/.pull/pad", 0500) }, "a.tgz"},
		{"out that cannot be read", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); os.Chmod(pullDir(dd), 0) }, ""},
		{"pad that cannot be read", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); os.Chmod(dd+"/.pull/pad", 0) }, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := t.TempDir()
			t.Cleanup(func() { chmodTree(base) })
			dd, outside := base+"/ns-a---shop", base+"/outside"
			os.MkdirAll(dd, 0700)
			os.MkdirAll(outside, 0700)
			c.build(dd, outside)
			d, err := openDeployment(dd)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			var got string
			var cerr error
			bounded(t, "the look", dd+"/.pull", func() { got, cerr = d.checkDownload() })
			if c.want != "" && (got != c.want || cerr != nil) {
				t.Errorf("%q %v, want %q", got, cerr, c.want)
			}
			if c.want == "" && (got != "" || cerr == nil || cerr.Error() != refusedChartArchive || !isRefusal(cerr)) {
				t.Errorf("%q %v, want a refusal with the rule CHART_ARCHIVE", got, cerr)
			}
		})
	}
}

func isRefusal(err error) bool {
	e, ok := err.(*RuleError)
	return ok && e.Rule == RuleChartArchive
}

func TestTheFreshDownloadDirectoryIsEmptyAndPrivateWhateverWasThereAndFailsOnlyWhereNothingCanBeRemoved(t *testing.T) {
	notRoot(t)
	withUmask(t, 0)
	mk := func(p, data string) {
		os.MkdirAll(p[:strings.LastIndex(p, "/")], 0700)
		os.WriteFile(p, []byte(data), 0600)
	}
	for _, c := range []struct {
		name  string
		build func(dd, o string)
		fails string
	}{
		{"nothing", func(dd, o string) {}, ""},
		{"a full one", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); mk(dd+"/.pull/x", "1") }, ""},
		{"a file", func(dd, o string) { mk(dd+"/.pull", "x") }, ""},
		{"a link", func(dd, o string) { mk(o+"/keep", "k"); os.Symlink(o, dd+"/.pull") }, ""},
		{"a pipe", func(dd, o string) { syscall.Mkfifo(dd+"/.pull", 0600) }, ""},
		{"a wide one", func(dd, o string) { os.MkdirAll(pullDir(dd), 0777); os.Chmod(dd+"/.pull", 0777) }, ""},
		{"a pad that takes no removal", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); os.Chmod(dd+"/.pull/pad", 0500) }, "RemoveAll .pull: permission denied"},
		{"a pad that cannot be read", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); os.Chmod(dd+"/.pull/pad", 0) }, "RemoveAll .pull: permission denied"},
		{"an out that cannot be read", func(dd, o string) { mk(pullDir(dd)+"/a.tgz", "1"); os.Chmod(pullDir(dd), 0) }, "RemoveAll .pull: permission denied"},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := t.TempDir()
			t.Cleanup(func() { chmodTree(base) })
			dd, outside := base+"/ns-a---shop", base+"/outside"
			os.MkdirAll(dd, 0700)
			os.MkdirAll(outside, 0700)
			c.build(dd, outside)
			d, err := openDeployment(dd)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			reportPanic(t, "the fresh directory", func() {
				if got := errText(d.freshDownloadDir()); got != map[bool]string{true: c.fails, false: "nil"}[c.fails != ""] {
					t.Errorf("the answer is %q, want %q", got, c.fails)
				}
			})
			if c.fails != "" {
				return
			}
			for _, p := range []string{".pull", ".pull/pad", ".pull/pad/out"} {
				info, err := os.Lstat(dd + "/" + p)
				if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
					t.Errorf("%s is %v (%v), want a directory of mode 0700", p, info, err)
				}
			}
			if entries, _ := os.ReadDir(pullDir(dd)); len(entries) != 0 {
				t.Errorf("out holds %v", entries)
			}
			if b, err := os.ReadFile(outside + "/keep"); c.name == "a link" && (err != nil || string(b) != "k") {
				t.Errorf("what the link pointed to: %q %v", b, err)
			}
		})
	}
}

func TestTheStoreStepGivesTheArchiveItsNameAndModeRemovesEveryOtherArchiveAndTheDownloadDirectoryInEveryState(t *testing.T) {
	notRoot(t)
	withUmask(t, 0)
	mk := func(p, data string) {
		os.MkdirAll(p[:strings.LastIndex(p, "/")], 0700)
		os.WriteFile(p, []byte(data), 0600)
	}
	type outcome struct {
		err   string
		files map[string]string // what must be there with its content ("" for a directory)
		gone  []string
	}
	for _, c := range []struct {
		name  string
		build func(dd, o string)
		want  outcome
	}{
		{"nothing stored", func(dd, o string) {}, outcome{"nil", map[string]string{"ch.tgz": "PULLED"}, []string{".pull", "pulled.tgz"}}},
		{"a stored file", func(dd, o string) { mk(dd+"/ch.tgz", "old") }, outcome{"nil", map[string]string{"ch.tgz": "PULLED"}, []string{".pull"}}},
		{"a stored link to a file outside", func(dd, o string) { mk(o+"/target", "t"); os.Symlink(o+"/target", dd+"/ch.tgz") }, outcome{"nil", map[string]string{"ch.tgz": "PULLED"}, []string{".pull"}}},
		{"a stored link to a file inside", func(dd, o string) { mk(dd+"/x.tgz", "inside"); os.Symlink("x.tgz", dd+"/ch.tgz") }, outcome{"nil", map[string]string{"ch.tgz": "PULLED"}, []string{".pull", "x.tgz"}}},
		{"a stored link to a directory inside", func(dd, o string) { mk(dd+"/real/in", "inside"); os.Symlink("real", dd+"/ch.tgz") }, outcome{"nil", map[string]string{"ch.tgz": "PULLED", "real/in": "inside"}, []string{".pull"}}},
		{"a stored link to a directory inside by its whole path", func(dd, o string) { mk(dd+"/real/in", "inside"); os.Symlink(dd+"/real", dd+"/ch.tgz") }, outcome{"nil", map[string]string{"ch.tgz": "PULLED", "real/in": "inside"}, []string{".pull"}}},
		{"a stored link to itself", func(dd, o string) { os.Symlink("ch.tgz", dd+"/ch.tgz") }, outcome{"nil", map[string]string{"ch.tgz": "PULLED"}, []string{".pull"}}},
		{"a stored directory", func(dd, o string) { mk(dd+"/ch.tgz/in", "old") }, outcome{"nil", map[string]string{"ch.tgz": "PULLED"}, []string{".pull", "ch.tgz/in"}}},
		{"other archives of every kind", func(dd, o string) {
			mk(dd+"/x.tgz", "o")
			mk(dd+"/.h.tgz", "o")
			mk(dd+"/y.TGZ", "o")
			mk(dd+"/z.tgz.bak", "o")
			mk(dd+"/d.tgz/in", "o")
			os.Symlink(o, dd+"/l.tgz")
			mk(dd+"/real/in", "inside")
			os.Symlink("real", dd+"/o.tgz")
		}, outcome{"nil", map[string]string{"ch.tgz": "PULLED", "y.TGZ": "o", "z.tgz.bak": "o", "real/in": "inside"}, []string{".pull", "x.tgz", ".h.tgz", "d.tgz", "l.tgz", "o.tgz"}}},
		{"the rest of the directory", func(dd, o string) {
			mk(dd+"/ch/Chart.yaml", "keep")
			mk(dd+"/values.yaml", "v")
			mk(dd+"/last_version", "1")
		}, outcome{"nil", map[string]string{"ch.tgz": "PULLED", "ch/Chart.yaml": "keep", "values.yaml": "v", "last_version": "1"}, []string{".pull"}}},
		{"a pulled file of mode 0666", func(dd, o string) { os.Chmod(pullDir(dd)+"/pulled.tgz", 0666) }, outcome{"nil", map[string]string{"ch.tgz": "PULLED"}, []string{".pull"}}},
		{"no pull directory", func(dd, o string) { os.RemoveAll(dd + "/.pull") }, outcome{"renameat .pull/pad/out/pulled.tgz ch.tgz: no such file or directory", nil, nil}},
		{"a directory that takes no new entry", func(dd, o string) { os.Chmod(dd, 0500) }, outcome{"renameat .pull/pad/out/pulled.tgz ch.tgz: permission denied", map[string]string{".pull/pad/out/pulled.tgz": "PULLED"}, nil}},
		{"an out that cannot be searched", func(dd, o string) { os.Chmod(pullDir(dd), 0) }, outcome{"renameat .pull/pad/out/pulled.tgz ch.tgz: permission denied", nil, []string{"ch.tgz"}}},
		{"another archive that cannot be removed", func(dd, o string) { mk(dd+"/d.tgz/in/f", "o"); os.Chmod(dd+"/d.tgz/in", 0500) },
			outcome{"RemoveAll d.tgz: permission denied", map[string]string{"ch.tgz": "PULLED", ".pull/keepme": "k"}, nil}},
		{"a stored directory that cannot be removed", func(dd, o string) { mk(dd+"/ch.tgz/in/f", "o"); os.Chmod(dd+"/ch.tgz/in", 0500) },
			outcome{"RemoveAll ch.tgz: permission denied", map[string]string{".pull/pad/out/pulled.tgz": "PULLED"}, nil}},
		{"a pulled file that is a link", func(dd, o string) {
			mk(o+"/target", "t")
			os.Remove(pullDir(dd) + "/pulled.tgz")
			os.Symlink(o+"/target", pullDir(dd)+"/pulled.tgz")
		}, outcome{"chmodat ch.tgz: path escapes from parent", map[string]string{".pull/keepme": "k"}, nil}},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := t.TempDir()
			t.Cleanup(func() { chmodTree(base) })
			dd, outside := base+"/ns-a---shop", base+"/outside"
			os.MkdirAll(dd, 0700)
			os.MkdirAll(outside, 0700)
			mk(outside+"/keep", "k")
			mk(pullDir(dd)+"/pulled.tgz", "PULLED")
			mk(dd+"/.pull/keepme", "k")
			c.build(dd, outside)
			d, err := openDeployment(dd)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			reportPanic(t, "the store step", func() {
				if got := errText(d.storeDownload("pulled.tgz", "ch")); got != c.want.err {
					t.Errorf("the answer is %q, want %q", got, c.want.err)
				}
			})
			chmodTree(base)
			for p, content := range c.want.files {
				b, err := os.ReadFile(dd + "/" + p)
				if err != nil || string(b) != content {
					t.Errorf("%s holds %q (%v), want %q", p, b, err, content)
				}
			}
			for _, p := range c.want.gone {
				if _, err := os.Lstat(dd + "/" + p); err == nil {
					t.Errorf("%s is still there", p)
				}
			}
			if _, ok := c.want.files["ch.tgz"]; ok {
				info, err := os.Lstat(dd + "/ch.tgz")
				if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
					t.Errorf("the stored archive is %v (%v), want a regular file of mode 0600", info, err)
				}
			}
			if b, err := os.ReadFile(outside + "/keep"); err != nil || string(b) != "k" {
				t.Errorf("what is outside: %q %v", b, err)
			}
			if entries, _ := os.ReadDir(outside); len(entries) > 2 {
				t.Errorf("the place outside holds %v", entries)
			}
		})
	}
}
