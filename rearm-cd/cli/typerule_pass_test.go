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

// Whole passes under the rule for the integration type: a conflict is held as
// it runs while the cleanup runs for others, every order gives one answer, and
// the agent's own entry is upgraded and never held or uninstalled by a type.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

// The fixed sentences, written out.
const (
	typeConflictSentence = "refused by rearm-cd before any command, rule TYPE_CONFLICT. The deployment data names this namespace and product with the type NONE and also with the type UNINSTALL. The deployment is left as it runs and rearm-cd does nothing for this entry, neither an upgrade nor an uninstall, until the plan entries of all instances for this namespace and product on ReARM carry only one of the two types."
	ownChartTypeSentence = "not applied by rearm-cd, rule OWN_CHART_TYPE. The deployment data sets the type NONE or UNINSTALL for the release rearm-cd in the namespace rearm-cd. rearm-cd neither holds nor uninstalls that release for a plan entry and keeps it at the version the deployment data gives. Remove that plan entry on ReARM or give it another type. To uninstall rearm-cd, run helm uninstall on the cluster."
)

// tpComp writes one component of a test export.
func tpComp(kind, group, name, version string, props ...string) string {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	out := `{"type":` + q(kind) + `,"name":` + q(name) + `,"group":` + q(group) + `,"version":` + q(version)
	if kind == "file" {
		out += `,"mime-type":"application/vnd.cncf.helm.config.v1+json"`
	}
	if len(props) > 0 {
		var parts []string
		for i := 0; i+1 < len(props); i += 2 {
			parts = append(parts, `{"name":`+q(props[i])+`,"value":`+q(props[i+1])+`}`)
		}
		out += `,"properties":[` + strings.Join(parts, ",") + `]`
	}
	return out + `}`
}

func tpExport(comps ...string) string {
	return `{"bomFormat":"CycloneDX","specVersion":"1.6","version":1,"components":[` + strings.Join(comps, ",") + `]}`
}

// tpRelease, tpChart and tpStub are the release component, the chart (1.2.3,
// no hash) and a stub of the given type of the product in the group.
func tpRelease(group string) string {
	return tpComp("application", group, "p", "2.0.1", "CONFIGURATION", "default")
}

func tpChart(group, chart string) string {
	return tpComp("file", group, "registry.example.com/charts/"+chart, "1.2.3")
}

func tpStub(group, word string) string {
	return tpComp("application", group, "p", "", "CONFIGURATION", "default", "reliza:devops:integrationType", word)
}

var (
	tpShopR = tpRelease("ns-a---shop")
	tpShopC = tpChart("ns-a---shop", "shop")
	tpShopN = tpStub("ns-a---shop", "NONE")
	tpShopU = tpStub("ns-a---shop", "UNINSTALL")
	tpOkR   = tpRelease("ns-a---ok")
	tpOkC   = tpChart("ns-a---ok", "ok")
)

var uninstallShop = cli.CmdOf(cli.HelmApp, "uninstall", "--namespace=ns-a", "--ignore-not-found", "--", "shop")

func tpEventsOf(events []cli.DeployFailure, key string) []cli.DeployFailure {
	var found []cli.DeployFailure
	for _, e := range events {
		if e.DeploymentName == key {
			found = append(found, e)
		}
	}
	return found
}

func tpFirstArgs(cmds []cli.Rec, verb string) []cli.Rec {
	var found []cli.Rec
	for _, c := range cmds {
		if len(c.Args) > 0 && c.Args[0] == verb {
			found = append(found, c)
		}
	}
	return found
}

func tpReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// tpOkWorld prepares ns-a---ok installed with its record, so it succeeds.
func tpOkWorld(t *testing.T) {
	t.Helper()
	installed(t, "ns-a---ok", "ok", "1.2.3")
	cli.WriteRecord(t, "ns-a---ok", "ns-a", "ok", "registry.example.com/charts/ok")
}

// T-4332
func TestAConflictIsKeptWhileTheCleanupRunsForOthers(t *testing.T) {
	cleanupWorld(t)
	tpOkWorld(t)
	record := tpReadFile(t, "workspace/ns-a---shop/recorded-deployed-data.json")
	p := pass(t, world{namespaces: "ns-a", export: tpExport(tpOkR, tpOkC, tpShopR, tpShopC, tpShopN, tpShopU)})
	cmds := p.Commands()
	if !holds(cmds, uninstallGone) || exists(t, "workspace/ns-a---gone") {
		t.Fatalf("ns-a---gone was not uninstalled and removed: %v", cmds)
	}
	if got := tpReadFile(t, "workspace/ns-a---shop/recorded-deployed-data.json"); got != record {
		t.Fatalf("the record of the conflicting entry changed: %q", got)
	}
	if got := naming(cmds, "ns-a---shop"); len(got) != 0 {
		t.Fatalf("commands for the conflicting entry: %v", got)
	}
	if !holds(cmds, cli.CmdOf(cli.HelmApp, "upgrade", "--install", "--namespace=ns-a", "--values=workspace/ns-a---ok/install-values.yaml", "--", "ok", "workspace/ns-a---ok/ok")) {
		t.Fatalf("ns-a---ok was not deployed: %v", cmds)
	}
	if got := p.WatcherLists(); !reflect.DeepEqual(got, []string{"ns-a"}) {
		t.Fatalf("watcher namespace lists %q", got)
	}
}

// T-4333
func TestAConflictIsReportedWithItsFixedSentenceOnEveryPass(t *testing.T) {
	inWorkspace(t)
	w := world{namespaces: "ns-a", export: tpExport(tpShopR, tpShopC, tpShopN, tpShopU)}
	var sent []string
	for i := 0; i < 2; i++ {
		events := pass(t, w).Events()
		if len(events) != 1 {
			t.Fatalf("pass %d: events %+v", i, events)
		}
		e := events[0]
		if e.DeploymentName != "ns-a---shop" || e.Namespace != "ns-a" || e.Phase != "UNKNOWN" || e.FailureClass != "UNKNOWN" || e.Detail != "" {
			t.Fatalf("pass %d: event %+v", i, e)
		}
		if e.Message != typeConflictSentence {
			t.Fatalf("pass %d: message %q", i, e.Message)
		}
		if len(e.Message) > 400 || strings.ContainsAny(e.Message, ":=") {
			t.Fatalf("the sentence has %d characters or a colon or an equals sign", len(e.Message))
		}
		data, _ := json.Marshal(e)
		sent = append(sent, string(data))
	}
	if sent[0] != sent[1] {
		t.Fatalf("the passes sent other bytes: %s %s", sent[0], sent[1])
	}
}

// T-4334
func TestAConflictIsOneLogLineAndCountedAsRefused(t *testing.T) {
	inWorkspace(t)
	tpOkWorld(t)
	logs := cli.ObserveLog(t)
	pass(t, world{namespaces: "ns-a", export: tpExport(tpShopR, tpShopC, tpShopN, tpShopU, tpOkR, tpOkC)})
	var refused []map[string]any
	var summaries []map[string]any
	for _, e := range logs.All() {
		switch e.Message {
		case "deployment refused":
			refused = append(refused, e.ContextMap())
		case "export checked":
			summaries = append(summaries, e.ContextMap())
		}
	}
	if len(refused) != 1 || refused[0]["key"] != "ns-a---shop" || refused[0]["rules"] != "TYPE_CONFLICT" {
		t.Fatalf("lines deployment refused %v", refused)
	}
	if len(summaries) != 1 || summaries[0]["entries"] != int64(2) || summaries[0]["accepted"] != int64(1) || summaries[0]["refused"] != int64(1) || summaries[0]["skipped"] != int64(0) {
		t.Fatalf("lines export checked %v", summaries)
	}
}

// T-4335
func TestAWholePassGivesOneAnswerForBothOrders(t *testing.T) {
	for _, c := range []struct {
		name   string
		export string
		remove bool
	}{
		{"UNINSTALL last", tpExport(tpShopR, tpShopC, tpShopU), true},
		{"UNINSTALL first", tpExport(tpShopU, tpShopR, tpShopC), true},
		{"NONE last", tpExport(tpShopR, tpShopC, tpShopN), false},
		{"NONE first", tpExport(tpShopN, tpShopR, tpShopC), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			inWorkspace(t)
			cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
			record := tpReadFile(t, "workspace/ns-a---shop/recorded-deployed-data.json")
			p := pass(t, world{namespaces: "ns-a", export: c.export})
			cmds := p.Commands()
			if c.remove {
				if !holds(cmds, uninstallShop) || exists(t, "workspace/ns-a---shop") {
					t.Fatalf("not uninstalled and removed: %v", cmds)
				}
				return
			}
			if got := naming(cmds, "shop"); len(got) != 0 {
				t.Fatalf("commands for the held entry: %v", got)
			}
			if got := tpReadFile(t, "workspace/ns-a---shop/recorded-deployed-data.json"); got != record {
				t.Fatalf("the record changed: %q", got)
			}
		})
	}
}

// T-4337
func TestANoneThatStandsLastDoesNotWinAndNothingOfAConflictIsKept(t *testing.T) {
	inWorkspace(t)
	tpOkWorld(t)
	cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
	record := tpReadFile(t, "workspace/ns-a---shop/recorded-deployed-data.json")
	both := world{namespaces: "ns-a", export: tpExport(tpOkR, tpOkC, tpShopR, tpShopC, tpShopU, tpShopN)}
	for i := 1; i <= 2; i++ {
		p := pass(t, both)
		if got := naming(p.Commands(), "shop"); len(got) != 0 {
			t.Fatalf("pass %d: commands that name shop: %v", i, got)
		}
		if got := tpReadFile(t, "workspace/ns-a---shop/recorded-deployed-data.json"); got != record {
			t.Fatalf("pass %d: the record changed: %q", i, got)
		}
		if events := tpEventsOf(p.Events(), "ns-a---shop"); len(events) != 1 || events[0].Message != typeConflictSentence {
			t.Fatalf("pass %d: events %+v", i, p.Events())
		}
		if !exists(t, "workspace/ns-a---ok") {
			t.Fatalf("pass %d: ns-a---ok is gone", i)
		}
	}
	p := pass(t, world{namespaces: "ns-a", export: tpExport(tpOkR, tpOkC, tpShopR, tpShopC, tpShopU)})
	if !holds(p.Commands(), uninstallShop) || exists(t, "workspace/ns-a---shop") {
		t.Fatalf("pass 3: not uninstalled and removed: %v", p.Commands())
	}
	if events := tpEventsOf(p.Events(), "ns-a---shop"); len(events) != 0 {
		t.Fatalf("pass 3: events %+v", events)
	}
	if !exists(t, "workspace/ns-a---ok") {
		t.Fatal("pass 3: ns-a---ok is gone")
	}
}

// The agent's own components as ReARM writes them, with the chart version
// 1.2.4, and a stub of its name whose values file is other.yaml.
var (
	tpOwnApp     = `{"type":"application","name":"ReARM CD","group":"rearm-cd---ReARM CD","version":"26.12.1","properties":[{"name":"CONFIGURATION","value":"default"}]}`
	tpOwnChart   = `{"type":"file","name":"registry.relizahub.com/library/rearm-cd","group":"rearm-cd---ReARM CD","version":"1.2.4","mime-type":"application/vnd.cncf.helm.config.v1+json","hashes":[{"alg":"SHA-256","content":"0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0"}]}`
	tpOwnCont    = `{"type":"container","name":"registry.relizahub.com/library/rearm-cd-app","group":"rearm-cd---ReARM CD","version":"26.12.1"}`
	tpOwnWatcher = `{"type":"container","name":"registry.relizahub.com/library/rearm-watcher","group":"rearm-cd---ReARM CD","version":"0.1.25"}`
)

func tpOwnStub(word string) string {
	return tpComp("application", "rearm-cd---ReARM CD", "ReARM CD", "", "CONFIGURATION", "other.yaml", "reliza:devops:integrationType", word)
}

// tpOwnExport is ns-a---ok, then extra before or after the agent's own four
// components.
func tpOwnExport(before bool, extra ...string) string {
	comps := []string{tpOkR, tpOkC}
	own := []string{tpOwnApp, tpOwnChart, tpOwnCont, tpOwnWatcher}
	if before {
		comps = append(append(comps, extra...), own...)
	} else {
		comps = append(append(comps, own...), extra...)
	}
	return tpExport(comps...)
}

// The upgrade of the agent's own chart to 1.2.4, written out.
var upgradeOwn = cli.CmdOf(cli.HelmApp, "upgrade", "--install", "--namespace=rearm-cd", "--values=workspace/rearm-cd---rearm-cd/install-values.yaml", "--", "rearm-cd", "workspace/rearm-cd---rearm-cd/rearm-cd")

// tpOwnWorld prepares the agent's own directory at 1.2.3 with its record, and
// ns-a---ok, and answers a pass as a cluster does: a pull leaves the archive
// of the version, tar unpacks it, the values for the diff are written, and a
// release once installed is listed. The export is the one export points at.
func tpOwnWorld(t *testing.T, export *string) func(string, []string) (string, bool) {
	t.Helper()
	inWorkspace(t)
	tpOkWorld(t)
	installed(t, "rearm-cd---rearm-cd", "rearm-cd", "1.2.3")
	cli.WriteRecord(t, "rearm-cd---rearm-cd", "rearm-cd", "ReARM CD", "registry.relizahub.com/library/rearm-cd")
	w := world{namespaces: "ns-a rearm-cd", delsecrets: `{"deliverableDownloadSecrets":{"type":"NOCREDS"}}`}
	return func(program string, args []string) (string, bool) {
		value := func(prefix string) string {
			for _, a := range args {
				if v, ok := strings.CutPrefix(a, prefix); ok {
					return v
				}
			}
			return ""
		}
		switch {
		case r2Rearm(program, args, "devops", "exportinst"):
			return *export, false
		case r2Helm(program, args, "pull"):
			var version string
			for _, a := range args {
				if v, ok := strings.CutPrefix(a, "--version="); ok {
					version = v
				}
			}
			chart := args[len(args)-1][strings.LastIndex(args[len(args)-1], "/")+1:]
			if err := os.WriteFile(filepath.Join(value("--destination="), chart+"-"+version+".tgz"), []byte("archive"), 0600); err != nil {
				t.Fatal(err)
			}
			return "", false
		case program == string(cli.TarApp):
			dir := args[len(args)-1]
			for _, a := range args {
				if strings.HasSuffix(a, ".tgz") {
					base := filepath.Base(a)
					chart := base[:strings.LastIndex(base, "-")]
					version := strings.TrimSuffix(base[strings.LastIndex(base, "-")+1:], ".tgz")
					if err := os.MkdirAll(filepath.Join(dir, chart), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, chart, "Chart.yaml"), []byte("apiVersion: v2\nname: "+chart+"\nversion: "+version+"\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			return "", false
		case r2Rearm(program, args, "devops", "replacetags") && value("--outfile=") != "":
			if err := os.WriteFile(value("--outfile="), []byte("image: same\n"), 0600); err != nil {
				t.Fatal(err)
			}
			return "", false
		case r2Helm(program, args, "list"):
			return "NAME\nrelease\n", false
		}
		if program == string(cli.KubectlApp) && len(args) > 1 && args[0] == "get" && args[1] == "ns" {
			return "NAME\nnamespace\n", false
		}
		return w.answer(program, args)
	}
}

func tpOwnPass(t *testing.T, answer func(string, []string) (string, bool)) *cli.PassRecorder {
	t.Helper()
	p := cli.RecordPass(t, answer)
	controller.RunPass()
	return p
}

// tpOwnReported checks the one report of the agent's own entry.
func tpOwnReported(t *testing.T, p *cli.PassRecorder) cli.DeployFailure {
	t.Helper()
	events := tpEventsOf(p.Events(), "rearm-cd---rearm-cd")
	if len(events) != 1 {
		t.Fatalf("events %+v", p.Events())
	}
	e := events[0]
	if e.Namespace != "rearm-cd" || e.Phase != "UNKNOWN" || e.FailureClass != "UNKNOWN" || e.Detail != "" || e.Message != ownChartTypeSentence {
		t.Fatalf("event %+v", e)
	}
	if len(e.Message) > 400 || strings.ContainsAny(e.Message, ":=") {
		t.Fatalf("the sentence has %d characters or a colon or an equals sign", len(e.Message))
	}
	for _, other := range p.Events() {
		if strings.Contains(other.Message, "TYPE_CONFLICT") {
			t.Fatalf("an event names TYPE_CONFLICT: %+v", other)
		}
	}
	return e
}

func tpNamingRearmCd(cmds []cli.Rec) []cli.Rec {
	var found []cli.Rec
	for _, c := range naming(cmds, "rearm-cd") {
		joined := strings.Join(c.Args, " ")
		if strings.Contains(joined, "--eventsfile=") {
			continue
		}
		found = append(found, c)
	}
	return found
}

// T-4339
func TestAnUninstallStubNeitherUninstallsNorHoldsTheAgentsOwnChart(t *testing.T) {
	var runs [][]cli.Rec
	for _, before := range []bool{true, false} {
		t.Run(map[bool]string{true: "stub before", false: "stub after"}[before], func(t *testing.T) {
			export := tpOwnExport(before, tpOwnStub("UNINSTALL"))
			answer := tpOwnWorld(t, &export)
			logs := cli.ObserveLog(t)
			p := tpOwnPass(t, answer)
			cmds := p.Commands()
			if got := tpFirstArgs(cmds, "uninstall"); len(got) != 0 {
				t.Fatalf("uninstalls %v", got)
			}
			if !holds(cmds, upgradeOwn) {
				t.Fatalf("no upgrade of the agent's own chart: %v", cmds)
			}
			if got := strings.TrimSpace(tpReadFile(t, "workspace/rearm-cd---rearm-cd/last_version")); got != "1.2.4" {
				t.Fatalf("last_version %q", got)
			}
			if got := naming(cmds, "other.yaml"); len(got) != 0 {
				t.Fatalf("the stub's values file was used: %v", got)
			}
			tpOwnReported(t, p)
			lines := 0
			for _, e := range logs.All() {
				if e.Message == "integration type not applied" {
					lines++
					if m := e.ContextMap(); m["rule"] != "OWN_CHART_TYPE" || m["key"] != "rearm-cd---rearm-cd" || m["namespace"] != "rearm-cd" {
						t.Fatalf("line %v", m)
					}
				}
			}
			if lines != 1 {
				t.Fatalf("%d lines integration type not applied", lines)
			}
			runs = append(runs, tpNamingRearmCd(cmds))
		})
	}
	if len(runs) == 2 && !reflect.DeepEqual(runs[0], runs[1]) {
		t.Fatalf("the commands that name rearm-cd differ:\n%v\n%v", runs[0], runs[1])
	}
}

// T-4340
func TestANoneStubDoesNotHoldTheAgentsOwnChart(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(map[bool]string{true: "stub before", false: "stub after"}[before], func(t *testing.T) {
			export := tpOwnExport(before, tpOwnStub("NONE"))
			w := tpOwnWorld(t, &export)
			first := tpOwnPass(t, w)
			if !holds(first.Commands(), upgradeOwn) {
				t.Fatalf("first pass: no upgrade of the agent's own chart: %v", first.Commands())
			}
			if got := strings.TrimSpace(tpReadFile(t, "workspace/rearm-cd---rearm-cd/last_version")); got != "1.2.4" {
				t.Fatalf("last_version %q", got)
			}
			firstEvent := tpOwnReported(t, first)
			second := tpOwnPass(t, w)
			for _, c := range tpFirstArgs(second.Commands(), "upgrade") {
				if r2Release(c) == "rearm-cd" || len(naming([]cli.Rec{c}, "rearm-cd---rearm-cd")) > 0 {
					t.Fatalf("second pass: the agent's own chart was upgraded again: %v", c)
				}
			}
			secondEvent := tpOwnReported(t, second)
			a, _ := json.Marshal(firstEvent)
			b, _ := json.Marshal(secondEvent)
			if string(a) != string(b) {
				t.Fatalf("the passes sent other bytes: %s %s", a, b)
			}
		})
	}
}

// T-4341
func TestAnotherNameIsStillUninstalledInTheSamePass(t *testing.T) {
	export := tpOwnExport(true, tpOwnStub("UNINSTALL"), tpShopR, tpShopC, tpShopU)
	answer := tpOwnWorld(t, &export)
	cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
	p := tpOwnPass(t, answer)
	cmds := p.Commands()
	if !holds(cmds, uninstallShop) || exists(t, "workspace/ns-a---shop") {
		t.Fatalf("ns-a---shop was not uninstalled and removed: %v", cmds)
	}
	if got := tpFirstArgs(cmds, "uninstall"); len(got) != 1 {
		t.Fatalf("uninstalls %v", got)
	}
	if !holds(cmds, upgradeOwn) {
		t.Fatalf("no upgrade of the agent's own chart: %v", cmds)
	}
}
