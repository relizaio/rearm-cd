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

// Mutation pins of TPF-397: every step of a deployment holds the cleanup back
// when it fails, the failed and the waiting names are all listed, the
// directories are walked in name order, only the agent's own directory is
// kept, and the hold events keep to the one bounded buffer.

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

// bigChartYaml is an archive of the chart shop whose Chart.yaml is over the
// size limit of the helper.
func bigChartYaml(t *testing.T) []byte {
	return cli.ChartArchiveWithChartYaml(t, "shop", strings.Repeat("x", 5<<20))
}

// Each step of a deployment that can fail, alone in its pass: the failure is
// reported in its phase, the other directory waits and is reported after it.
func TestEveryFailedStepHoldsTheCleanupBack(t *testing.T) {
	const group = "ns-a---shop"
	command := func(program, start, without string) func(string, string) bool {
		return func(p, joined string) bool {
			return p == program && strings.HasPrefix(joined, start) && (without == "" || !strings.Contains(joined, without))
		}
	}
	rearm := string(cli.RearmCliApp)
	cases := []struct {
		name  string
		phase string
		entry func(*cli.TestEntry)
		block func(t *testing.T)
		fail  func(program, joined string) bool
	}{
		{name: "the registry login of the hub", phase: "SECRETS",
			entry: func(e *cli.TestEntry) { e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256 },
			fail:  command(rearm, "devops delsecrets", "")},
		{name: "keeping the previous values", phase: "VALUES_MERGE", block: func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root removes a file of a directory without the write mode")
			}
			locked := "workspace/" + group + "/values-diff-prev.yaml/locked"
			if err := os.MkdirAll(locked+"/kept", 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(locked, 0500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(locked, 0700) })
		}},
		{name: "the values merge", phase: "VALUES_MERGE", fail: command(rearm, "devops helmvalues", "")},
		{name: "the tag replace for the diff", phase: "TAG_REPLACE",
			fail: func(p, joined string) bool { return p == rearm && strings.Contains(joined, "--fordiff=true") }},
		{name: "the app version of the chart", phase: "HELM_INSTALL",
			// The stored archive, named by the entry, holds a Chart.yaml over the
			// size limit of the helper, so the app version cannot be taken from
			// it. The chart directory is unpacked from that archive afresh
			// (TPF-343), so a change to the directory alone would be undone.
			entry: func(e *cli.TestEntry) {
				e.AppVersion = "9.9.9"
				e.Hash = cli.Sha256Hex(bigChartYaml(t))
			},
			block: func(t *testing.T) {
				if err := os.WriteFile("workspace/"+group+"/shop.tgz", bigChartYaml(t), 0600); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "the tag replace for the install", phase: "TAG_REPLACE",
			fail: command(rearm, "devops replacetags", "--fordiff=true")},
		{name: "the install", phase: "HELM_INSTALL", fail: upgradeOf("shop")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inWorkspace(t)
			cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
			installed(t, group, "shop", "1.2.3")
			e := entry(group, chartAddress)
			if c.entry != nil {
				c.entry(&e)
			}
			if c.block != nil {
				c.block(t)
			}
			fail := c.fail
			if fail == nil {
				fail = func(string, string) bool { return false }
			}
			w := world{export: cli.ExportJSON(e), namespaces: "ns-a"}
			p := cli.RecordPass(t, failing(w, fail))
			controller.RunPass()
			events := p.Events()
			if len(events) != 2 || events[0].DeploymentName != group || events[0].Namespace != "ns-a" || events[0].Phase != c.phase {
				t.Fatalf("events %+v", events)
			}
			if events[1] != holdEventOf("ns-a---gone") {
				t.Errorf("hold event %+v", events[1])
			}
			if got := removals(p.Commands()); len(got) != 0 {
				t.Errorf("the cleanup ran: %v", got)
			}
			if !exists(t, "workspace/ns-a---gone") {
				t.Error("ns-a---gone was removed")
			}
			if exists(t, "workspace/"+group+"/recorded-deployed-data.json") {
				t.Error("the record of the failed deployment was written")
			}
		})
	}
}

// Every failed deployment of the pass is named, in the order of the pass, and
// every waiting directory in the order of the names.
func TestEveryFailedDeploymentAndWaitingDirectoryIsNamed(t *testing.T) {
	inWorkspace(t)
	for _, chart := range []string{"z", "a"} {
		installed(t, "ns-a---"+chart+"1", chart, "1.2.3")
	}
	installed(t, "ns-a---ok1", "ok", "1.2.3")
	var waiting []string
	for i := 0; i < 8; i++ {
		name := fmt.Sprintf("ns-a---d%d", i)
		cli.WriteRecord(t, name, "ns-a", fmt.Sprintf("d%d", i), "registry.example.com/charts/gone")
		waiting = append(waiting, name)
	}
	w := world{namespaces: "ns-a", export: cli.ExportJSON(
		entry("ns-a---z1", "registry.example.com/charts/z"),
		entry("ns-a---ok1", okChart),
		entry("ns-a---a1", "registry.example.com/charts/a"))}
	p, lines := passWithLog(t, failing(w, func(program, joined string) bool {
		return upgradeOf("z")(program, joined) || upgradeOf("a")(program, joined)
	}))
	warn := logged(lines, "Skipping cleanup of obsolete deployments because a deployment failed")
	if len(warn) != 1 {
		t.Fatalf("warn lines: %v", warn)
	}
	if got := namesIn(t, warn[0], "failed"); !reflect.DeepEqual(got, []string{"ns-a---z1", "ns-a---a1"}) {
		t.Errorf("failed: %v", got)
	}
	if warn[0]["failedCount"] != float64(2) || warn[0]["heldBackCount"] != float64(8) || warn[0]["heldBackReported"] != float64(8) {
		t.Errorf("counts: %v", warn[0])
	}
	var held []string
	for _, ev := range holdEvents(p.Events()) {
		held = append(held, ev.DeploymentName)
	}
	if !reflect.DeepEqual(held, waiting) {
		t.Errorf("hold events for %v", held)
	}
}

func TestTheCleanupTakesTheDirectoriesInTheOrderOfTheirNames(t *testing.T) {
	inWorkspace(t)
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	installed(t, "ns-a---ok1", "ok", "1.2.3")
	want := []cli.Rec{}
	for i := 0; i < 8; i++ {
		release := fmt.Sprintf("d%d", i)
		cli.WriteRecord(t, "ns-a---"+release, "ns-a", release, "registry.example.com/charts/"+release)
		want = append(want, cli.CmdOf(cli.HelmApp, "uninstall", "--namespace=ns-a", "--ignore-not-found", "--", release))
	}
	// ns-a---gone sorts after the eight.
	want = append(want, uninstallGone)
	p := pass(t, world{export: cli.ExportJSON(entry("ns-a---ok1", okChart)), namespaces: "ns-a"})
	var got []cli.Rec
	for _, c := range p.Commands() {
		if c.Program == cli.CmdOf(cli.HelmApp).Program && len(c.Args) > 0 && c.Args[0] == "uninstall" {
			got = append(got, c)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("uninstalls\n got %v\nwant %v", got, want)
	}
}

// The line of an export with no entry that passed counts the directories the
// cleanup would have taken: shop, gone and old, not the agent's own.
func TestTheLineOfAnEmptyExportCountsTheObsoleteDirectories(t *testing.T) {
	cleanupWorld(t)
	cli.WriteRecord(t, "ns-a---old", "ns-a", "old", chartAddress)
	cli.WriteRecord(t, "rearm-cd---rearm-cd", "rearm-cd", "rearm-cd", "registry.example.com/charts/rearm-cd")
	_, lines := passWithLog(t, world{export: cli.ExportJSON(), namespaces: "ns-a"}.answer)
	warn := logged(lines, "Skipping cleanup of obsolete deployments because the export holds no entry that passed")
	if len(warn) != 1 || warn[0]["obsoleteDirectories"] != float64(3) {
		t.Errorf("warn lines: %v", warn)
	}
}

func TestOnlyTheAgentsOwnDirectoryIsKept(t *testing.T) {
	others := []string{"ns-a---rearm-cd", "rearm-cd---other", "rearm-cd---rearm-cd-two"}
	inWorkspace(t)
	installed(t, "ns-a---ok1", "ok", "1.2.3")
	for _, dir := range others {
		ns, product, _ := strings.Cut(dir, "---")
		cli.WriteRecord(t, dir, ns, product, "registry.example.com/charts/gone")
	}
	pass(t, world{export: cli.ExportJSON(entry("ns-a---ok1", okChart)), namespaces: "ns-a"})
	for _, dir := range others {
		if exists(t, "workspace/"+dir) {
			t.Errorf("%s was not removed", dir)
		}
	}
}

// The hold events share the buffer of the failures: 200, the newest.
func TestAHoldEventPushesTheOldestFailureOutOfAFullBuffer(t *testing.T) {
	name, err := cli.ParseDirectoryName("ns-a---gone")
	if err != nil {
		t.Fatal(err)
	}
	cli.DrainDeployFailures()
	for i := 0; i < 200; i++ {
		cli.RecordDeployFailure(fmt.Sprintf("ns-a---f%d", i), "ns-a", cli.PhaseHelmInstall, errors.New("boom"))
	}
	cli.RecordCleanupHeld(name)
	got := cli.DrainDeployFailures()
	if len(got) != 200 {
		t.Fatalf("%d events", len(got))
	}
	if got[0].DeploymentName != "ns-a---f1" || got[199] != holdEventOf("ns-a---gone") {
		t.Errorf("first %+v last %+v", got[0], got[199])
	}
}

// Without the lock of the buffer, events of concurrent callers are lost.
func TestNoHoldEventIsLostWhenManyAreRecordedAtOnce(t *testing.T) {
	name, err := cli.ParseDirectoryName("ns-a---gone")
	if err != nil {
		t.Fatal(err)
	}
	cli.DrainDeployFailures()
	for round := 0; round < 200; round++ {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for j := 0; j < 25; j++ {
					cli.RecordCleanupHeld(name)
				}
			}()
		}
		close(start)
		wg.Wait()
		if got := len(cli.DrainDeployFailures()); got != 200 {
			t.Fatalf("round %d: %d of 200 events", round, got)
		}
	}
}
