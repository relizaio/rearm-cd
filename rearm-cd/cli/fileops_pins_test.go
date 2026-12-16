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

// TPF-359 mutation round: the file functions of the agent that went through
// the helper (removal of the chart files, the list and digests of archives,
// the appVersion line, the manifests and the Argo application's values).

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

func TestTheChartFilesAreRemovedWithTheChartDirectoryOnlyAndTheArchivesStay(t *testing.T) {
	dir, _ := storedIn(t, nil)
	chartIn(t, dir)
	os.WriteFile(dir+"shop.tgz", []byte("a"), 0600)
	os.WriteFile(dir+"other.tgz", []byte("b"), 0600)
	os.WriteFile(dir+"values.yaml", []byte("c"), 0600)
	os.MkdirAll(dir+"shop2", 0700)
	logs := observeLog(t)
	removeChartFiles(dir, "shop")
	if got := strings.Join(dirTreeOf(t, dir), "|"); got != "other.tgz|shop.tgz|shop2/|values.yaml" {
		t.Errorf("the tree is %q", got)
	}
	if len(logs.All()) != 0 {
		t.Errorf("lines were logged: %v", logs.All())
	}
	// a link at the name is removed and not followed
	outside := t.TempDir()
	os.WriteFile(outside+"/keep", []byte("k"), 0600)
	os.Symlink(outside, dir+"shop")
	removeChartFiles(dir, "shop")
	if exists(dir+"shop") || readFile(t, outside+"/keep") != "k" {
		t.Error("the link was followed or stayed")
	}
	// what this process knows of the chart is forgotten with the directory
	chartIn(t, dir)
	d, _ := openDeployment(dir)
	defer d.Close()
	d.markChartUnpacked("shop")
	if !d.chartDirectoryUsable("shop") {
		t.Fatal("not usable")
	}
	removeChartFiles(dir, "shop")
	chartIn(t, dir)
	os.Symlink("/etc", dir+"shop/link")
	if d.chartDirectoryUsable("shop") {
		t.Error("a chart made after the removal was trusted")
	}
}

func TestTheChartFilesOfAPartThatIsNoNameAreNotRemovedAndOneErrorLineSaysSo(t *testing.T) {
	for _, chart := range []string{".", "..", ""} {
		dir, _ := storedIn(t, nil)
		os.MkdirAll(dir+"keep/in", 0700)
		os.WriteFile(dir+"top", []byte("x"), 0600)
		logs := observeLog(t)
		removeChartFiles(dir, chart)
		want := "refused to remove the chart files of " + dir + ": the chart part is " + chart
		lines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
		if len(lines) != 1 || lines[0].Message != want {
			t.Errorf("%q: the lines are %v, want %q", chart, lines, want)
		}
		if got := strings.Join(dirTreeOf(t, dir), "|"); got != "keep/|keep/in/|top" {
			t.Errorf("%q: the tree is %q", chart, got)
		}
	}
}

func TestTheChartFilesOfAMissingOrUnusableDirectoryAreNotRemovedAndOnlyTheUnusableOneIsLogged(t *testing.T) {
	base := t.TempDir()
	logs := observeLog(t)
	removeChartFiles(base+"/missing/", "shop")
	if len(logs.All()) != 0 {
		t.Errorf("a missing directory logged %v", logs.All())
	}
	os.WriteFile(base+"/afile", []byte("x"), 0600)
	removeChartFiles(base+"/afile/", "shop")
	lines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(lines) != 1 || !strings.HasPrefix(lines[0].Message, "Failed to open the deployment directory: ") {
		t.Errorf("the lines are %v", lines)
	}
}

func TestTheChartFilesThatCannotBeRemovedAreOneErrorLine(t *testing.T) {
	notRoot(t)
	dir, _ := storedIn(t, nil)
	chartIn(t, dir)
	os.Chmod(dir+"shop/templates", 0500)
	t.Cleanup(func() { os.Chmod(dir+"shop/templates", 0700) })
	logs := observeLog(t)
	removeChartFiles(dir, "shop")
	lines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(lines) != 1 || !strings.HasPrefix(lines[0].Message, "Failed to remove unpacked chart: ") {
		t.Errorf("the lines are %v", lines)
	}
}

func TestTheArchivesOfADirectoryAreListedWithTheDirectoryAndDigestedOneByOne(t *testing.T) {
	dir, _ := storedIn(t, nil)
	outside := t.TempDir()
	os.WriteFile(outside+"/real.tgz", []byte("outside"), 0600)
	sum := func(s string) string {
		h := sha256.Sum256([]byte(s))
		return hex.EncodeToString(h[:])
	}
	os.WriteFile(dir+"b.tgz", []byte("bbb"), 0600)
	os.WriteFile(dir+"a.tgz", []byte("aaa"), 0600)
	os.WriteFile(dir+".hidden.tgz", []byte("hhh"), 0600)
	os.WriteFile(dir+"c.tar.gz", []byte("ccc"), 0600)
	if got := strings.Join(chartArchives(dir), "|"); got != dir+"a.tgz|"+dir+"b.tgz" {
		t.Errorf("the archives are %q", got)
	}
	if got := chartDigests(dir); got != sum("aaa")+sum("bbb") {
		t.Errorf("the digests are %q", got)
	}
	// a link, a directory and a missing directory
	os.Symlink(outside+"/real.tgz", dir+"link.tgz")
	os.Mkdir(dir+"dir.tgz", 0700)
	logs := observeLog(t)
	if got := chartDigests(dir); got != sum("aaa")+sum("bbb") {
		t.Errorf("the digests with a link and a directory are %q", got)
	}
	lines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(lines) != 2 {
		t.Fatalf("the error lines are %v", lines)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l.Message, "Failed to compute chart digest: ") {
			t.Errorf("the line is %q", l.Message)
		}
	}
	if got := chartDigests(t.TempDir() + "/missing/"); got != "" {
		t.Errorf("a missing directory: %q", got)
	}
	if got := chartArchives(t.TempDir() + "/missing/"); got != nil {
		t.Errorf("a missing directory: %q", got)
	}
	empty, _ := storedIn(t, nil)
	if got := chartDigests(empty); got != "" {
		t.Errorf("no archive: %q", got)
	}
	link := t.TempDir()
	os.Symlink(dir, link+"/ns-a---shop")
	if got := chartDigests(link + "/ns-a---shop/"); got != "" {
		t.Errorf("a link as the directory: %q", got)
	}
	if got := chartArchives(link + "/ns-a---shop/"); got != nil {
		t.Errorf("a link as the directory: %q", got)
	}
}

func TestTheAppVersionLineIsReplacedInAChartFileOfUpTo4MiBAndTheModeStays(t *testing.T) {
	for _, mask := range []int{0, 022, 077} {
		for _, mode := range []fs.FileMode{0600, 0644, 0640, 0755} {
			withUmask(t, mask)
			dir, d := storedIn(t, nil)
			os.MkdirAll(dir+"shop", 0700)
			os.WriteFile(dir+"shop/Chart.yaml", []byte("name: shop\nappVersion: 1.0\nversion: 1.2.3\n"), mode)
			os.Chmod(dir+"shop/Chart.yaml", mode)
			if err := setChartAppVersion(d, "shop/Chart.yaml", "v2.0.1+b.1"); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, dir+"shop/Chart.yaml"); got != "name: shop\nappVersion: \"v2.0.1+b.1\"\nversion: 1.2.3\n" {
				t.Errorf("the chart file holds %q", got)
			}
			if info, err := os.Lstat(dir + "shop/Chart.yaml"); err != nil || info.Mode() != mode {
				t.Errorf("umask %o, mode %v: the chart file is %v (%v)", mask, mode, info, err)
			}
			if got := strings.Join(dirTreeOf(t, dir), "|"); got != "shop/|shop/Chart.yaml" {
				t.Errorf("the tree is %q", got)
			}
		}
	}
	const limit = 4 * 1024 * 1024
	for size, ok := range map[int]bool{limit - 1: true, limit: true, limit + 1: false} {
		dir, d := storedIn(t, nil)
		os.MkdirAll(dir+"shop", 0700)
		head := "appVersion: 1\n#"
		os.WriteFile(dir+"shop/Chart.yaml", []byte(head+strings.Repeat("a", size-len(head))), 0600)
		err := setChartAppVersion(d, "shop/Chart.yaml", "2")
		if ok && err != nil {
			t.Errorf("%d bytes: %v", size, err)
		}
		if ok && !strings.HasPrefix(readFile(t, dir+"shop/Chart.yaml"), "appVersion: \"2\"\n#") {
			t.Errorf("%d bytes: the line was not replaced", size)
		}
		if !ok && (err == nil || !strings.HasSuffix(err.Error(), ": file is too large")) {
			t.Errorf("%d bytes: the error is %v", size, err)
		}
	}
}

func TestTheAppVersionOfAChartFileThatIsNotThereOrNotRegularIsAnErrorAndNothingIsWritten(t *testing.T) {
	dir, d := storedIn(t, nil)
	outside := t.TempDir()
	os.WriteFile(outside+"/Chart.yaml", []byte("appVersion: 1\n"), 0600)
	os.MkdirAll(dir+"shop", 0700)
	os.Symlink(outside+"/Chart.yaml", dir+"shop/Chart.yaml")
	if err := setChartAppVersion(d, "shop/Chart.yaml", "2"); err == nil || !strings.HasSuffix(err.Error(), "too many levels of symbolic links") {
		t.Errorf("a link: %v", err)
	}
	if got := readFile(t, outside+"/Chart.yaml"); got != "appVersion: 1\n" {
		t.Errorf("what the link pointed to holds %q", got)
	}
	if err := setChartAppVersion(d, "none/Chart.yaml", "2"); err == nil || !strings.HasSuffix(err.Error(), "no such file or directory") {
		t.Errorf("a missing file: %v", err)
	}
	os.Remove(dir + "shop/Chart.yaml")
	os.Mkdir(dir+"shop/Chart.yaml", 0700)
	if err := setChartAppVersion(d, "shop/Chart.yaml", "2"); err == nil || !strings.HasSuffix(err.Error(), "is a directory") {
		t.Errorf("a directory: %v", err)
	}
	// a version with a line feed is refused before the file is looked at
	if err := setChartAppVersion(d, "none/Chart.yaml", "2\n3"); err == nil || err.Error() != "refused to set the chart's appVersion: the version holds a line break" {
		t.Errorf("a line feed: %v", err)
	}
	// without a line the file is not touched
	os.Remove(dir + "shop/Chart.yaml")
	os.WriteFile(dir+"shop/Chart.yaml", []byte("name: shop\n # appVersion: 1\n"), 0640)
	before, _ := os.Lstat(dir + "shop/Chart.yaml")
	if err := setChartAppVersion(d, "shop/Chart.yaml", "2"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Lstat(dir + "shop/Chart.yaml")
	if !os.SameFile(before, after) || readFile(t, dir+"shop/Chart.yaml") != "name: shop\n # appVersion: 1\n" {
		t.Error("a chart file without an appVersion line was written")
	}
}

func TestTheAppVersionLinesOfEveryEndingAreReplacedAndTheOtherBytesStay(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"no line feed at the end": {"a: 1\nappVersion: 1", "a: 1\nappVersion: \"V\""},
		"two lines":               {"appVersion: 1\nx: 2\nappVersion: 3\n", "appVersion: \"V\"\nx: 2\nappVersion: \"V\"\n"},
		"a comment after":         {"appVersion: 1 # c\n", "appVersion: \"V\"\n"},
		"an indented line":        {" appVersion: 1\n", " appVersion: 1\n"},
		"a longer key":            {"appVersionX: 1\n", "appVersionX: 1\n"},
		"capitals":                {"AppVersion: 1\n", "AppVersion: 1\n"},
		"only the line":           {"appVersion:\n", "appVersion: \"V\"\n"},
		"empty":                   {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir, d := storedIn(t, nil)
			os.MkdirAll(dir+"shop", 0700)
			os.WriteFile(dir+"shop/Chart.yaml", []byte(c.in), 0600)
			if err := setChartAppVersion(d, "shop/Chart.yaml", "V"); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, dir+"shop/Chart.yaml"); got != c.want {
				t.Errorf("the chart file holds %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheAppVersionThatCannotBeWrittenIsAnErrorThatNamesTheStepAndKeepsTheFile(t *testing.T) {
	notRoot(t)
	dir, d := storedIn(t, nil)
	os.MkdirAll(dir+"shop", 0700)
	os.WriteFile(dir+"shop/Chart.yaml", []byte("appVersion: 1\n"), 0600)
	os.Chmod(dir+"shop", 0500)
	t.Cleanup(func() { os.Chmod(dir+"shop", 0700) })
	err := setChartAppVersion(d, "shop/Chart.yaml", "2")
	if err == nil || err.Error() != "set the chart's appVersion: open "+dir+"shop/Chart.yaml: permission denied" {
		t.Errorf("the error is %v", err)
	}
	if got := readFile(t, dir+"shop/Chart.yaml"); got != "appVersion: 1\n" {
		t.Errorf("the chart file holds %q", got)
	}
}

func TestAManifestIsWrittenByRenameAsAFileOf0600InAnOpenDirectoryOnly(t *testing.T) {
	for _, mask := range []int{0, 022, 077} {
		withUmask(t, mask)
		dir, _ := storedIn(t, nil)
		outside := t.TempDir()
		os.WriteFile(outside+"/keep", []byte("k"), 0600)
		os.Symlink(outside+"/keep", dir+RepositorySecretManifest)
		rd := downloadRd("registry.example.com/charts/" + dlChart)
		if err := WriteRepositorySecret(dir+RepositorySecretManifest, rd, ComponentAuth{}, "rearm-cd", GetHelmRepoInfoFromDeployment(rd), "", ""); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Lstat(dir + RepositorySecretManifest); err != nil || info.Mode() != 0600 {
			t.Errorf("umask %o: the manifest is %v (%v), want 0600", mask, info, err)
		}
		if got := readFile(t, outside+"/keep"); got != "k" {
			t.Errorf("what the link pointed to holds %q", got)
		}
	}
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	base := t.TempDir()
	os.Symlink(t.TempDir(), base+"/ns-a---web-shop")
	path := base + "/ns-a---web-shop/" + RepositorySecretManifest
	err := WriteRepositorySecret(path, rd, ComponentAuth{}, "rearm-cd", GetHelmRepoInfoFromDeployment(rd), "", "")
	if err == nil || !strings.HasPrefix(err.Error(), "write the manifest "+path+": ") || !strings.Contains(err.Error(), "is not a real directory") {
		t.Errorf("the error is %v", err)
	}
	err = WriteRepositorySecret(base+"/missing/"+RepositorySecretManifest, rd, ComponentAuth{}, "rearm-cd", GetHelmRepoInfoFromDeployment(rd), "", "")
	if err == nil || !strings.HasPrefix(err.Error(), "write the manifest "+base+"/missing/"+RepositorySecretManifest+": ") {
		t.Errorf("the error is %v", err)
	}
}

func TestTheApplicationTakesItsValuesFromARegularFileOfAtMost32MiB(t *testing.T) {
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	const limit = 32 * 1024 * 1024
	for size, ok := range map[int]bool{0: true, 10: true, limit - 1: true, limit: true, limit + 1: false} {
		dir, _ := storedIn(t, nil)
		os.WriteFile(dir+InstallValues, []byte(strings.Repeat("a", size)), 0600)
		path := dir + ArgoApplicationManifest
		err := writeArgoApplication(path, rd, "rearm-cd", dir, "")
		if ok && (err != nil || !exists(path)) {
			t.Errorf("%d bytes: %v", size, err)
		}
		if !ok && (err == nil || !strings.HasPrefix(err.Error(), "read the values of the Argo CD application: ") || !strings.HasSuffix(err.Error(), ": file is too large") || exists(path)) {
			t.Errorf("%d bytes: the error is %v (the file is there: %v)", size, err, exists(path))
		}
	}
	outside := t.TempDir()
	os.WriteFile(outside+"/v", []byte("a: 1\n"), 0600)
	for name, prepare := range map[string]func(dir string){
		"a link":    func(dir string) { os.Symlink(outside+"/v", dir+InstallValues) },
		"a missing": func(dir string) {},
		"a dir":     func(dir string) { os.Mkdir(dir+InstallValues, 0700) },
	} {
		dir, _ := storedIn(t, nil)
		prepare(dir)
		err := writeArgoApplication(dir+ArgoApplicationManifest, rd, "rearm-cd", dir, "")
		if err == nil || !strings.HasPrefix(err.Error(), "read the values of the Argo CD application: ") || exists(dir+ArgoApplicationManifest) {
			t.Errorf("%s: the error is %v", name, err)
		}
	}
	err := writeArgoApplication(t.TempDir()+"/x.yaml", rd, "rearm-cd", t.TempDir()+"/missing/", "")
	if err == nil || !strings.HasPrefix(err.Error(), "read the values of the Argo CD application: ") {
		t.Errorf("a missing directory: %v", err)
	}
}
