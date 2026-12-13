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

// TPF-359 mutation round: the answers of the helper's calls where the
// operating system refuses, with the whole text of the error, and the calls
// that must not panic when a directory or file they open is not there.

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

// withoutDir writes the temporary directory of a test as $T in a text.
func withoutDir(dir, text string) string { return strings.ReplaceAll(text, dir, "$T") }

func TestAnythingThatIsNotARealDirectoryIsRefusedByEnsureAndOpenWithTheGivenPathInTheText(t *testing.T) {
	for _, suffix := range []string{"", "/"} {
		root := t.TempDir()
		os.WriteFile(root+"/ns---x", []byte("x"), 0600)
		want := `the deployment directory "` + root + `/ns---x` + suffix + `" is not a real directory`
		var err error
		reportPanic(t, "EnsureDeploymentDir", func() { err = EnsureDeploymentDir(root + "/ns---x" + suffix) })
		if err == nil || err.Error() != want {
			t.Errorf("EnsureDeploymentDir%q: %v, want %q", suffix, err, want)
		}
		reportPanic(t, "openDeployment", func() { _, err = openDeployment(root + "/ns---x" + suffix) })
		if err == nil || err.Error() != want {
			t.Errorf("openDeployment%q: %v, want %q", suffix, err, want)
		}
		reportPanic(t, "ensureDeployment", func() { _, err = ensureDeployment(root + "/ns---x" + suffix) })
		if err == nil || err.Error() != want {
			t.Errorf("ensureDeployment%q: %v, want %q", suffix, err, want)
		}
	}
}

func TestTheDigestOfAFileThatCannotBeReadIsEmptyAndTheErrorIsTheOneOfTheOperatingSystem(t *testing.T) {
	notRoot(t)
	for _, c := range []struct {
		name  string
		build func(dir string)
		text  string
		is    error
	}{
		{"missing", func(dir string) {}, "open $T/ns---x/f: no such file or directory", fs.ErrNotExist},
		{"mode 0000", func(dir string) { os.WriteFile(dir+"f", []byte("hello"), 0); os.Chmod(dir+"f", 0) }, "openat f: permission denied", fs.ErrPermission},
		{"a directory", func(dir string) { os.Mkdir(dir+"f", 0700) }, "read $T/ns---x/f: is a directory", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, d := storedIn(t, nil)
			c.build(dir)
			var sum string
			var err error
			reportPanic(t, "sha256Of", func() { sum, err = d.sha256Of("f") })
			if sum != "" {
				t.Errorf("the digest is %q", sum)
			}
			text := ""
			if err != nil {
				text = strings.ReplaceAll(withoutDir(strings.TrimSuffix(dir, "/ns-a---shop/"), err.Error()), "ns-a---shop", "ns---x")
			}
			if err == nil || text != c.text {
				t.Errorf("the error is %q, want %q", text, c.text)
			}
			if c.is != nil && !errors.Is(err, c.is) {
				t.Errorf("the error is not %v", c.is)
			}
		})
	}
}

func TestTheNamesOfADirectoryThatCannotBeListedAreNoneAndTheErrorIsTheOneOfTheOperatingSystem(t *testing.T) {
	notRoot(t)
	for _, c := range []struct {
		name  string
		build func(dir string)
		text  string
		is    error
	}{
		{"missing", func(dir string) {}, "openat f: no such file or directory", fs.ErrNotExist},
		{"a file", func(dir string) { os.WriteFile(dir+"f", []byte("hello world"), 0600) }, "readdirent $T/ns---x/f: not a directory", nil},
		{"an empty file", func(dir string) { os.WriteFile(dir+"f", nil, 0600) }, "readdirent $T/ns---x/f: not a directory", nil},
		{"mode 0000", func(dir string) { os.Mkdir(dir+"f", 0700); os.Chmod(dir+"f", 0) }, "openat f: permission denied", fs.ErrPermission},
		{"a link to a file", func(dir string) { os.WriteFile(dir+"g", []byte("g"), 0600); os.Symlink("g", dir+"f") }, "readdirent $T/ns---x/f: not a directory", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, d := storedIn(t, nil)
			c.build(dir)
			var names []string
			var err error
			reportPanic(t, "names", func() { names, err = d.names("f") })
			if len(names) != 0 {
				t.Errorf("the names are %v", names)
			}
			text := ""
			if err != nil {
				text = strings.ReplaceAll(withoutDir(strings.TrimSuffix(dir, "/ns-a---shop/"), err.Error()), "ns-a---shop", "ns---x")
			}
			if err == nil || text != c.text {
				t.Errorf("the error is %q, want %q", text, c.text)
			}
			if c.is != nil && !errors.Is(err, c.is) {
				t.Errorf("the error is not %v", c.is)
			}
			os.Chmod(dir+"f", 0700)
		})
	}
}

func TestTheListOfTheWorkspaceIsNoneWithTheErrorWhereTheWorkspaceCannotBeOpenedOrRead(t *testing.T) {
	notRoot(t)
	for _, c := range []struct {
		name  string
		build func()
		mode  os.FileMode
		want  []string
		text  string
	}{
		{"missing", func() {}, 0, nil, "open workspace: no such file or directory"},
		{"a file", func() { os.WriteFile("workspace", []byte("x"), 0600) }, 0, nil, "open workspace: not a directory"},
		{"no read", func() { os.Mkdir("workspace", 0700); os.Mkdir("workspace/ns---a", 0700) }, 0o400, nil, "openat .: permission denied"},
		{"no search", func() { os.Mkdir("workspace", 0700); os.Mkdir("workspace/ns---a", 0700) }, 0o300, nil, "open workspace: permission denied"},
		{"read only", func() {
			os.Mkdir("workspace", 0700)
			os.Mkdir("workspace/ns---b", 0700)
			os.Mkdir("workspace/ns---a", 0700)
		}, 0o500, []string{"ns---a", "ns---b"}, ""},
		{"files and links are not listed", func() {
			os.Mkdir("workspace", 0700)
			os.Mkdir("workspace/z", 0700)
			os.WriteFile("workspace/a", []byte("x"), 0600)
			os.Symlink("z", "workspace/b")
		}, 0, []string{"z"}, ""},
		{"empty", func() { os.Mkdir("workspace", 0700) }, 0, nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			c.build()
			if c.mode != 0 {
				os.Chmod("workspace", c.mode)
				t.Cleanup(func() { os.Chmod("workspace", 0700) })
			}
			var got []string
			var err error
			reportPanic(t, "ListWorkspaceDirectories", func() { got, err = ListWorkspaceDirectories() })
			if strings.Join(got, ",") != strings.Join(c.want, ",") || (got == nil) != (c.want == nil) {
				t.Errorf("the list is %#v, want %#v", got, c.want)
			}
			if (err == nil) != (c.text == "") || err != nil && err.Error() != c.text {
				t.Errorf("the error is %v, want %q", err, c.text)
			}
		})
	}
}

func TestTheChartCheckOfADeploymentThatIsNotThereIsNoAndDoesNotPanic(t *testing.T) {
	withAgentState(t)
	root := t.TempDir()
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	os.WriteFile(root+"/file", []byte("x"), 0600)
	for _, p := range []string{root + "/none/", root + "/file/", root + "/file", "/"} {
		var ok bool
		reportPanic(t, "ChartDirectoryUsable", func() { ok = ChartDirectoryUsable(p, rd) })
		if ok {
			t.Errorf("%q: the chart is usable", p)
		}
	}
}
