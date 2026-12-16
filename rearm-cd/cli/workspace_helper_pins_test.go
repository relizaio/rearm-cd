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

// TPF-359 mutation round: the helper of the workspace, call by call. A
// directory of a deployment is opened as a real directory only; a write goes
// through a temporary file; a read takes a regular file of a stated size and
// anything else reads as absent; every failure keeps the text of the call.
// Every test works in temporary directories and does not run programs.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// notRoot skips a test that needs the permission bits to be obeyed.
func notRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits are not obeyed")
	}
}

// withUmask sets the umask of the process for one test.
func withUmask(t *testing.T, mask int) {
	t.Helper()
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}

func TestADeploymentDirectoryIsOpenedAsARealDirectoryOnly(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(base+"/afile", []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, base+"/alink"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base+"/missing", base+"/dangling"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(base+"/real", 0700); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		path    string
		create  bool
		want    string
		wantErr string
	}{
		"a directory":                 {base + "/real/", false, base + "/real/", ""},
		"a directory without a slash": {base + "/real", false, base + "/real/", ""},
		"an unclean path":             {base + "/x/../real//", false, base + "/real/", ""},
		"a file":                      {base + "/afile", false, "", "the deployment directory \"" + base + "/afile\" is not a real directory"},
		"a link to a directory":       {base + "/alink", false, "", "the deployment directory \"" + base + "/alink\" is not a real directory"},
		"a link to a directory made":  {base + "/alink", true, "", "the deployment directory \"" + base + "/alink\" is not a real directory"},
		"a file made":                 {base + "/afile", true, "", "the deployment directory \"" + base + "/afile\" is not a real directory"},
		"a dangling link":             {base + "/dangling", false, "", "is not a real directory"},
		"a dangling link made":        {base + "/dangling", true, "", "is not a real directory"},
		"a missing directory":         {base + "/none", false, "", "statat none: no such file or directory"},
		"a missing parent":            {base + "/none/deep", false, "", "no such file or directory"},
		"a dot":                       {".", false, "", "not a deployment directory: \".\""},
		"a dot dot":                   {"..", true, "", "not a deployment directory: \"..\""},
		"the root":                    {"/", true, "", "not a deployment directory: \"/\""},
		"the empty path":              {"", true, "", "not a deployment directory: \"\""},
		"a parent that is a file":     {base + "/afile/x", true, "", "afile/: file exists"},
	} {
		t.Run(name, func(t *testing.T) {
			d, err := openDir(c.path, c.create)
			switch {
			case c.wantErr == "":
				if err != nil {
					t.Fatal(err)
				}
				if d.path != c.want {
					t.Errorf("path is %q, want %q", d.path, c.want)
				}
				d.Close()
			default:
				if err == nil {
					d.Close()
					t.Fatalf("opened, want an error holding %q", c.wantErr)
				}
				if !strings.Contains(err.Error(), c.wantErr) {
					t.Errorf("the error is %q, want it to hold %q", err, c.wantErr)
				}
			}
		})
	}
}

func TestADeploymentDirectoryThatIsMissingIsMadeWithItsParentsAs0700(t *testing.T) {
	for _, mask := range []int{0, 022, 077} {
		withUmask(t, mask)
		base := t.TempDir()
		path := base + "/workspace/ns-a---shop/"
		d, err := ensureDeployment(path)
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
		for _, p := range []string{base + "/workspace", base + "/workspace/ns-a---shop"} {
			info, err := os.Lstat(p)
			if err != nil || info.Mode() != fs.ModeDir|0700 {
				t.Errorf("umask %o: %s is %v (%v), want a directory of 0700", mask, p, info, err)
			}
		}
		// A second call opens what is there and changes nothing.
		if err := os.WriteFile(path+"keep", []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := EnsureDeploymentDir(path); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, path+"keep"); got != "x" {
			t.Errorf("keep holds %q", got)
		}
	}
}

func TestEnsureDeploymentDirRefusesAFileAndALinkAndMakesNothingThrough(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, base+"/ns-a---shop"); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDeploymentDir(base + "/ns-a---shop/"); err == nil {
		t.Error("a link was accepted")
	}
	if got := dirTreeOf(t, outside); len(got) != 0 {
		t.Errorf("something was made through the link: %q", got)
	}
	// open without creating does not make the directory
	if _, err := openDeployment(base + "/ns-b---shop"); err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing directory opened: %v", err)
	}
	if exists(base + "/ns-b---shop") {
		t.Error("openDeployment made the directory")
	}
	// a parent that cannot be made
	if err := os.WriteFile(base+"/file", []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDeploymentDir(base + "/file/ns-a---shop/"); err == nil {
		t.Error("a directory below a file was made")
	}
	if _, err := ensureDeployment(base + "/file/ns-a---shop/"); err == nil {
		t.Error("a directory below a file was made")
	}
}

func TestEnsureDeploymentDirFailsWhenTheDirectoryCannotBeMade(t *testing.T) {
	notRoot(t)
	base := t.TempDir()
	if err := os.Chmod(base, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(base, 0700) })
	d, err := ensureDeployment(base + "/ns-a---shop/")
	if err == nil {
		d.Close()
		t.Fatal("made in a read-only directory")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the error is %v, want a permission error", err)
	}
	// the parent of the parent: made 0700 but not writable above
	if _, err := ensureDeployment(base + "/ws/ns-a---shop/"); err == nil || !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the error is %v, want a permission error", err)
	}
	if _, err := openDeployment(base + "/missing/ns-a---shop/"); err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the error is %v", err)
	}
}

func TestAWriteMakesTheFileAtTheModeAskedWhateverTheUmaskIs(t *testing.T) {
	for _, mask := range []int{0, 022, 077} {
		for _, mode := range []fs.FileMode{0600, 0644, 0755, 0400} {
			withUmask(t, mask)
			dir, d := storedIn(t, nil)
			if err := d.writeFile("f", []byte("data"), mode); err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(dir + "f")
			if err != nil || info.Mode() != mode {
				t.Errorf("umask %o, mode %v: the file is %v (%v)", mask, mode, info, err)
			}
			if got := readFile(t, dir+"f"); got != "data" {
				t.Errorf("the file holds %q", got)
			}
		}
	}
}

func TestAWriteReplacesTheContentWholeAndLeavesNoTemporaryFile(t *testing.T) {
	dir, d := storedIn(t, nil)
	if err := os.MkdirAll(dir+"shop/templates", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"shop/templates/a.yaml", []byte("a much longer old content\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := d.writeFile("shop/templates/a.yaml", []byte("new"), 0640); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dir+"shop/templates/a.yaml"); got != "new" {
		t.Errorf("the file holds %q", got)
	}
	if info, _ := os.Lstat(dir + "shop/templates/a.yaml"); info.Mode() != 0640 {
		t.Errorf("the mode is %v, want 0640 (the mode of the new write)", info.Mode())
	}
	if got := dirTreeOf(t, dir); strings.Join(got, "|") != "shop/|shop/templates/|shop/templates/a.yaml" {
		t.Errorf("the tree: %q", got)
	}
	for _, p := range dirTreeOf(t, dir) {
		if strings.Contains(p, ".tmp-") {
			t.Errorf("a temporary file is left: %s", p)
		}
	}
}

// A write is a rename: a file that is another name of the same inode keeps its old content.
func TestAWriteDoesNotChangeAFileThatSharesTheInode(t *testing.T) {
	dir, d := storedIn(t, nil)
	other := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(other, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(other, dir+"values.yaml"); err != nil {
		t.Skip("no hard links here: ", err)
	}
	if err := d.writeFile("values.yaml", []byte("replaced"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, other); got != "original" {
		t.Errorf("the other name of the file holds %q", got)
	}
	if got := readFile(t, dir+"values.yaml"); got != "replaced" {
		t.Errorf("the file holds %q", got)
	}
}

func TestAWriteFailsWithTheTextOfTheCallAndNothingIsLeft(t *testing.T) {
	dir, d := storedIn(t, nil)
	if err := os.MkdirAll(dir+"shop/adir/inner", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"afile", []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ file, want string }{
		"a directory at the name":     {"shop/adir", "open " + dir + "shop/adir: is a directory"},
		"a missing directory":         {"nodir/x", "open " + dir + "nodir/x: no such file or directory"},
		"a file where a directory is": {"afile/x", "open " + dir + "afile/x: not a directory"},
	} {
		t.Run(name, func(t *testing.T) {
			err := d.writeFile(c.file, []byte("data"), 0600)
			if err == nil || err.Error() != c.want {
				t.Errorf("the error is %v, want %q", err, c.want)
			}
			if _, ok := err.(*fs.PathError); !ok {
				t.Errorf("the error is a %T, want a path error", err)
			}
		})
	}
	for _, p := range dirTreeOf(t, dir) {
		if strings.Contains(p, ".tmp-") {
			t.Errorf("a temporary file is left: %s", p)
		}
	}
	if got := readFile(t, dir+"afile"); got != "x" {
		t.Errorf("afile holds %q", got)
	}
}

func TestAWriteIntoADirectoryThatTakesNothingFailsAndLeavesTheOldFile(t *testing.T) {
	notRoot(t)
	dir, d := storedIn(t, nil)
	if err := os.WriteFile(dir+"values.yaml", []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	err := d.writeFile("values.yaml", []byte("new"), 0600)
	if err == nil || err.Error() != "open "+dir+"values.yaml: permission denied" {
		t.Errorf("the error is %v", err)
	}
	if got := readFile(t, dir+"values.yaml"); got != "old" {
		t.Errorf("the file holds %q", got)
	}
}

func TestTheNamesTheHelperTakesStayInsideTheDirectory(t *testing.T) {
	_, d := storedIn(t, nil)
	for _, name := range []string{"", "/abs", "..", "../x", "a/..", "a/../b", "a/b/../../../c", "/"} {
		want := "not a name inside the deployment directory: " + `"` + name + `"`
		if err := checkName(name); err == nil || err.Error() != want {
			t.Errorf("checkName(%q) is %v, want %q", name, err, want)
		}
		if err := d.writeFile(name, []byte("x"), 0600); err == nil || err.Error() != want {
			t.Errorf("writeFile(%q) is %v, want %q", name, err, want)
		}
		if _, err := d.readFile(name, 10); err == nil || err.Error() != want {
			t.Errorf("readFile(%q) is %v, want %q", name, err, want)
		}
		if err := d.removeAll(name); err == nil || err.Error() != want {
			t.Errorf("removeAll(%q) is %v, want %q", name, err, want)
		}
	}
	for _, name := range []string{"a", "a/b", "a..b", "..a", "a/..b/c", "a/.../b", "...", ".hidden", "a b", "A+b=c.v1"} {
		if err := checkName(name); err != nil {
			t.Errorf("checkName(%q) is %v", name, err)
		}
	}
}
