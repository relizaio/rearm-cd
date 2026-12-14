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

// TPF-359 mutation round: the cleanup of an obsolete deployment, its record,
// the custom values and the output paths of the programs, with a chart whose
// name is not the product's.

import (
	"errors"
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

const (
	obsoleteKey   = "ns-a---web-shop"
	obsoleteChart = "my.chart-2"
)

func obsoleteWebShop(t *testing.T) DeploymentName {
	t.Helper()
	name, err := ParseDirectoryName(obsoleteKey)
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func webShopRecord(chart string) string {
	return strings.NewReplacer("ns-a---shop", obsoleteKey, "registry.example.com/charts/shop", "registry.example.com/charts/"+chart, `"Product":"shop"`, `"Product":"web-shop"`).Replace(goldenRecord)
}

func TestAGoodRecordIsUninstalledByItsChartPartAndItsNamesAndTheDirectoryGoes(t *testing.T) {
	for _, argo := range []bool{false, true} {
		withAgentState(t)
		argoInfo = ArgoInfo{IsArgoEnabled: argo}
		t.Chdir(t.TempDir())
		r := record(t, nil)
		writeFile(t, "workspace/"+obsoleteKey+"/"+RecordedDeloyedData, webShopRecord(obsoleteChart))
		os.WriteFile("workspace/"+obsoleteKey+"/other", []byte("x"), 0600)
		DeleteObsoleteDeployment(obsoleteWebShop(t), ReleaseOwners{})
		var first rec
		if argo {
			first = cmdOf(KubectlApp, "delete", "application", "--selector=reliza.io/type=cdresource,reliza.io/name="+obsoleteKey, "--namespace=rearm-cd")
		} else {
			first = cmdOf(HelmApp, "uninstall", "--namespace=ns-a", "--ignore-not-found", "--", obsoleteChart)
		}
		assertCommands(t, r, first,
			cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource,reliza.io/name="+obsoleteKey, "--namespace=rearm-cd"),
			cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource,reliza.io/name=ecr-"+obsoleteKey, "--namespace=rearm-cd"),
			cmdOf(KubectlApp, "delete", "secret", "--selector=reliza.io/type=cdresource,reliza.io/name="+obsoleteKey, "--namespace=rearm-cd"),
		)
		if exists("workspace/" + obsoleteKey) {
			t.Errorf("argo %v: the directory is still there", argo)
		}
	}
}

func TestADirectoryThatIsALinkIsLeftAndNothingRuns(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	outside := t.TempDir()
	os.WriteFile(outside+"/"+RecordedDeloyedData, []byte(webShopRecord(obsoleteChart)), 0600)
	os.MkdirAll("workspace", 0700)
	os.Symlink(outside, "workspace/"+obsoleteKey)
	logs := observeLog(t)
	DrainDeployFailures()
	r := record(t, nil)
	DeleteObsoleteDeployment(obsoleteWebShop(t), ReleaseOwners{})
	assertCommands(t, r)
	if _, err := os.Lstat("workspace/" + obsoleteKey); err != nil {
		t.Errorf("the link went: %v", err)
	}
	if !exists(outside + "/" + RecordedDeloyedData) {
		t.Error("the record outside went")
	}
	lines := logs.FilterLevelExact(zapcore.WarnLevel).All()
	if len(lines) != 1 || lines[0].Message != "obsolete deployment directory is not usable" || lines[0].ContextMap()["key"] != obsoleteKey {
		t.Errorf("the warning lines are %v", lines)
	}
	if events := DrainDeployFailures(); len(events) != 0 {
		t.Errorf("events: %+v", events)
	}
}

func TestADirectoryWithoutARecordIsRemovedWithOneWarningAndOnlyItsRepositoryObjectsAreDeleted(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	writeFile(t, "workspace/"+obsoleteKey+"/other", "x")
	logs := observeLog(t)
	DrainDeployFailures()
	r := record(t, nil)
	DeleteObsoleteDeployment(obsoleteWebShop(t), ReleaseOwners{})
	assertCommands(t, r,
		cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource,reliza.io/name="+obsoleteKey, "--namespace=rearm-cd"),
		cmdOf(KubectlApp, "delete", "sealedsecret", "--selector=reliza.io/type=cdresource,reliza.io/name=ecr-"+obsoleteKey, "--namespace=rearm-cd"),
		cmdOf(KubectlApp, "delete", "secret", "--selector=reliza.io/type=cdresource,reliza.io/name="+obsoleteKey, "--namespace=rearm-cd"),
	)
	if exists("workspace/" + obsoleteKey) {
		t.Error("the directory is still there")
	}
	lines := logs.FilterLevelExact(zapcore.WarnLevel).All()
	if len(lines) != 1 || lines[0].Message != "Recorded deployment data not found for obsolete deployment, no release or Application is removed" ||
		lines[0].ContextMap()["path"] != "workspace/"+obsoleteKey+"/"+RecordedDeloyedData {
		t.Errorf("the warning lines are %v", lines)
	}
	if events := DrainDeployFailures(); len(events) != 0 {
		t.Errorf("events: %+v", events)
	}
}

func TestARecordThatIsNotARegularFileRefusesTheCleanupAndKeepsTheDirectory(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(dir, outside string)
		logged  bool
	}{
		"a link":      {func(dir, outside string) { os.Symlink(outside+"/rec", dir+RecordedDeloyedData) }, true},
		"a directory": {func(dir, outside string) { os.Mkdir(dir+RecordedDeloyedData, 0700) }, false},
		"a dangling link": {func(dir, outside string) {
			os.Symlink(outside+"/none", dir+RecordedDeloyedData)
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			outside := t.TempDir()
			os.WriteFile(outside+"/rec", []byte(webShopRecord(obsoleteChart)), 0600)
			dir := "workspace/" + obsoleteKey + "/"
			os.MkdirAll(dir, 0700)
			c.prepare(dir, outside)
			logs := observeLog(t)
			DrainDeployFailures()
			r := record(t, nil)
			DeleteObsoleteDeployment(obsoleteWebShop(t), ReleaseOwners{})
			assertCommands(t, r)
			if !exists(dir) {
				t.Error("the directory went")
			}
			events := DrainDeployFailures()
			if len(events) != 1 || events[0].Phase != "HELM_UNINSTALL" || events[0].DeploymentName != obsoleteKey || events[0].Namespace != "ns-a" {
				t.Errorf("events %+v", events)
			}
			readErrs := 0
			for _, l := range logs.FilterLevelExact(zapcore.ErrorLevel).All() {
				if strings.HasPrefix(l.Message, "Failed to read the record of an obsolete deployment: ") {
					readErrs++
				}
			}
			if (readErrs == 1) != c.logged || readErrs > 1 {
				t.Errorf("the read error was logged %d times, want logged=%v", readErrs, c.logged)
			}
			if len(logs.FilterMessage("record refused").All()) != 1 {
				t.Errorf("the refusal was not logged once: %v", logs.All())
			}
		})
	}
}

func TestTheRecordIsReadAtMost64KiBAndAnErrorOfTheReadIsLoggedExceptForTheTwoQuietCases(t *testing.T) {
	name := obsoleteWebShop(t)
	pad := func(n int) string {
		base := webShopRecord(obsoleteChart)
		return base[:len(base)-1] + `,"Pad":"` + strings.Repeat("a", n-len(base)-len(`,"Pad":""`)) + `"}`
	}
	for size, ok := range map[int]bool{64*1024 - 1: true, 64 * 1024: true, 64*1024 + 1: false} {
		dir, d := storedIn(t, nil)
		os.WriteFile(dir+RecordedDeloyedData, []byte(pad(size)), 0600)
		logs := observeLog(t)
		chart, got := checkedRecord(d, name)
		if got != ok || (ok && chart.String() != obsoleteChart) {
			t.Errorf("%d bytes: %q %v", size, chart.String(), got)
		}
		if len(logs.FilterLevelExact(zapcore.ErrorLevel).All()) != 0 {
			t.Errorf("%d bytes: an error was logged: %v", size, logs.All())
		}
	}
	dir, d := storedIn(t, nil)
	logs := observeLog(t)
	if _, ok := checkedRecord(d, name); ok {
		t.Error("a missing record was accepted")
	}
	lines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(lines) != 1 || lines[0].Message != "Failed to read the record of an obsolete deployment: open "+dir+RecordedDeloyedData+": no such file or directory" {
		t.Errorf("the lines are %v", lines)
	}
	if got := errors.Is(errTooLarge, errNotRegular); got {
		t.Error("the two errors are one")
	}
}

func TestACustomValuesTextIsWrittenAsABytesFileInTheChartDirectoryAndTheCountIsInBytes(t *testing.T) {
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	custom := "name: caf\xc3\xa9\n"
	for _, mask := range []int{0, 022, 077} {
		withUmask(t, mask)
		dir, _ := storedIn(t, nil)
		os.MkdirAll(dir+dlChart, 0700)
		outside := t.TempDir()
		os.WriteFile(outside+"/keep", []byte("k"), 0600)
		os.Symlink(outside+"/keep", dir+dlChart+"/"+CustomValuesFile)
		logs := observeLog(t)
		record(t, func(c command, n int) (runResult, error) {
			return runResult{Stdout: `{"properties":[{"key":"CUSTOM_VALUES","value":"name: caf\u00e9\n"}]}`}, nil
		})
		present, err := resolveCustomValuesFromHub(dir, rd)
		if err != nil || !present {
			t.Fatalf("%v %v", present, err)
		}
		if got := readFile(t, dir+dlChart+"/"+CustomValuesFile); got != custom {
			t.Errorf("the file holds %q", got)
		}
		if info, err := os.Lstat(dir + dlChart + "/" + CustomValuesFile); err != nil || info.Mode() != 0644 {
			t.Errorf("umask %o: the file is %v (%v), want 0644", mask, info, err)
		}
		if got := readFile(t, outside+"/keep"); got != "k" {
			t.Errorf("what the link pointed to holds %q", got)
		}
		wrote := logs.FilterMessage("Wrote 12 bytes to custom-values.yaml").All()
		if len(wrote) != 1 || wrote[0].Level != zapcore.DebugLevel {
			t.Errorf("the count line: %v", logs.All())
		}
	}
}

func TestCustomValuesThatCannotBeWrittenAreAnErrorWithTheDirectoryAndTheName(t *testing.T) {
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	answer := func(c command, n int) (runResult, error) {
		return runResult{Stdout: `{"properties":[{"key":"CUSTOM_VALUES","value":"a: 1\n"}]}`}, nil
	}
	record(t, answer)
	dir, _ := storedIn(t, nil)
	present, err := resolveCustomValuesFromHub(dir, rd)
	want := "write custom values to " + dir + dlChart + "/" + CustomValuesFile + ": open " + dir + dlChart + "/" + CustomValuesFile + ": no such file or directory"
	if present || err == nil || err.Error() != want {
		t.Errorf("a missing chart directory: %v %v, want %q", present, err, want)
	}
	base := t.TempDir()
	os.Symlink(t.TempDir(), base+"/ns-a---web-shop")
	present, err = resolveCustomValuesFromHub(base+"/ns-a---web-shop/", rd)
	if present || err == nil || !strings.HasPrefix(err.Error(), "open the deployment directory "+base+"/ns-a---web-shop/: ") {
		t.Errorf("a link as the directory: %v %v", present, err)
	}
	// nothing to write: the directory is not opened
	record(t, func(c command, n int) (runResult, error) {
		return runResult{Stdout: `{"properties":[{"key":"CUSTOM_VALUES","value":""}]}`}, nil
	})
	if present, err := resolveCustomValuesFromHub(base+"/missing/", rd); present || err != nil {
		t.Errorf("an empty value: %v %v", present, err)
	}
}

func TestEachProgramOutputPathIsClearedBeforeItsProgramAndAFailureHasItsOwnPhase(t *testing.T) {
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	base := t.TempDir()
	outside := t.TempDir()
	os.Symlink(outside, base+"/ns-a---web-shop")
	link := base + "/ns-a---web-shop/"
	record(t, func(c command, n int) (runResult, error) { return runResult{Stdout: `{"properties":[]}`}, nil })
	var pe *PhaseError
	err := MergeHelmValues(link, rd)
	if !errors.As(err, &pe) || pe.Phase != PhaseValuesMerge || !strings.Contains(err.Error(), "is not a real directory") {
		t.Errorf("the merge: %#v", err)
	}
	err = ReplaceTagsForInstall(link, "ns-a")
	if !errors.As(err, &pe) || pe.Phase != PhaseTagReplace || !strings.Contains(err.Error(), "is not a real directory") {
		t.Errorf("the install replace: %#v", err)
	}
	err = ReplaceTagsForDiff(link, "ns-a")
	if err == nil || errors.As(err, &pe) || !strings.Contains(err.Error(), "is not a real directory") {
		t.Errorf("the diff replace: %#v", err)
	}
	if got := dirTreeOf(t, outside); len(got) != 0 {
		t.Errorf("something was made through the link: %q", got)
	}
}
