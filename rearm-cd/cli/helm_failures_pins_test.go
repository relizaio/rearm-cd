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

// TPF-359 mutation round: the steps that fail because the system will not
// remove something, with what each leaves and what each does not run.

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

// locked makes path a directory that cannot be removed: it holds a directory
// that takes no change, with a file in it.
func locked(t *testing.T, path string) {
	t.Helper()
	inner := path + "/inner"
	if err := os.MkdirAll(inner, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inner+"/f", []byte("f"), 0600); err != nil {
		t.Fatal(err)
	}
	os.Chmod(inner, 0500)
	t.Cleanup(func() { os.Chmod(inner, 0700) })
}

func TestOutputPathsAreClearedInTheOrderGivenAndTheFirstThatCannotBeClearedEndsIt(t *testing.T) {
	notRoot(t)
	for _, c := range []struct {
		name   string
		order  []string
		failed bool
		left   []string // the names still a link afterwards
	}{
		{"both links", []string{"a", "b"}, false, nil},
		{"link then locked", []string{"a", "lock"}, true, nil},
		{"locked then link", []string{"lock", "b"}, true, []string{"b"}},
		{"locked only", []string{"lock"}, true, nil},
		{"nothing", nil, false, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, _ := storedIn(t, nil)
			outside := t.TempDir()
			os.Symlink(outside, dir+"a")
			os.Symlink(outside, dir+"b")
			locked(t, dir+"lock")
			err := clearOutputs(dir, c.order...)
			if (err != nil) != c.failed || err != nil && !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("the error is %v, want failure %v", err, c.failed)
			}
			for _, n := range []string{"a", "b"} {
				info, lerr := os.Lstat(dir + n)
				still := lerr == nil && info.Mode()&os.ModeSymlink != 0
				want := false
				for _, l := range c.left {
					want = want || l == n
				}
				asked := false
				for _, o := range c.order {
					asked = asked || o == n
				}
				if !asked {
					want = true
				}
				if still != want {
					t.Errorf("%s: still a link %v, want %v", n, still, want)
				}
			}
			if _, err := os.Lstat(dir + "lock/inner/f"); err != nil {
				t.Errorf("what was locked went: %v", err)
			}
		})
	}
}

func TestAStepWhoseOutputPathCannotBeClearedFailsWithItsPhaseAndNoDetailAndRunsNothingMore(t *testing.T) {
	notRoot(t)
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	for _, c := range []struct {
		name  string
		path  string
		run   func(dir string) error
		phase string
		cmds  int
	}{
		{"merge", WorkValues, func(dir string) error { return MergeHelmValues(dir, rd) }, PhaseValuesMerge, 1},
		{"install values", InstallValues, func(dir string) error { return ReplaceTagsForInstall(dir, "ns-a") }, PhaseTagReplace, 0},
		{"diff values", ValuesDiff, func(dir string) error { return ReplaceTagsForDiff(dir, "ns-a") }, "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, _ := storedIn(t, nil)
			locked(t, dir+c.path)
			r := record(t, func(cmd command, n int) (runResult, error) { return runResult{Stdout: `{"properties":[]}`}, nil })
			err := c.run(dir)
			if err == nil || !strings.Contains(err.Error(), "permission denied") {
				t.Fatalf("the error is %v", err)
			}
			var pe *PhaseError
			if c.phase == "" {
				if errors.As(err, &pe) {
					t.Errorf("the error has a phase: %v", pe.Phase)
				}
			} else if !errors.As(err, &pe) || pe.Phase != c.phase || pe.Detail != "" {
				t.Errorf("the phase error is %#v", pe)
			}
			if len(r.cmds) != c.cmds {
				t.Errorf("%d programs ran: %v", len(r.cmds), r.cmds)
			}
		})
	}
}

func TestThePreviousValuesDiffThatCannotBeRemovedFailsWithThatErrorAndOneLineAndIsNotCopiedOver(t *testing.T) {
	notRoot(t)
	logs := observeLog(t)
	dir, _ := storedIn(t, nil)
	locked(t, dir+ValuesDiffPrev)
	os.WriteFile(dir+ValuesDiff, []byte("a: 1\n"), 0600)
	err := ResolvePreviousDiffFile(dir)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("the error is %v", err)
	}
	lines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(lines) != 1 || !strings.HasPrefix(lines[0].Message, "Failed to keep the previous values diff: ") || !strings.Contains(lines[0].Message, "permission denied") {
		t.Errorf("the lines are %v", lines)
	}
	if info, err := os.Lstat(dir + ValuesDiffPrev); err != nil || !info.IsDir() {
		t.Errorf("the previous diff is %v (%v)", info, err)
	}
}

func TestARecordThatIsTooLargeIsRefusedQuietlyAndNeverPanics(t *testing.T) {
	name := obsoleteWebShop(t)
	base := webShopRecord(obsoleteChart)
	big := base[:len(base)-1] + `,"Pad":"` + strings.Repeat("a", 64*1024) + `"}`
	dir, d := storedIn(t, nil)
	os.WriteFile(dir+RecordedDeloyedData, []byte(big), 0600)
	logs := observeLog(t)
	var ok bool
	reportPanic(t, "checkedRecord", func() { _, ok = checkedRecord(d, name) })
	if ok {
		t.Error("a record over the limit was accepted")
	}
	if len(logs.All()) != 0 {
		t.Errorf("lines were logged: %v", logs.All())
	}
}

func TestADanglingOrInnerLinkAsTheRecordIsARecordThatIsNotAFileAndTheDirectoryStays(t *testing.T) {
	for name, prepare := range map[string]func(dir string){
		"a dangling link inside": func(dir string) { os.Symlink("none", dir+RecordedDeloyedData) },
		"a link to a file inside": func(dir string) {
			os.WriteFile(dir+"other", []byte(webShopRecord(obsoleteChart)), 0600)
			os.Symlink("other", dir+RecordedDeloyedData)
		},
		"a link to a directory inside": func(dir string) {
			os.Mkdir(dir+"sub", 0700)
			os.Symlink("sub", dir+RecordedDeloyedData)
		},
	} {
		t.Run(name, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			dir := "workspace/" + obsoleteKey + "/"
			os.MkdirAll(dir, 0700)
			prepare(dir)
			logs := observeLog(t)
			DrainDeployFailures()
			r := record(t, nil)
			DeleteObsoleteDeployment(obsoleteWebShop(t), ReleaseOwners{})
			assertCommands(t, r)
			if !exists(dir) {
				t.Error("the directory went")
			}
			if events := DrainDeployFailures(); len(events) != 1 || events[0].Phase != "HELM_UNINSTALL" {
				t.Errorf("events %+v", events)
			}
			if len(logs.FilterMessage("record refused").All()) != 1 || len(logs.FilterMessage("Recorded deployment data not found for obsolete deployment, skipping cleanup").All()) != 0 {
				t.Errorf("the lines are %v", logs.All())
			}
		})
	}
}

func TestADownloadThatCannotStartOrRestartItsDirectoryFailsBeforeTheNextPull(t *testing.T) {
	notRoot(t)
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	for _, c := range []struct {
		name  string
		start func(t *testing.T, dir string)
		pulls int
	}{
		{"at the start", func(t *testing.T, dir string) { locked(t, dir+".pull") }, 0},
		{"at the retry", nil, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, _ := storedIn(t, nil)
			os.MkdirAll(dir+dlChart, 0700)
			os.WriteFile(dir+dlChart+"/Chart.yaml", []byte("old"), 0600)
			if c.start != nil {
				c.start(t, dir)
			}
			r := record(t, pullTo(t, func(n int, destination string) bool {
				locked(t, destination+"/left")
				return false
			}))
			err := downloadHelmChart(dir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
			if err == nil || !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("the error is %v", err)
			}
			pulls := 0
			for _, c := range r.cmds {
				if c.Program == HelmApp && len(c.Args) > 0 && c.Args[0] == "pull" {
					pulls++
				}
			}
			if pulls != c.pulls {
				t.Errorf("%d pulls, want %d", pulls, c.pulls)
			}
			if got := readFile(t, dir+dlChart+"/Chart.yaml"); got != "old" {
				t.Errorf("the chart holds %q", got)
			}
		})
	}
}

func TestADownloadThatCannotStoreItsArchiveKeepsTheChartDirectoryAndUnpacksNothing(t *testing.T) {
	notRoot(t)
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	dir, _ := storedIn(t, nil)
	os.MkdirAll(dir+dlChart, 0700)
	os.WriteFile(dir+dlChart+"/Chart.yaml", []byte("old"), 0600)
	locked(t, dir+dlChart+".tgz")
	record(t, pullTo(t, func(n int, destination string) bool {
		os.WriteFile(destination+"/c.tgz", chartArchiveOf(t, dlChart), 0600)
		return true
	}))
	err := downloadHelmChart(dir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("the error is %v", err)
	}
	if got := readFile(t, dir+dlChart+"/Chart.yaml"); got != "old" {
		t.Errorf("the chart holds %q", got)
	}
	if exists(dir + dlChart + "/templates") {
		t.Error("the archive was unpacked")
	}
}

func TestADownloadThatCannotRemoveTheOldChartFailsWithThatErrorAndUnpacksNothing(t *testing.T) {
	notRoot(t)
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	dir, _ := storedIn(t, nil)
	locked(t, dir+dlChart)
	record(t, pullTo(t, func(n int, destination string) bool {
		os.WriteFile(destination+"/c.tgz", chartArchiveOf(t, dlChart), 0600)
		return true
	}))
	err := downloadHelmChart(dir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("the error is %v", err)
	}
	if exists(dir + dlChart + "/templates") {
		t.Error("the archive was unpacked over the old chart")
	}
	if !exists(dir + dlChart + ".tgz") {
		t.Error("the archive was not stored")
	}
}

func TestTheDownloadGoesWhereTheCleanedPathSaysAndTheChartIsTheOneOfTheAddress(t *testing.T) {
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	for _, form := range []func(dir string) string{
		func(dir string) string { return strings.TrimSuffix(dir, "/") },
		func(dir string) string { return dir },
		func(dir string) string { return strings.TrimSuffix(dir, "/") + "//" },
		func(dir string) string {
			return filepath.Dir(strings.TrimSuffix(dir, "/")) + "/./" + filepath.Base(dir) + "/"
		},
	} {
		dir, _ := storedIn(t, nil)
		given := form(dir)
		var destination string
		record(t, pullTo(t, func(n int, d string) bool {
			destination = d
			os.WriteFile(d+"/c.tgz", chartArchiveOf(t, dlChart), 0600)
			return true
		}))
		info := GetHelmRepoInfoFromDeployment(rd)
		info.ChartName = "Another.Name"
		if err := downloadHelmChart(given, rd, &RegistryCredentials{Type: "NOCREDS"}, info); err != nil {
			t.Fatalf("%q: %v", given, err)
		}
		if want := strings.TrimSuffix(dir, "/") + "/.pull/pad/out"; destination != want {
			t.Errorf("%q: the destination is %q, want %q", given, destination, want)
		}
		if !exists(dir+dlChart+".tgz") || !exists(dir+dlChart+"/Chart.yaml") || exists(dir+"Another.Name.tgz") {
			t.Errorf("%q: the archive is not stored under the chart of the address", given)
		}
	}
}

func TestTheChartFilesOfAChartPartThatIsNoNameAreRefusedBeforeTheDirectoryIsLookedAt(t *testing.T) {
	logs := observeLog(t)
	base := t.TempDir()
	os.Symlink(t.TempDir(), base+"/ns-a---shop")
	for _, group := range []string{base + "/missing/", base + "/ns-a---shop/"} {
		for _, chart := range []string{"", ".", ".."} {
			removeChartFiles(group, chart)
		}
	}
	lines := logs.All()
	if len(lines) != 6 {
		t.Fatalf("%d lines: %v", len(lines), lines)
	}
	for _, l := range lines {
		if l.Level != zapcore.ErrorLevel || !strings.HasPrefix(l.Message, "refused to remove the chart files of ") {
			t.Errorf("the line is %v", l)
		}
	}
}

func TestAChartDirectoryThatCannotBeRemovedIsOneErrorLineWithItsText(t *testing.T) {
	notRoot(t)
	logs := observeLog(t)
	dir, _ := storedIn(t, nil)
	locked(t, dir+dlChart)
	removeChartFiles(dir, dlChart)
	lines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	want := "Failed to remove unpacked chart: RemoveAll " + dlChart + ": permission denied"
	if len(lines) != 1 || lines[0].Message != want {
		t.Errorf("the lines are %v, want %q", lines, want)
	}
}

func TestAVersionWithALineBreakIsRefusedWhateverTheStateOfTheChartFile(t *testing.T) {
	dir, d := storedIn(t, nil)
	os.MkdirAll(dir+dlChart, 0700)
	for _, state := range []string{"missing", "present"} {
		if state == "present" {
			os.WriteFile(dir+dlChart+"/Chart.yaml", []byte("appVersion: 1\n"), 0600)
		}
		err := setChartAppVersion(d, dlChart+"/Chart.yaml", "1.0\n2")
		if err == nil || err.Error() != "refused to set the chart's appVersion: the version holds a line break" {
			t.Errorf("%s: the error is %v", state, err)
		}
	}
	if got := readFile(t, dir+dlChart+"/Chart.yaml"); got != "appVersion: 1\n" {
		t.Errorf("the chart holds %q", got)
	}
}

func TestARecordThatIsWrittenLogsNothingAndOneThatCannotBeWrittenLogsItsError(t *testing.T) {
	notRoot(t)
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	dir, _ := storedIn(t, nil)
	logs := observeLog(t)
	RecordDeployedData(dir, rd)
	if !exists(dir + RecordedDeloyedData) {
		t.Error("the record is not there")
	}
	if len(logs.All()) != 0 {
		t.Errorf("lines were logged: %v", logs.All())
	}
	os.Remove(dir + RecordedDeloyedData)
	os.Chmod(dir, 0500)
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	RecordDeployedData(dir, rd)
	if lines := logs.FilterLevelExact(zapcore.ErrorLevel).All(); len(lines) != 1 || !strings.HasSuffix(lines[0].Message, ": permission denied") {
		t.Errorf("the lines are %v", logs.All())
	}
}

func TestCustomValuesThatCannotBeWrittenAreNotReportedAsWritten(t *testing.T) {
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	dir, _ := storedIn(t, nil)
	os.WriteFile(dir+dlChart, []byte("a file where the chart directory belongs"), 0600)
	logs := observeLog(t)
	record(t, func(c command, n int) (runResult, error) {
		return runResult{Stdout: `{"properties":[{"key":"CUSTOM_VALUES","value":"a: 1\n"}]}`}, nil
	})
	present, err := resolveCustomValuesFromHub(dir, rd)
	if present || err == nil {
		t.Fatalf("%v %v", present, err)
	}
	if lines := logs.FilterMessage("Writing CUSTOM_VALUES to: " + dir + dlChart + "/" + CustomValuesFile).All(); len(lines) != 1 || lines[0].Level != zapcore.DebugLevel {
		t.Errorf("the line of the write is %v", logs.All())
	}
	for _, l := range logs.All() {
		if strings.HasPrefix(l.Message, "Wrote ") {
			t.Errorf("the line %q says the file was written", l.Message)
		}
	}
}

func TestAnObsoleteDeploymentWithoutARecordLogsNoReadErrorAndTheDirectoryOutlivesTheCommands(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	dir := "workspace/" + obsoleteKey + "/"
	os.MkdirAll(dir, 0700)
	logs := observeLog(t)
	record(t, nil)
	DeleteObsoleteDeployment(obsoleteWebShop(t), ReleaseOwners{})
	if len(logs.FilterLevelExact(zapcore.ErrorLevel).All()) != 0 {
		t.Errorf("an error was logged: %v", logs.All())
	}
	if exists(dir) {
		t.Error("the directory is still there")
	}

	os.MkdirAll(dir, 0700)
	os.WriteFile(dir+RecordedDeloyedData, []byte(webShopRecord(obsoleteChart)), 0600)
	var after []bool
	record(t, func(c command, n int) (runResult, error) {
		after = append(after, exists(dir))
		return runResult{}, nil
	})
	DeleteObsoleteDeployment(obsoleteWebShop(t), ReleaseOwners{})
	if len(after) != 4 {
		t.Fatalf("%d commands ran", len(after))
	}
	for i, there := range after {
		if !there {
			t.Errorf("the directory was gone when command %d ran", i)
		}
	}
	if exists(dir) {
		t.Error("the directory is still there at the end")
	}
}

func TestAWorkspaceDirectoryWhoseParentIsNotThereIsLeftAloneWithoutAPanicOrALine(t *testing.T) {
	logs := observeLog(t)
	base := t.TempDir()
	os.WriteFile(base+"/file", []byte("x"), 0600)
	for _, p := range []string{base + "/none/ns---x/", base + "/file/ns---x/", base + "/none/", "none/", "ns---x"} {
		reportPanic(t, "RemoveDeploymentDirectory", func() { RemoveDeploymentDirectory(p) })
	}
	if len(logs.All()) != 0 {
		t.Errorf("lines were logged: %v", logs.All())
	}
	if !exists(base + "/file") {
		t.Error("the file went")
	}
}

// A file far over the limit is not read into memory: the read stops one byte
// over the limit and refuses. The file is sparse, so the test needs no disk.
func TestAFileOverTheLimitIsRefusedWithoutReadingItIntoMemory(t *testing.T) {
	dir, d := storedIn(t, nil)
	const size = 256 << 20
	f, err := os.Create(dir + "big")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		f.Close()
		t.Skip("no sparse files here")
	}
	f.Close()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, rerr := d.readFile("big", 100)
	runtime.ReadMemStats(&after)
	if rerr == nil || !errors.Is(rerr, errTooLarge) {
		t.Errorf("the error is %v", rerr)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 8<<20 {
		t.Errorf("the read allocated %d bytes for a limit of 100", got)
	}
	// at the limit and one over, with a size that is not a power of two
	for _, n := range []int{99, 100, 101} {
		os.WriteFile(dir+"small", make([]byte, n), 0600)
		data, err := d.readFile("small", 100)
		if (err == nil) != (n <= 100) || err != nil && !errors.Is(err, errTooLarge) || err == nil && len(data) != n {
			t.Errorf("%d bytes: %d %v", n, len(data), err)
		}
	}
}

func TestTheVersionOfAChartIsRecordedQuietlyAndAFailureIsOneLineWithItsText(t *testing.T) {
	notRoot(t)
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	dir, _ := storedIn(t, nil)
	logs := observeLog(t)
	RecordHelmChartVersion(dir, rd)
	if got := readFile(t, dir+LastVersionFile); got != dlVersion+"\n" {
		t.Errorf("the file holds %q", got)
	}
	if len(logs.All()) != 0 {
		t.Errorf("lines were logged: %v", logs.All())
	}
	os.Remove(dir + LastVersionFile)
	os.Chmod(dir, 0500)
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	RecordHelmChartVersion(dir, rd)
	lines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(lines) != 1 || !strings.HasPrefix(lines[0].Message, "Failed to record the chart version: ") || !strings.HasSuffix(lines[0].Message, ": permission denied") {
		t.Errorf("the lines are %v", logs.All())
	}
}

func TestAValuesFileThatCannotBeReadIsNotCopiedAsAnEmptyFileAndTheFixedTextIsWrittenInstead(t *testing.T) {
	notRoot(t)
	dir, d := storedIn(t, nil)
	os.WriteFile(dir+ValuesDiff, []byte("a: 1\n"), 0600)
	os.Chmod(dir+ValuesDiff, 0)
	err := copyFile(d, ValuesDiff, "copy.yaml")
	if err == nil || !errors.Is(err, os.ErrPermission) || err.Error() != "open "+dir+ValuesDiff+": permission denied" {
		t.Errorf("the error is %v", err)
	}
	if exists(dir + "copy.yaml") {
		t.Error("a file was made from what could not be read")
	}
	if err := copyPrevValues(d); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dir+ValuesDiffPrev); got != noPrevValuesText {
		t.Errorf("the previous diff holds %q", got)
	}
	if info, _ := os.Lstat(dir + ValuesDiffPrev); info.Mode() != 0644 {
		t.Errorf("the mode is %v", info.Mode())
	}
}

// The name of the temporary file is random. With a source of randomness the
// test controls, the name is known, and whatever is planted at it (a file, a
// link to a file inside the directory, a link that points nowhere) must make
// the write fail and must not be written through.
type repeatByte byte

func (b repeatByte) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}

func TestAFileOrLinkPlantedAtTheTemporaryNameIsNeverWrittenThrough(t *testing.T) {
	old := rand.Reader
	rand.Reader = repeatByte(0xab)
	t.Cleanup(func() { rand.Reader = old })
	tmp := ".tmp-abababababababab"
	for _, c := range []struct {
		name  string
		plant func(dir string)
	}{
		{"a file", func(dir string) { os.WriteFile(dir+tmp, []byte("planted"), 0600) }},
		{"a link to a file inside", func(dir string) {
			os.WriteFile(dir+"victim", []byte("victim"), 0600)
			os.Symlink("victim", dir+tmp)
		}},
		{"a link that points nowhere", func(dir string) { os.Symlink("gone", dir+tmp) }},
		{"a directory", func(dir string) { os.Mkdir(dir+tmp, 0700) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, d := storedIn(t, nil)
			c.plant(dir)
			before := dirTreeOf(t, dir)
			err := d.writeFile("out", []byte("new content"), 0600)
			if err == nil || err.Error() != "open "+dir+"out: file exists" || !errors.Is(err, os.ErrExist) {
				t.Errorf("the error is %v", err)
			}
			if got := dirTreeOf(t, dir); strings.Join(got, ",") != strings.Join(before, ",") {
				t.Errorf("the directory was %q and is now %q", before, got)
			}
			if exists(dir+"out") || exists(dir+"gone") {
				t.Error("a file was made")
			}
			if b, _ := os.ReadFile(dir + "victim"); c.name == "a link to a file inside" && string(b) != "victim" {
				t.Errorf("the file behind the link holds %q", b)
			}
			if b, _ := os.ReadFile(dir + tmp); c.name == "a file" && string(b) != "planted" {
				t.Errorf("the planted file holds %q", b)
			}
		})
	}
	// with nothing planted the same name is used and goes again
	dir, d := storedIn(t, nil)
	for i := 0; i < 2; i++ {
		if err := d.writeFile("out", []byte("new content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := dirTreeOf(t, dir); strings.Join(got, ",") != "out" {
		t.Errorf("the directory holds %q", got)
	}
}

// A download that cannot list the deployment directory after storing the
// archive fails with that error, and the archive it stored has its mode.
func TestADownloadThatCannotListTheDirectoryAfterTheRenameFailsAndTheStoredArchiveHasItsMode(t *testing.T) {
	notRoot(t)
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	dir, _ := storedIn(t, nil)
	os.WriteFile(dir+"old.tgz", []byte("an older archive"), 0600)
	record(t, pullTo(t, func(n int, destination string) bool {
		os.WriteFile(destination+"/c.tgz", chartArchiveOf(t, dlChart), 0644)
		// From here the directory can be entered and written, not read.
		os.Chmod(dir, 0300)
		return true
	}))
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	err := downloadHelmChart(dir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	os.Chmod(dir, 0700)
	if err == nil || !errors.Is(err, os.ErrPermission) || !strings.HasPrefix(err.Error(), "openat ") {
		t.Errorf("the error is %v", err)
	}
	info, serr := os.Lstat(dir + dlChart + ".tgz")
	if serr != nil || info.Mode() != 0600 {
		t.Errorf("the stored archive is %v (%v)", info, serr)
	}
	if !exists(dir + "old.tgz") {
		t.Error("the older archive was removed although the listing failed")
	}
	if exists(dir + dlChart + "/Chart.yaml") {
		t.Error("the chart was unpacked after the failure")
	}
}
