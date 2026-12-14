package cli

// TPF-359 mutation round 8: regularFileInDeployment, the read-only look of a dry run at the unpacked chart.
// It says yes only for a regular file at the name (a link, a directory, a pipe, a file that is not there and
// a directory that cannot be searched or opened say no), it changes nothing (no file, no directory, no mode,
// no time) and it holds no descriptor. Each test names the change of the code that fails it.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

// snapshot is every path under root with its mode, size, inode, change time, link target, and the error of
// listing a directory that cannot be listed.
func snapshot(root string) []string {
	var out []string
	var walk func(p string)
	walk = func(p string) {
		info, err := os.Lstat(p)
		if err != nil {
			out = append(out, p+" !"+err.Error())
			return
		}
		st := info.Sys().(*syscall.Stat_t)
		line := fmt.Sprintf("%s %o size=%d ino=%d mtime=%d ctime=%d", p, info.Mode(), info.Size(), st.Ino, st.Mtim.Nano(), st.Ctim.Nano())
		if info.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(p)
			line += " -> " + target
		}
		out = append(out, line)
		if !info.IsDir() {
			return
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			out = append(out, p+" !"+err.Error())
			return
		}
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, n := range names {
			walk(p + "/" + n)
		}
	}
	walk(root)
	return out
}

// looked calls regularFileInDeployment, turns a panic into a failure of the test, and a call that does not
// return in five seconds too (opening a pipe for writing waits for a reader): the pipe is then opened for
// reading so that the call ends.
func looked(t *testing.T, label, groupPath, name string) bool {
	t.Helper()
	done := make(chan bool, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s: regularFileInDeployment(%q) panicked: %v", label, name, r)
				done <- false
			}
		}()
		done <- regularFileInDeployment(groupPath, name)
	}()
	select {
	case got := <-done:
		return got
	case <-time.After(5 * time.Second):
		t.Errorf("%s: regularFileInDeployment(%q) did not return within five seconds", label, name)
		if f, err := os.OpenFile(groupPath+name, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
			defer f.Close()
		}
		return <-done
	}
}

// Over every kind of thing at the name, every mode of the directory (0700 and 0500 can be searched, 0600 and
// 0400 open but cannot be searched, the others do not open) and the names n, ./n, s/n (in a sub-directory),
// n/x and n/: yes only for a regular file, whatever its own mode; and nothing changes: the tree with its
// modes and times and inodes is the same, no descriptor stays open. Fails when a link, a directory, a pipe, a
// file that is not readable, an error of the look other than not-exist, or a directory that cannot be opened
// counts as a regular file; when the link is followed; when the file is opened for writing, created,
// emptied, rewritten, touched or its mode changed; when the directory is made, closed too early or never.
func TestARegularFileOfADeploymentDirectoryIsSeenOnlyForWhatItIsAndNothingChanges(t *testing.T) {
	notRoot(t)
	modes := []os.FileMode{0700, 0500, 0600, 0400, 0300, 0200, 0100, 0000}
	for _, mode := range modes {
		for _, row := range existsRows() {
			root := inScratchWorkspace(t)
			outside := t.TempDir()
			dir := filepath.Join(root, "workspace/ns-a---shop")
			row.make(t, dir, outside)
			// the same thing one level down, as a Chart.yaml is
			must(t, os.MkdirAll(dir+"/s", 0700))
			row.make(t, dir+"/s", outside)
			info, err := os.Lstat(dir + "/n")
			regular := err == nil && info.Mode().IsRegular()
			infoS, errS := os.Lstat(dir + "/s/n")
			regularS := errS == nil && infoS.Mode().IsRegular()
			must(t, os.Chmod(goldenDir, mode))
			searchable := mode&0100 != 0 && mode&0400 != 0
			before := snapshot(root)
			fds := countOpenDescriptors(t)
			for _, name := range []string{"n", "./n", "s/n", "n/x", "n/", "m", "s/m"} {
				want := searchable && (regular && (name == "n" || name == "./n") || regularS && name == "s/n")
				if got := looked(t, fmt.Sprintf("%s, mode %o", row.label, mode), goldenDir, name); got != want {
					t.Errorf("%s, mode %o: regularFileInDeployment(%q) is %v, want %v", row.label, mode, name, got, want)
				}
			}
			if after := snapshot(root); strings.Join(before, "\n") != strings.Join(after, "\n") {
				t.Errorf("%s, mode %o: the tree changed:\nbefore %q\n after %q", row.label, mode, before, after)
			}
			if got := countOpenDescriptors(t); got != fds {
				t.Errorf("%s, mode %o: %d descriptors stay open", row.label, mode, got-fds)
			}
		}
	}
}

// The deployment directory itself: missing (and not made), the workspace missing (and not made), a link, a
// dangling link, a file, a directory whose parent cannot be searched, and names that are no deployment
// directory: no file, nothing changes. Fails when the directory is made or a link to a directory is followed
// or an error of opening the directory counts as the file.
func TestARegularFileOfADirectoryThatIsNotARealDirectoryIsNoFileAndNothingIsMade(t *testing.T) {
	notRoot(t)
	for _, c := range []struct {
		label string
		setup func(t *testing.T)
		path  string
	}{
		{"directory missing", func(t *testing.T) { must(t, os.MkdirAll("workspace", 0700)) }, "workspace/ns-a---shop/"},
		{"workspace missing", func(t *testing.T) {}, "workspace/ns-a---shop/"},
		{"a link to a directory", func(t *testing.T) {
			put(t, "elsewhere/n", "x", 0600)
			must(t, os.MkdirAll("workspace", 0700))
			must(t, os.Symlink("../elsewhere", "workspace/ns-a---shop"))
		}, "workspace/ns-a---shop/"},
		{"a dangling link", func(t *testing.T) {
			must(t, os.MkdirAll("workspace", 0700))
			must(t, os.Symlink("nowhere", "workspace/ns-a---shop"))
		}, "workspace/ns-a---shop/"},
		{"a file", func(t *testing.T) { put(t, "workspace/ns-a---shop", "x", 0600) }, "workspace/ns-a---shop/"},
		{"a workspace of mode 0", func(t *testing.T) {
			put(t, "workspace/ns-a---shop/n", "x", 0600)
			must(t, os.Chmod("workspace", 0))
		}, "workspace/ns-a---shop/"},
		{"a workspace of mode 0400", func(t *testing.T) {
			put(t, "workspace/ns-a---shop/n", "x", 0600)
			must(t, os.Chmod("workspace", 0400))
		}, "workspace/ns-a---shop/"},
		{"an empty path", func(t *testing.T) { put(t, "n", "x", 0600) }, ""},
		{"the working directory", func(t *testing.T) { put(t, "n", "x", 0600) }, "."},
		{"the parent", func(t *testing.T) { put(t, "n", "x", 0600) }, ".."},
		{"the root", func(t *testing.T) { put(t, "n", "x", 0600) }, "/"},
	} {
		withAgentState(t)
		root := t.TempDir()
		t.Chdir(root)
		t.Cleanup(func() { unlockAll(root) })
		c.setup(t)
		before := snapshot(root)
		if looked(t, c.label, c.path, "n") {
			t.Errorf("%s: a file is there", c.label)
		}
		if after := snapshot(root); strings.Join(before, "\n") != strings.Join(after, "\n") {
			t.Errorf("%s: the tree changed:\nbefore %q\n after %q", c.label, before, after)
		}
	}
}

// The preview of a dry run, with the version of the record as planned, over every kind of thing that can
// stand at Chart.yaml of the unpacked chart: only a regular file says "the chart is there" (the release list
// is then looked at: PreviewInstall, or PreviewUnchanged with a release), everything else says "download and
// install" and does not read the release list. Nothing changes whatever is there. Fails when a link, a
// directory, a pipe or a file that is missing counts as the chart file, when the other file of the chart
// directory counts for it, when the test is inverted and when the look changes anything.
func TestThePreviewTakesOnlyARegularChartYamlForTheChartAndChangesNothing(t *testing.T) {
	notRoot(t)
	chartYaml := goldenDir + goldenChart + "/Chart.yaml"
	for _, row := range existsRows() {
		for _, release := range []bool{false, true} {
			// the chart directory also holds a pipe and a link, which the chart directory as a whole would
			// not take: the preview looks at Chart.yaml only
			extra := release
			withAgentState(t)
			root := t.TempDir()
			t.Chdir(root)
			t.Cleanup(func() { unlockAll(root) })
			put(t, goldenDir+LastVersionFile, goldenVersion, 0600)
			must(t, os.MkdirAll(goldenDir+goldenChart, 0700))
			// the thing is made as "n" of the chart directory and moved to the name of the chart file
			row.make(t, root+"/workspace/ns-a---shop/"+goldenChart, root+"/outside")
			if _, err := os.Lstat(goldenDir + goldenChart + "/n"); err == nil {
				must(t, os.Rename(goldenDir+goldenChart+"/n", chartYaml))
			}
			if extra {
				must(t, syscall.Mkfifo(goldenDir+goldenChart+"/pipe", 0600))
				must(t, os.Symlink("nowhere", goldenDir+goldenChart+"/link"))
			}
			// a regular file of the other name must not do
			put(t, goldenDir+goldenChart+"/chart.yaml", "name: shop\n", 0600)
			info, err := os.Lstat(chartYaml)
			regular := err == nil && info.Mode().IsRegular()
			observeLog(t)
			DryRun = true
			r := record(t, func(c command, _ int) (runResult, error) {
				if release {
					return runResult{Stdout: "NAME\tNAMESPACE\nshop\tns-a\n"}, nil
				}
				return runResult{Stdout: "NAME\tNAMESPACE\n"}, nil
			})
			want, lists := PreviewDownloadAndInstall, 0
			if regular && release {
				want, lists = PreviewUnchanged, 1
			} else if regular {
				want, lists = PreviewInstall, 1
			}
			before := snapshot(root)
			got := PreviewDeployment(goldenDeployment())
			DryRun = false
			if got != want || len(r.cmds) != lists {
				t.Errorf("%s, release %v: the preview is %v with %d commands, want %v with %d", row.label, release, got, len(r.cmds), want, lists)
			}
			if after := snapshot(root); strings.Join(before, "\n") != strings.Join(after, "\n") {
				t.Errorf("%s, release %v: the tree changed:\nbefore %q\n after %q", row.label, release, before, after)
			}
		}
	}
}
