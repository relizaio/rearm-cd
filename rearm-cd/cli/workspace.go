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

// The one helper for the files of a deployment. Every file call that touches
// a deployment directory is made here (or in unpack.go); a guard test keeps
// it so. The directory is opened as an os.Root, so no name given to it can
// lead a Go file call out of the directory, whatever the files in it are.
//
//   - Writes go to a temporary name in the same directory and are renamed
//     over the target: a link at the target name is replaced, never followed.
//   - Reads take a regular file (by Lstat) of at most a stated size; anything
//     else reads as absent.
//   - A program that is handed an output path gets it after anything there
//     that is not a regular file was removed.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
)

// maxArchiveBytes is the largest archive file that is kept and unpacked: 32 MiB.
// It is a variable only so that a test can lower it.
var maxArchiveBytes int64 = 32 * 1024 * 1024

const (
	// downloadDirName is the download directory inside a deployment directory.
	// It begins with a dot: no chart part can have this name, and the list of
	// archives passes over such names.
	downloadDirName = ".pull"
	// downloadDestination is helm's --destination below the deployment
	// directory: two levels below the download directory, so that every file
	// helm can create for any name lies inside the directory that is thrown away.
	downloadDestination = downloadDirName + "/pad/out"

	// maxValuesFileBytes is the largest values file that is read back.
	maxValuesFileBytes = 32 * 1024 * 1024
	// maxChartFileBytes is the largest Chart.yaml that is read.
	maxChartFileBytes = 4 * 1024 * 1024
)

var errNotRegular = errors.New("not a regular file")
var errTooLarge = errors.New("file is too large")

// notRegularError is what a read of a name that is not a regular file gives.
// It is absent for every caller (it is fs.ErrNotExist), and its text says
// what was found, with the path as the programs of the agent name it.
type notRegularError struct {
	op   string
	path string
	mode fs.FileMode
}

func (e *notRegularError) cause() error {
	switch {
	case e.mode.IsDir():
		return syscall.EISDIR
	case e.mode&fs.ModeSymlink != 0:
		return syscall.ELOOP
	}
	return errNotRegular
}

func (e *notRegularError) Error() string { return e.Unwrap().Error() }

// Unwrap is the error of the plain file call that would have been made.
func (e *notRegularError) Unwrap() error {
	return &fs.PathError{Op: e.op, Path: e.path, Err: e.cause()}
}

func (e *notRegularError) Is(target error) bool { return target == fs.ErrNotExist }

// isDirectory tells whether the thing found was a directory.
func (e *notRegularError) isDirectory() bool { return e.mode.IsDir() }

// pathErr gives an error of the root the path of the deployment directory in
// front of its name and the operation of the plain file call: "open
// workspace/<name>/<file>: ...".
func (d *deploymentDir) pathErr(op, name string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return &fs.PathError{Op: op, Path: d.path + name, Err: pe.Err}
	}
	return err
}

// checkName refuses a name that is absolute or has a .. part: the root would
// refuse it too, this is the first line and gives the same answer for a name
// whose directories are not there.
func checkName(name string) error {
	if name == "" || filepath.IsAbs(name) {
		return fmt.Errorf("not a name inside the deployment directory: %q", name)
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return fmt.Errorf("not a name inside the deployment directory: %q", name)
		}
	}
	return nil
}

// deploymentDir is an open deployment directory. path is the directory as the
// programs of the agent name it: with a trailing slash.
type deploymentDir struct {
	root *os.Root
	path string
}

// openDeployment opens a deployment directory: a real directory, never a link.
func openDeployment(groupPath string) (*deploymentDir, error) {
	return openDir(groupPath, false)
}

// ensureDeployment makes the directory when it is missing (mode 0700) and
// opens it.
func ensureDeployment(groupPath string) (*deploymentDir, error) {
	return openDir(groupPath, true)
}

// EnsureDeploymentDir makes a deployment directory and checks that it is a
// real directory and not a link.
func EnsureDeploymentDir(groupPath string) error {
	d, err := ensureDeployment(groupPath)
	if err != nil {
		return err
	}
	return d.Close()
}

func openDir(groupPath string, create bool) (*deploymentDir, error) {
	clean := filepath.Clean(groupPath)
	parent, base := filepath.Split(clean)
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return nil, fmt.Errorf("not a deployment directory: %q", groupPath)
	}
	if parent == "" {
		parent = "."
	}
	if create {
		if err := os.MkdirAll(parent, 0700); err != nil {
			return nil, err
		}
	}
	pr, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	defer pr.Close()
	info, err := pr.Lstat(base)
	if err != nil {
		if !create || !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err := pr.Mkdir(base, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if info, err = pr.Lstat(base); err != nil {
			return nil, err
		}
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("the deployment directory %q is not a real directory", groupPath)
	}
	root, err := pr.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	return &deploymentDir{root: root, path: strings.TrimRight(clean, "/") + "/"}, nil
}

// Close closes the directory.
func (d *deploymentDir) Close() error { return d.root.Close() }

// randomSuffix is a fresh part of a temporary name.
func randomSuffix() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Without randomness the name is still unique among the agent's own
		// files, which are written one at a time.
		return "fallback"
	}
	return hex.EncodeToString(b[:])
}

// writeFile writes data to name through a temporary file in the same
// directory and renames it over name. A link, a file or a pipe at name is
// replaced; a directory there is an error.
func (d *deploymentDir) writeFile(name string, data []byte, mode fs.FileMode) error {
	if err := checkName(name); err != nil {
		return err
	}
	if info, err := d.root.Lstat(name); err == nil && info.IsDir() {
		return &fs.PathError{Op: "open", Path: d.path + name, Err: syscall.EISDIR}
	}
	dirPart := filepath.Dir(name)
	tmp := filepath.Join(dirPart, ".tmp-"+randomSuffix())
	f, err := d.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return d.pathErr("open", name, err)
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = d.root.Chmod(tmp, mode)
	}
	if werr == nil {
		werr = d.root.Rename(tmp, name)
	}
	if werr != nil {
		d.root.Remove(tmp)
		return d.pathErr("open", name, werr)
	}
	return nil
}

// regularInfo is the Lstat of name, which must be a regular file. Anything
// else, a link too, is reported as absent.
func (d *deploymentDir) regularInfo(name string) (fs.FileInfo, error) {
	info, err := d.root.Lstat(name)
	if err != nil {
		return nil, d.pathErr("open", name, err)
	}
	if !info.Mode().IsRegular() {
		op := "open"
		if info.IsDir() {
			op = "read"
		}
		return nil, &notRegularError{op: op, path: d.path + name, mode: info.Mode()}
	}
	return info, nil
}

// exists tells whether anything may be at name, a link included (it is not
// followed). Only "not there" is absent: a look that fails for another reason
// (a directory that cannot be searched) answers true, so the caller goes on to
// the read, which fails and refuses, and never takes a record it cannot look
// at for no record.
func (d *deploymentDir) exists(name string) bool {
	_, err := d.root.Lstat(name)
	return !errors.Is(err, fs.ErrNotExist)
}

// isRegular tells whether name is a regular file.
func (d *deploymentDir) isRegular(name string) bool {
	_, err := d.regularInfo(name)
	return err == nil
}

// readFile reads a regular file of at most max bytes. Anything that is not a
// regular file reads as absent (an error that is fs.ErrNotExist).
func (d *deploymentDir) readFile(name string, max int64) ([]byte, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	if _, err := d.regularInfo(name); err != nil {
		return nil, err
	}
	f, err := d.root.Open(name)
	if err != nil {
		return nil, d.pathErr("open", name, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, d.pathErr("read", name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, &notRegularError{op: "read", path: d.path + name, mode: info.Mode()}
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, d.pathErr("read", name, err)
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%s: %w", d.path+name, errTooLarge)
	}
	return data, nil
}

// sha256Of is the lower-case hex SHA-256 of a regular file.
func (d *deploymentDir) sha256Of(name string) (string, error) {
	if _, err := d.regularInfo(name); err != nil {
		return "", err
	}
	f, err := d.root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// removeAll removes name with everything below it. A link is removed, not
// followed. A name that is not there is not an error.
func (d *deploymentDir) removeAll(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	if err := d.root.RemoveAll(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// removeInDeployment removes one file of a deployment directory (a link is
// removed, not followed; a directory that is not empty is an error, as for
// os.Remove). A name that is not there is not an error.
func removeInDeployment(groupPath, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	d, err := openDeployment(groupPath)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// clearOutput prepares the path of a file a program is going to write: if
// anything is there that is not a regular file, it is removed (a link is
// removed, not followed).
func (d *deploymentDir) clearOutput(name string) error {
	info, err := d.root.Lstat(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode().IsRegular() {
		return nil
	}
	return d.removeAll(name)
}

// names lists the names in a directory of the deployment ("." for the
// deployment directory itself), in the order the system gives them.
func (d *deploymentDir) names(dir string) ([]string, error) {
	f, err := d.root.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out, nil
}

// archiveNames lists the archives of the directory: names that end with .tgz
// and do not begin with a dot, sorted.
func (d *deploymentDir) archiveNames() []string {
	names, err := d.names(".")
	if err != nil {
		return nil
	}
	var archives []string
	for _, n := range names {
		if strings.HasSuffix(n, ".tgz") && !strings.HasPrefix(n, ".") {
			archives = append(archives, n)
		}
	}
	sort.Strings(archives)
	return archives
}

// walkedCharts are the chart directories (by deployment directory and chart
// part) that this process has unpacked or has walked and found clean.
var (
	walkedMu     sync.Mutex
	walkedCharts = map[string]bool{}
)

func walkKey(d *deploymentDir, chart string) string { return d.path + chart }

// chartDirectoryUsable tells whether the chart directory can be used as it
// is: it holds Chart.yaml as a regular file, and, once per deployment and
// process, a walk found directories and regular files only. A chart directory
// with anything else in it is removed and reported as absent.
func (d *deploymentDir) chartDirectoryUsable(chart string) bool {
	if info, err := d.root.Lstat(chart); err != nil || !info.IsDir() {
		if err == nil {
			// A file or a link where the directory belongs.
			d.removeAll(chart)
		}
		return false
	}
	walkedMu.Lock()
	done := walkedCharts[walkKey(d, chart)]
	walkedMu.Unlock()
	if !done {
		clean := true
		sub, err := d.root.OpenRoot(chart)
		if err != nil {
			clean = false
		} else {
			walkErr := fs.WalkDir(sub.FS(), ".", func(p string, e fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !e.IsDir() && !e.Type().IsRegular() {
					return errNotRegular
				}
				return nil
			})
			sub.Close()
			clean = walkErr == nil
		}
		if !clean {
			sugar.Warn("The chart directory of a deployment holds an entry that is neither a directory nor a regular file; it is removed and downloaded again")
			d.removeAll(chart)
			return false
		}
		walkedMu.Lock()
		walkedCharts[walkKey(d, chart)] = true
		walkedMu.Unlock()
	}
	return d.isRegular(chart + "/Chart.yaml")
}

// markChartUnpacked records that this process made the chart directory.
func (d *deploymentDir) markChartUnpacked(chart string) {
	walkedMu.Lock()
	walkedCharts[walkKey(d, chart)] = true
	walkedMu.Unlock()
}

// forgetChart forgets what a walk found for a chart directory.
func (d *deploymentDir) forgetChart(chart string) {
	walkedMu.Lock()
	delete(walkedCharts, walkKey(d, chart))
	walkedMu.Unlock()
}

// ChartDirectoryUsable tells, for the controller, whether the deployment's
// chart directory can be used as it is.
func ChartDirectoryUsable(groupPath string, rd *RearmDeployment) bool {
	d, err := openDeployment(groupPath)
	if err != nil {
		return false
	}
	defer d.Close()
	return d.chartDirectoryUsable(GetChartNameFromDeployment(rd))
}

// regularFileInDeployment tells, read-only, whether name in the deployment
// directory is a regular file (a link is not one). A directory that cannot be
// opened has no such file. It changes nothing, so a dry run may use it.
func regularFileInDeployment(groupPath, name string) bool {
	d, err := openDeployment(groupPath)
	if err != nil {
		return false
	}
	defer d.Close()
	return d.isRegular(name)
}

// ListWorkspaceDirectories lists the directories directly in the workspace,
// by name, as they were when it was read; a link is not a directory here.
func ListWorkspaceDirectories() ([]string, error) {
	root, err := os.OpenRoot("workspace")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)
	return dirs, nil
}

// RemoveDeploymentDirectory removes a deployment directory with everything in
// it. A link at its name is removed, not followed.
func RemoveDeploymentDirectory(groupPath string) {
	clean := filepath.Clean(groupPath)
	parent, base := filepath.Split(clean)
	if base == "" || base == "." || base == ".." {
		return
	}
	if parent == "" {
		parent = "."
	}
	pr, err := os.OpenRoot(parent)
	if err != nil {
		return
	}
	defer pr.Close()
	if err := pr.RemoveAll(base); err != nil {
		sugar.Error("Failed to remove a deployment directory: ", err)
	}
}

// checkDownload looks at the download directory after a transport reported
// success: .pull holds exactly pad, a directory; pad holds exactly out, a
// directory; out holds exactly one entry, a regular file whose name ends in
// .tgz and that is at most maxArchiveBytes. It gives that entry's name. Any
// other state is a failed download with the rule CHART_ARCHIVE.
func (d *deploymentDir) checkDownload() (string, error) {
	level := func(dir string, wantName string, isDir bool) (string, bool) {
		names, err := d.names(dir)
		if err != nil || len(names) != 1 {
			return "", false
		}
		if wantName != "" && names[0] != wantName {
			return "", false
		}
		info, err := d.root.Lstat(dir + "/" + names[0])
		if err != nil {
			return "", false
		}
		if isDir != info.IsDir() || (!isDir && !info.Mode().IsRegular()) {
			return "", false
		}
		return names[0], true
	}
	if _, ok := level(downloadDirName, "pad", true); !ok {
		return "", refused(RuleChartArchive)
	}
	if _, ok := level(downloadDirName+"/pad", "out", true); !ok {
		return "", refused(RuleChartArchive)
	}
	name, ok := level(downloadDestination, "", false)
	if !ok || !strings.HasSuffix(name, ".tgz") {
		return "", refused(RuleChartArchive)
	}
	info, err := d.root.Lstat(downloadDestination + "/" + name)
	if err != nil || info.Size() > maxArchiveBytes {
		return "", refused(RuleChartArchive)
	}
	return name, nil
}

// freshDownloadDir removes .pull with everything in it and makes it again,
// with pad and out, each with mode 0700.
func (d *deploymentDir) freshDownloadDir() error {
	if err := d.removeAll(downloadDirName); err != nil {
		return err
	}
	return d.root.MkdirAll(downloadDestination, 0700)
}

// storeDownload replaces the stored archive: the pulled file is renamed to
// <chart>.tgz (replacing a file or link of that name) with mode 0600, every
// other entry whose name ends in .tgz is removed, and .pull is removed.
func (d *deploymentDir) storeDownload(pulled string, chart string) error {
	stored := chart + ".tgz"
	if info, err := d.root.Lstat(stored); err == nil && info.IsDir() {
		if err := d.removeAll(stored); err != nil {
			return err
		}
	}
	if err := d.root.Rename(downloadDestination+"/"+pulled, stored); err != nil {
		return err
	}
	if err := d.root.Chmod(stored, 0600); err != nil {
		return err
	}
	names, err := d.names(".")
	if err != nil {
		return err
	}
	for _, n := range names {
		if n != stored && strings.HasSuffix(n, ".tgz") {
			if err := d.removeAll(n); err != nil {
				return err
			}
		}
	}
	return d.removeAll(downloadDirName)
}
