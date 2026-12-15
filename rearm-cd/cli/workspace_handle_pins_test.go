/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

// The helper opens a deployment directory once and goes on with the os.Root of
// it. These tests move the directory away after the open and put a link to
// another directory at its name: every step of the helper must still act on the
// directory that was opened, and leave the other one as it was.

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// swappedDeployment is a deployment directory that was opened and then moved
// away, with a link to another directory in its place.
type swappedDeployment struct {
	d      *deploymentDir
	opened string // where the opened directory is now
	other  string // the directory the link at its old name points to
}

// swapDeployment builds one. An entry of a tree is "path" -> content; a path
// that ends in a slash is a directory.
func swapDeployment(t *testing.T, opened, other map[string]string) swappedDeployment {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "dep")
	s := swappedDeployment{opened: filepath.Join(base, "dep.opened"), other: filepath.Join(base, "other")}
	for root, tree := range map[string]map[string]string{dir: opened, s.other: other} {
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		for name, content := range tree {
			p := filepath.Join(root, name)
			if strings.HasSuffix(name, "/") {
				if err := os.MkdirAll(p, 0700); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	d, err := openDeployment(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := os.Rename(dir, s.opened); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(s.other, dir); err != nil {
		t.Fatal(err)
	}
	s.d = d
	return s
}

// entriesOf is every entry below root: a directory as "name/", a file as its
// content, with its permissions.
func entriesOf(t *testing.T, root string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		name, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if e.IsDir() {
			got[name+"/"] = info.Mode().Perm().String()
			return nil
		}
		data, err := os.ReadFile(p)
		got[name] = info.Mode().Perm().String() + " " + string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func wantTree(t *testing.T, which, root string, want map[string]string) {
	t.Helper()
	if got := entriesOf(t, root); !reflect.DeepEqual(got, want) {
		t.Errorf("%s holds %v, want %v", which, got, want)
	}
}

const (
	privateDir  = "-rwx------"
	privateFile = "-rw------- "
)

func TestAWriteStaysInTheOpenedDirectoryWhenItsNameIsALinkToAnother(t *testing.T) {
	for _, c := range []struct {
		name          string
		opened, other map[string]string
	}{
		{"both hold the file", map[string]string{"f": "old"}, map[string]string{"f": "theirs"}},
		{"the other holds a directory of the name", map[string]string{"f": "old"}, map[string]string{"f/": ""}},
		{"the other holds nothing", map[string]string{"f": "old"}, nil},
		{"the other holds a subdirectory the name is not in", nil, map[string]string{"x/": ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := swapDeployment(t, c.opened, c.other)
			before := entriesOf(t, s.other)
			if err := s.d.writeFile("f", []byte("new"), 0640); err != nil {
				t.Fatalf("the write failed: %v", err)
			}
			wantTree(t, "the opened directory", s.opened, map[string]string{"f": "-rw-r----- new"})
			wantTree(t, "the other directory", s.other, before)
		})
	}
}

func TestAWriteOverADirectoryOfTheOpenedDirectoryIsRefusedWhateverTheOtherHolds(t *testing.T) {
	s := swapDeployment(t, map[string]string{"f/": ""}, map[string]string{"f": "theirs"})
	err := s.d.writeFile("f", []byte("new"), 0600)
	want := "open " + s.d.path + "f: is a directory"
	if err == nil || err.Error() != want {
		t.Errorf("the write answered %v, want %s", err, want)
	}
	wantTree(t, "the opened directory", s.opened, map[string]string{"f/": privateDir})
	wantTree(t, "the other directory", s.other, map[string]string{"f": privateFile + "theirs"})
}

func TestAReadIsOfTheOpenedDirectoryWhenItsNameIsALinkToAnother(t *testing.T) {
	for _, c := range []struct {
		name          string
		opened, other map[string]string
	}{
		{"both hold the file", map[string]string{"f": "old"}, map[string]string{"f": "theirs"}},
		{"the other holds no such file", map[string]string{"f": "old"}, nil},
		{"the other holds a directory of the name", map[string]string{"f": "old"}, map[string]string{"f/": ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := swapDeployment(t, c.opened, c.other)
			if data, err := s.d.readFile("f", 100); err != nil || string(data) != "old" {
				t.Errorf("read %q, %v, want old", data, err)
			}
			if info, err := s.d.regularInfo("f"); err != nil || info.Size() != 3 {
				t.Errorf("the look at f gave %v, %v, want the file of 3 bytes", info, err)
			}
			if !s.d.isRegular("f") {
				t.Errorf("f is a regular file of the opened directory")
			}
		})
	}
	t.Run("only the other holds the file", func(t *testing.T) {
		s := swapDeployment(t, nil, map[string]string{"f": "theirs"})
		if data, err := s.d.readFile("f", 100); !os.IsNotExist(err) || data != nil {
			t.Errorf("read %q, %v, want absent", data, err)
		}
		if s.d.isRegular("f") {
			t.Errorf("f is not in the opened directory")
		}
	})
}

func TestClearingAnOutputPathLooksAtTheOpenedDirectoryOnly(t *testing.T) {
	for _, other := range []map[string]string{{"o": "theirs"}, nil} {
		s := swapDeployment(t, map[string]string{"o/x": "1"}, other)
		before := entriesOf(t, s.other)
		if err := s.d.clearOutput("o"); err != nil {
			t.Fatal(err)
		}
		wantTree(t, "the opened directory", s.opened, map[string]string{})
		wantTree(t, "the other directory", s.other, before)
	}
}

func TestTheChartDirectoryThatIsLookedAtIsTheOneOfTheOpenedDirectory(t *testing.T) {
	for _, c := range []struct {
		name          string
		opened, other map[string]string
		usable        bool
	}{
		{"a chart here, nothing there", map[string]string{"c/Chart.yaml": "1"}, nil, true},
		{"a chart here, a file there", map[string]string{"c/Chart.yaml": "1"}, map[string]string{"c": "x"}, true},
		{"nothing here, a chart there", nil, map[string]string{"c/Chart.yaml": "1"}, false},
		{"a file here, a chart there", map[string]string{"c": "x"}, map[string]string{"c/Chart.yaml": "1"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := swapDeployment(t, c.opened, c.other)
			before := entriesOf(t, s.other)
			opened := entriesOf(t, s.opened)
			// What is known of the chart is taken from the opened directory, and
			// the comparison looks at the opened directory only (TPF-343).
			s.d.markChartUnpacked("c")
			if got := s.d.chartDirectoryUsable("c"); got != c.usable {
				t.Errorf("usable %v, want %v", got, c.usable)
			}
			wantTree(t, "the opened directory", s.opened, opened)
			wantTree(t, "the other directory", s.other, before)
		})
	}
}

func TestAPullIsLookedAtInTheOpenedDirectory(t *testing.T) {
	old := maxArchiveBytes
	maxArchiveBytes = 4
	t.Cleanup(func() { maxArchiveBytes = old })
	const pulled = ".pull/pad/out/c.tgz"
	for _, c := range []struct {
		name          string
		opened, other map[string]string
		want          string
	}{
		{"a good pull here, nothing there", map[string]string{pulled: "arch"}, nil, "c.tgz"},
		{"a good pull here, a directory there", map[string]string{pulled: "arch"}, map[string]string{pulled + "/": ""}, "c.tgz"},
		{"a good pull here, a large one there", map[string]string{pulled: "arch"}, map[string]string{pulled: "large"}, "c.tgz"},
		{"a large pull here, a good one there", map[string]string{pulled: "large"}, map[string]string{pulled: "arch"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := swapDeployment(t, c.opened, c.other)
			name, err := s.d.checkDownload()
			if name != c.want || (err == nil) != (c.want != "") {
				t.Errorf("%q, %v, want %q", name, err, c.want)
			}
		})
	}
}

func TestAFreshDownloadDirectoryIsMadeInTheOpenedDirectory(t *testing.T) {
	s := swapDeployment(t, map[string]string{".pull/x": "1"}, map[string]string{"keep": "k"})
	if err := s.d.freshDownloadDir(); err != nil {
		t.Fatal(err)
	}
	wantTree(t, "the opened directory", s.opened,
		map[string]string{".pull/": privateDir, ".pull/pad/": privateDir, ".pull/pad/out/": privateDir})
	wantTree(t, "the other directory", s.other, map[string]string{"keep": privateFile + "k"})
}

func TestTheStoreStepStaysInTheOpenedDirectory(t *testing.T) {
	const pulled = ".pull/pad/out/c.tgz"
	for _, c := range []struct {
		name          string
		opened, other map[string]string
	}{
		{"a directory at the stored name here", map[string]string{pulled: "arch", "c.tgz/x": "1"}, map[string]string{pulled: "theirs"}},
		{"a directory at the stored name there", map[string]string{pulled: "arch"}, map[string]string{"c.tgz/x": "1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := swapDeployment(t, c.opened, c.other)
			before := entriesOf(t, s.other)
			if err := s.d.storeDownload("c.tgz", "c"); err != nil {
				t.Fatalf("the store step failed: %v", err)
			}
			wantTree(t, "the opened directory", s.opened, map[string]string{"c.tgz": privateFile + "arch"})
			wantTree(t, "the other directory", s.other, before)
		})
	}
}

// A second entry of a name replaces the first, in the opened directory.
func TestASecondEntryOfTheSameNameReplacesTheFirstInTheOpenedDirectory(t *testing.T) {
	archive := string(buildArchive(t,
		tarEntry{name: "shop/f", body: "first"},
		tarEntry{name: "shop/f", body: "second"},
	))
	for _, other := range []map[string]string{{"shop/f": "theirs"}, nil} {
		s := swapDeployment(t, map[string]string{"shop.tgz": archive}, other)
		before := entriesOf(t, s.other)
		if err := s.d.unpackChartArchive("shop"); err != nil {
			t.Errorf("the unpacking failed: %v", err)
		}
		wantTree(t, "the opened directory", s.opened,
			map[string]string{"shop.tgz": privateFile + archive, "shop/": privateDir, "shop/f": privateFile + "second"})
		wantTree(t, "the other directory", s.other, before)
	}
}
