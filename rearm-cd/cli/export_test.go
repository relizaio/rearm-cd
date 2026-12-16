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
	"sync"
	"testing"
	"time"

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
	cluster *fakeCluster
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
		// The objects of the agent live in the recorder's cluster, unless the
		// test's answer gives an output of its own.
		return runResult{Stdout: out}, nil
	})
	// One cluster per test: the passes of a test read what earlier passes
	// wrote, as passes over one cluster do.
	p.r.cluster = clusterOf(t)
	p.cluster = p.r.cluster
	return p
}

// testClusters holds the cluster of each test that records passes.
var testClusters sync.Map

func clusterOf(t *testing.T) *fakeCluster {
	if v, ok := testClusters.Load(t); ok {
		return v.(*fakeCluster)
	}
	fc := newFakeCluster(t)
	testClusters.Store(t, fc)
	t.Cleanup(func() { testClusters.Delete(t) })
	return fc
}

// Cluster is the cluster of the tests that the pass reads and writes.
func (p *PassRecorder) Cluster() *FakeCluster { return p.cluster }

// FakeCluster is the cluster of the tests (owned_rig_test.go).
type FakeCluster = fakeCluster

// Put puts an object, given as JSON, into the cluster.
func (fc *fakeCluster) Put(resource, namespace, name, text string) {
	fc.put(resource, namespace, name, text)
}

// Get is an object of the cluster, or nil.
func (fc *fakeCluster) Get(resource, namespace, name string) map[string]any {
	return fc.get(resource, namespace, name)
}

// Remove takes an object out of the cluster.
func (fc *fakeCluster) Remove(resource, namespace, name string) { fc.remove(resource, namespace, name) }

// Writes are the writes of one verb: create, replace or apply.
func (fc *fakeCluster) Writes(verb string) []ClusterWrite { return fc.writesOf(verb) }

// ClusterWrite is one write the cluster received.
type ClusterWrite = clusterWrite

// SetUnsealed sets the data the controller puts into the Secrets it makes.
func (fc *fakeCluster) SetUnsealed(data map[string]string) { fc.unsealed = data }

// SetUnsealedFor sets the data the controller puts into the Secret of one name.
func (fc *fakeCluster) SetUnsealedFor(name string, data map[string]string) {
	if fc.unsealedByName == nil {
		fc.unsealedByName = map[string]map[string]string{}
	}
	fc.unsealedByName[name] = data
}

// SetControllerOff makes the controller make no Secret and write no status.
func (fc *fakeCluster) SetControllerOff(off bool) { fc.controllerOff = off }

// SetSpecRule makes the cluster keep the generation of a replace with an
// equal spec, and its controller act only on a create or a change of spec.
func (fc *fakeCluster) SetSpecRule(on bool) { fc.specRule = on }

// ResetObjectState forgets the counts of the objects, as after a start, and
// sets the adoption setting for one test.
func ResetObjectState(t *testing.T, mode AdoptionMode) {
	t.Helper()
	// A new workspace stands beside a new cluster.
	testClusters.Delete(t)
	origAdopt := AdoptObjects
	AdoptObjects = mode
	objectCountsMu.Lock()
	passObjectCounts, lastObjectCounts = objectCounts{}, nil
	objectCountsMu.Unlock()
	t.Cleanup(func() { AdoptObjects = origAdopt })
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

// IsWatcherPull tells whether a recorded command is the pull of the watcher's
// chart (TPF-371), which every install of the watcher starts with and which
// is no pull of a deployment.
func IsWatcherPull(c Rec) bool {
	if c.Program != HelmApp || len(c.Args) == 0 || c.Args[0] != "pull" {
		return false
	}
	for _, a := range c.Args {
		if a == "--destination="+watcherDestination {
			return true
		}
	}
	return false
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
	argoInfo = ArgoInfo{IsArgoEnabled: true, ArgoNamespace: "argocd"}
}

// GoodShopSha256 is the SHA-256 of GoodChartArchive(t, "shop"), written out.
const GoodShopSha256 = goodShopSha256

// DigestOfGoodChart is the SHA-256 of the good archive of a chart, computed by
// the test rig: the digest an entry names for the archive the pull leaves.
func DigestOfGoodChart(chart string) string { return sha256Hex(goodArchive(nil, chart)) }

// GoodChartArchive is a good archive of a chart, as bytes.
func GoodChartArchive(t testing.TB, chart string) []byte { return goodArchive(t, chart) }

// ResetChartWalks forgets which chart directories this process unpacked and
// which pulls it refused, and puts the clock back.
func ResetChartWalks() { resetChartState() }

// resetWalkedCharts is resetChartState under its earlier name.
func resetWalkedCharts() { resetChartState() }

// SetChartClock sets the clock of the ten-minute limit for one test.
func SetChartClock(t *testing.T, now func() time.Time) {
	t.Helper()
	chartMu.Lock()
	chartClock = now
	chartMu.Unlock()
	t.Cleanup(resetChartState)
}

// ResetChartRefusals empties the counts of the chart refusals of the pass.
var ResetChartRefusals = ResetChartRefusalCounts

// LinkChartArchive is an archive of a chart that holds a symbolic link.
func LinkChartArchive(t testing.TB, chart string) []byte {
	return buildArchive(t,
		tarEntry{name: chart + "/Chart.yaml", body: "name: " + chart + "\n"},
		tarEntry{name: chart + "/link", typeflag: 50, link: "/etc/passwd"}, // tar.TypeSymlink
	)
}

// ChartArchiveWithChartYaml is an archive of a chart that holds only its
// Chart.yaml with the given content.
func ChartArchiveWithChartYaml(t testing.TB, chart string, body string) []byte {
	return buildArchive(t, tarEntry{name: chart + "/Chart.yaml", body: body})
}

// Sha256Hex is the lower-case hex SHA-256 of the bytes, computed by the test rig.
func Sha256Hex(data []byte) string { return sha256Hex(data) }

// FixtureArchive is the bytes of a fixture chart of testdata/.
var FixtureArchive = fixtureArchive

// SetArchiveEntryLimit sets how many entries an archive may hold, for one test.
func SetArchiveEntryLimit(t *testing.T, n int) { limits(t, maxUnpackedBytes, n) }

// ChartArchiveOfEmptyFiles is an archive of a chart that holds n empty files.
func ChartArchiveOfEmptyFiles(t testing.TB, chart string, n int) []byte {
	var entries []tarEntry
	for i := 0; i < n; i++ {
		entries = append(entries, tarEntry{name: chart + "/f" + string(rune('a'+i))})
	}
	return buildArchive(t, entries...)
}

// StopRecorder is rig X (a recorder in place of exitProcess) for the tests of
// package cli_test.
type StopRecorder = stopRecorder

// RecordStops puts rig X in place of exitProcess for one test: each call
// notes its code and unwinds with a value IsStop knows.
func RecordStops(t *testing.T) *StopRecorder { return recordStops(t) }

// Codes are the codes exitProcess was called with.
func (x *stopRecorder) Codes() []int { return append([]int(nil), x.codes...) }

// IsStop says whether a recovered value is the unwinding of rig X.
func IsStop(v any) bool {
	_, ok := v.(stopUnwind)
	return ok
}

// StopReasons are the reasons of the lines "rearm-cd cannot start".
func StopReasons(logs *observer.ObservedLogs) []string {
	var out []string
	for _, e := range stopEntries(logs) {
		r, _ := fieldOf(e, "reason")
		out = append(out, r)
	}
	return out
}
