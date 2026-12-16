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

// Tests of whole passes of the agent: the controller reads a recorded export,
// and the commands it runs, the directories it leaves and the lines it logs
// are checked. The controller imports package cli, so these tests are outside
// it and reach its test rig through export_test.go.

import (
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const (
	agentNs      = "rearm-cd"
	chartAddress = "registry.example.com/charts/shop"
	// ecrChartAddress is the chart address of a component with ECR credentials.
	ecrChartAddress = "123456789012.dkr.ecr.us-east-1.amazonaws.com/charts/shop"
	refusedEcr      = `{"deliverableDownloadSecrets":{"login":"AWS","password":"x","type":"ECR"}}`
	noCredsAnswer   = `{"deliverableDownloadSecrets":{"type":"NOCREDS"}}`
)

// world answers the commands of a pass. Every command not named here
// succeeds with no output.
type world struct {
	export     string
	namespaces string // the listing of kubectl get namespaces; empty fails it
	delsecrets string
	// byDigest answers the request for credentials by the digest asked with
	// (sha256:<hex>), before delsecrets.
	byDigest map[string]string
}

// pull stands in for helm pull: it writes a good archive of the chart named
// by the last argument into the --destination.
func (w world) pull(args []string) {
	var destination string
	for _, a := range args {
		if d, ok := strings.CutPrefix(a, "--destination="); ok {
			destination = d
		}
	}
	chart := path.Base(args[len(args)-1])
	if destination == "" {
		return
	}
	if err := os.MkdirAll(destination, 0700); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(destination, chart+"-1.2.3.tgz"), cli.GoodChartArchive(nil, chart), 0600); err != nil {
		panic(err)
	}
}

func (w world) answer(program string, args []string) (string, bool) {
	joined := strings.Join(args, " ")
	switch {
	case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops exportinst"):
		return w.export, false
	case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops instprops"):
		return `{"properties":[]}`, false
	case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops delsecrets"):
		for _, a := range args {
			if d, ok := strings.CutPrefix(a, "--deldigest="); ok {
				if answer, set := w.byDigest[d]; set {
					return answer, false
				}
			}
		}
		if w.delsecrets == "" {
			// No answer set: the hub names no credentials for the digest.
			return noCredsAnswer, false
		}
		return w.delsecrets, false
	case program == string(cli.HelmApp) && len(args) > 0 && args[0] == "pull":
		// A pull that works: a good archive of the chart in the destination.
		w.pull(args)
		return "", false
	case program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get namespaces"):
		return w.namespaces, w.namespaces == ""
	case program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get deployment"):
		return "", true
	}
	return "", false
}

// inWorkspace runs a test in an empty directory with a workspace, as the
// agent runs in its volume.
func inWorkspace(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("workspace", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REARM_URI", "https://rearm.example.com")
	cli.WithAgentState(t)
	cli.ResetChartWalks()
	cli.ResetExportSummary()
	cli.ResetObjectState(t, cli.AdoptKnown)
}

// pass runs one pass against the world and returns the recorder.
func pass(t *testing.T, w world) *cli.PassRecorder {
	t.Helper()
	p := cli.RecordPass(t, w.answer)
	controller.RunPass()
	return p
}

// installed prepares a deployment directory as an earlier pass left it: the
// chart of the version is unpacked, so the pass does not pull it.
func installed(t *testing.T, dir, chart, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join("workspace", dir, chart), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("workspace", dir, "last_version"), []byte(version), 0644); err != nil {
		t.Fatal(err)
	}
	chartYaml := "apiVersion: v2\nname: " + chart + "\nversion: " + version + "\n"
	if err := os.WriteFile(filepath.Join("workspace", dir, chart, "Chart.yaml"), []byte(chartYaml), 0644); err != nil {
		t.Fatal(err)
	}
	// The stored archive is the one the entry names, so that nothing is pulled.
	if err := os.WriteFile(filepath.Join("workspace", dir, chart+".tgz"), cli.GoodChartArchive(t, chart), 0644); err != nil {
		t.Fatal(err)
	}
}

// entry is a deployment whose hub answer names no credentials. It names the
// SHA-256 of the archive the rig's pull leaves for its chart (TPF-343: an
// entry without a usable digest is refused before any program).
func entry(group, address string) cli.TestEntry {
	e := cli.GoldenEntry()
	e.Group, e.Address, e.HelmAppVer, e.AppVersion = group, address, "", ""
	e.HashAlg, e.Hash = "SHA-256", cli.DigestOfGoodChart(path.Base(address))
	return e
}

// refusedVersion is an entry refused for its version only.
func refusedVersion(group string) cli.TestEntry {
	e := entry(group, chartAddress)
	e.Version = "1.2.3 beta"
	return e
}

func naming(cmds []cli.Rec, text string) []cli.Rec {
	var found []cli.Rec
	for _, c := range cmds {
		for _, a := range c.Args {
			if strings.Contains(a, text) {
				found = append(found, c)
				break
			}
		}
	}
	return found
}

func holds(cmds []cli.Rec, want cli.Rec) bool {
	for _, c := range cmds {
		if reflect.DeepEqual(c, want) {
			return true
		}
	}
	return false
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func TestDerivedNamesReachTheWorkspaceAndKubectlAsBefore(t *testing.T) {
	rows := []struct{ group, name string }{
		{"ns-a---shop", "ns-a---shop"},
		{"ns-a---Shop", "ns-a---shop"},
		{"ns-a---My Shop", "ns-a---my-shop"},
		{"rearm-cd---ReARM CD", "rearm-cd---rearm-cd"},
		{"ns-a---shop.v2", "ns-a---shop.v2"},
		{"ns-a---shop-2", "ns-a---shop-2"},
		{"ns-a--- shop", "ns-a----shop"},
		{"ns-a---a---b", "ns-a---a---b"},
	}
	for _, row := range rows {
		t.Run(row.group, func(t *testing.T) {
			inWorkspace(t)
			p := pass(t, world{export: cli.ExportJSON(entry(row.group, chartAddress))})
			if !exists(t, "workspace/"+row.name) {
				t.Fatalf("no directory workspace/%s", row.name)
			}
			cmds := p.Commands()
			for _, want := range []cli.Rec{
				cli.CmdOf(cli.KubectlApp, "create", "--filename=workspace/"+row.name+"/reposecret.yaml", "--output=jsonpath={.metadata.uid}/{.metadata.generation}"),
				cli.CmdOf(cli.KubectlApp, "get", "secret", "--namespace="+agentNs, "--ignore-not-found", "--output=json", "--", row.name),
			} {
				if !holds(cmds, want) {
					t.Fatalf("no command %v in %v", want, cmds)
				}
			}
		})
	}
}

func TestARefusedEntryRunsNothing(t *testing.T) {
	inWorkspace(t)
	p := pass(t, world{export: cli.ExportJSON(refusedVersion("ns-a---shop"))})
	if got := naming(p.Commands(), "ns-a---shop"); len(got) != 0 {
		t.Fatalf("commands for the refused entry: %v", got)
	}
	if exists(t, "workspace/ns-a---shop") {
		t.Fatal("a directory was made for the refused entry")
	}
}

// cleanupWorld has the directories of a refused deployment and of one that
// left the export, both with records.
func cleanupWorld(t *testing.T) {
	t.Helper()
	inWorkspace(t)
	cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
}

var uninstallGone = cli.CmdOf(cli.HelmApp, "uninstall", "--namespace=ns-a", "--ignore-not-found", "--", "gone")

func TestARefusedEntryIsKeptWhileTheCleanupRuns(t *testing.T) {
	cleanupWorld(t)
	installed(t, "ns-a---ok", "ok", "1.2.3")
	record, err := os.ReadFile("workspace/ns-a---shop/recorded-deployed-data.json")
	if err != nil {
		t.Fatal(err)
	}
	p := pass(t, world{export: cli.ExportJSON(refusedVersion("ns-a---shop"), entry("ns-a---ok", "registry.example.com/charts/ok"))})
	cmds := p.Commands()
	if !holds(cmds, uninstallGone) {
		t.Fatalf("ns-a---gone was not uninstalled: %v", cmds)
	}
	if exists(t, "workspace/ns-a---gone") {
		t.Fatal("ns-a---gone was not removed")
	}
	if got, err := os.ReadFile("workspace/ns-a---shop/recorded-deployed-data.json"); err != nil || string(got) != string(record) {
		t.Fatalf("the refused deployment's record changed: %q %v", got, err)
	}
	if got := naming(cmds, "ns-a---shop"); len(got) != 0 {
		t.Fatalf("commands for the refused entry: %v", got)
	}
}

func TestTheCleanupGateCountsTheEntriesThatWereNotRefused(t *testing.T) {
	t.Run("refused only", func(t *testing.T) {
		cleanupWorld(t)
		p := pass(t, world{export: cli.ExportJSON(refusedVersion("ns-a---shop"))})
		if got := naming(p.Commands(), "uninstall"); len(got) != 0 {
			t.Fatalf("the cleanup ran: %v", got)
		}
		if !exists(t, "workspace/ns-a---gone") {
			t.Fatal("ns-a---gone was removed")
		}
	})
	t.Run("refused and skipped", func(t *testing.T) {
		cleanupWorld(t)
		// A NONE entry is skipped: it is not checked.
		skipped := entry("ns-a---held", chartAddress)
		skipped.Integration = "NONE"
		p := pass(t, world{export: cli.ExportJSON(refusedVersion("ns-a---shop"), skipped)})
		if !holds(p.Commands(), uninstallGone) {
			t.Fatalf("the cleanup did not run: %v", p.Commands())
		}
		if !exists(t, "workspace/ns-a---shop") {
			t.Fatal("the refused deployment was removed")
		}
	})
}

func TestARefusedDeploymentStaysWatchedWhenItsNamespaceIsValid(t *testing.T) {
	inWorkspace(t)
	p := pass(t, world{export: cli.ExportJSON(refusedVersion("ns-a---shop"), refusedVersion("Ns B---shop"))})
	lists := p.WatcherLists()
	if !reflect.DeepEqual(lists, []string{"ns-a"}) {
		t.Fatalf("watcher namespace lists %q", lists)
	}
}

func TestThePassGoesOnAfterARefusedEntry(t *testing.T) {
	inWorkspace(t)
	installed(t, "ns-a---one", "one", "1.2.3")
	installed(t, "ns-b---two", "two", "1.2.3")
	p := pass(t, world{
		namespaces: "ns-a ns-b",
		export: cli.ExportJSON(
			entry("ns-a---one", "registry.example.com/charts/one"),
			refusedVersion("ns-a---shop"),
			entry("ns-b---two", "registry.example.com/charts/two")),
	})
	var installs []string
	for _, c := range p.Commands() {
		if c.Program == cli.HelmApp && len(c.Args) > 1 && c.Args[0] == "upgrade" && c.Args[len(c.Args)-2] != "rearm-watcher" {
			installs = append(installs, c.Args[len(c.Args)-2])
		}
	}
	if !reflect.DeepEqual(installs, []string{"one", "two"}) {
		t.Fatalf("installs %q", installs)
	}
}

func TestEachRefusedEntryIsOneLogLineThatNoValueCanForge(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	forged := refusedVersion("ns-a---shop\nforged line")
	pass(t, world{export: cli.ExportJSON(refusedVersion("ns-a---shop"), forged)})
	refused := 0
	for _, e := range logs.All() {
		if e.Message == "deployment refused" {
			refused++
		}
		if strings.Contains(e.Message, "\n") || strings.HasPrefix(e.Message, "forged") || strings.HasPrefix(e.Message, "ns-a") {
			t.Fatalf("a line begins with a value: %q", e.Message)
		}
		for k, v := range e.ContextMap() {
			if s, ok := v.(string); ok && strings.Contains(s, "\n") {
				t.Fatalf("field %s holds a line end: %q", k, s)
			}
		}
	}
	if refused != 2 {
		t.Fatalf("%d lines deployment refused", refused)
	}
}

func TestTheExportSummaryIsLoggedWhenItsCountsChange(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	one := world{export: cli.ExportJSON(refusedVersion("ns-a---shop"))}
	two := world{export: cli.ExportJSON(refusedVersion("ns-a---shop"), refusedVersion("ns-a---more"))}
	var summaries [][]int64
	for i, w := range []world{one, one, two} {
		before := len(logs.All())
		pass(t, w)
		for _, e := range logs.All()[before:] {
			if e.Message != "export checked" {
				continue
			}
			m := e.ContextMap()
			summaries = append(summaries, []int64{int64(i), m["entries"].(int64), m["accepted"].(int64), m["skipped"].(int64), m["refused"].(int64)})
		}
	}
	want := [][]int64{{0, 1, 0, 0, 1}, {2, 2, 0, 0, 2}}
	if !reflect.DeepEqual(summaries, want) {
		t.Fatalf("summaries (pass, entries, accepted, skipped, refused) %v, want %v", summaries, want)
	}
}

func TestTheEcrNameIsCheckedWhereItIsMade(t *testing.T) {
	inWorkspace(t)
	group := "ns-a---" + strings.Repeat("p", 53)
	if len(group) != 60 {
		t.Fatal(len(group))
	}
	e := entry(group, chartAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	p := pass(t, world{export: cli.ExportJSON(e), delsecrets: refusedEcr})
	if got := naming(p.Commands(), "--filename=workspace/"); len(got) != 0 {
		t.Fatalf("applied: %v", got)
	}
	if exists(t, "workspace/"+group+"/ecrreposecret.yaml") || exists(t, "workspace/"+group+"/reposecret.yaml") {
		t.Fatal("a manifest was written")
	}
	events := p.Events()
	if len(events) != 1 || events[0].Phase != cli.PhaseSecrets || events[0].DeploymentName != group {
		t.Fatalf("events %+v", events)
	}
}

func TestTheStreamNamesOnlyCheckedNamespaces(t *testing.T) {
	inWorkspace(t)
	installed(t, "ns-a---shop", "shop", "1.2.3")
	if err := os.MkdirAll("workspace/Bad_ns---shop", 0700); err != nil {
		t.Fatal(err)
	}
	p := pass(t, world{namespaces: "ns-a", export: cli.ExportJSON(entry("ns-a---shop", chartAddress))})
	var streamed []string
	for _, c := range p.Commands() {
		if c.Program != cli.RearmCliApp || len(c.Args) < 2 || c.Args[1] != "instdata" {
			continue
		}
		for _, a := range c.Args {
			if ns, ok := strings.CutPrefix(a, "--namespace="); ok {
				streamed = append(streamed, ns)
			}
		}
	}
	if !reflect.DeepEqual(streamed, []string{"ns-a"}) {
		t.Fatalf("streamed namespaces %q", streamed)
	}
}
