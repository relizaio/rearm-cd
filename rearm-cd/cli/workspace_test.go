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

// TPF-359: the one helper for the files of a deployment. Tests T-3775, T-3786
// to T-3791. Everything happens in temporary directories.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// T-3775: the size limit of a downloaded archive, on both sides.
func TestTheSizeOfADownloadedArchiveIsLimited(t *testing.T) {
	orig := maxArchiveBytes
	maxArchiveBytes = 1024
	t.Cleanup(func() { maxArchiveBytes = orig })
	for size, ok := range map[int]bool{1024: true, 1025: false} {
		_, d := storedIn(t, nil)
		if err := d.freshDownloadDir(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(d.path+downloadDestination+"/a.tgz", make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
		name, err := d.checkDownload()
		if ok && (err != nil || name != "a.tgz") {
			t.Errorf("%d bytes: %q %v", size, name, err)
		}
		if !ok {
			assertRefused(t, err)
		}
	}
}

// T-3786: a link at the name of a file the agent writes is replaced, never followed.
func TestAWriteReplacesALinkAndNeverFollowsIt(t *testing.T) {
	withAgentState(t)
	rd := goldenDeployment()
	writers := map[string]func(dir string, d *deploymentDir) error{
		LastVersionFile: func(dir string, d *deploymentDir) error { return writeLastVersion(d, "1.2.3") },
		RecordedDeloyedData: func(dir string, d *deploymentDir) error {
			RecordDeployedData(dir, rd)
			return nil
		},
		ValuesDiffPrev: func(dir string, d *deploymentDir) error { return ResolvePreviousDiffFile(dir) },
		RepositorySecretManifest: func(dir string, d *deploymentDir) error {
			return WriteRepositorySecret(dir+RepositorySecretManifest, rd, ComponentAuth{}, goldenAgentNs, GetHelmRepoInfoFromDeployment(rd), "", "")
		},
		"shop/" + CustomValuesFile: func(dir string, d *deploymentDir) error {
			return d.writeFile("shop/"+CustomValuesFile, []byte("a: 1\n"), 0644)
		},
		"shop/Chart.yaml": func(dir string, d *deploymentDir) error {
			return d.writeFile("shop/Chart.yaml", []byte("name: shop\n"), 0644)
		},
	}
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			dir, d := storedIn(t, nil)
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir+"shop", 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, dir+name); err != nil {
				t.Fatal(err)
			}
			if err := write(dir, d); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, outside); got != "outside" {
				t.Errorf("the file outside was written: %q", got)
			}
			info, err := os.Lstat(dir + name)
			if err != nil || !info.Mode().IsRegular() {
				t.Errorf("%s is %v (%v), want a regular file", name, info, err)
			}
		})
	}
}

// T-3787: reads take regular files only.
func TestReadsTakeRegularFilesOnly(t *testing.T) {
	withAgentState(t)
	dir, d := storedIn(t, nil)
	outside := t.TempDir()
	if err := os.WriteFile(outside+"/version", []byte("1.2.3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside+"/record", []byte(goldenRecord), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside+"/version", dir+LastVersionFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside+"/record", dir+RecordedDeloyedData); err != nil {
		t.Fatal(err)
	}
	if got := GetLastHelmVersion(dir); got != "none" {
		t.Errorf("last_version through a link reads %q", got)
	}
	if _, ok := checkedRecord(d, obsoleteName(t)); ok {
		t.Error("a record through a link was accepted")
	}
}

// T-3790: an output path that is a link is removed before a program is given it.
func TestAnOutputPathThatIsALinkIsRemovedBeforeTheProgramRuns(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(goldenDir+"shop", 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	link := goldenDir + WorkValues
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	linkGone := false
	record(t, func(c command, n int) (runResult, error) {
		if len(c.args) > 1 && c.args[1] == "helmvalues" {
			_, err := os.Lstat(link)
			linkGone = os.IsNotExist(err)
		}
		if len(c.args) > 1 && c.args[1] == "instprops" {
			return runResult{Stdout: `{"properties":[]}`}, nil
		}
		return runResult{}, nil
	})
	if err := MergeHelmValues(goldenDir, goldenDeployment()); err != nil {
		t.Fatal(err)
	}
	if !linkGone {
		t.Error("the link was still there when the CLI was called")
	}
	if got := readFile(t, outside); got != "outside" {
		t.Errorf("the file outside: %q", got)
	}
	// The two other output paths, the same way.
	for _, name := range []string{ValuesDiff, InstallValues} {
		if err := os.Symlink(outside, goldenDir+name); err != nil {
			t.Fatal(err)
		}
	}
	if err := ReplaceTagsForDiff(goldenDir, goldenNs); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceTagsForInstall(goldenDir, goldenNs); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{ValuesDiff, InstallValues} {
		if _, err := os.Lstat(goldenDir + name); !os.IsNotExist(err) {
			t.Errorf("%s: the link is still there (%v)", name, err)
		}
	}
}

// T-3791: the helper does not take a name that leaves the directory.
func TestTheHelperRefusesNamesThatLeaveTheDirectory(t *testing.T) {
	_, d := storedIn(t, nil)
	outside := filepath.Join(filepath.Dir(strings.TrimSuffix(d.path, "/")), "outside")
	for _, name := range []string{"../outside", "shop/../../outside", outside} {
		if err := d.writeFile(name, []byte("x"), 0600); err == nil {
			t.Errorf("a write to %q was accepted", name)
		}
		if _, err := d.readFile(name, 10); err == nil {
			t.Errorf("a read of %q was accepted", name)
		}
		if err := d.removeAll(name); err == nil {
			t.Errorf("a removal of %q was accepted", name)
		}
	}
	if exists(outside) {
		t.Error("a file was written outside")
	}
}
