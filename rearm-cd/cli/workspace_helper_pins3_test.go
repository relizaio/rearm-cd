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
	"net"
	"os"
	"strings"
	"syscall"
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

func TestAChartDirectoryIsUsableWhenItHoldsAChartFileAndNothingButDirectoriesAndFiles(t *testing.T) {
	withAgentState(t)
	for name, c := range map[string]struct {
		prepare func(t *testing.T, dir, outside string)
		usable  bool
		gone    bool
	}{
		"nothing": {func(t *testing.T, dir, outside string) {}, false, true},
		"a file at the name": {func(t *testing.T, dir, outside string) {
			os.WriteFile(dir+"shop", []byte("x"), 0600)
		}, false, true},
		"a link to a directory at the name": {func(t *testing.T, dir, outside string) {
			os.Symlink(outside, dir+"shop")
		}, false, true},
		"a dangling link at the name": {func(t *testing.T, dir, outside string) {
			os.Symlink(dir+"nothing", dir+"shop")
		}, false, true},
		"an empty directory": {func(t *testing.T, dir, outside string) { os.Mkdir(dir+"shop", 0700) }, false, false},
		"a directory without the chart file": {func(t *testing.T, dir, outside string) {
			os.MkdirAll(dir+"shop/templates", 0700)
			os.WriteFile(dir+"shop/templates/a.yaml", []byte("x"), 0600)
		}, false, false},
		"a chart": {func(t *testing.T, dir, outside string) { chartIn(t, dir) }, true, false},
		"a chart file that is a directory": {func(t *testing.T, dir, outside string) {
			os.MkdirAll(dir+"shop/Chart.yaml", 0700)
		}, false, false},
		"a chart file that is a link": {func(t *testing.T, dir, outside string) {
			chartIn(t, dir)
			os.Remove(dir + "shop/Chart.yaml")
			os.Symlink(outside+"/target", dir+"shop/Chart.yaml")
		}, false, true},
		"a link below": {func(t *testing.T, dir, outside string) {
			chartIn(t, dir)
			os.Symlink(outside, dir+"shop/templates/deep/link")
		}, false, true},
		"a dangling link below": {func(t *testing.T, dir, outside string) {
			chartIn(t, dir)
			os.Symlink(dir+"nothing", dir+"shop/link")
		}, false, true},
		"a pipe below": {func(t *testing.T, dir, outside string) {
			chartIn(t, dir)
			syscall.Mkfifo(dir+"shop/templates/pipe", 0600)
		}, false, true},
		"a socket below": {func(t *testing.T, dir, outside string) {
			chartIn(t, dir)
			l, err := net.Listen("unix", dir+"shop/templates/sock")
			if err != nil {
				t.Skip("no unix sockets: ", err)
			}
			t.Cleanup(func() { l.Close() })
		}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			resetWalkedCharts()
			logs := observeLog(t)
			dir, d := storedIn(t, nil)
			outside := t.TempDir()
			os.WriteFile(outside+"/target", []byte("outside"), 0600)
			c.prepare(t, dir, outside)
			if got := d.chartDirectoryUsable("shop"); got != c.usable {
				t.Errorf("usable is %v, want %v", got, c.usable)
			}
			if _, err := os.Lstat(dir + "shop"); errors.Is(err, fs.ErrNotExist) != c.gone {
				t.Errorf("the chart directory is gone: %v, want %v (%v)", errors.Is(err, fs.ErrNotExist), c.gone, err)
			}
			if got := readFile(t, outside+"/target"); got != "outside" {
				t.Errorf("what a link pointed to: %q", got)
			}
			walkWarned := len(logs.FilterMessage(walkWarning).All())
			wantWarned := 0
			if strings.Contains(name, "below") || name == "a chart file that is a link" {
				wantWarned = 1
			}
			if walkWarned != wantWarned {
				t.Errorf("the walk warning was logged %d times, want %d", walkWarned, wantWarned)
			}
			if wantWarned == 1 && logs.FilterMessage(walkWarning).All()[0].Level.String() != "warn" {
				t.Errorf("the walk warning is at level %s", logs.FilterMessage(walkWarning).All()[0].Level)
			}
		})
	}
}

// The walk is done once for a deployment and a chart in a process; it is
// keyed by both, so another deployment with the same chart name, and another
// chart in the same deployment, are walked by themselves.
func TestTheWalkOfAChartDirectoryIsDoneOncePerDeploymentAndChart(t *testing.T) {
	withAgentState(t)
	dirA, a := storedIn(t, nil)
	dirB, b := storedIn(t, nil)
	chartIn(t, dirA)
	chartIn(t, dirB)
	os.Symlink("/etc", dirB+"shop/templates/link")
	if !a.chartDirectoryUsable("shop") {
		t.Fatal("a clean chart is not usable")
	}
	// the same name of a chart in another deployment
	if b.chartDirectoryUsable("shop") {
		t.Error("a chart with a link is usable because another deployment's chart was clean")
	}
	// a link that comes later is not looked for again in the same process
	os.Symlink("/etc", dirA+"shop/templates/late")
	if !a.chartDirectoryUsable("shop") {
		t.Error("the chart was walked again")
	}
	// another chart in the same deployment
	if err := os.MkdirAll(dirA+"shop2/t", 0700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(dirA+"shop2/Chart.yaml", []byte("x"), 0600)
	os.Symlink("/etc", dirA+"shop2/t/link")
	if a.chartDirectoryUsable("shop2") {
		t.Error("a chart with a link is usable because another chart of the deployment was clean")
	}
	if exists(dirA + "shop2") {
		t.Error("the chart with a link was not removed")
	}
	// after the walks are forgotten the late link is found
	resetWalkedCharts()
	if a.chartDirectoryUsable("shop") {
		t.Error("the late link was not found after the walks were forgotten")
	}
}

func TestAnUnpackedChartIsTrustedAndAForgottenOneIsWalkedAgain(t *testing.T) {
	withAgentState(t)
	dir, d := storedIn(t, nil)
	chartIn(t, dir)
	d.markChartUnpacked("shop")
	os.Symlink("/etc", dir+"shop/link")
	if !d.chartDirectoryUsable("shop") {
		t.Error("a chart this process unpacked was walked")
	}
	d.forgetChart("shop")
	if d.chartDirectoryUsable("shop") {
		t.Error("a forgotten chart was not walked")
	}
	// the chart of a deployment as the controller asks for it
	chartIn(t, dir)
	rd := goldenDeployment()
	if ChartDirectoryUsable(dir, rd) != true {
		t.Error("ChartDirectoryUsable of a chart is false")
	}
	if ChartDirectoryUsable(dir+"missing/", rd) {
		t.Error("ChartDirectoryUsable of a missing directory is true")
	}
	os.Symlink(t.TempDir(), dir+"asLink")
	if ChartDirectoryUsable(dir+"asLink", rd) {
		t.Error("ChartDirectoryUsable of a link is true")
	}
}

func TestAChartDirectoryThatCannotBeWalkedIsRemoved(t *testing.T) {
	notRoot(t)
	withAgentState(t)
	logs := observeLog(t)
	dir, d := storedIn(t, nil)
	chartIn(t, dir)
	if err := os.Chmod(dir+"shop", 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir+"shop", 0700) })
	if d.chartDirectoryUsable("shop") {
		t.Error("an unreadable chart is usable")
	}
	if len(logs.FilterMessage(walkWarning).All()) != 1 {
		t.Errorf("the warning was logged %d times", len(logs.FilterMessage(walkWarning).All()))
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
