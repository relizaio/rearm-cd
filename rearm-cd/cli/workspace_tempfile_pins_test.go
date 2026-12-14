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

// TPF-359 mutation round: the temporary file of a write, seen from the
// directory as the system reports it (inotify, Linux): one new file with a
// name that is new every time, in the directory of the target, which is then
// renamed over the target.

import (
	"encoding/binary"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"syscall"
	"testing"
)

// inotifyHeader is the size of the fixed part of an event (wd, mask, cookie, len).
const inotifyHeader = 16

type dirEvent struct {
	dir  string
	mask uint32
	name string
	cook uint32
}

type dirWatch struct {
	t     *testing.T
	fd    int
	names map[int32]string
}

func watchDirs(t *testing.T, dirs ...string) *dirWatch {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		t.Skip("no inotify: " + err.Error())
	}
	t.Cleanup(func() { syscall.Close(fd) })
	w := &dirWatch{t: t, fd: fd, names: map[int32]string{}}
	for _, d := range dirs {
		wd, err := syscall.InotifyAddWatch(fd, d, syscall.IN_CREATE|syscall.IN_DELETE|syscall.IN_MOVED_FROM|syscall.IN_MOVED_TO|syscall.IN_CLOSE_WRITE)
		if err != nil {
			t.Skip("no inotify watch: " + err.Error())
		}
		w.names[int32(wd)] = d
	}
	return w
}

// events takes what was reported since the last call.
func (w *dirWatch) events() []dirEvent {
	w.t.Helper()
	var out []dirEvent
	buf := make([]byte, 64*1024)
	for {
		n, err := syscall.Read(w.fd, buf)
		if err != nil || n <= 0 {
			return out
		}
		for off := 0; off < n; {
			wd := int32(binary.NativeEndian.Uint32(buf[off:]))
			mask := binary.NativeEndian.Uint32(buf[off+4:])
			cookie := binary.NativeEndian.Uint32(buf[off+8:])
			l := int(binary.NativeEndian.Uint32(buf[off+12:]))
			name := strings.TrimRight(string(buf[off+inotifyHeader:off+inotifyHeader+l]), "\x00")
			out = append(out, dirEvent{dir: w.names[wd], mask: mask, name: name, cook: cookie})
			off += inotifyHeader + l
		}
	}
}

var tempName = regexp.MustCompile(`^\.tmp-[0-9a-f]{16}$`)

func TestAWriteMakesOneNewTemporaryFileBesideTheTargetAndRenamesItOverTheTarget(t *testing.T) {
	dir := t.TempDir() + "/ns-a---shop/"
	os.MkdirAll(dir+"sub/deeper", 0700)
	d, err := openDeployment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	w := watchDirs(t, strings.TrimSuffix(dir, "/"), dir+"sub", dir+"sub/deeper")
	seen := map[string]bool{}
	for _, c := range []struct{ target, parent string }{
		{"f.txt", strings.TrimSuffix(dir, "/")}, {"sub/f.txt", dir + "sub"}, {"sub/deeper/My.File-2+x=y.yaml", dir + "sub/deeper"},
		{"f.txt", strings.TrimSuffix(dir, "/")}, {"sub/f.txt", dir + "sub"}, {"f.txt", strings.TrimSuffix(dir, "/")},
	} {
		w.events()
		if err := d.writeFile(c.target, []byte("data"), 0640); err != nil {
			t.Fatal(err)
		}
		var created, from, to string
		var cookie, toCookie uint32
		for _, e := range w.events() {
			switch {
			case e.mask&syscall.IN_CREATE != 0:
				if created != "" {
					t.Errorf("%s: two files were made: %q and %q", c.target, created, e.name)
				}
				created = e.name
				if e.dir != c.parent {
					t.Errorf("%s: the temporary file was made in %s, want %s", c.target, e.dir, c.parent)
				}
			case e.mask&syscall.IN_MOVED_FROM != 0:
				from, cookie = e.name, e.cook
				if e.dir != c.parent {
					t.Errorf("%s: the rename starts in %s, want %s", c.target, e.dir, c.parent)
				}
			case e.mask&syscall.IN_MOVED_TO != 0:
				to, toCookie = e.name, e.cook
				if e.dir != c.parent {
					t.Errorf("%s: the rename ends in %s, want %s", c.target, e.dir, c.parent)
				}
			case e.mask&syscall.IN_DELETE != 0:
				t.Errorf("%s: %q was deleted by a write that passed", c.target, e.name)
			}
		}
		if !tempName.MatchString(created) {
			t.Errorf("%s: the temporary name is %q, want .tmp- and 16 hex digits", c.target, created)
		}
		if seen[created] {
			t.Errorf("%s: the temporary name %q was used before", c.target, created)
		}
		seen[created] = true
		base := c.target[strings.LastIndex(c.target, "/")+1:]
		if from != created || to != base || cookie != toCookie || cookie == 0 {
			t.Errorf("%s: renamed %q to %q (cookies %d, %d), want %q to %q", c.target, from, to, cookie, toCookie, created, base)
		}
	}
}

func TestAWriteThatFailsMakesNoFileAtAll(t *testing.T) {
	dir := t.TempDir() + "/ns-a---shop/"
	os.MkdirAll(dir+"f.txt", 0700)
	d, err := openDeployment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	w := watchDirs(t, strings.TrimSuffix(dir, "/"))
	for _, name := range []string{"f.txt", "../x", "/abs", "", "a/../../b"} {
		if err := d.writeFile(name, []byte("x"), 0600); err == nil {
			t.Errorf("%q was written", name)
		}
	}
	if ev := w.events(); len(ev) != 0 {
		t.Errorf("the directory saw %v", ev)
	}
}

func TestTheTemporaryNameIsSixteenHexDigitsAndNeverTheSameTwice(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 500; i++ {
		s := randomSuffix()
		if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(s) {
			t.Fatalf("%q", s)
		}
		if seen[s] {
			t.Fatalf("%q came twice", s)
		}
		seen[s] = true
	}
}

// What a link to a directory inside the deployment directory is replaced by.
func TestAWriteReplacesALinkToADirectoryInsideTheDeploymentAndNeverWritesIntoIt(t *testing.T) {
	dir := t.TempDir() + "/ns-a---shop/"
	os.MkdirAll(dir+"real", 0700)
	os.WriteFile(dir+"real/in", []byte("in"), 0600)
	d, err := openDeployment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for what, link := range map[string]string{"a relative link": "real", "an absolute link": dir + "real"} {
		os.Remove(dir + "f")
		os.Symlink(link, dir+"f")
		if err := d.writeFile("f", []byte("NEW"), 0640); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		if info, err := os.Lstat(dir + "f"); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0640 {
			t.Errorf("%s: f is %v (%v)", what, info, err)
		}
		if entries, _ := os.ReadDir(dir + "real"); len(entries) != 1 || entries[0].Name() != "in" {
			t.Errorf("%s: the directory behind the link holds %v", what, entries)
		}
	}
	os.Remove(dir + "f")
	os.MkdirAll(dir+"f/x", 0700)
	err = d.writeFile("f", []byte("NEW"), 0640)
	var pe *fs.PathError
	if err == nil || err.Error() != "open "+dir+"f: is a directory" || !errorsAs(err, &pe) {
		t.Errorf("a directory at the target: %v", err)
	}
	if _, e := os.Stat(dir + "f/x"); e != nil {
		t.Error("the directory was changed")
	}
}

func errorsAs(err error, target **fs.PathError) bool {
	pe, ok := err.(*fs.PathError)
	if ok {
		*target = pe
	}
	return ok
}
