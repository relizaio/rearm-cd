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

// A dry run over the shared rules, looked at whole: the README says that under
// DRY_RUN the refusals of shared names and releases are decided and logged, and
// that nothing is written and nothing is reported to ReARM. These tests take a
// snapshot of the whole working directory (the workspace and everything beside
// it), allow the pass only commands that read, and count what the pass logs.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// sdReadOnly says that a command only reads: a Helm list, a kubectl get, and
// the two calls of the CLI that fetch the plan and its properties.
func sdReadOnly(c cli.Rec) bool {
	if len(c.Args) == 0 {
		return false
	}
	switch c.Program {
	case cli.HelmApp:
		return c.Args[0] == "list"
	case cli.KubectlApp:
		return c.Args[0] == "get"
	case cli.RearmCliApp:
		return len(c.Args) > 1 && c.Args[0] == "devops" && (c.Args[1] == "exportinst" || c.Args[1] == "instprops")
	}
	return false
}

// sdSentenceStart is how every fixed sentence of a refusal begins.
const sdSentenceStart = "refused by rearm-cd before any command"

type sdWorld struct {
	name    string
	setup   func(t *testing.T)
	export  []string
	answer  func(w world) func(string, []string) (string, bool)
	refused map[string]int // rule -> lines of "deployment refused"
	logs    []string       // lines the pass must write, so that the pass did look at the case
}

func sdPlain(w world) func(string, []string) (string, bool) { return w.answer }

func sdWorlds() []sdWorld {
	return []sdWorld{
		{"one name on two charts", spShopWorld,
			[]string{tpShopR, tpShopC, spOtherC, tpOkR, tpOkC}, sdPlain,
			map[string]int{"SHARED_NAME": 2}, []string{"DRY_RUN: would report"}},
		{"one release under two names", spReleaseWorld,
			[]string{tpShopR, tpShopC, spWebR, spWebC}, sdPlain,
			map[string]int{"SHARED_RELEASE": 2}, []string{"DRY_RUN: would report"}},
		{"one name on two charts, nothing on the volume", inWorkspace,
			[]string{tpShopR, tpShopC, spOtherC, tpOkR, tpOkC}, sdPlain,
			map[string]int{"SHARED_NAME": 2}, []string{"DRY_RUN: would report"}},
		{"one release under two names, nothing on the volume", inWorkspace,
			[]string{tpShopR, tpShopC, spWebR, spWebC}, sdPlain,
			map[string]int{"SHARED_RELEASE": 2}, []string{"DRY_RUN: would report"}},
		{"a product renamed into a held name", func(t *testing.T) {
			inWorkspace(t)
			tpOkWorld(t)
			installed(t, "ns-a---shop", "shop", "1.2.3")
			cli.WriteRecord(t, "ns-a---shop", "ns-a", "shop", chartAddress)
			cli.WriteRecord(t, "ns-a---old-name", "ns-a", "other", scOtherAddress)
		}, []string{tpOkR, tpOkC, tpShopR, tpShopC, spOtherC}, sdPlain,
			map[string]int{"SHARED_NAME": 2}, []string{"DRY_RUN: would remove the directory", "DRY_RUN: would report"}},
		{"one of two products on a release leaves", func(t *testing.T) {
			spReleaseWorld(t)
			scSteady(t, "ns-a---shop")
		}, []string{tpShopR, tpShopC}, func(w world) func(string, []string) (string, bool) { return scRunning(w) },
			nil, []string{"release kept, another deployment runs it", "DRY_RUN: would remove the directory"}},
	}
}

// Under DRY_RUN a pass over each case of the shared rules changes nothing in
// the working directory, runs only commands that read, sends nothing to ReARM,
// writes the lines of the refusals, and writes the line that counts the
// reports it would have sent.
func TestADryRunPassOverTheSharedRulesWritesNothingAnywhere(t *testing.T) {
	for _, c := range sdWorlds() {
		t.Run(c.name, func(t *testing.T) {
			c.setup(t)
			before := spSnapshot(t, ".")
			cli.DryRun = true
			t.Cleanup(func() { cli.DryRun = false })
			p, lines := passWithLog(t, c.answer(world{namespaces: "ns-a", export: tpExport(c.export...)}))
			if after := spSnapshot(t, "."); !reflect.DeepEqual(before, after) {
				t.Errorf("the working directory changed: before %d entries, after %d", len(before), len(after))
				for k, v := range after {
					if old, ok := before[k]; !ok || old != v {
						t.Errorf("  changed or new: %s", k)
					}
				}
				for k := range before {
					if _, ok := after[k]; !ok {
						t.Errorf("  gone: %s", k)
					}
				}
			}
			for _, cmd := range p.Commands() {
				if !sdReadOnly(cmd) {
					t.Errorf("a command that is not a read: %s %v", cmd.Program, cmd.Args)
				}
			}
			if got := p.Events(); len(got) != 0 {
				t.Errorf("events were sent: %+v", got)
			}
			rules := map[string]int{}
			for _, l := range logged(lines, "deployment refused") {
				rules[l["rules"].(string)]++
			}
			if len(rules) == 0 {
				rules = nil
			}
			if !reflect.DeepEqual(rules, c.refused) {
				t.Errorf("lines of refusals by rule: %v, want %v", rules, c.refused)
			}
			for _, msg := range c.logs {
				if got := logged(lines, msg); len(got) == 0 {
					t.Errorf("no line %q", msg)
				}
			}
		})
	}
}

// The log line of a refusal names the key, the namespace and the rule (seven
// fields with the level, the time and the caller). The fixed sentence of the
// rule is in the report to ReARM and is not in the log, in a pass and in a dry
// run alike: a reader of the agent's log finds the rule name and reads the
// sentence on ReARM or in the README.
func TestTheLogOfAPassHoldsTheRuleOfARefusalAndNotItsSentence(t *testing.T) {
	for _, dry := range []bool{false, true} {
		for _, c := range sdWorlds()[:2] {
			name := c.name
			if dry {
				name += ", dry run"
			}
			t.Run(name, func(t *testing.T) {
				c.setup(t)
				cli.DryRun = dry
				t.Cleanup(func() { cli.DryRun = false })
				p, lines := passWithLog(t, c.answer(world{namespaces: "ns-a", export: tpExport(c.export...)}))
				refused := logged(lines, "deployment refused")
				if len(refused) != 2 {
					t.Fatalf("%d lines of refusals: %v", len(refused), refused)
				}
				for _, l := range refused {
					if len(l) != 7 || l["key"] == nil || l["namespace"] != "ns-a" || l["level"] != "warn" || l["rules"] == nil {
						t.Errorf("fields of the line: %v", l)
					}
				}
				for _, l := range lines {
					for k, v := range l {
						if s, ok := v.(string); ok && strings.Contains(s, sdSentenceStart) {
							t.Errorf("the log holds a sentence of a refusal (field %s): %q", k, s)
						}
					}
				}
				if dry {
					if got := len(p.Events()); got != 0 {
						t.Errorf("%d events were sent", got)
					}
				} else if got := len(p.Events()); got != 2 {
					t.Errorf("%d events, want 2", got)
				}
			})
		}
	}
}
