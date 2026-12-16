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

// TPF-359 mutation round: a pipe where a file belongs is never opened, by any
// call of the agent. Opening a pipe blocks for ever, so each call runs with a
// time limit and a call that does not return is a failure of the test and not
// a hang of the run.

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// bounded runs f and fails the test when it does not return in time; a
// reader is given to the pipe afterwards so that the stuck call can end.
func bounded(t *testing.T, what, pipe string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s panicked: %v", what, r)
			}
		}()
		f()
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Errorf("%s did not return: it opened a pipe", what)
		if fd, err := syscall.Open(pipe, syscall.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
			defer syscall.Close(fd)
			<-done
		}
	}
}

func TestNoCallOfTheAgentOpensAPipeWhereAFileBelongs(t *testing.T) {
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	for _, c := range []struct {
		name string
		file string
		call func(t *testing.T, dir string)
	}{
		{"a read", "f", func(t *testing.T, dir string) {
			d, _ := openDeployment(dir)
			defer d.Close()
			if b, err := d.readFile("f", 100); err == nil || len(b) != 0 {
				t.Errorf("%q %v", b, err)
			}
		}},
		{"a digest", "f", func(t *testing.T, dir string) {
			d, _ := openDeployment(dir)
			defer d.Close()
			if s, err := d.sha256Of("f"); err == nil || s != "" {
				t.Errorf("%q %v", s, err)
			}
		}},
		{"a look", "f", func(t *testing.T, dir string) {
			d, _ := openDeployment(dir)
			defer d.Close()
			if d.isRegular("f") {
				t.Error("a pipe is a regular file")
			}
			if _, err := d.regularInfo("f"); err == nil {
				t.Error("no error for a pipe")
			}
		}},
		{"the values diff", ValuesDiff, func(t *testing.T, dir string) { IsValuesDiff(dir) }},
		{"the previous values diff", ValuesDiffPrev, func(t *testing.T, dir string) { IsValuesDiff(dir) }},
		{"the copy of the values diff", ValuesDiff, func(t *testing.T, dir string) { ResolvePreviousDiffFile(dir) }},
		{"the last version", LastVersionFile, func(t *testing.T, dir string) {
			if got := GetLastHelmVersion(dir); got != noLastVersion {
				t.Errorf("%q", got)
			}
		}},
		{"the record of the cleanup", RecordedDeloyedData, func(t *testing.T, dir string) {
			record(t, nil)
			DeleteObsoleteDeployment(uncheckedName("ns-a---web-shop"), ReleaseOwners{})
		}},
		{"the values of the Argo application", InstallValues, func(t *testing.T, dir string) {
			if err := writeArgoApplication(dir+"app.json", rd, "ns", dir, ""); err == nil {
				t.Error("an application was written from a pipe")
			}
		}},
		{"the chart file", dlChart + "/Chart.yaml", func(t *testing.T, dir string) {
			if err := SetHelmChartAppVersion(dir, rd); err == nil {
				t.Error("the chart file was taken from a pipe")
			}
		}},
		{"the chart check", dlChart + "/Chart.yaml", func(t *testing.T, dir string) {
			resetWalkedCharts()
			if ChartDirectoryUsable(dir, rd) {
				t.Error("a chart with a pipe for its chart file is usable")
			}
		}},
		{"the walk of the chart", dlChart + "/templates/pipe", func(t *testing.T, dir string) {
			resetWalkedCharts()
			if ChartDirectoryUsable(dir, rd) {
				t.Error("a chart with a pipe in it is usable")
			}
		}},
		{"the stored archive", dlChart + ".tgz", func(t *testing.T, dir string) {
			d, _ := openDeployment(dir)
			defer d.Close()
			if err := d.unpackChartArchive(dlChart); err == nil {
				t.Error("an archive was unpacked from a pipe")
			}
		}},
		{"the digests", "a.tgz", func(t *testing.T, dir string) {
			if got := chartDigests(dir); got != "" {
				t.Errorf("%q", got)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir() + "/ns-a---web-shop/"
			os.MkdirAll(dir+dlChart+"/templates", 0700)
			os.WriteFile(dir+dlChart+"/Chart.yaml", []byte("name: x\nappVersion: 1\n"), 0600)
			os.WriteFile(dir+InstallValues, []byte("v: 1\n"), 0600)
			os.Remove(dir + c.file)
			if err := syscall.Mkfifo(dir+c.file, 0600); err != nil {
				t.Fatal(err)
			}
			bounded(t, c.name, dir+c.file, func() { c.call(t, dir) })
		})
	}
}

// A pipe where the deployment directory belongs is a directory that is not
// real, and nothing is opened.
func TestAPipeForTheDeploymentDirectoryIsRefusedWithoutBeingOpened(t *testing.T) {
	for _, call := range []struct {
		name string
		f    func(path string) error
	}{
		{"open", func(p string) error { d, err := openDeployment(p); closeIfOpen(d); return err }},
		{"ensure", func(p string) error { d, err := ensureDeployment(p); closeIfOpen(d); return err }},
		{"the controller's call", EnsureDeploymentDir},
	} {
		path := t.TempDir() + "/ns-a---shop"
		if err := syscall.Mkfifo(path, 0600); err != nil {
			t.Fatal(err)
		}
		bounded(t, call.name, path, func() {
			err := call.f(path)
			if err == nil || err.Error() != "the deployment directory \""+path+"\" is not a real directory" && !strings.HasSuffix(err.Error(), "is not a real directory") {
				t.Errorf("%s: %v", call.name, err)
			}
		})
	}
}
