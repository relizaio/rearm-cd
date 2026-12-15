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

// TPF-359 mutation round: the walk of a chart directory, the listing of the
// workspace, the removal of a deployment directory, the download directory
// and the store step, each by itself.

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

const walkWarning = "The chart directory of a deployment holds an entry that is neither a directory nor a regular file; it is removed and downloaded again"

// chartIn makes shop/Chart.yaml and shop/templates/a.yaml below dir.
func chartIn(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir+"shop/templates/deep", 0700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"shop/Chart.yaml", "shop/templates/a.yaml", "shop/templates/deep/b.yaml"} {
		if err := os.WriteFile(dir+f, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTheWorkspaceListsItsDirectoriesByNameAndNothingElse(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := ListWorkspaceDirectories(); err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing workspace: %v", err)
	}
	for _, name := range []string{"workspace/b", "workspace/a", "workspace/.hidden", "workspace/lost+found", "workspace/A", "workspace/ns-a---shop"} {
		if err := os.MkdirAll(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile("workspace/afile", []byte("x"), 0600)
	os.Symlink(t.TempDir(), "workspace/alink")
	os.Symlink("nothing", "workspace/dangling")
	got, err := ListWorkspaceDirectories()
	if err != nil {
		t.Fatal(err)
	}
	if want := ".hidden|A|a|b|lost+found|ns-a---shop"; strings.Join(got, "|") != want {
		t.Errorf("the directories are %q, want %q", strings.Join(got, "|"), want)
	}
}

func TestADeploymentDirectoryIsRemovedWithAllInItAndALinkIsRemovedNotFollowed(t *testing.T) {
	t.Chdir(t.TempDir())
	outside := t.TempDir()
	os.WriteFile(outside+"/keep", []byte("k"), 0600)
	os.MkdirAll("workspace/ns-a---shop/shop/templates", 0700)
	os.WriteFile("workspace/ns-a---shop/shop/templates/a", []byte("x"), 0600)
	os.WriteFile("workspace/other", []byte("o"), 0600)
	os.Symlink(outside, "workspace/ns-b---shop")
	logs := observeLog(t)
	RemoveDeploymentDirectory("workspace/ns-a---shop/")
	RemoveDeploymentDirectory("workspace/ns-b---shop/")
	RemoveDeploymentDirectory("workspace/ns-c---none/")
	if got := dirTreeOf(t, "workspace"); strings.Join(got, "|") != "other" {
		t.Errorf("the workspace holds %q", got)
	}
	if got := readFile(t, outside+"/keep"); got != "k" {
		t.Errorf("what the link pointed to: %q", got)
	}
	if n := len(logs.All()); n != 0 {
		t.Errorf("%d lines were logged: %v", n, logs.All())
	}
	// names that are no deployment directory remove nothing
	for _, name := range []string{"", ".", "..", "/", "workspace/.."} {
		RemoveDeploymentDirectory(name)
	}
	if !exists("workspace/other") {
		t.Error("the workspace was removed")
	}
}

func TestADeploymentDirectoryThatCannotBeRemovedIsOneErrorLine(t *testing.T) {
	notRoot(t)
	t.Chdir(t.TempDir())
	os.MkdirAll("workspace/ns-a---shop/locked", 0700)
	os.WriteFile("workspace/ns-a---shop/locked/f", []byte("x"), 0600)
	os.Chmod("workspace/ns-a---shop/locked", 0500)
	t.Cleanup(func() { os.Chmod("workspace/ns-a---shop/locked", 0700) })
	logs := observeLog(t)
	RemoveDeploymentDirectory("workspace/ns-a---shop/")
	lines := logs.All()
	if len(lines) != 1 || lines[0].Level.String() != "error" || !strings.HasPrefix(lines[0].Message, "Failed to remove a deployment directory: ") ||
		!strings.HasSuffix(lines[0].Message, "permission denied") {
		t.Errorf("the log is %v", lines)
	}
}

func TestTheDownloadDirectoryIsMadeEmptyAndPrivateAndAnOldOneIsReplaced(t *testing.T) {
	for _, mask := range []int{0, 022, 077} {
		withUmask(t, mask)
		dir, d := storedIn(t, nil)
		outside := t.TempDir()
		os.WriteFile(outside+"/keep", []byte("k"), 0600)
		os.MkdirAll(dir+".pull/pad/out/more", 0700)
		os.WriteFile(dir+".pull/pad/out/more/old.tgz", []byte("old"), 0600)
		os.Symlink(outside, dir+".pull/link")
		if err := d.freshDownloadDir(); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(dirTreeOf(t, dir), "|"); got != ".pull/|.pull/pad/|.pull/pad/out/" {
			t.Errorf("umask %o: the tree is %q", mask, got)
		}
		for _, p := range []string{".pull", ".pull/pad", ".pull/pad/out"} {
			if info, err := os.Lstat(dir + p); err != nil || info.Mode() != fs.ModeDir|0700 {
				t.Errorf("umask %o: %s is %v (%v), want 0700", mask, p, info, err)
			}
		}
		if got := readFile(t, outside+"/keep"); got != "k" {
			t.Errorf("what a link pointed to: %q", got)
		}
	}
	// a link in place of the download directory is removed, not followed
	dir, d := storedIn(t, nil)
	outside := t.TempDir()
	os.MkdirAll(outside+"/pad/out", 0700)
	os.WriteFile(outside+"/pad/out/keep", []byte("k"), 0600)
	os.Symlink(outside, dir+".pull")
	if err := d.freshDownloadDir(); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, outside+"/pad/out/keep"); got != "k" {
		t.Errorf("what the link pointed to: %q", got)
	}
	if info, err := os.Lstat(dir + ".pull"); err != nil || !info.IsDir() {
		t.Errorf(".pull is %v (%v)", info, err)
	}
}

func TestTheDownloadDirectoryThatCannotBeMadeIsAnError(t *testing.T) {
	notRoot(t)
	dir, d := storedIn(t, nil)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	if err := d.freshDownloadDir(); err == nil || !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the error is %v, want a permission error", err)
	}
	os.Chmod(dir, 0700)
	os.MkdirAll(dir+".pull/locked", 0700)
	os.WriteFile(dir+".pull/locked/f", []byte("x"), 0600)
	os.Chmod(dir+".pull/locked", 0500)
	t.Cleanup(func() { os.Chmod(dir+".pull/locked", 0700) })
	if err := d.freshDownloadDir(); err == nil || !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the error is %v, want a permission error", err)
	}
}
