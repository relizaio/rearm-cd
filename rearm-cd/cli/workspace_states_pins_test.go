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

// TPF-359 mutation round: the directory calls of the helper over every state a
// deployment directory can be in, with the whole text of each answer. Every
// call runs where a panic is reported as a failure (no panic ends the agent).

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func reportPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s panicked: %v", what, r)
		}
	}()
	f()
}

func errText(err error) string {
	if err == nil {
		return "nil"
	}
	return err.Error()
}

func TestTheDirectoryCallsAnswerEveryStateOfADeploymentDirectoryWithTheWholeText(t *testing.T) {
	notRoot(t)
	withUmask(t, 0)
	for _, c := range []struct {
		name  string
		build func(ws, outside string)
		// open and ensure: the answers of openDeployment, ensureDeployment and EnsureDeploymentDir
		open, ensure string
		madeBy       bool // the directory exists as a real directory afterwards
	}{
		{"missing", func(ws, o string) {}, "statat ns---x: no such file or directory", "nil", true},
		{"a file", func(ws, o string) { os.WriteFile(ws+"/ns---x", []byte("x"), 0600) }, "NOT", "NOT", false},
		{"an empty file", func(ws, o string) { os.WriteFile(ws+"/ns---x", nil, 0600) }, "NOT", "NOT", false},
		{"a link to a directory", func(ws, o string) { os.Symlink(o, ws+"/ns---x") }, "NOT", "NOT", false},
		{"a link to a file", func(ws, o string) { os.WriteFile(o+"/t", []byte("x"), 0600); os.Symlink(o+"/t", ws+"/ns---x") }, "NOT", "NOT", false},
		{"a dangling link", func(ws, o string) { os.Symlink(o+"/none", ws+"/ns---x") }, "NOT", "NOT", false},
		{"a link to the parent", func(ws, o string) { os.Symlink("..", ws+"/ns---x") }, "NOT", "NOT", false},
		{"a pipe", func(ws, o string) { syscall.Mkfifo(ws+"/ns---x", 0600) }, "NOT", "NOT", false},
		{"a directory", func(ws, o string) { os.Mkdir(ws+"/ns---x", 0700) }, "nil", "nil", true},
		{"a directory of mode 0755", func(ws, o string) { os.Mkdir(ws+"/ns---x", 0755) }, "nil", "nil", true},
		{"a directory that cannot be opened", func(ws, o string) { os.Mkdir(ws+"/ns---x", 0700); os.Chmod(ws+"/ns---x", 0) }, "openat ns---x: permission denied", "openat ns---x: permission denied", false},
		{"a parent that takes no new directory", func(ws, o string) { os.Chmod(ws, 0500) }, "statat ns---x: no such file or directory", "mkdirat ns---x: permission denied", false},
		{"a parent that cannot be searched", func(ws, o string) { os.Mkdir(ws+"/ns---x", 0700); os.Chmod(ws, 0600) }, "statat ns---x: permission denied", "statat ns---x: permission denied", false},
	} {
		for _, op := range []string{"open", "ensure", "EnsureDeploymentDir"} {
			t.Run(c.name+"/"+op, func(t *testing.T) {
				base := t.TempDir()
				ws, outside := base+"/ws", base+"/outside"
				os.Mkdir(ws, 0700)
				os.Mkdir(outside, 0700)
				c.build(ws, outside)
				t.Cleanup(func() { chmodTree(base) })
				path := ws + "/ns---x"
				want := c.ensure
				if op == "open" {
					want = c.open
				}
				if want == "NOT" {
					want = `the deployment directory "` + path + `" is not a real directory`
				}
				var got string
				reportPanic(t, op, func() {
					switch op {
					case "open":
						d, err := openDeployment(path)
						got = errText(err)
						if d != nil {
							if err != nil || d.path != path+"/" {
								t.Errorf("a directory with an error: %v %q", err, d.path)
							}
							d.Close()
						}
					case "ensure":
						d, err := ensureDeployment(path)
						got = errText(err)
						if d != nil {
							d.Close()
						}
					default:
						got = errText(EnsureDeploymentDir(path))
					}
				})
				if got != want {
					t.Errorf("%s: %q, want %q", op, got, want)
				}
				if c.name == "missing" && op != "open" {
					if info, err := os.Lstat(path); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
						t.Errorf("the directory made is %v (%v)", info, err)
					}
				}
				if c.name == "missing" && op == "open" {
					if _, err := os.Lstat(path); err == nil {
						t.Error("an open made the directory")
					}
				}
				if entries, _ := os.ReadDir(outside); len(entries) > 1 {
					t.Errorf("something was made through a link: %v", entries)
				}
				if filepath.Base(c.name) == "a link to the parent" {
					if entries, _ := os.ReadDir(base); len(entries) != 2 {
						t.Errorf("the base holds %v", entries)
					}
				}
			})
		}
	}
}

func chmodTree(dir string) {
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			os.Chmod(p, 0700)
		}
		return nil
	})
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			os.Chmod(p, 0700)
		}
		return nil
	})
}

// A path that ends in a capital X or in a slash, or that has dots in it.
func TestTheDirectoryOfADeploymentKeepsTheShapeOfItsPath(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, c := range []struct{ given, path string }{
		{"dirX", "dirX/"}, {"dirXX//", "dirXX/"}, {"a/X", "a/X/"}, {"x/./y", "x/y/"}, {"x//y/", "x/y/"}, {"./single", "single/"},
		{"a/../b", "b/"}, {"single", "single/"}, {"caf\xc3\xa9", "caf\xc3\xa9/"}, {"My.Dir_2+x=y", "My.Dir_2+x=y/"},
	} {
		for _, create := range []bool{true, false} {
			if create {
				os.RemoveAll(c.given)
			} else {
				os.MkdirAll(c.given, 0700)
			}
			var d *deploymentDir
			var err error
			reportPanic(t, c.given, func() {
				if create {
					d, err = ensureDeployment(c.given)
				} else {
					d, err = openDeployment(c.given)
				}
			})
			if err != nil || d == nil || d.path != c.path {
				t.Errorf("%q (create %v): %v %v", c.given, create, d, err)
				continue
			}
			if err := d.writeFile("probe.txt", []byte("p"), 0600); err != nil {
				t.Errorf("%q: %v", c.given, err)
			}
			d.Close()
			if b, err := os.ReadFile(filepath.Join(c.given, "probe.txt")); err != nil || string(b) != "p" {
				t.Errorf("%q: %q %v", c.given, b, err)
			}
		}
	}
}

// A name that is no directory of a deployment: the text keeps the name as it
// was given, and nothing is made, opened or removed.
func TestAPathThatIsNoDirectoryOfADeploymentIsRefusedWithItsNameAndNothingChanges(t *testing.T) {
	t.Chdir(t.TempDir())
	os.MkdirAll("x/y", 0700)
	os.MkdirAll("ns---x", 0700)
	logs := observeLog(t)
	for _, name := range []string{"", ".", "..", "/", "a/..", "./", "x/..", "x/y/../.."} {
		for what, call := range map[string]func() error{
			"open":   func() error { d, err := openDeployment(name); closeIfOpen(d); return err },
			"ensure": func() error { d, err := ensureDeployment(name); closeIfOpen(d); return err },
			"Ensure": func() error { return EnsureDeploymentDir(name) },
			"remove": func() error { RemoveDeploymentDirectory(name); return nil },
		} {
			reportPanic(t, what+" "+name, func() {
				want := `not a deployment directory: "` + name + `"`
				if what == "remove" {
					want = "nil"
				}
				if got := errText(call()); got != want {
					t.Errorf("%s %q: %q, want %q", what, name, got, want)
				}
			})
		}
	}
	if lines := logs.All(); len(lines) != 0 {
		t.Errorf("a refused name was logged: %v", lines)
	}
	for _, p := range []string{"x/y", "ns---x"} {
		if info, err := os.Lstat(p); err != nil || !info.IsDir() {
			t.Errorf("%s is gone: %v", p, err)
		}
	}
}

func TestADeploymentDirectoryWithNoDirectoryPartIsRemovedFromTheWorkingDirectory(t *testing.T) {
	for _, name := range []string{"shop", "shop/", "./shop"} {
		t.Chdir(t.TempDir())
		os.MkdirAll("shop/inner/deep", 0700)
		os.WriteFile("shop/inner/f", []byte("x"), 0600)
		os.WriteFile("keep", []byte("k"), 0600)
		reportPanic(t, name, func() { RemoveDeploymentDirectory(name) })
		if _, err := os.Lstat("shop"); err == nil {
			t.Errorf("%q: the directory is still there", name)
		}
		if b, err := os.ReadFile("keep"); err != nil || string(b) != "k" {
			t.Errorf("%q: a neighbour was touched", name)
		}
	}
}

func TestADeploymentDirectoryThatCannotBeRemovedIsOneErrorLineWithTheWholeText(t *testing.T) {
	notRoot(t)
	base := t.TempDir()
	os.MkdirAll(base+"/ws/ns---x/f/in", 0700)
	os.Chmod(base+"/ws/ns---x/f", 0500)
	t.Cleanup(func() { chmodTree(base) })
	logs := observeLog(t)
	RemoveDeploymentDirectory(base + "/ws/ns---x")
	lines := logs.All()
	if len(lines) != 1 || lines[0].Level.String() != "error" || lines[0].Message != "Failed to remove a deployment directory: RemoveAll ns---x: permission denied" {
		t.Errorf("the log is %v", lines)
	}
}
