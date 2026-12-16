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

// Pass-level tests of the rules SHARED_NAME and SHARED_RELEASE: an entry of a
// set that shares a deployment name or a Helm release gets no command, keeps
// its directory byte for byte, is reported on every pass in the same words,
// and does not hold back the entries around it.

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// The fixed sentences, written out.
const (
	sharedNameSentence    = "refused by rearm-cd before any command, rule SHARED_NAME. The deployment data holds more than one Helm chart or chart version for this namespace and product name. Letter case and a blank against a dash do not make another name. The deployment is left as it runs and rearm-cd does nothing for any entry of this name, neither an upgrade nor an uninstall, until the plan on ReARM gives this name one chart."
	sharedReleaseSentence = "refused by rearm-cd before any command, rule SHARED_RELEASE. Another entry of the deployment data, or rearm-cd itself, has a Helm chart of the same name in this namespace, and without Argo CD the chart name is the Helm release name. The deployment is left as it runs and rearm-cd does nothing for any entry that shares the release, neither an upgrade nor an uninstall, until the plan on ReARM keeps one of them in this namespace."
)

// A second chart for the name ns-a---shop, and a second name on the release
// shop: the chart of ns-a---web has the last part shop too.
var (
	spOtherC = tpChart("ns-a---shop", "other")
	spWebR   = tpRelease("ns-a---web")
	spWebC   = tpComp("file", "ns-a---web", "registry.example.org/mirror/shop", "1.2.3")
)

// spTempFile is the name of a temporary file of the events, which differs per
// run. The file is made in os.TempDir(), which is $TMPDIR when it is set, so
// the pattern is built from that directory and not from /tmp.
var spTempFile = regexp.MustCompile(regexp.QuoteMeta(filepath.Join(os.TempDir(), "rearm-deploy-failures-")) + `[0-9]+\.json`)

// spSnapshot reads every file under a directory into a map by relative path.
func spSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			out[path+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[path] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// spNamesNone says that no recorded command names any of the texts.
func spNamesNone(t *testing.T, cmds []cli.Rec, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if got := naming(cmds, text); len(got) != 0 {
			t.Fatalf("commands that name %s: %v", text, got)
		}
	}
}

// spShopWorld prepares ns-a---shop installed with its record and the
// unrelated ns-a---ok installed.
func spShopWorld(t *testing.T) {
	t.Helper()
	inWorkspace(t)
	installed(t, "ns-a---shop", "shop", "1.2.3")
	cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
	tpOkWorld(t)
}

// T-5705
func TestAnEntryThatSharesANameGetsNoCommandAndKeepsItsDirectory(t *testing.T) {
	spShopWorld(t)
	before := spSnapshot(t, "workspace/ns-a---shop")
	for i := 1; i <= 2; i++ {
		p := pass(t, world{namespaces: "ns-a", export: tpExport(tpShopR, tpShopC, spOtherC, tpOkR, tpOkC)})
		cmds := p.Commands()
		spNamesNone(t, cmds, "shop", "other")
		if got := spSnapshot(t, "workspace/ns-a---shop"); !reflect.DeepEqual(got, before) {
			t.Fatalf("pass %d: the directory changed: %v", i, got)
		}
		for _, c := range cmds {
			if len(c.Args) > 0 && c.Args[0] == "uninstall" {
				t.Fatalf("pass %d: an uninstall was recorded: %v", i, c)
			}
		}
		if got := naming(cmds, "ns-a---ok"); len(got) == 0 {
			t.Fatalf("pass %d: the unrelated entry was not installed: %v", i, cmds)
		}
		if got := p.WatcherLists(); !reflect.DeepEqual(got, []string{"ns-a"}) {
			t.Fatalf("pass %d: watcher namespace lists %q", i, got)
		}
	}
}

// T-5706
func TestASharedEntryIsReportedOnEveryPassInTheSameWords(t *testing.T) {
	spShopWorld(t)
	logs := cli.ObserveLog(t)
	var sent [][]string
	for i := 1; i <= 2; i++ {
		p := pass(t, world{namespaces: "ns-a", export: tpExport(tpShopR, tpShopC, spOtherC, tpOkR, tpOkC)})
		events := tpEventsOf(p.Events(), "ns-a---shop")
		if len(events) != 2 {
			t.Fatalf("pass %d: events %+v", i, p.Events())
		}
		var messages []string
		for _, e := range events {
			if e.Message != sharedNameSentence || e.Namespace != "ns-a" || e.Phase != "UNKNOWN" || e.Detail != "" {
				t.Fatalf("pass %d: event %+v", i, e)
			}
			messages = append(messages, e.Message)
		}
		sent = append(sent, messages)
	}
	if !reflect.DeepEqual(sent[0], sent[1]) {
		t.Fatalf("the passes sent other words: %v", sent)
	}
	refused := 0
	var summaries []map[string]any
	for _, e := range logs.All() {
		switch e.Message {
		case "deployment refused":
			c := e.ContextMap()
			if c["key"] != "ns-a---shop" || c["namespace"] != "ns-a" || c["rules"] != "SHARED_NAME" {
				t.Fatalf("line %v", c)
			}
			refused++
		case "export checked":
			summaries = append(summaries, e.ContextMap())
		}
	}
	if refused != 4 || len(summaries) == 0 {
		t.Fatalf("%d refusal lines and %d summaries", refused, len(summaries))
	}
	for _, s := range summaries {
		if s["entries"] != int64(3) || s["accepted"] != int64(1) || s["refused"] != int64(2) {
			t.Fatalf("line export checked %v", s)
		}
	}

	// A shared release reports two keys, each with its own sentence.
	inWorkspace(t)
	p := pass(t, world{namespaces: "ns-a", export: tpExport(tpShopR, tpShopC, spWebR, spWebC)})
	for _, key := range []string{"ns-a---shop", "ns-a---web"} {
		events := tpEventsOf(p.Events(), key)
		if len(events) != 1 || events[0].Message != sharedReleaseSentence {
			t.Fatalf("%s: events %+v", key, p.Events())
		}
	}
}

// T-5707
func TestTheOrderOfASharedPairInTheExportChangesNothing(t *testing.T) {
	var runs [][]string
	var files []map[string]string
	var msgs [][]string
	for _, export := range []string{
		tpExport(tpShopR, tpShopC, spOtherC, tpOkR, tpOkC),
		tpExport(tpOkR, tpOkC, spOtherC, tpShopR, tpShopC),
	} {
		spShopWorld(t)
		p := pass(t, world{namespaces: "ns-a", export: export})
		var lines []string
		for _, c := range p.Commands() {
			lines = append(lines, spTempFile.ReplaceAllString(string(c.Program)+" "+strings.Join(c.Args, " "), "TEMP"))
		}
		runs = append(runs, lines)
		files = append(files, spSnapshot(t, "workspace/ns-a---shop"))
		var m []string
		for _, e := range tpEventsOf(p.Events(), "ns-a---shop") {
			m = append(m, e.Message)
		}
		msgs = append(msgs, m)
	}
	if !reflect.DeepEqual(runs[0], runs[1]) || !reflect.DeepEqual(files[0], files[1]) || !reflect.DeepEqual(msgs[0], msgs[1]) {
		t.Fatalf("the orders differ:\n%v\n%v", runs[0], runs[1])
	}
}

// T-5708
func TestACollisionDoesNotHoldBackTheCleanupOfOthers(t *testing.T) {
	cleanupWorld(t)
	tpOkWorld(t)
	installed(t, "ns-a---shop", "shop", "1.2.3")
	before := spSnapshot(t, "workspace/ns-a---shop")

	// An unrelated accepted entry: the obsolete directory goes, the pair's stays.
	p := pass(t, world{namespaces: "ns-a", export: tpExport(tpOkR, tpOkC, tpShopR, tpShopC, spOtherC)})
	if !holds(p.Commands(), uninstallGone) || exists(t, "workspace/ns-a---gone") {
		t.Fatalf("ns-a---gone was not uninstalled and removed: %v", p.Commands())
	}
	if got := spSnapshot(t, "workspace/ns-a---shop"); !reflect.DeepEqual(got, before) {
		t.Fatalf("the directory of the pair changed: %v", got)
	}

	// Only refused entries: the cleanup does not run.
	cleanupWorld(t)
	installed(t, "ns-a---shop", "shop", "1.2.3")
	p = pass(t, world{namespaces: "ns-a", export: tpExport(tpShopR, tpShopC, spOtherC)})
	if holds(p.Commands(), uninstallGone) || !exists(t, "workspace/ns-a---gone") {
		t.Fatalf("the cleanup ran with only refused entries: %v", p.Commands())
	}

	// The second entry leaves: the first is processed like any accepted entry.
	p = pass(t, world{namespaces: "ns-a", export: tpExport(tpShopR, tpShopC)})
	if events := tpEventsOf(p.Events(), "ns-a---shop"); len(events) != 0 {
		t.Fatalf("events %+v", events)
	}
	if !holds(p.Commands(), uninstallGone) || exists(t, "workspace/ns-a---gone") {
		t.Fatalf("the cleanup did not run once the pair was repaired: %v", p.Commands())
	}
}

// spHelmNaming returns the helm commands that upgrade or uninstall and name the text.
func spHelmNaming(cmds []cli.Rec, text string) []cli.Rec {
	var found []cli.Rec
	for _, c := range naming(cmds, text) {
		if c.Program == cli.HelmApp && len(c.Args) > 0 && (c.Args[0] == "upgrade" || c.Args[0] == "uninstall") {
			found = append(found, c)
		}
	}
	return found
}

// spReleaseWorld prepares two installed products of one namespace on the
// chart name shop.
func spReleaseWorld(t *testing.T) {
	t.Helper()
	inWorkspace(t)
	installed(t, "ns-a---shop", "shop", "1.2.3")
	cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
	installed(t, "ns-a---web", "shop", "1.2.3")
	cli.WriteRecord(t, "ns-a---web", "ns-a", "web", "registry.example.org/mirror/shop")
}

// T-5709
func TestTwoProductsOnOneChartNameAreLeftAsTheyRunWithoutArgo(t *testing.T) {
	spReleaseWorld(t)
	shop, web := spSnapshot(t, "workspace/ns-a---shop"), spSnapshot(t, "workspace/ns-a---web")
	p := pass(t, world{namespaces: "ns-a", export: tpExport(tpShopR, tpShopC, spWebR, spWebC)})
	if got := spHelmNaming(p.Commands(), "shop"); len(got) != 0 {
		t.Fatalf("helm commands for the shared release: %v", got)
	}
	if !reflect.DeepEqual(spSnapshot(t, "workspace/ns-a---shop"), shop) || !reflect.DeepEqual(spSnapshot(t, "workspace/ns-a---web"), web) {
		t.Fatal("a directory changed")
	}
	if got := p.WatcherLists(); !reflect.DeepEqual(got, []string{"ns-a"}) {
		t.Fatalf("watcher namespace lists %q", got)
	}
	// A pass later the pair is repaired: the product that stays is accepted.
	p = pass(t, world{namespaces: "ns-a", export: tpExport(tpShopR, tpShopC)})
	if events := tpEventsOf(p.Events(), "ns-a---shop"); len(events) != 0 {
		t.Fatalf("events %+v", events)
	}
}

// T-5711
func TestTheSharedRulesAreDecidedAndLoggedInADryRun(t *testing.T) {
	for _, c := range []struct {
		name  string
		world func(t *testing.T)
		out   string
		dirs  []string
		chart []string
	}{
		{"shared name", spShopWorld, tpExport(tpShopR, tpShopC, spOtherC, tpOkR, tpOkC), []string{"workspace/ns-a---shop"}, []string{"shop", "other"}},
		{"shared release", spReleaseWorld, tpExport(tpShopR, tpShopC, spWebR, spWebC), []string{"workspace/ns-a---shop", "workspace/ns-a---web"}, []string{"shop"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			lines := func(dry bool) ([]string, []cli.Rec, map[string]string) {
				c.world(t)
				cli.DryRun = dry
				t.Cleanup(func() { cli.DryRun = false })
				logs := cli.ObserveLog(t)
				p := pass(t, world{namespaces: "ns-a", export: c.out})
				var got []string
				for _, e := range logs.All() {
					if e.Message == "deployment refused" {
						m := e.ContextMap()
						got = append(got, m["key"].(string)+" "+m["namespace"].(string)+" "+m["rules"].(string))
					}
				}
				files := map[string]string{}
				for _, d := range c.dirs {
					for k, v := range spSnapshot(t, d) {
						files[k] = v
					}
				}
				return got, p.Commands(), files
			}
			normal, _, _ := lines(false)
			dry, cmds, after := lines(true)
			if len(normal) == 0 || !reflect.DeepEqual(normal, dry) {
				t.Fatalf("lines: normal %v, dry run %v", normal, dry)
			}
			for _, chart := range c.chart {
				if got := spHelmNaming(cmds, chart); len(got) != 0 {
					t.Fatalf("helm commands for %s in a dry run: %v", chart, got)
				}
			}
			c.world(t)
			before := map[string]string{}
			for _, d := range c.dirs {
				for k, v := range spSnapshot(t, d) {
					before[k] = v
				}
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatal("a directory of a refused entry changed in a dry run")
			}
		})
	}
}
