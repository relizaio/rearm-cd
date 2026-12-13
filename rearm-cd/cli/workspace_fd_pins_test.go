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

// TPF-359 mutation round: the directory name of the helper, a name with no
// directory part, and the descriptors the helper opens (Linux).

import (
	"os"
	"testing"
)

func countOpenDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip("no /proc/self/fd")
	}
	return len(entries)
}

func TestTheHelperRefusesADirectoryNameWithTheWholeText(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"", ".", "..", "/", "a/..", "workspace/..", "../.."} {
		want := `not a deployment directory: "` + name + `"`
		for what, open := range map[string]func(string) error{
			"ensure": EnsureDeploymentDir,
			"open":   func(p string) error { d, err := openDeployment(p); closeIfOpen(d); return err },
		} {
			if err := open(name); err == nil || err.Error() != want {
				t.Errorf("%s %q: %v, want %s", what, name, err, want)
			}
		}
	}
}

func closeIfOpen(d *deploymentDir) {
	if d != nil {
		d.Close()
	}
}

// A name with no directory part is a directory of the working directory.
func TestADeploymentNameWithNoDirectoryPartIsADirectoryOfTheWorkingDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := EnsureDeploymentDir("shop"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat("shop"); err != nil || !info.IsDir() {
		t.Fatalf("%v %v", info, err)
	}
	d, err := openDeployment("shop")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.path != "shop/" {
		t.Errorf("path %q", d.path)
	}
	if err := d.writeFile("a.txt", []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile("shop/a.txt"); err != nil || string(b) != "x" {
		t.Errorf("%q %v", b, err)
	}
	for _, p := range []string{"shop/", "./shop", "./shop/", "shop//"} {
		d, err := openDeployment(p)
		if err != nil || d.path != "shop/" {
			t.Errorf("%q: %v %v", p, d, err)
		}
		closeIfOpen(d)
	}
}

// Every directory the helper opens is closed again: the parent root when the
// directory is open, and the directory itself by EnsureDeploymentDir.
func TestTheHelperClosesWhatItOpens(t *testing.T) {
	t.Chdir(t.TempDir())
	os.MkdirAll("workspace", 0700)
	os.Symlink(t.TempDir(), "workspace/link")
	os.WriteFile("workspace/file", []byte("x"), 0600)
	before := countOpenDescriptors(t)
	for i := 0; i < 40; i++ {
		if err := EnsureDeploymentDir("workspace/ns-a---shop"); err != nil {
			t.Fatal(err)
		}
		d, err := openDeployment("workspace/ns-a---shop")
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
		if _, err := openDeployment("workspace/link"); err == nil {
			t.Fatal("a link was opened")
		}
		if _, err := openDeployment("workspace/file"); err == nil {
			t.Fatal("a file was opened")
		}
		if _, err := openDeployment("workspace/none"); err == nil {
			t.Fatal("a missing directory was opened")
		}
		if err := EnsureDeploymentDir("workspace/link"); err == nil {
			t.Fatal("a link was made usable")
		}
	}
	if after := countOpenDescriptors(t); after > before+3 {
		t.Errorf("%d descriptors before, %d after", before, after)
	}
}
