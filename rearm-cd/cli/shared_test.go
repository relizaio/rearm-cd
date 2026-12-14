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

// Decode-level tests of the rules SHARED_NAME and SHARED_RELEASE: what is one
// deployment name, what differs, which names hold a release, and the agent's
// own entry. Every test decodes the export in more than one order and checks
// that the answers are equal.

import (
	"reflect"
	"strings"
	"testing"
)

// snChart is the chart of an entry: the group, an address and a version, with
// an optional digest (SHA-256, the hex given).
func snChart(group, address, version, hex string) string {
	extra := ""
	if hex != "" {
		extra = `,"hashes":[{"alg":"SHA-256","content":"` + hex + `"}]`
	}
	return pinComponent("file", group, address, version, HelmMimeType, extra)
}

// snEntry is the application component and the chart of an entry.
func snEntry(group, address, version string) []string {
	return []string{trRelease(group, "2.0.1"), snChart(group, address, version, "")}
}

// snDecode decodes the export of the entries, once per ordering of the
// entries (as given and reversed), and returns the first answer after it has
// checked that the answers have the same refused keys and rules and the same
// accepted names.
func snDecode(t *testing.T, entries ...[]string) DecodedExport {
	t.Helper()
	var forward, backward []string
	for _, e := range entries {
		forward = append(forward, e...)
	}
	for i := len(entries) - 1; i >= 0; i-- {
		backward = append(backward, entries[i]...)
	}
	a, err := DecodeExport(pinExport(forward...))
	if err != nil {
		t.Fatal(err)
	}
	b, err := DecodeExport(pinExport(backward...))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snSummary(a), snSummary(b)) {
		t.Fatalf("the order of the export changes the answer:\n%v\n%v", snSummary(a), snSummary(b))
	}
	return a
}

// snSummary is what an answer decides, independent of the order: the sorted
// accepted names and the sorted refused keys with their rules.
func snSummary(d DecodedExport) map[string]string {
	out := map[string]string{}
	for _, rd := range d.Deployments {
		out["accepted "+rd.Name.String()+" "+rd.ArtUri.String()+" "+rd.ArtVersion.String()] = "ok"
	}
	for _, r := range d.Refused {
		out["refused "+r.Key+" "+r.Namespace+" "+string(append([]byte(nil), ruleNames(r.Rules)...))] = "x"
	}
	return out
}

const (
	snAddrA = "registry.example.com/charts/shop"
	snAddrB = "registry.example.org/other/web"
)

// T-5700
func TestTwoChartsOnOneNameAreRefusedWithSharedNameAlone(t *testing.T) {
	withAgentState(t)
	d := snDecode(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), snEntry("ns-a---shop", snAddrB, "1.2.3"))
	if len(d.Deployments) != 0 || len(d.Refused) != 2 {
		t.Fatalf("%+v", d)
	}
	for _, r := range d.Refused {
		if r.Key != "ns-a---shop" || r.Namespace != "ns-a" || !reflect.DeepEqual(r.Rules, []Rule{RuleSharedName}) {
			t.Fatalf("refused %+v", r)
		}
	}
	if got := namesOf(d.Seen); len(got) == 0 || got[0] != "ns-a---shop" {
		t.Fatalf("seen %q", got)
	}
	if len(d.Watch) != 2 || d.Watch[0].String() != "ns-a" {
		t.Fatalf("watch %v", d.Watch)
	}
}

// T-5701
func TestWhatIsOneNameAndWhatDiffers(t *testing.T) {
	withAgentState(t)
	t.Run("letter case and a blank against a dash are one name", func(t *testing.T) {
		d := snDecode(t, snEntry("ns-a---My Shop", snAddrA, "1.2.3"), snEntry("ns-a---my-shop", snAddrB, "1.2.3"))
		if len(d.Deployments) != 0 || len(d.Refused) != 2 {
			t.Fatalf("%+v", d)
		}
	})
	t.Run("a version alone refuses", func(t *testing.T) {
		d := snDecode(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), snEntry("ns-a---shop", snAddrA, "1.2.4"))
		if len(d.Deployments) != 0 || len(d.Refused) != 2 {
			t.Fatalf("%+v", d)
		}
	})
	t.Run("a digest alone refuses", func(t *testing.T) {
		one := []string{trRelease("ns-a---shop", "2.0.1"), snChart("ns-a---shop", snAddrA, "1.2.3", "aa11")}
		two := []string{snChart("ns-a---shop", snAddrA, "1.2.3", "bb22")}
		d := snDecode(t, one, two)
		if len(d.Deployments) != 0 || len(d.Refused) != 2 || !reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleSharedName}) {
			t.Fatalf("%+v", d)
		}
	})
	t.Run("twins stay accepted, once each", func(t *testing.T) {
		d := snDecode(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), snEntry("ns-a---shop", snAddrA, "1.2.3"))
		if len(d.Deployments) != 2 || len(d.Refused) != 0 {
			t.Fatalf("%+v", d)
		}
	})
	t.Run("one product name in two namespaces is accepted", func(t *testing.T) {
		d := snDecode(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), snEntry("ns-b---shop", snAddrB, "1.2.3"))
		if len(d.Deployments) != 2 || len(d.Refused) != 0 {
			t.Fatalf("%+v", d)
		}
	})
	t.Run("an entry refused for its version takes no part", func(t *testing.T) {
		d := snDecode(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), snEntry("ns-a---shop", snAddrB, "not a version"))
		if len(d.Deployments) != 1 || d.Deployments[0].ArtUri.String() != snAddrA || len(d.Refused) != 1 ||
			!reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleVersion}) {
			t.Fatalf("%+v", d)
		}
	})
	t.Run("the types NONE and UNINSTALL take no part", func(t *testing.T) {
		none := []string{trRelease("ns-a---shop", "2.0.1"), trStub("ns-a---shop", "NONE"), snChart("ns-a---shop", snAddrA, "1.2.3", ""), snChart("ns-a---shop", snAddrB, "1.2.3", "")}
		d := snDecode(t, none)
		if len(d.Deployments) != 0 || len(d.Refused) != 0 || d.Skipped != 2 {
			t.Fatalf("NONE: %+v", d)
		}
		gone := []string{trRelease("ns-a---shop", "2.0.1"), trStub("ns-a---shop", "UNINSTALL"), snChart("ns-a---shop", snAddrA, "1.2.3", ""), snChart("ns-a---shop", snAddrB, "1.2.3", "")}
		d = snDecode(t, gone)
		if len(d.Deployments) != 2 || len(d.Refused) != 0 {
			t.Fatalf("UNINSTALL: %+v", d)
		}
	})
}

// T-5702
func TestTwoNamesOnOneReleaseAreRefusedWithoutArgo(t *testing.T) {
	withAgentState(t)
	same := snEntry("ns-a---shop", snAddrA, "1.2.3")
	other := snEntry("ns-a---web", "registry.example.org/mirror/shop", "1.2.3")
	d := snDecode(t, same, other)
	if len(d.Deployments) != 0 || len(d.Refused) != 2 {
		t.Fatalf("%+v", d)
	}
	for _, r := range d.Refused {
		if !reflect.DeepEqual(r.Rules, []Rule{RuleSharedRelease}) {
			t.Fatalf("refused %+v", r)
		}
	}
	d = snDecode(t, same, snEntry("ns-b---web", "registry.example.org/mirror/shop", "1.2.3"))
	if len(d.Deployments) != 2 || len(d.Refused) != 0 {
		t.Fatalf("the same part in two namespaces: %+v", d)
	}
	WithArgo(t)
	d = snDecode(t, same, other)
	if len(d.Deployments) != 2 || len(d.Refused) != 0 {
		t.Fatalf("with Argo CD: %+v", d)
	}
}

// T-5703
func TestANameThatBreaksBothRulesTakesTheGeneralSentence(t *testing.T) {
	withAgentState(t)
	d := snDecode(t,
		snEntry("ns-a---shop", snAddrA, "1.2.3"),
		snEntry("ns-a---shop", "registry.example.org/mirror/shop2", "1.2.3"),
		snEntry("ns-a---web", "registry.example.org/mirror/shop", "1.2.3"))
	if len(d.Deployments) != 0 || len(d.Refused) != 3 {
		t.Fatalf("%+v", d)
	}
	for _, r := range d.Refused {
		switch r.Key {
		case "ns-a---shop":
			// The rules are those of the name: both entries carry both.
			if !reflect.DeepEqual(r.Rules, []Rule{RuleSharedName, RuleSharedRelease}) {
				t.Fatalf("refused %+v", r)
			}
		case "ns-a---web":
			if !reflect.DeepEqual(r.Rules, []Rule{RuleSharedRelease}) {
				t.Fatalf("refused %+v", r)
			}
		default:
			t.Fatalf("refused %+v", r)
		}
	}
	both := 0
	for _, r := range d.Refused {
		if len(r.Rules) == 2 {
			both++
			if got := refusalMessage(r.Rules); strings.Contains(got, "rule SHARED_NAME.") || !strings.Contains(got, "rules SHARED_NAME, SHARED_RELEASE.") {
				t.Fatalf("the sentence of two rules: %q", got)
			}
		}
	}
	if both != 2 {
		t.Fatalf("%d entries carry both rules: %+v", both, d.Refused)
	}
}

// T-5704
func TestTheAgentsOwnReleasesAreNeverRefusedByTheSharedRules(t *testing.T) {
	withAgentState(t)
	own := snEntry("rearm-cd---ReARM CD", "registry.relizahub.com/library/rearm-cd", "1.2.4")
	t.Run("another entry on the own name or release is refused", func(t *testing.T) {
		d := snDecode(t, own, snEntry("rearm-cd---rearm-cd", "registry.example.org/mirror/other", "1.0.0"))
		if len(d.Deployments) != 1 || d.Deployments[0].ArtVersion.String() != "1.2.4" || len(d.Refused) != 1 ||
			!reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleSharedName}) {
			t.Fatalf("on the name: %+v", d)
		}
		d = snDecode(t, own, snEntry("rearm-cd---shop", "registry.example.org/mirror/rearm-cd", "1.0.0"))
		if len(d.Deployments) != 1 || len(d.Refused) != 1 || !reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleSharedRelease}) || d.Refused[0].Key != "rearm-cd---shop" {
			t.Fatalf("on the release: %+v", d)
		}
	})
	t.Run("the chart of the watcher in the agent's namespace", func(t *testing.T) {
		// Argo CD, set below, ends with this sub test.
		withAgentState(t)
		d := snDecode(t, snEntry("rearm-cd---shop", "registry.example.org/mirror/rearm-watcher", "1.0.0"))
		if len(d.Deployments) != 0 || len(d.Refused) != 1 || !reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleSharedRelease}) {
			t.Fatalf("in the agent's namespace: %+v", d)
		}
		d = snDecode(t, snEntry("ns-a---shop", "registry.example.org/mirror/rearm-watcher", "1.0.0"))
		if len(d.Deployments) != 1 || len(d.Refused) != 0 {
			t.Fatalf("in another namespace: %+v", d)
		}
		WithArgo(t)
		d = snDecode(t, snEntry("rearm-cd---shop", "registry.example.org/mirror/rearm-watcher", "1.0.0"))
		if len(d.Deployments) != 1 || len(d.Refused) != 0 {
			t.Fatalf("with Argo CD: %+v", d)
		}
	})
	t.Run("two own entries that differ are both kept, in export order", func(t *testing.T) {
		d, err := DecodeExport(pinExport(append(own, snEntry("rearm-cd---rearm-cd", "registry.example.org/mirror/rearm-cd", "1.0.0")...)...))
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Deployments) != 2 || len(d.Refused) != 0 ||
			d.Deployments[0].ArtVersion.String() != "1.2.4" || d.Deployments[1].ArtVersion.String() != "1.0.0" {
			t.Fatalf("%+v", d)
		}
		d, err = DecodeExport(pinExport(append(own, append(snEntry("rearm-cd---rearm-cd", "registry.example.org/mirror/rearm-cd", "1.0.0"), snEntry("rearm-cd---rearm-cd", "registry.example.org/x/not-own", "1.0.0")...)...)...))
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Deployments) != 2 || len(d.Refused) != 1 || d.Refused[0].Key != "rearm-cd---rearm-cd" ||
			!reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleSharedName}) {
			t.Fatalf("a third entry that is not own: %+v", d)
		}
	})
}

// T-5710
func TestTheSentencesOfTheSharedRules(t *testing.T) {
	for rule, other := range map[Rule]Rule{RuleSharedName: RuleSharedRelease, RuleSharedRelease: RuleSharedName} {
		got := refusalMessage([]Rule{rule})
		if strings.Contains(got, "\n") || strings.ContainsAny(got, ":=") || len(got) > 450 {
			t.Errorf("%s: %d characters, a line break, a colon or an equals sign: %q", rule, len(got), got)
		}
		if !strings.HasPrefix(got, "refused by rearm-cd before any command, rule "+string(rule)+".") || strings.Contains(got, string(other)) {
			t.Errorf("%s: %q", rule, got)
		}
	}
	if refusalMessage([]Rule{RuleSharedName}) == refusalMessage([]Rule{RuleSharedRelease}) {
		t.Error("the two rules share a sentence")
	}
}
