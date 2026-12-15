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

// Exports for the tests of the agent's pass, which live in package cli_test
// because they drive the controller, which imports this package. This file is
// compiled into the tests only.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zaptest/observer"
)

// Rec is one recorded command.
type Rec = rec

// TestEntry is one deployment of a test export.
type TestEntry = testEntry

// ExportJSON writes a test export.
var ExportJSON = exportJSON

// GoldenEntry is the golden deployment as an entry of the export.
var GoldenEntry = goldenEntry

// WithAgentState sets the agent's namespaces and modes for one test.
var WithAgentState = withAgentState

// ObserveLog replaces the agent's logger with an observer for one test.
func ObserveLog(t *testing.T) *observer.ObservedLogs { return observeLog(t) }

// PassRecorder records the commands of a pass and the events it reports.
type PassRecorder struct {
	r       *recorder
	events  []DeployFailure
	watched []string
}

// RecordPass replaces the runner for one test. answer gives a command's
// output by its program and arguments, and whether it failed.
func RecordPass(t *testing.T, answer func(program string, args []string) (string, bool)) *PassRecorder {
	t.Helper()
	return RecordPassErr(t, func(program string, args []string) (string, string, bool) {
		out, failed := answer(program, args)
		return out, "", failed
	})
}

// RecordPassErr is RecordPass with the standard error of a command that
// fails: answer gives the output, the standard error and whether it failed.
func RecordPassErr(t *testing.T, answer func(program string, args []string) (string, string, bool)) *PassRecorder {
	t.Helper()
	DrainDeployFailures()
	sealingCertificateJustChecked(t)
	p := &PassRecorder{}
	p.r = record(t, func(c command, _ int) (runResult, error) {
		for _, a := range c.args {
			if path, ok := strings.CutPrefix(a, "--eventsfile="); ok {
				var events []DeployFailure
				data, err := os.ReadFile(path)
				if err != nil || json.Unmarshal(data, &events) != nil {
					t.Errorf("unreadable events file %s", path)
				}
				p.events = append(p.events, events...)
			}
		}
		if c.program == HelmApp && len(c.args) > 2 && c.args[0] == "upgrade" && c.args[len(c.args)-2] == watcherReleaseName {
			p.watched = append(p.watched, watcherValuesNamespace(t))
		}
		out, stderr, failed := answer(string(c.program), c.args)
		if failed {
			return failWith(out, stderr)
		}
		return runResult{Stdout: out}, nil
	})
	return p
}

// WatcherLists are the namespace lists of the watcher's installs, read from
// the values file as each install found it.
func (p *PassRecorder) WatcherLists() []string { return p.watched }

// watcherValuesNamespace is the namespace list of the watcher's values file.
func watcherValuesNamespace(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(watcherValuesFile)
	if err != nil {
		t.Errorf("the watcher's install found no values file: %v", err)
		return ""
	}
	var v watcherValues
	if err := json.Unmarshal(data, &v); err != nil {
		t.Errorf("the watcher's values file is no JSON: %v", err)
	}
	return v.Namespace
}

// Events are the events the recorded passes reported to ReARM.
func (p *PassRecorder) Events() []DeployFailure { return p.events }

// WriteRecord writes the record of a deployment into its directory, as the
// agent writes it after an install.
func WriteRecord(t *testing.T, name, ns, product, address string) {
	t.Helper()
	rd := uncheckedDeployment(name, ns, product, address, goldenVersion, goldenValues, goldenAppVer)
	if err := os.MkdirAll(rd.Name.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	RecordDeployedData(rd.Name.Dir(), rd)
}

// Commands are the recorded commands, without their input.
func (p *PassRecorder) Commands() []Rec { return p.r.lists() }

// Reset forgets the recorded commands.
func (p *PassRecorder) Reset() { p.r.reset() }

// CmdOf is a command as the recorder holds it.
func CmdOf(p program, args ...string) Rec { return cmdOf(p, args...) }

// ResetExportSummary forgets the counts of the last summary line, as after a
// start.
func ResetExportSummary() {
	exportCountsMu.Lock()
	lastExportCounts = nil
	exportCountsMu.Unlock()
}

// WithArgo runs a test in Argo CD mode, with Argo CD in the namespace argocd.
// WithAgentState restores the mode after the test.
func WithArgo(t *testing.T) {
	t.Helper()
	argoInfo = ArgoInfo{IsArgoDetected: true, IsArgoEnabled: true, ArgoNamespace: "argocd"}
}

// GoodChartArchive is a good archive of a chart, as bytes.
func GoodChartArchive(t testing.TB, chart string) []byte { return goodArchive(t, chart) }

// ResetChartWalks forgets which chart directories were walked or unpacked by
// this process.
func ResetChartWalks() { resetWalkedCharts() }

func resetWalkedCharts() {
	walkedMu.Lock()
	walkedCharts = map[string]bool{}
	walkedMu.Unlock()
}

// LinkChartArchive is an archive of a chart that holds a symbolic link.
func LinkChartArchive(t testing.TB, chart string) []byte {
	return buildArchive(t,
		tarEntry{name: chart + "/Chart.yaml", body: "name: " + chart + "\n"},
		tarEntry{name: chart + "/link", typeflag: 50, link: "/etc/passwd"}, // tar.TypeSymlink
	)
}
