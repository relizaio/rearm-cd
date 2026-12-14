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

// TPF-359 mutation round: the check of a chart directory over every state a
// chart directory can be in, with what is left of it and what is logged.

import (
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
)

// makeSocket makes a socket file at path (the name of a socket is short, so
// it is bound in a short place and moved).
func makeSocket(t *testing.T, path string) bool {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "s")
	if err != nil {
		return false
	}
	defer os.RemoveAll(short)
	l, err := net.Listen("unix", short+"/s")
	if err != nil {
		return false
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	return os.Rename(short+"/s", path) == nil
}

func TestAChartDirectoryIsUsableOrNotWithWhatIsLeftOfItAndWhatIsLoggedForEveryState(t *testing.T) {
	notRoot(t)
	good := func(dd string) { os.MkdirAll(dd+"/ch", 0700); os.WriteFile(dd+"/ch/Chart.yaml", []byte("a: b"), 0600) }
	for _, c := range []struct {
		name    string
		build   func(t *testing.T, dd, outside string)
		usable  bool
		stays   bool
		warning bool
	}{
		{"a good chart", func(t *testing.T, dd, o string) { good(dd) }, true, true, false},
		{"a chart with nested directories", func(t *testing.T, dd, o string) {
			good(dd)
			os.MkdirAll(dd+"/ch/templates/deep", 0700)
			os.WriteFile(dd+"/ch/templates/deep/a.yaml", []byte("x"), 0600)
		}, true, true, false},
		{"an empty chart file", func(t *testing.T, dd, o string) {
			os.MkdirAll(dd+"/ch", 0700)
			os.WriteFile(dd+"/ch/Chart.yaml", nil, 0600)
		}, true, true, false},
		{"a chart directory that takes no writes", func(t *testing.T, dd, o string) { good(dd); os.Chmod(dd+"/ch", 0500) }, true, true, false},
		{"no chart file", func(t *testing.T, dd, o string) { os.MkdirAll(dd+"/ch/templates", 0700) }, false, true, false},
		{"a directory for the chart file", func(t *testing.T, dd, o string) { os.MkdirAll(dd+"/ch/Chart.yaml", 0700) }, false, true, false},
		{"a link for the chart file", func(t *testing.T, dd, o string) {
			os.MkdirAll(dd+"/ch", 0700)
			os.WriteFile(o+"/target", []byte("secret"), 0600)
			os.Symlink(o+"/target", dd+"/ch/Chart.yaml")
		}, false, false, true},
		{"a pipe for the chart file", func(t *testing.T, dd, o string) {
			os.MkdirAll(dd+"/ch", 0700)
			syscall.Mkfifo(dd+"/ch/Chart.yaml", 0600)
		}, false, false, true},
		{"a link in the chart", func(t *testing.T, dd, o string) { good(dd); os.Symlink(o, dd+"/ch/ln") }, false, false, true},
		{"a link deep in the chart", func(t *testing.T, dd, o string) {
			good(dd)
			os.MkdirAll(dd+"/ch/a/b", 0700)
			os.Symlink(o, dd+"/ch/a/b/ln")
		}, false, false, true},
		{"a dangling link in the chart", func(t *testing.T, dd, o string) { good(dd); os.Symlink(o+"/none", dd+"/ch/ln") }, false, false, true},
		{"a pipe in the chart", func(t *testing.T, dd, o string) { good(dd); syscall.Mkfifo(dd+"/ch/p", 0600) }, false, false, true},
		{"a pipe deep in the chart", func(t *testing.T, dd, o string) {
			good(dd)
			os.MkdirAll(dd+"/ch/a", 0700)
			syscall.Mkfifo(dd+"/ch/a/p", 0600)
		}, false, false, true},
		{"a socket in the chart", func(t *testing.T, dd, o string) {
			good(dd)
			if !makeSocket(t, dd+"/ch/sock") {
				t.Skip("no socket")
			}
		}, false, false, true},
		{"a directory inside that cannot be read", func(t *testing.T, dd, o string) {
			good(dd)
			os.MkdirAll(dd+"/ch/a", 0700)
			os.WriteFile(dd+"/ch/a/f", []byte("x"), 0600)
			os.Chmod(dd+"/ch/a", 0)
		}, false, true, true},
		{"a link in a directory that cannot be changed", func(t *testing.T, dd, o string) {
			good(dd)
			os.MkdirAll(dd+"/ch/a", 0700)
			os.Symlink(o, dd+"/ch/a/ln")
			os.Chmod(dd+"/ch/a", 0500)
		}, false, true, true},
		{"a chart directory that cannot be opened", func(t *testing.T, dd, o string) { good(dd); os.Chmod(dd+"/ch", 0) }, false, true, true},
		{"a file for the chart directory", func(t *testing.T, dd, o string) { os.WriteFile(dd+"/ch", []byte("file"), 0600) }, false, false, false},
		{"a link to a directory for the chart directory", func(t *testing.T, dd, o string) {
			os.WriteFile(o+"/Chart.yaml", []byte("x"), 0600)
			os.Symlink(o, dd+"/ch")
		}, false, false, false},
		{"a dangling link for the chart directory", func(t *testing.T, dd, o string) { os.Symlink(o+"/none", dd+"/ch") }, false, false, false},
		{"a pipe for the chart directory", func(t *testing.T, dd, o string) { syscall.Mkfifo(dd+"/ch", 0600) }, false, false, false},
		{"no chart directory", func(t *testing.T, dd, o string) {}, false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			resetWalkedCharts()
			base := t.TempDir()
			t.Cleanup(func() { chmodTree(base) })
			dd, outside := base+"/ns-a---shop", base+"/outside"
			os.MkdirAll(dd, 0700)
			os.MkdirAll(outside, 0700)
			os.WriteFile(outside+"/keep", []byte("keep"), 0600)
			c.build(t, dd, outside)
			logs := observeLog(t)
			d, err := openDeployment(dd)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			var got bool
			bounded(t, "the check", dd+"/ch", func() { got = d.chartDirectoryUsable("ch") })
			if got != c.usable {
				t.Errorf("usable is %v, want %v", got, c.usable)
			}
			_, lerr := os.Lstat(dd + "/ch")
			if (lerr == nil) != c.stays {
				t.Errorf("the chart directory stays: %v (%v), want %v", lerr == nil, lerr, c.stays)
			}
			warns := 0
			for _, l := range logs.All() {
				if l.Message == walkWarning && l.Level.String() == "warn" {
					warns++
				} else {
					t.Errorf("a line that is not the warning: %v", l)
				}
			}
			if want := map[bool]int{true: 1, false: 0}[c.warning]; warns != want {
				t.Errorf("%d warnings, want %d", warns, want)
			}
			if b, err := os.ReadFile(outside + "/keep"); err != nil || string(b) != "keep" {
				t.Errorf("what a link pointed to: %q %v", b, err)
			}
			if entries, _ := os.ReadDir(outside); len(entries) > 2 || strings.Contains(c.name, "link") && len(entries) > 2 {
				t.Errorf("the place behind a link holds %v", entries)
			}
		})
	}
}
