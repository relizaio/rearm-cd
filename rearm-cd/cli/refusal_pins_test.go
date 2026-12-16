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

// Pins for the refusal, its report, its log lines and the summary line of a
// pass: the exact bytes of an event, the cut at 253, the level and the fields
// of every line, the ten names, and each count of the summary on its own.

import (
	"fmt"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

// pinSentence is the fixed sentence of a refusal for the rule words.
func pinSentence(word, names string) string {
	return "refused by rearm-cd before any command, " + word + " " + names +
		". The value does not pass the rule of that name in the rearm-cd README. The deployment is left as it runs and rearm-cd does nothing for this entry, neither an upgrade nor an uninstall, until the value is corrected on ReARM."
}

// pinFields is the keys of a logged line, in the order they were written.
func pinFields(fields []zapcore.Field) []string {
	var keys []string
	for _, f := range fields {
		keys = append(keys, f.Key)
	}
	return keys
}

func TestARefusalEventHasExactlyTheseBytes(t *testing.T) {
	for _, c := range []struct {
		key, ns, phase string
		rules          []Rule
		want           DeployFailure
	}{
		{"ns-a---shop", "ns-a", PhaseUnknown, []Rule{RuleVersion},
			DeployFailure{DeploymentName: "ns-a---shop", Namespace: "ns-a", Phase: "UNKNOWN", FailureClass: "UNKNOWN", Message: pinSentence("rule", "VERSION")}},
		{"k", "", PhaseSecrets, []Rule{RuleName},
			DeployFailure{DeploymentName: "k", Phase: "SECRETS", FailureClass: "UNKNOWN", Message: pinSentence("rule", "NAME")}},
		{"k", "n", PhaseHelmUninstall, []Rule{RuleRecord},
			DeployFailure{DeploymentName: "k", Namespace: "n", Phase: "HELM_UNINSTALL", FailureClass: "UNKNOWN", Message: pinSentence("rule", "RECORD")}},
		{"k", "n", PhaseHelmInstall, []Rule{RuleGroup, RuleNamespace, RuleProduct},
			DeployFailure{DeploymentName: "k", Namespace: "n", Phase: "HELM_INSTALL", FailureClass: "UNKNOWN", Message: pinSentence("rules", "GROUP, NAMESPACE, PRODUCT")}},
		{"k", "n", PhaseUnknown, []Rule{RuleChartPart, RuleVersion},
			DeployFailure{DeploymentName: "k", Namespace: "n", Phase: "UNKNOWN", FailureClass: "UNKNOWN", Message: pinSentence("rules", "CHART_PART, VERSION")}},
	} {
		DrainDeployFailures()
		RecordRefusal(c.key, c.ns, c.phase, c.rules)
		events := DrainDeployFailures()
		if len(events) != 1 || events[0] != c.want {
			t.Errorf("%+v: events %+v", c, events)
		}
		if len(c.want.Message) > 400 || strings.ContainsAny(c.want.Message, ":=\n") {
			t.Errorf("message %q", c.want.Message)
		}
	}
}

func TestARefusalKeyAndNamespaceAreCutAtExactly253(t *testing.T) {
	for _, n := range []int{252, 253, 254, 300} {
		DrainDeployFailures()
		RecordRefusal(strings.Repeat("a", n), strings.Repeat("N", n), PhaseUnknown, []Rule{RuleVersion})
		events := DrainDeployFailures()
		want := n
		if want > 253 {
			want = 253
		}
		if len(events) != 1 || events[0].DeploymentName != strings.Repeat("a", want) || events[0].Namespace != strings.Repeat("N", want) {
			t.Errorf("%d: %d and %d bytes", n, len(events[0].DeploymentName), len(events[0].Namespace))
		}
	}
	// A cut never leaves half an escape: 63 escapes are 252 bytes, a 64th does not fit.
	DrainDeployFailures()
	RecordRefusal(strings.Repeat("\n", 100), "", PhaseUnknown, []Rule{RuleVersion})
	if got := DrainDeployFailures()[0].DeploymentName; got != strings.Repeat(`\x0a`, 63) {
		t.Errorf("escapes cut to %d bytes: %q", len(got), got)
	}
	DrainDeployFailures()
	RecordRefusal(strings.Repeat("a", 251)+"\\\\", "", PhaseUnknown, []Rule{RuleVersion})
	if got := DrainDeployFailures()[0].DeploymentName; got != strings.Repeat("a", 251)+`\\` {
		t.Errorf("a backslash at the cut: %d bytes: %q", len(got), got)
	}
}

func TestARefusalEscapesTheKeyAndSendsTheNamespaceAsWritten(t *testing.T) {
	for _, c := range []struct{ key, ns, wantKey, wantNs string }{
		{"a\\b", "n", `a\\b`, "n"}, {"a\rb\x1bc", "n", `a\x0db\x1bc`, "n"}, {"\u00e9", "\u00e9", `\xc3\xa9`, "\u00e9"},
		{"k", "Ns A", "k", "Ns A"}, {"k", "n\nm", "k", ""}, {"k", "n\x7fm", "k", ""}, {"k", "n\u0085m", "k", ""}, {"k", "n\xffm", "k", ""},
		{"k", "n\u00a0m", "k", "n\u00a0m"}, {"k", "", "k", ""},
	} {
		DrainDeployFailures()
		RecordRefusal(c.key, c.ns, PhaseUnknown, []Rule{RuleVersion})
		events := DrainDeployFailures()
		if len(events) != 1 || events[0].DeploymentName != c.wantKey || events[0].Namespace != c.wantNs {
			t.Errorf("%q %q: %+v", c.key, c.ns, events)
		}
	}
}

func TestEachRefusedEntryIsOneWarningWithItsKeyNamespaceAndRules(t *testing.T) {
	withAgentState(t)
	logs := observeLog(t)
	DrainDeployFailures()
	bad, plain := goldenEntry(), goldenEntry()
	bad.Group = "Ns\u00e9---a\nb"
	plain.Group, plain.Version = "ns-a---plain", "1 2"
	d, err := DecodeExport(exportJSON(bad, plain))
	if err != nil || len(d.Refused) != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	ReportRefusedEntries(d.Refused)
	lines := logs.All()
	if len(lines) != 2 {
		t.Fatalf("%d lines: %v", len(lines), lines)
	}
	for i, want := range []struct{ key, ns, rules string }{
		{`ns\xc3\xa9---a\x0ab`, `Ns\xc3\xa9`, "NAMESPACE, PRODUCT"}, {"ns-a---plain", "ns-a", "VERSION"},
	} {
		line := lines[i]
		ctx := line.ContextMap()
		if line.Level != zapcore.WarnLevel || line.Message != "deployment refused" || fmt.Sprint(pinFields(line.Context)) != "[key namespace rules]" ||
			ctx["key"] != want.key || ctx["namespace"] != want.ns || ctx["rules"] != want.rules {
			t.Errorf("line %d: %s %q %v", i, line.Level, line.Message, ctx)
		}
	}
	events := DrainDeployFailures()
	if len(events) != 2 ||
		events[0] != (DeployFailure{DeploymentName: `ns\xc3\xa9---a\x0ab`, Namespace: "Ns\u00e9", Phase: "UNKNOWN", FailureClass: "UNKNOWN", Message: pinSentence("rules", "NAMESPACE, PRODUCT")}) ||
		events[1] != (DeployFailure{DeploymentName: "ns-a---plain", Namespace: "ns-a", Phase: "UNKNOWN", FailureClass: "UNKNOWN", Message: pinSentence("rule", "VERSION")}) {
		t.Errorf("events %+v", events)
	}
}

func TestTheKeyOfARefusedEntryIsNeverCutTwiceOrEscapedTwice(t *testing.T) {
	withAgentState(t)
	observeLog(t)
	DrainDeployFailures()
	e := goldenEntry()
	e.Group = "ns-a---" + strings.Repeat("\n", 70)
	d, err := DecodeExport(exportJSON(e))
	if err != nil || len(d.Refused) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	if want := "ns-a---" + strings.Repeat(`\x0a`, 61); d.Refused[0].Key != want {
		t.Errorf("key of %d bytes: %q", len(d.Refused[0].Key), d.Refused[0].Key)
	}
	ReportRefusedEntries(d.Refused)
	if got := DrainDeployFailures()[0].DeploymentName; got != d.Refused[0].Key {
		t.Errorf("the event holds %q, the line holds %q", got, d.Refused[0].Key)
	}
}

// pinCounts is a decoded export with these counts.
func pinCounts(entries, accepted, skipped, refused int) DecodedExport {
	return DecodedExport{Entries: entries, Deployments: make([]RearmDeployment, accepted), Skipped: skipped, Refused: make([]RefusedEntry, refused)}
}

func pinResetSummary() {
	exportCountsMu.Lock()
	lastExportCounts = nil
	exportCountsMu.Unlock()
}

func TestTheSummaryLineHasEveryCountInItsPlace(t *testing.T) {
	logs := observeLog(t)
	pinResetSummary()
	LogExportChecked(pinCounts(7, 2, 3, 4), []string{"x", "a\nb", "c", "d", "e"})
	lines := logs.All()
	if len(lines) != 1 {
		t.Fatalf("%d lines", len(lines))
	}
	line := lines[0]
	ctx := line.ContextMap()
	if line.Level != zapcore.InfoLevel || line.Message != "export checked" ||
		fmt.Sprint(pinFields(line.Context)) != "[entries accepted skipped refused unknownDirectories unknownDirectoryNames credentialsWithoutNamedHost withoutDigest digestMismatch]" ||
		ctx["entries"] != int64(7) || ctx["accepted"] != int64(2) || ctx["skipped"] != int64(3) || ctx["refused"] != int64(4) || ctx["unknownDirectories"] != int64(5) ||
		fmt.Sprint(ctx["unknownDirectoryNames"]) != `[x a\x0ab c d e]` {
		t.Errorf("%s %q %v", line.Level, line.Message, ctx)
	}
}

func TestTheSummaryIsLoggedAgainWhenAnyOneCountChanges(t *testing.T) {
	logs := observeLog(t)
	unknown := []string{"u1", "u2", "u3"}
	base := func() (DecodedExport, []string) { return pinCounts(5, 2, 1, 2), unknown }
	variants := map[string]func() (DecodedExport, []string){
		"entries":            func() (DecodedExport, []string) { return pinCounts(6, 2, 1, 2), unknown },
		"accepted":           func() (DecodedExport, []string) { return pinCounts(5, 3, 1, 2), unknown },
		"skipped":            func() (DecodedExport, []string) { return pinCounts(5, 2, 2, 2), unknown },
		"refused":            func() (DecodedExport, []string) { return pinCounts(5, 2, 1, 3), unknown },
		"unknownDirectories": func() (DecodedExport, []string) { return pinCounts(5, 2, 1, 2), unknown[:2] },
	}
	for what, variant := range variants {
		pinResetSummary()
		before := len(logs.All())
		d, u := base()
		LogExportChecked(d, u)
		LogExportChecked(d, u)
		if got := len(logs.All()) - before; got != 1 {
			t.Errorf("%s: the same counts twice gave %d lines", what, got)
		}
		d, u = variant()
		LogExportChecked(d, u)
		if got := len(logs.All()) - before; got != 2 {
			t.Errorf("%s: a change of this count alone gave %d lines in all", what, got)
		}
		LogExportChecked(d, u)
		if got := len(logs.All()) - before; got != 2 {
			t.Errorf("%s: the changed counts twice gave %d lines in all", what, got)
		}
		d, u = base()
		LogExportChecked(d, u)
		if got := len(logs.All()) - before; got != 3 {
			t.Errorf("%s: going back gave %d lines in all", what, got)
		}
	}
}

func TestTheSummaryNamesAtMostTenUnknownDirectoriesInTheOrderGiven(t *testing.T) {
	logs := observeLog(t)
	all := []string{"m", "c", "k", "a", "z", "b", "y", "d", "x", "e", "w", "f"}
	for _, n := range []int{0, 1, 9, 10, 11, 12} {
		pinResetSummary()
		before := len(logs.All())
		LogExportChecked(pinCounts(1, 1, 0, 0), all[:n])
		line := logs.All()[before]
		want := n
		if want > 10 {
			want = 10
		}
		ctx := line.ContextMap()
		names := fmt.Sprint(ctx["unknownDirectoryNames"])
		if ctx["unknownDirectories"] != int64(n) || names != fmt.Sprint(all[:want]) {
			t.Errorf("%d unknown: count %v names %s", n, ctx["unknownDirectories"], names)
		}
	}
}

func TestTheStartUpCheckSaysWhereTheNamespaceCameFromAndNeverItsValue(t *testing.T) {
	for _, c := range []struct{ source, want string }{
		{agentNamespaceVariable, "rearm-cd stops: MY_NAMESPACE is not a Kubernetes namespace name (rule NAMESPACE)"},
		{secretsNamespaceSource, "rearm-cd stops: the Argo CD namespace found in the cluster is not a Kubernetes namespace name (rule NAMESPACE)"},
	} {
		for _, bad := range []string{"a b", "Rearm", "a_b", "a\n", " ", strings.Repeat("a", 64), "-a", "a-"} {
			if err := checkAgentNamespace(c.source, bad); err == nil || err.Error() != c.want {
				t.Errorf("%s %q: %v", c.source, bad, err)
			}
		}
		for _, good := range []string{"", "a", "rearm-cd", "argocd", strings.Repeat("a", 63), "0", "a-0"} {
			if err := checkAgentNamespace(c.source, good); err != nil {
				t.Errorf("%s %q: %v", c.source, good, err)
			}
		}
	}
	if agentNamespaceVariable != "MY_NAMESPACE" {
		t.Errorf("the variable is %q", agentNamespaceVariable)
	}
}
