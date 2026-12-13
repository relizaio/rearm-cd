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

// Edges of the rules SHARED_NAME and SHARED_RELEASE: which entries of a name
// are compared, which names count as holders of a release, the agent's own
// releases without the agent's own entry, and what is left of the answer once
// the entries of a set are taken out.

import (
	"reflect"
	"testing"
)

// snAccepted is the accepted entries as "name address version", in order.
func snAccepted(d DecodedExport) []string {
	out := []string{}
	for _, rd := range d.Deployments {
		out = append(out, rd.Name.String()+" "+rd.ArtUri.String()+" "+rd.ArtVersion.String())
	}
	return out
}

// snRefused is the refused entries as "key namespace rules", in order.
func snRefused(d DecodedExport) []string {
	out := []string{}
	for _, r := range d.Refused {
		out = append(out, r.Key+" "+r.Namespace+" "+ruleNames(r.Rules))
	}
	return out
}

// snExport decodes the entries in the given order alone.
func snExport(t *testing.T, entries ...[]string) DecodedExport {
	t.Helper()
	var all []string
	for _, e := range entries {
		all = append(all, e...)
	}
	d, err := DecodeExport(pinExport(all...))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func snExpect(t *testing.T, d DecodedExport, accepted []string, refused []string) {
	t.Helper()
	if got := snAccepted(d); !reflect.DeepEqual(got, accepted) {
		t.Errorf("accepted %q, want %q", got, accepted)
	}
	if got := snRefused(d); !reflect.DeepEqual(got, refused) {
		t.Errorf("refused %q, want %q", got, refused)
	}
}

func TestEveryEntryOfASharedNameIsComparedWithTheOthers(t *testing.T) {
	withAgentState(t)
	a := snEntry("ns-a---shop", snAddrA, "1.2.3")
	b := snEntry("ns-a---shop", snAddrA, "1.2.4")
	refused := "ns-a---shop ns-a SHARED_NAME"
	for name, entries := range map[string][][]string{
		"the third differs":  {a, a, b},
		"the second differs": {a, b, a},
		"the first differs":  {b, a, a},
		"two and two":        {a, a, b, b},
	} {
		t.Run(name, func(t *testing.T) {
			var want []string
			for range entries {
				want = append(want, refused)
			}
			snExpect(t, snExport(t, entries...), []string{}, want)
		})
	}
}

// Each name is compared with its own first entry, not with the first entry of
// the export.
func TestTwinsAfterAnotherEntryStayAccepted(t *testing.T) {
	withAgentState(t)
	twin := snEntry("ns-a---shop", snAddrA, "1.2.3")
	d := snExport(t, snEntry("ns-a---web", snAddrB, "2.0.0"), twin, twin)
	accepted := "ns-a---shop " + snAddrA + " 1.2.3"
	snExpect(t, d, []string{"ns-a---web " + snAddrB + " 2.0.0", accepted, accepted}, []string{})
}

func TestWhatMakesAnotherChartOfOneName(t *testing.T) {
	withAgentState(t)
	refused := []string{"ns-a---shop ns-a SHARED_NAME", "ns-a---shop ns-a SHARED_NAME"}
	t.Run("another registry with the same chart part", func(t *testing.T) {
		d := snDecode(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), snEntry("ns-a---shop", "registry.example.org/mirror/shop", "1.2.3"))
		snExpect(t, d, []string{}, refused)
	})
	t.Run("a digest on one entry only", func(t *testing.T) {
		with := []string{trRelease("ns-a---shop", "2.0.1"), snChart("ns-a---shop", snAddrA, "1.2.3", "aa11")}
		without := []string{snChart("ns-a---shop", snAddrA, "1.2.3", "")}
		snExpect(t, snDecode(t, with, without), []string{}, refused)
	})
}

// Two spellings of one name are one holder of the release.
func TestTwoSpellingsOfOneNameWithOneChartStayAccepted(t *testing.T) {
	withAgentState(t)
	d := snExport(t, snEntry("ns-a---My Shop", snAddrA, "1.2.3"), snEntry("ns-a---my-shop", snAddrA, "1.2.3"))
	accepted := "ns-a---my-shop " + snAddrA + " 1.2.3"
	snExpect(t, d, []string{accepted, accepted}, []string{})
}

// Names on one release are refused whether their chart addresses are equal or
// only end in the same part, and however many they are.
func TestEveryNameOnOneReleaseIsRefused(t *testing.T) {
	withAgentState(t)
	refused := []string{"ns-a---shop ns-a SHARED_RELEASE", "ns-a---web ns-a SHARED_RELEASE"}
	t.Run("two names with one chart address", func(t *testing.T) {
		d := snExport(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), snEntry("ns-a---web", snAddrA, "1.2.3"))
		snExpect(t, d, []string{}, refused)
	})
	t.Run("three names", func(t *testing.T) {
		d := snExport(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), snEntry("ns-a---web", snAddrA, "1.2.3"), snEntry("ns-a---api", snAddrA, "1.2.3"))
		snExpect(t, d, []string{}, append(refused, "ns-a---api ns-a SHARED_RELEASE"))
	})
}

// ReARM names the namespace of the agent's own entry, wherever the agent runs,
// so that entry holds its release there too.
func TestTheOwnEntryHoldsItsReleaseWhenTheAgentRunsElsewhere(t *testing.T) {
	withAgentState(t)
	RearmCdNamespace = "agents-1"
	const own = "registry.relizahub.com/library/rearm-cd"
	d := snExport(t,
		snEntry("rearm-cd---ReARM CD", own, "1.2.4"),
		snEntry("rearm-cd---shop", "registry.example.org/mirror/rearm-cd", "1.0.0"))
	snExpect(t, d, []string{"rearm-cd---rearm-cd " + own + " 1.2.4"}, []string{"rearm-cd---shop rearm-cd SHARED_RELEASE"})
}

// An entry to uninstall has no chart, so two of them share no release.
func TestEntriesToUninstallTakeNoPartInTheSharedRelease(t *testing.T) {
	withAgentState(t)
	gone := func(group string) []string {
		return []string{trRelease(group, "2.0.1"), trStub(group, "UNINSTALL"), snChart(group, snAddrA, "1.2.3", "")}
	}
	d := snExport(t, gone("ns-a---shop"), gone("ns-a---web"))
	snExpect(t, d, []string{"ns-a---shop  ", "ns-a---web  "}, []string{})
}

// The releases of the agent and of its watcher are held in the agent's
// namespace, whether or not the export holds the agent's own entry.
func TestTheReleasesOfTheAgentAreHeldInTheAgentsNamespace(t *testing.T) {
	withAgentState(t)
	for _, agentNs := range []string{"rearm-cd", "agents-1"} {
		for _, part := range []string{"rearm-cd", "rearm-watcher"} {
			t.Run(agentNs+"/"+part, func(t *testing.T) {
				RearmCdNamespace = agentNs
				address := "registry.example.org/mirror/" + part
				d := snExport(t, snEntry(agentNs+"---shop", address, "1.0.0"))
				snExpect(t, d, []string{}, []string{agentNs + "---shop " + agentNs + " SHARED_RELEASE"})
				d = snExport(t, snEntry("ns-a---shop", address, "1.0.0"))
				snExpect(t, d, []string{"ns-a---shop " + address + " 1.0.0"}, []string{})
			})
		}
	}
	t.Run("the namespace rearm-cd of an agent that runs elsewhere", func(t *testing.T) {
		RearmCdNamespace = "agents-1"
		address := "registry.example.org/mirror/rearm-watcher"
		d := snExport(t, snEntry("rearm-cd---shop", address, "1.0.0"))
		snExpect(t, d, []string{"rearm-cd---shop " + address + " 1.0.0"}, []string{})
	})
}

// Taking the entries of a set out keeps the order of the others and leaves
// each refused entry with its own key, namespace, claim and watched namespace.
func TestTheOtherEntriesKeepTheirPlaceAndOrder(t *testing.T) {
	withAgentState(t)
	const webAddr = "registry.example.org/mirror/web"
	gone := []string{trRelease("ns-a---gone", "2.0.1"), trStub("ns-a---gone", "UNINSTALL"), snChart("ns-a---gone", snAddrA, "1.2.3", "")}
	d := snExport(t,
		gone,
		snEntry("ns-a---one", "registry.example.com/charts/one", "1.0.0"),
		snEntry("ns-b---shop", snAddrA, "1.2.3"),
		snEntry("ns-a---two", "registry.example.com/charts/two", "2.0.0"),
		snEntry("ns-c---web", webAddr, "1.2.3"),
		snEntry("ns-b---shop", snAddrA, "1.2.4"),
		snEntry("ns-c---web", webAddr, "1.2.4"),
		snEntry("ns-a---three", "registry.example.com/charts/three", "3.0.0"))
	snExpect(t, d,
		[]string{
			"ns-a---gone  ",
			"ns-a---one registry.example.com/charts/one 1.0.0",
			"ns-a---two registry.example.com/charts/two 2.0.0",
			"ns-a---three registry.example.com/charts/three 3.0.0",
		},
		[]string{
			"ns-b---shop ns-b SHARED_NAME",
			"ns-c---web ns-c SHARED_NAME",
			"ns-b---shop ns-b SHARED_NAME",
			"ns-c---web ns-c SHARED_NAME",
		})
	if got, want := namesOf(d.Seen), []string{"ns-b---shop", "ns-c---web", "ns-b---shop", "ns-c---web"}; !reflect.DeepEqual(got, want) {
		t.Errorf("seen %q, want %q", got, want)
	}
	watch := []string{}
	for _, ns := range d.Watch {
		watch = append(watch, ns.String())
	}
	if want := []string{"ns-b", "ns-c", "ns-b", "ns-c"}; !reflect.DeepEqual(watch, want) {
		t.Errorf("watch %q, want %q", watch, want)
	}
}
