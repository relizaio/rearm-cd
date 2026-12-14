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

// Round 2 pins of TPF-357, package cli. A record on the volume is not trusted:
// a record that exists but cannot be opened is refused like any other bad
// record (nothing is uninstalled, the directory stays, the refusal is
// reported); a one-character app version is written into Chart.yaml; a failed
// write of last_version is logged at error level; the buffer of refusals is
// bounded as the buffer of failures is.

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const r2RecordPath = "workspace/ns-a---shop/" + RecordedDeloyedData

// r2Open is what the cleanup does first with a record that exists: it opens it.
func r2Open(path string) error {
	f, err := os.Open(path)
	if err == nil {
		f.Close()
	}
	return err
}

// r2Unreadable writes a record nobody can open (mode 0000); it reports false
// where the file opens whatever its mode (the user is root).
func r2Unreadable(t *testing.T, path string) bool {
	t.Helper()
	if err := os.WriteFile(path, []byte(goldenRecord), 0000); err != nil {
		t.Fatal(err)
	}
	return r2Open(path) != nil
}

// r2Loop makes the record a link to itself: it exists for a stat of the link
// target (the error is not "does not exist") and no open of it succeeds, for
// every user.
func r2Loop(t *testing.T, path string) bool {
	t.Helper()
	if err := os.Symlink(RecordedDeloyedData, path); err != nil {
		t.Fatal(err)
	}
	return r2Open(path) != nil
}

// r2Dir makes the record a directory: it opens, and reading it fails.
func r2Dir(t *testing.T, path string) bool {
	t.Helper()
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return true
}

// r2Empty makes the record an empty file.
func r2Empty(t *testing.T, path string) bool {
	t.Helper()
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	return true
}

func TestARecordThatCannotBeOpenedIsRefusedAndNothingIsRemoved(t *testing.T) {
	rows := []struct {
		name      string
		make      func(t *testing.T, path string) bool
		openFails bool
	}{
		{"unreadable mode", r2Unreadable, true},
		{"link to itself", r2Loop, true},
		{"a directory", r2Dir, false},
		{"empty", r2Empty, false},
	}
	for _, argo := range []bool{false, true} {
		for _, row := range rows {
			t.Run(fmt.Sprintf("argo=%v/%s", argo, row.name), func(t *testing.T) {
				withAgentState(t)
				if argo {
					argoInfo = ArgoInfo{IsArgoEnabled: true}
				}
				t.Chdir(t.TempDir())
				logs := observeLog(t)
				DrainDeployFailures()
				r := record0(t)
				if err := os.MkdirAll("workspace/ns-a---shop", 0700); err != nil {
					t.Fatal(err)
				}
				if !row.make(t, r2RecordPath) {
					// The file opens whatever its mode (root): the row has nothing to show.
					t.Log("the record opens for this user")
					return
				}
				openErr := r2Open(r2RecordPath)
				name, err := ParseDirectoryName("ns-a---shop")
				if err != nil {
					t.Fatal(err)
				}
				DeleteObsoleteDeployment(name, ReleaseOwners{})

				if cmds := r.lists(); len(cmds) != 0 {
					t.Errorf("a refused record ran commands: %v", cmds)
				}
				if _, err := os.Lstat("workspace/ns-a---shop"); err != nil {
					t.Errorf("the directory is gone: %v", err)
				}
				want := DeployFailure{DeploymentName: "ns-a---shop", Namespace: "ns-a", Phase: "HELM_UNINSTALL", FailureClass: "UNKNOWN", Message: pinSentence("rule", "RECORD")}
				if events := DrainDeployFailures(); len(events) != 1 || events[0] != want {
					t.Errorf("events %+v, want one %+v", events, want)
				}
				var refused, readErrors []observer.LoggedEntry
				for _, e := range logs.All() {
					if e.Message == "record refused" {
						refused = append(refused, e)
					}
					if strings.HasPrefix(e.Message, "Failed to read the record of an obsolete deployment") {
						readErrors = append(readErrors, e)
					}
				}
				if len(refused) != 1 || refused[0].Level != zapcore.WarnLevel || len(refused[0].Context) != 1 || refused[0].Context[0].String != "ns-a---shop" {
					t.Errorf("the record refused lines: %+v", refused)
				}
				if row.openFails {
					wantText := "Failed to read the record of an obsolete deployment: " + openErr.Error()
					if len(readErrors) != 1 || readErrors[0].Level != zapcore.ErrorLevel || readErrors[0].Message != wantText {
						t.Errorf("the read error lines: %+v, want one at error level with %q", readErrors, wantText)
					}
				} else if len(readErrors) != 0 {
					t.Errorf("a record that opens logged a read error: %+v", readErrors)
				}
			})
		}
	}
}

func TestAGoodRecordIsUsedAndItsDirectoryRemoved(t *testing.T) {
	cmds, events, _, lines := pinCleanup(t, false, goldenRecord)
	if len(events) != 0 || lines != 0 || !sameCommands(cmds, pinHelmCommands("shop")) {
		t.Errorf("commands %v events %+v lines %d", cmds, events, lines)
	}
	if _, err := os.Stat("workspace/ns-a---shop"); err == nil {
		t.Error("the directory of a deployment with a good record is kept")
	}
}

func TestAnAppVersionOfAnyAllowedLengthIsWrittenIntoTheChart(t *testing.T) {
	for _, version := range []string{"7", "ab", "2.0.1", strings.Repeat("v", 128)} {
		withAgentState(t)
		record(t, nil)
		dir := t.TempDir() + "/"
		chartFile := dir + goldenChart + "/Chart.yaml"
		if err := os.MkdirAll(dir+goldenChart, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(chartFile, []byte("name: shop\nappVersion: 0.0.1\nversion: 1.0.0\n"), 0600); err != nil {
			t.Fatal(err)
		}
		rd := goldenDeployment()
		rd.AppVersion = uncheckedAppVersion(version)
		if err := SetHelmChartAppVersion(dir, rd); err != nil {
			t.Fatalf("%q: %v", version, err)
		}
		got, err := os.ReadFile(chartFile)
		if want := "name: shop\nappVersion: \"" + version + "\"\nversion: 1.0.0\n"; err != nil || string(got) != want {
			t.Errorf("app version %q: the chart is %q, want %q", version, got, want)
		}
	}
}

func TestAFailedWriteOfLastVersionIsLoggedAtErrorLevelAndAGoodOneIsNot(t *testing.T) {
	withAgentState(t)
	logs := observeLog(t)
	failures := func() []observer.LoggedEntry {
		var found []observer.LoggedEntry
		for _, e := range logs.All() {
			if strings.HasPrefix(e.Message, "Failed to record the chart version") {
				found = append(found, e)
			}
		}
		return found
	}
	rd := goldenDeployment()
	good := t.TempDir() + "/"
	RecordHelmChartVersion(good, rd)
	if found := failures(); len(found) != 0 {
		t.Errorf("a good write logged %+v", found)
	}
	if got, err := os.ReadFile(good + LastVersionFile); err != nil || string(got) != goldenVersion+"\n" {
		t.Errorf("last_version is %q (%v)", got, err)
	}
	missing := t.TempDir() + "/no-such-directory/"
	cause := writeLastVersionAt(missing+LastVersionFile, goldenVersion)
	if cause == nil {
		t.Fatal("a write into a directory that does not exist worked")
	}
	RecordHelmChartVersion(missing, rd)
	found := failures()
	wantText := "Failed to record the chart version: " + cause.Error()
	if len(found) != 1 || found[0].Level != zapcore.ErrorLevel || found[0].Message != wantText {
		t.Errorf("a failed write logged %+v, want one error line %q", found, wantText)
	}
}

func r2Keys(events []DeployFailure) []string {
	keys := make([]string, len(events))
	for i, e := range events {
		keys[i] = e.DeploymentName
	}
	return keys
}

func TestTheBufferOfRefusalsKeepsTheNewestTwoHundredAndOnlyThose(t *testing.T) {
	for _, n := range []int{maxBufferedFailures - 1, maxBufferedFailures, maxBufferedFailures + 1, maxBufferedFailures + 5} {
		DrainDeployFailures()
		for i := 0; i < n; i++ {
			RecordRefusal(fmt.Sprintf("ns-a---k%d", i), "ns-a", PhaseSecrets, []Rule{RuleName})
		}
		got := r2Keys(DrainDeployFailures())
		kept := n
		if kept > maxBufferedFailures {
			kept = maxBufferedFailures
		}
		if len(got) != kept {
			t.Errorf("%d refusals: %d reports kept, want %d", n, len(got), kept)
			continue
		}
		first := n - kept
		if got[0] != fmt.Sprintf("ns-a---k%d", first) || got[len(got)-1] != fmt.Sprintf("ns-a---k%d", n-1) {
			t.Errorf("%d refusals: kept %s .. %s, want k%d .. k%d", n, got[0], got[len(got)-1], first, n-1)
		}
	}
	if maxBufferedFailures != 200 {
		t.Errorf("the bound is %d", maxBufferedFailures)
	}
}

func TestRefusalsAndFailuresShareOneBoundedBufferOldestFirst(t *testing.T) {
	DrainDeployFailures()
	for i := 0; i < 150; i++ {
		RecordDeployFailure(fmt.Sprintf("ns-a---f%d", i), "ns-a", PhaseHelmInstall, fmt.Errorf("failed %d", i))
	}
	for i := 0; i < 100; i++ {
		RecordRefusal(fmt.Sprintf("ns-a---r%d", i), "ns-a", PhaseSecrets, []Rule{RuleName})
	}
	got := r2Keys(DrainDeployFailures())
	if len(got) != 200 || got[0] != "ns-a---f50" || got[99] != "ns-a---f149" || got[100] != "ns-a---r0" || got[199] != "ns-a---r99" {
		t.Errorf("%d reports, first %q, last %q: %v", len(got), got[0], got[len(got)-1], got)
	}
}

func TestTheStartupRefusalIsAlsoWrittenAsOneErrorLineWithoutTheValue(t *testing.T) {
	const want = "rearm-cd stops: MY_NAMESPACE is not a Kubernetes namespace name (rule NAMESPACE)"
	bad := "Bad_NS"
	code, stderr := pinStart(t, &bad)
	if code == 0 {
		t.Fatal("the agent started")
	}
	var found []map[string]any
	for _, l := range strings.Split(stderr, "\n") {
		var fields map[string]any
		if strings.HasPrefix(l, "{") && json.Unmarshal([]byte(l), &fields) == nil && fields["msg"] == want {
			found = append(found, fields)
		}
	}
	if len(found) != 1 || found[0]["level"] != "error" {
		t.Errorf("the log lines that hold the refusal: %v", found)
	}
}
