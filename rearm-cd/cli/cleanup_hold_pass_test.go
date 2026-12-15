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
package cli_test

// TPF-397 (TPF-346 child 1): the cleanup of obsolete deployments runs only in
// a pass in which no deployment failed, and a removal that waits is reported.
// Tests T-5600 to T-5608 of the design.

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const heldSentence = "held back by rearm-cd, the removal of this deployment waits. " +
	"Another deployment of this cluster failed in this pass, and rearm-cd removes nothing in a pass with a failure. " +
	"The removal runs in the first pass without a failed deployment, once the failing one is repaired on ReARM, " +
	"given the type NONE or taken off the plan."

// failing answers as the world does, except that a program for which fail says
// so fails.
func failing(w world, fail func(program, joined string) bool) func(string, []string) (string, bool) {
	return func(program string, args []string) (string, bool) {
		if fail(program, strings.Join(args, " ")) {
			return "", true
		}
		return w.answer(program, args)
	}
}

func chartPullOf(chart string) func(string, string) bool {
	return func(program, joined string) bool {
		return program == string(cli.HelmApp) && strings.HasPrefix(joined, "pull") && strings.Contains(joined, chart)
	}
}

// upgradeOf matches the install of each of the releases; the two ok entries
// have releases of their own, as one release per name is the rule.
func upgradeOf(releases ...string) func(string, string) bool {
	return func(program, joined string) bool {
		if program != string(cli.HelmApp) || !strings.HasPrefix(joined, "upgrade --install") {
			return false
		}
		for _, release := range releases {
			if strings.Contains(joined, "-- "+release+" ") {
				return true
			}
		}
		return false
	}
}

// passWithLog runs a pass with the standard error of the process in a file, as
// the controller's logger cannot be replaced, and gives the recorder and the
// lines it wrote.
func passWithLog(t *testing.T, answer func(string, []string) (string, bool)) (*cli.PassRecorder, []map[string]any) {
	t.Helper()
	p := cli.RecordPass(t, answer)
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	saved, err := syscall.Dup(2)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Dup3(int(f.Fd()), 2, 0); err != nil {
		syscall.Close(saved)
		t.Fatal(err)
	}
	func() {
		defer func() {
			syscall.Dup3(saved, 2, 0)
			syscall.Close(saved)
		}()
		controller.RunPass()
	}()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	var lines []map[string]any
	for _, l := range strings.Split(string(data), "\n") {
		var fields map[string]any
		if json.Unmarshal([]byte(l), &fields) == nil {
			lines = append(lines, fields)
		}
	}
	return p, lines
}

func logged(lines []map[string]any, msg string) []map[string]any {
	var found []map[string]any
	for _, l := range lines {
		if m, _ := l["msg"].(string); strings.Contains(m, msg) {
			found = append(found, l)
		}
	}
	return found
}

func namesIn(t *testing.T, line map[string]any, field string) []string {
	t.Helper()
	var names []string
	raw, _ := line[field].([]any)
	for _, n := range raw {
		names = append(names, fmt.Sprint(n))
	}
	return names
}

func holdEvents(events []cli.DeployFailure) []cli.DeployFailure {
	var held []cli.DeployFailure
	for _, e := range events {
		if e.Phase == "HELM_UNINSTALL" {
			held = append(held, e)
		}
	}
	return held
}

func holdEventOf(name string) cli.DeployFailure {
	return cli.DeployFailure{DeploymentName: name, Namespace: "ns-a", Phase: "HELM_UNINSTALL", FailureClass: "UNKNOWN", Message: heldSentence}
}

const (
	badChart = "registry.example.com/charts/bad"
	okChart  = "registry.example.com/charts/ok"
	ok2Chart = "registry.example.com/charts/ok2"
)

// holdWorld has a deployment of three entries, a directory that left the plan
// and one whose entry has the type UNINSTALL, both with records.
type holdWorld struct {
	badDownloads bool // ns-a---bad has no chart unpacked: the pass downloads it
	badType      string
	badInExport  bool
}

func (h holdWorld) build(t *testing.T) world {
	t.Helper()
	inWorkspace(t)
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	cli.WriteRecord(t, "ns-a---stop", "ns-a", "stop", "registry.example.com/charts/stop")
	if !h.badDownloads {
		installed(t, "ns-a---bad", "bad", "1.2.3")
	}
	installed(t, "ns-a---ok1", "ok", "1.2.3")
	installed(t, "ns-a---ok2", "ok2", "1.2.3")
	var entries []cli.TestEntry
	if h.badInExport {
		bad := entry("ns-a---bad", badChart)
		bad.Integration = h.badType
		entries = append(entries, bad)
	}
	stop := entry("ns-a---stop", "registry.example.com/charts/stop")
	stop.Integration = "UNINSTALL"
	entries = append(entries, entry("ns-a---ok1", okChart), entry("ns-a---ok2", ok2Chart), stop)
	return world{export: cli.ExportJSON(entries...), namespaces: "ns-a"}
}

func removals(cmds []cli.Rec) []cli.Rec {
	var found []cli.Rec
	for _, c := range cmds {
		if len(c.Args) > 0 && (c.Args[0] == "uninstall" || c.Args[0] == "delete") {
			found = append(found, c)
		}
	}
	return found
}

// T-5600
func TestAFailureAnywhereInThePassHoldsTheCleanupBack(t *testing.T) {
	w := holdWorld{badDownloads: true, badInExport: true}.build(t)
	p, lines := passWithLog(t, failing(w, chartPullOf("bad")))
	if got := removals(p.Commands()); len(got) != 0 {
		t.Fatalf("the cleanup ran: %v", got)
	}
	for _, dir := range []string{"ns-a---gone", "ns-a---stop"} {
		if !exists(t, "workspace/"+dir+"/recorded-deployed-data.json") {
			t.Errorf("the directory or the record of %s is gone", dir)
		}
	}
	warn := logged(lines, "Skipping cleanup of obsolete deployments because a deployment failed")
	if len(warn) != 1 || warn[0]["level"] != "warn" {
		t.Fatalf("warn lines: %v", warn)
	}
	if got := namesIn(t, warn[0], "failed"); len(got) != 1 || got[0] != "ns-a---bad" {
		t.Errorf("failed: %v", got)
	}
	if got := namesIn(t, warn[0], "heldBack"); strings.Join(got, ",") != "ns-a---gone,ns-a---stop" {
		t.Errorf("heldBack: %v", got)
	}
	if warn[0]["failedCount"] != float64(1) || warn[0]["heldBackCount"] != float64(2) {
		t.Errorf("counts: %v", warn[0])
	}
}

// The failure is the first of three, with later deployments that install: the
// flag is not overwritten by the last one.
func TestAFailureOfTheFirstDeploymentIsNotClearedByTheLastOne(t *testing.T) {
	// The first entry fails and two install after it.
	w := holdWorld{badDownloads: true, badInExport: true}.build(t)
	p := cli.RecordPass(t, failing(w, chartPullOf("bad")))
	controller.RunPass()
	if got := removals(p.Commands()); len(got) != 0 {
		t.Fatalf("the cleanup ran: %v", got)
	}
	if !holds(p.Commands(), cli.CmdOf(cli.HelmApp, "upgrade", "--install", "--namespace=ns-a", "--values=workspace/ns-a---ok2/install-values.yaml", "--", "ok2", "workspace/ns-a---ok2/ok2")) {
		t.Errorf("the last deployment was not installed: %v", p.Commands())
	}
}

// T-5601
func TestAFailedInstallIsAFailureOfTheDeployment(t *testing.T) {
	w := holdWorld{}.build(t)
	p, _ := passWithLog(t, failing(w, upgradeOf("ok", "ok2")))
	// Both ok entries share the release name ok; the upgrade fails for both.
	if got := removals(p.Commands()); len(got) != 0 {
		t.Fatalf("the cleanup ran: %v", got)
	}
	for _, dir := range []string{"ns-a---ok1", "ns-a---ok2"} {
		if exists(t, "workspace/"+dir+"/recorded-deployed-data.json") {
			t.Errorf("a record was written for %s", dir)
		}
		n := 0
		for _, e := range p.Events() {
			if e.DeploymentName == dir && e.Phase == "HELM_INSTALL" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%d HELM_INSTALL events for %s", n, dir)
		}
	}
}

// T-5602
func TestTheHoldEndsWhenTheFailureEnds(t *testing.T) {
	cases := []struct {
		name  string
		h     holdWorld
		fail  func(program, joined string) bool
		extra func(t *testing.T)
		gone  []string
	}{
		{name: "the failure is gone", h: holdWorld{badInExport: true}, fail: func(string, string) bool { return false },
			gone: []string{"ns-a---gone", "ns-a---stop"}},
		{name: "the failing entry carries the type NONE", h: holdWorld{badDownloads: true, badInExport: true, badType: "NONE"},
			fail: chartPullOf("bad"), gone: []string{"ns-a---gone", "ns-a---stop"}},
		{name: "the failing entry is off the export", h: holdWorld{badDownloads: true},
			fail: chartPullOf("bad"), extra: func(t *testing.T) {
				cli.WriteRecord(t, "ns-a---bad", "ns-a", "bad", badChart)
			}, gone: []string{"ns-a---gone", "ns-a---stop", "ns-a---bad"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := c.h.build(t)
			if c.extra != nil {
				c.extra(t)
			}
			p := cli.RecordPass(t, failing(w, c.fail))
			controller.RunPass()
			for _, dir := range c.gone {
				name := strings.TrimPrefix(dir, "ns-a---")
				if !holds(p.Commands(), cli.CmdOf(cli.HelmApp, "uninstall", "--namespace=ns-a", "--ignore-not-found", "--", name)) {
					t.Errorf("%s was not uninstalled: %v", dir, p.Commands())
				}
				if exists(t, "workspace/"+dir) {
					t.Errorf("%s was not removed", dir)
				}
			}
		})
	}
}

// T-5603
func TestARefusedEcrNameOfTheLastEntryDoesNotHoldTheCleanupBack(t *testing.T) {
	cleanupWorld(t)
	installed(t, "ns-a---ok", "ok", "1.2.3")
	group, e := r2EcrEntry(53)
	w := world{export: cli.ExportJSON(entry("ns-a---ok", okChart), e), delsecrets: refusedEcr, namespaces: "ns-a",
		byDigest: map[string]string{"sha256:" + cli.DigestOfGoodChart("ok"): noCredsAnswer}}
	p, lines := passWithLog(t, w.answer)
	if !holds(p.Commands(), uninstallGone) || exists(t, "workspace/ns-a---gone") {
		t.Errorf("the cleanup did not run: %v", p.Commands())
	}
	refusals := 0
	for _, ev := range p.Events() {
		if ev.DeploymentName == group && ev.Phase == "SECRETS" && strings.Contains(ev.Message, "rule NAME") {
			refusals++
		}
	}
	if refusals != 1 {
		t.Errorf("%d refusal events: %+v", refusals, p.Events())
	}
	if got := logged(lines, "Skipping deployment due to error"); len(got) != 0 {
		t.Errorf("lines of a skipped deployment: %v", got)
	}
}

// T-5604
func TestEveryHeldBackPassReportsOneEventPerWaitingDirectory(t *testing.T) {
	w := holdWorld{badDownloads: true, badInExport: true}.build(t)
	var first []cli.DeployFailure
	for i := 0; i < 2; i++ {
		p := cli.RecordPass(t, failing(w, chartPullOf("bad")))
		controller.RunPass()
		held := holdEvents(p.Events())
		want := []cli.DeployFailure{holdEventOf("ns-a---gone"), holdEventOf("ns-a---stop")}
		if fmt.Sprint(held) != fmt.Sprint(want) {
			t.Fatalf("pass %d: hold events %+v", i, held)
		}
		if i == 0 {
			first = held
		} else if fmt.Sprint(first) != fmt.Sprint(held) {
			t.Errorf("the events of the two passes differ")
		}
	}
	// A pass without a failure: the cleanup runs and reports no hold.
	installed(t, "ns-a---bad", "bad", "1.2.3")
	p := pass(t, w)
	if got := holdEvents(p.Events()); len(got) != 0 {
		t.Errorf("hold events in a clean pass: %+v", got)
	}
	if exists(t, "workspace/ns-a---gone") {
		t.Error("the cleanup did not run in the clean pass")
	}
}

// T-5605
func TestTheHoldSentenceIsOneLinePlainAsciiWithoutAColonOrAnEqualsSign(t *testing.T) {
	if strings.ContainsAny(heldSentence, ":=\r\n") || len(heldSentence) > 500 {
		t.Fatalf("the sentence: %d bytes", len(heldSentence))
	}
	for _, r := range heldSentence {
		if r > 127 || r < 32 {
			t.Fatalf("not plain ASCII: %q", r)
		}
	}
	name, err := cli.ParseDirectoryName("ns-a---gone")
	if err != nil {
		t.Fatal(err)
	}
	cli.DrainDeployFailures()
	cli.RecordCleanupHeld(name)
	got := cli.DrainDeployFailures()
	if len(got) != 1 || got[0] != holdEventOf("ns-a---gone") {
		t.Errorf("buffered %+v", got)
	}
}

// T-5606
func TestAtMostFiftyWaitingDirectoriesAreReportedAndTheFailureIsStillThere(t *testing.T) {
	w := holdWorld{badInExport: true}.build(t)
	var want []string
	for i := 0; i < 60; i++ {
		name := fmt.Sprintf("ns-a---d%02d", i)
		cli.WriteRecord(t, name, "ns-a", fmt.Sprintf("d%02d", i), "registry.example.com/charts/gone")
		if i < 50 {
			want = append(want, name)
		}
	}
	p, lines := passWithLog(t, failing(w, upgradeOf("ok", "ok2")))
	held := holdEvents(p.Events())
	if len(held) != 50 {
		t.Fatalf("%d hold events", len(held))
	}
	for i, ev := range held {
		if ev.DeploymentName != want[i] {
			t.Fatalf("event %d is for %s, want %s", i, ev.DeploymentName, want[i])
		}
	}
	failures := 0
	for _, ev := range p.Events() {
		if ev.Phase == "HELM_INSTALL" {
			failures++
		}
	}
	if failures == 0 {
		t.Error("the failure of the pass is not in the report")
	}
	warn := logged(lines, "Skipping cleanup of obsolete deployments because a deployment failed")
	if len(warn) != 1 || warn[0]["heldBackCount"] != float64(62) || warn[0]["heldBackReported"] != float64(50) {
		t.Errorf("warn lines: %v", warn)
	}
	if got := namesIn(t, warn[0], "heldBack"); len(got) != 10 {
		t.Errorf("%d names in the line", len(got))
	}
}

// T-5607
func TestTheAgentsOwnDirectoryIsNeverACleanupCandidate(t *testing.T) {
	const own = "rearm-cd---rearm-cd"
	build := func(t *testing.T) world {
		inWorkspace(t)
		cli.WriteRecord(t, own, "rearm-cd", "rearm-cd", "registry.example.com/charts/rearm-cd")
		cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
		installed(t, "ns-a---ok1", "ok", "1.2.3")
		return world{export: cli.ExportJSON(entry("ns-a---ok1", okChart)), namespaces: "ns-a"}
	}
	t.Run("no failure", func(t *testing.T) {
		w := build(t)
		p, lines := passWithLog(t, w.answer)
		if !holds(p.Commands(), uninstallGone) {
			t.Errorf("the other directory was not cleaned: %v", p.Commands())
		}
		if got := naming(p.Commands(), "uninstall"); len(got) != 1 {
			t.Errorf("uninstalls: %v", got)
		}
		if !exists(t, "workspace/"+own+"/recorded-deployed-data.json") {
			t.Error("the own directory was removed")
		}
		if got := logged(lines, "own directory kept"); len(got) != 1 || got[0]["level"] != "info" {
			t.Errorf("info lines: %v", got)
		}
	})
	t.Run("a failing entry", func(t *testing.T) {
		w := build(t)
		p, _ := passWithLog(t, failing(w, upgradeOf("ok", "ok2")))
		for _, ev := range holdEvents(p.Events()) {
			if ev.DeploymentName == own {
				t.Errorf("a hold event for the own directory: %+v", ev)
			}
		}
		if got := holdEvents(p.Events()); len(got) != 1 || got[0].DeploymentName != "ns-a---gone" {
			t.Errorf("hold events: %+v", got)
		}
	})
}

// T-5608
func TestAnExportWithNoEntryThatPassedRemovesNothing(t *testing.T) {
	for name, export := range map[string]string{
		"every entry refused": cli.ExportJSON(refusedVersion("ns-a---shop")),
		"an empty export":     cli.ExportJSON(),
	} {
		t.Run(name, func(t *testing.T) {
			cleanupWorld(t)
			p, lines := passWithLog(t, world{export: export, namespaces: "ns-a"}.answer)
			if got := removals(p.Commands()); len(got) != 0 {
				t.Fatalf("removals: %v", got)
			}
			if !exists(t, "workspace/ns-a---gone") {
				t.Error("ns-a---gone was removed")
			}
			warn := logged(lines, "Skipping cleanup of obsolete deployments because the export holds no entry that passed")
			if len(warn) != 1 || warn[0]["level"] != "warn" || warn[0]["obsoleteDirectories"] == nil {
				t.Errorf("warn lines: %v", warn)
			}
			if got := holdEvents(p.Events()); len(got) != 0 {
				t.Errorf("hold events: %+v", got)
			}
		})
	}
}
