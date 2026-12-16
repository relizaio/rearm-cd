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

// The words of the README about a dry run over the shared rules, tied to what
// the agent does. The sentence says what is logged (a line that names the
// rule), what is not (the fixed sentence of the rule: it goes to the report to
// ReARM only), what is decided, and that nothing is reported. Each name the
// README quotes is taken from the README and looked for in the log of a real
// pass, so that a README and a log line that drift apart fail here, and not
// only a README that differs from a copy of itself in a test.

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

func rcReadme(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../README.md")
	if os.IsNotExist(err) {
		t.Skip("README.md is outside the build context of the agent image; the test runs in a full checkout")
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// rcBetween is the text between the first open and the next close behind it.
func rcBetween(t *testing.T, text, open, close string) string {
	t.Helper()
	if strings.Count(text, open) != 1 {
		t.Fatalf("the text holds %q %d times, want once", open, strings.Count(text, open))
	}
	rest := text[strings.Index(text, open)+len(open):]
	end := strings.Index(rest, close)
	if end < 0 {
		t.Fatalf("no %q after %q", close, open)
	}
	return rest[:end]
}

// rcLooking is the paragraph "Looking before the upgrade" of the README.
func rcLooking(t *testing.T) string {
	t.Helper()
	readme := rcReadme(t)
	const open = "**Looking before the upgrade.** "
	if strings.Count(readme, open) != 1 {
		t.Fatalf("the README holds the paragraph %d times, want once", strings.Count(readme, open))
	}
	para := readme[strings.Index(readme, open):]
	if end := strings.Index(para, "\n\n"); end >= 0 {
		para = para[:end]
	}
	return para
}

// rcDryRunSection is the section "Dry Run Mode" of the README.
func rcDryRunSection(t *testing.T) string {
	t.Helper()
	readme := rcReadme(t)
	const heading = "\n## Dry Run Mode\n"
	if strings.Count(readme, heading) != 1 {
		t.Fatalf("the README holds the section %d times, want once", strings.Count(readme, heading))
	}
	section := readme[strings.Index(readme, heading)+len(heading):]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	return section
}

// rcSharedSection is the section of the README on shared names and releases.
func rcSharedSection(t *testing.T) string {
	t.Helper()
	readme := rcReadme(t)
	const heading = "\n## Deployments that share a name or a release\n"
	start := strings.Index(readme, heading)
	if start < 0 || strings.Count(readme, heading) != 1 {
		t.Fatalf("the README holds the section %d times, want once", strings.Count(readme, heading))
	}
	section := readme[start+len(heading):]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	return section
}

// rcRulesOfTheTable are the rule names of the table of the section on shared
// names and releases, in the order of its rows.
func rcRulesOfTheTable(t *testing.T) []string {
	t.Helper()
	readme := rcReadme(t)
	start := strings.Index(readme, "\n## Deployments that share a name or a release\n")
	if start < 0 {
		t.Fatal("the README has no section on shared names and releases")
	}
	section := readme[start:]
	if end := strings.Index(section[10:], "\n## "); end >= 0 {
		section = section[:end+10]
	}
	var rules []string
	for _, m := range regexp.MustCompile("(?m)^\\| `([A-Z_]+)` \\|").FindAllStringSubmatch(section, -1) {
		rules = append(rules, m[1])
	}
	return rules
}

// rcWorld is a pass over the shared rules: what is on the volume, the entries
// of the export, and the lines of refusals it must write, key by key.
type rcWorld struct {
	name    string
	setup   func(t *testing.T)
	answer  func(w world) func(string, []string) (string, bool)
	ns      string
	export  []string
	refused map[string][]string // key -> the text of the field rules of each line of its refusals
}

// rcTotal is the number of lines of refusals.
func rcTotal(refused map[string][]string) int {
	n := 0
	for _, lines := range refused {
		n += len(lines)
	}
	return n
}

var (
	rcAgentRelease = tpRelease("rearm-cd---shop")
	rcAgentChart   = tpComp("file", "rearm-cd---shop", "registry.example.org/mirror/rearm-watcher", "1.0.0")
)

func rcWorlds() []rcWorld {
	plain := func(w world) func(string, []string) (string, bool) { return w.answer }
	return []rcWorld{
		{"one name on two charts", spShopWorld, plain, "ns-a",
			[]string{tpShopR, tpShopC, spOtherC, tpOkR, tpOkC},
			map[string][]string{"ns-a---shop": {"SHARED_NAME", "SHARED_NAME"}}},
		{"one release under two names", spReleaseWorld, plain, "ns-a",
			[]string{tpShopR, tpShopC, spWebR, spWebC},
			map[string][]string{"ns-a---shop": {"SHARED_RELEASE"}, "ns-a---web": {"SHARED_RELEASE"}}},
		{"a name on two charts, one of them the chart of a release that a second name holds", func(t *testing.T) { spReleaseWorld(t); tpOkWorld(t) }, plain, "ns-a",
			[]string{tpShopR, tpShopC, spOtherC, spWebR, spWebC, tpOkR, tpOkC},
			map[string][]string{"ns-a---shop": {"SHARED_NAME, SHARED_RELEASE", "SHARED_NAME, SHARED_RELEASE"}, "ns-a---web": {"SHARED_RELEASE"}}},
		{"a product in the namespace of rearm-cd on the chart of the watcher", inWorkspace, plain, "rearm-cd",
			[]string{rcAgentRelease, rcAgentChart},
			map[string][]string{"rearm-cd---shop": {"SHARED_RELEASE"}}},
	}
}

// rcPass runs one pass of the world, dry or not, and gives the recorder and the
// lines the agent's logger of the package cli wrote, as maps with the message
// under msg and the level under level. The lines are those of an observer,
// which no sampling of the process logger thins out: that logger lets only
// the first 100 lines of one message through in a second, and a package of
// many passes in a second would lose lines of the claim under test.
func rcPass(t *testing.T, c rcWorld, dry bool, argo ...bool) (*cli.PassRecorder, []map[string]any) {
	t.Helper()
	c.setup(t)
	if len(argo) > 0 && argo[0] {
		cli.WithArgo(t)
	}
	cli.DryRun = dry
	t.Cleanup(func() { cli.DryRun = false })
	logs := cli.ObserveLog(t)
	p := pass(t, world{namespaces: c.ns, export: tpExport(c.export...)})
	var lines []map[string]any
	for _, e := range logs.All() {
		l := e.ContextMap()
		l["msg"], l["level"] = e.Message, e.Level.String()
		lines = append(lines, l)
	}
	return p, lines
}

// rcRefusedLines are the lines of the log whose message is exactly msg.
func rcRefusedLines(lines []map[string]any, msg string) []map[string]any {
	var found []map[string]any
	for _, l := range lines {
		if l["msg"] == msg {
			found = append(found, l)
		}
	}
	return found
}

// rcKeyRules are the key and the rules of each line of refusals.
func rcKeyRules(t *testing.T, lines []map[string]any, msg string) map[string][]string {
	t.Helper()
	got := map[string][]string{}
	for _, l := range rcRefusedLines(lines, msg) {
		key, _ := l["key"].(string)
		rules, _ := l["rules"].(string)
		got[key] = append(got[key], rules)
	}
	return got
}

// The sentence of the README names the line of a refusal and says that it
// names the rule. The line is looked for by the name the README gives it, in
// the log of a pass and of a dry pass over each case; its fields are the key,
// the namespace and the rules, and each rule is one the README table names.
func TestTheLineTheReadmeNamesIsTheLineOfARefusalWithTheRuleInAPassAndInADryRun(t *testing.T) {
	para := rcLooking(t)
	line := rcBetween(t, para, "(the line `", "` names the rule)")
	table := rcRulesOfTheTable(t)
	if !reflect.DeepEqual(table, []string{string(cli.RuleSharedName), string(cli.RuleSharedRelease)}) {
		t.Fatalf("the rules of the table: %v", table)
	}
	for _, c := range rcWorlds() {
		for _, dry := range []bool{false, true} {
			name := c.name
			if dry {
				name += ", dry run"
			}
			t.Run(name, func(t *testing.T) {
				_, lines := rcPass(t, c, dry)
				found := rcRefusedLines(lines, line)
				if len(found) != rcTotal(c.refused) {
					t.Fatalf("%d lines named %q: %v", len(found), line, found)
				}
				for _, l := range found {
					if l["level"] != "warn" || l["namespace"] != c.ns || len(l) != 5 {
						t.Errorf("fields of the line: %v", l)
					}
				}
				if got := rcKeyRules(t, lines, line); !reflect.DeepEqual(got, c.refused) {
					t.Errorf("keys and rules: %v, want %v", got, c.refused)
				}
				for key, texts := range c.refused {
					for _, rule := range strings.Split(strings.Join(texts, ", "), ", ") {
						known := false
						for _, r := range table {
							known = known || r == rule
						}
						if !known {
							t.Errorf("%s: the log names the rule %q, which the README table does not", key, rule)
						}
					}
				}
			})
		}
	}
}

// The log holds the rule and never the sentence: the fixed sentence goes to
// the report to ReARM, which the README says is not sent under a dry run. The
// beginning of the sentence is the one the README quotes for the instance's
// page; a pass sends it for each refused entry, a dry pass sends nothing and
// says only how many reports it would have sent.
func TestTheSentenceOfARefusalGoesToTheReportAndNeverToTheLogAndADryRunSendsNone(t *testing.T) {
	section := rcDryRunSection(t)
	para := rcLooking(t)
	if strings.Contains(para, "its sentence") || strings.Contains(para, "and the sentence") {
		t.Errorf("the paragraph says that a sentence is logged: %q", para)
	}
	readme := rcReadme(t)
	begin := rcBetween(t, readme, "the instance's page on ReARM lists the entry with a message that begins \"", "\"")
	would := rcBetween(t, section, "(one line `", "` gives the count)")
	for _, c := range rcWorlds() {
		t.Run(c.name, func(t *testing.T) {
			for _, dry := range []bool{false, true} {
				p, lines := rcPass(t, c, dry)
				for _, l := range lines {
					for k, v := range l {
						if s, ok := v.(string); ok && strings.Contains(s, begin) {
							t.Errorf("dry=%v: the log holds the sentence in the field %s: %q", dry, k, s)
						}
					}
				}
				events := p.Events()
				countLines := rcRefusedLines(lines, would)
				if dry {
					if len(events) != 0 {
						t.Errorf("a dry pass sent %d events: %+v", len(events), events)
					}
					if len(countLines) != 1 || countLines[0]["count"] != int64(rcTotal(c.refused)) {
						t.Errorf("lines %q: %v, want one with count %d", would, countLines, rcTotal(c.refused))
					}
					for _, cmd := range p.Commands() {
						if cmd.Program == cli.RearmCliApp && len(cmd.Args) > 1 && cmd.Args[0] == "devops" &&
							(cmd.Args[1] == "instevent" || cmd.Args[1] == "instdata") {
							t.Errorf("a dry pass ran %s %v", cmd.Program, cmd.Args)
						}
					}
					continue
				}
				if len(countLines) != 0 {
					t.Errorf("a pass logs %q: %v", would, countLines)
				}
				// The events of the refusals; another entry of the world may report
				// a failure of its own, which is none of the claim.
				var refusals []cli.DeployFailure
				for _, e := range events {
					if _, ok := c.refused[e.DeploymentName]; ok {
						refusals = append(refusals, e)
					}
				}
				if len(refusals) != rcTotal(c.refused) {
					t.Fatalf("a pass sent %d events of refusals, want %d: %+v", len(refusals), rcTotal(c.refused), events)
				}
				for _, e := range refusals {
					if !strings.HasPrefix(e.Message, begin) {
						t.Errorf("event %+v does not begin %q", e, begin)
					}
					texts := c.refused[e.DeploymentName][0]
					word := "rule"
					if strings.Contains(texts, ",") {
						word = "rules"
					}
					if !strings.Contains(e.Message, " "+word+" "+texts+".") {
						t.Errorf("event %+v does not name %s %q", e, word, texts)
					}
				}
			}
		})
	}
}

// The README says in two places what the line of a refusal holds: in the
// paragraph on the rules and in the sentence on the dry run. The log of a pass
// and of a dry pass holds the rule and never the fixed sentence (the tests
// above), so each place may say that the line names the rule, and no place of
// the sections on shared names and on a dry run may say that the log holds a
// sentence, a text or a message: those are the report to ReARM.
func TestEveryPlaceTheReadmeSaysWhatTheLineOfARefusalHoldsSaysItNamesTheRule(t *testing.T) {
	readme := rcReadme(t)
	line := rcBetween(t, rcLooking(t), "(the line `", "` names the rule)")
	clauses := regexp.MustCompile("the line `"+regexp.QuoteMeta(line)+"` ([^,)]*)").FindAllStringSubmatch(readme, -1)
	if len(clauses) != 2 {
		t.Fatalf("the README speaks of the line %q %d times, want 2", line, len(clauses))
	}
	for _, c := range clauses {
		if c[1] != "names the rule" {
			t.Errorf("the README says that the line %q %s", line, c[1])
		}
	}
	for name, text := range map[string]string{"the section on shared names and releases": rcSharedSection(t), "the section Dry Run Mode": rcDryRunSection(t)} {
		for _, word := range []string{"sentence", "message"} {
			for _, at := range regexp.MustCompile(`(?i)[^.]*\b`+word+`\b[^.]*\.`).FindAllString(text, -1) {
				if strings.Contains(strings.ToLower(at), "log") {
					t.Errorf("%s says %q of the log: %q", name, word, at)
				}
			}
		}
	}
}

// "Decided as in every pass": a dry pass refuses the entries that a pass
// refuses, with the same rules, in each case the README names, and under
// Argo CD the shared release is not a rule in either (the table says
// "without Argo CD only"), while the shared name is.
func TestADryPassDecidesTheRefusalsOfAPassInEveryCaseOfTheReadmeAndWithArgoCD(t *testing.T) {
	pass2 := func(t *testing.T, c rcWorld, argo, dry bool) map[string][]string {
		_, lines := rcPass(t, c, dry, argo)
		return rcKeyRules(t, lines, "deployment refused")
	}
	for _, c := range rcWorlds() {
		t.Run(c.name, func(t *testing.T) {
			normal, dry := pass2(t, c, false, false), pass2(t, c, false, true)
			if !reflect.DeepEqual(normal, c.refused) || !reflect.DeepEqual(dry, c.refused) {
				t.Errorf("without Argo CD: a pass refused %v, a dry pass %v, want %v", normal, dry, c.refused)
			}
			// With Argo CD only the shared name stays a rule.
			want := map[string][]string{}
			for key, texts := range c.refused {
				for _, rules := range texts {
					if rules == "SHARED_NAME" || rules == "SHARED_NAME, SHARED_RELEASE" {
						want[key] = append(want[key], "SHARED_NAME")
					}
				}
			}
			if len(want) == 0 {
				want = map[string][]string{}
			}
			normal, dry = pass2(t, c, true, false), pass2(t, c, true, true)
			if !reflect.DeepEqual(normal, want) || !reflect.DeepEqual(dry, want) {
				t.Errorf("with Argo CD: a pass refused %v, a dry pass %v, want %v", normal, dry, want)
			}
		})
	}
}

// "The releases of rearm-cd itself and of its watcher are kept in every case":
// a product of the namespace of rearm-cd whose chart ends in rearm-cd or
// rearm-watcher leaves the plan, and the release is not uninstalled, in a pass
// and in a dry pass; the directory of the product goes in a pass and stays in a
// dry pass, and the line that says why the release stays names the agent as
// its owner.
func TestTheReleaseOfTheAgentAndOfItsWatcherIsKeptWhenAProductOnItsChartNameLeaves(t *testing.T) {
	for _, chart := range []string{"rearm-cd", "rearm-watcher"} {
		for _, dry := range []bool{false, true} {
			name := chart
			if dry {
				name += ", dry run"
			}
			t.Run(name, func(t *testing.T) {
				inWorkspace(t)
				tpOkWorld(t)
				installed(t, "rearm-cd---shop", chart, "1.0.0")
				cli.WriteRecord(t, "rearm-cd---shop", "rearm-cd", "shop", "registry.example.org/mirror/"+chart)
				cli.DryRun = dry
				t.Cleanup(func() { cli.DryRun = false })
				logs := cli.ObserveLog(t)
				p := pass(t, world{namespaces: "ns-a", export: tpExport(tpOkR, tpOkC)})
				var lines []map[string]any
				for _, e := range logs.All() {
					l := e.ContextMap()
					l["msg"] = e.Message
					lines = append(lines, l)
				}
				for _, c := range p.Commands() {
					if c.Program == cli.HelmApp && len(c.Args) > 0 && c.Args[0] == "uninstall" {
						t.Errorf("a release was uninstalled: %v", c.Args)
					}
				}
				kept := rcRefusedLines(lines, "release kept, another deployment runs it")
				if len(kept) != 1 || kept[0]["owner"] != "rearm-cd" || kept[0]["chart"] != chart ||
					kept[0]["namespace"] != "rearm-cd" || kept[0]["directory"] != "rearm-cd---shop" {
					t.Errorf("the line of the kept release: %v", kept)
				}
				if got := exists(t, "workspace/rearm-cd---shop"); got != dry {
					t.Errorf("the directory exists: %v, want %v", got, dry)
				}
				if got := len(rcRefusedLines(lines, "DRY_RUN: would remove the directory")); got != map[bool]int{true: 1, false: 0}[dry] {
					t.Errorf("%d lines of would remove the directory", got)
				}
			})
		}
	}
}
