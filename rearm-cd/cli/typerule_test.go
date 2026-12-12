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

// Tests of the rule for the integration type of a deployment name: every
// application component of a name may vote, wherever it stands, and the
// agent's own entry is always managed. Each test builds the export once per
// listed sequence of its components and asserts the written expectation for
// each, then that the decoded results are equal to each other.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	cdx "github.com/CycloneDX/cyclonedx-go"
)

// trProps writes the properties of a component, given as name, value pairs.
func trProps(pairs ...string) string {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, `{"name":`+q(pairs[i])+`,"value":`+q(pairs[i+1])+`}`)
	}
	return `,"properties":[` + strings.Join(parts, ",") + `]`
}

// trRelease is the application component of a product release: a version,
// CONFIGURATION and no type.
func trRelease(group string, version string) string {
	return pinComponent("application", group, "shop", version, "", trProps("CONFIGURATION", "default"))
}

// trChart is the chart of an entry, version 1.2.3, without a hash.
func trChart(group string, address string) string {
	return pinComponent("file", group, address, "1.2.3", HelmMimeType, "")
}

// trStub is the application component of an entry of the given type: no
// version, CONFIGURATION and the type.
func trStub(group string, word string) string {
	return pinComponent("application", group, "shop", "", "", trProps("CONFIGURATION", "default", "reliza:devops:integrationType", word))
}

// The golden entry of these tests: namespace ns-a, product shop.
var (
	trR = trRelease("ns-a---shop", "2.0.1")
	trC = trChart("ns-a---shop", "registry.example.com/charts/shop")
	trN = trStub("ns-a---shop", "NONE")
	trU = trStub("ns-a---shop", "UNINSTALL")
)

// trDecodeEach decodes the export once per sequence of components and checks
// each result; then it checks that the results are equal.
func trDecodeEach(t *testing.T, sequences [][]string, check func(t *testing.T, d DecodedExport)) {
	t.Helper()
	withAgentState(t)
	var results []DecodedExport
	for i, seq := range sequences {
		d, err := DecodeExport(pinExport(seq...))
		if err != nil {
			t.Fatalf("sequence %d: %v", i, err)
		}
		t.Run("sequence", func(t *testing.T) { check(t, d) })
		results = append(results, d)
	}
	for i := 1; i < len(results); i++ {
		if !reflect.DeepEqual(results[i], results[0]) {
			t.Fatalf("sequence %d decodes otherwise than sequence 0:\n%+v\n%+v", i, results[i], results[0])
		}
	}
}

func trHeld(t *testing.T, d DecodedExport) {
	t.Helper()
	if len(d.Deployments) != 0 || len(d.Refused) != 0 || d.Skipped != 1 || !reflect.DeepEqual(namesOf(d.Seen), []string{"ns-a---shop"}) {
		t.Fatalf("%+v", d)
	}
}

func trRemoved(t *testing.T, d DecodedExport) {
	t.Helper()
	if len(d.Deployments) != 1 || d.Deployments[0].Name.String() != "ns-a---shop" || d.Deployments[0].IntegrationType != "UNINSTALL" ||
		len(d.Refused) != 0 || len(d.Seen) != 0 {
		t.Fatalf("%+v", d)
	}
}

func trConflict(t *testing.T, d DecodedExport) {
	t.Helper()
	if len(d.Deployments) != 0 || len(d.Refused) != 1 {
		t.Fatalf("%+v", d)
	}
	r := d.Refused[0]
	if r.Key != "ns-a---shop" || r.Namespace != "ns-a" || !reflect.DeepEqual(r.Rules, []Rule{"TYPE_CONFLICT"}) {
		t.Fatalf("refused %+v", r)
	}
	if !reflect.DeepEqual(namesOf(d.Seen), []string{"ns-a---shop"}) || len(d.Watch) != 1 || d.Watch[0].String() != "ns-a" {
		t.Fatalf("seen %q watch %v", namesOf(d.Seen), d.Watch)
	}
}

func trManaged(t *testing.T, d DecodedExport) {
	t.Helper()
	if len(d.Deployments) != 1 || d.Deployments[0].Name.String() != "ns-a---shop" || d.Deployments[0].IntegrationType != "" || len(d.Refused) != 0 {
		t.Fatalf("%+v", d)
	}
}

// T-4320
func TestTheTypeOfANameIsAFunctionOfTwoFacts(t *testing.T) {
	for _, c := range []struct {
		hold, remove bool
		want         IntegrationType
		conflict     bool
	}{
		{false, false, "", false},
		{true, false, "NONE", false},
		{false, true, "UNINSTALL", false},
		{true, true, "", true},
	} {
		got, conflict := typeVotes{hold: c.hold, remove: c.remove}.verdict()
		if got != c.want || conflict != c.conflict {
			t.Errorf("hold %v remove %v: %q %v, want %q %v", c.hold, c.remove, got, conflict, c.want, c.conflict)
		}
	}
}

// T-4321
func TestOnlyTheExactWordsNoneAndUninstallVote(t *testing.T) {
	for _, c := range []struct {
		word         string
		hold, remove bool
	}{
		{"NONE", true, false},
		{"UNINSTALL", false, true},
		{"", false, false},
		{"TARGET", false, false},
		{"FOLLOW", false, false},
		{"INTEGRATE", false, false},
		{"none", false, false},
		{"Uninstall", false, false},
		{" NONE", false, false},
		{"NONE ", false, false},
		{"HOLD", false, false},
	} {
		stub := cdx.Component{Type: "application", Name: "shop", Group: "ns-a---shop",
			Properties: &[]cdx.Property{{Name: "CONFIGURATION", Value: "default"}, {Name: "reliza:devops:integrationType", Value: c.word}}}
		got := votesByName([]cdx.Component{stub})
		if want := map[string]typeVotes{"ns-a---shop": {hold: c.hold, remove: c.remove}}; !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v, want %+v", c.word, got, want)
		}
	}
}

// T-4322
func TestAReleaseWithAHoldIsHeldInEveryOrder(t *testing.T) {
	trDecodeEach(t, [][]string{{trR, trC, trN}, {trN, trR, trC}, {trC, trN, trR}}, trHeld)
}

// T-4323
func TestAReleaseWithARemovalIsUninstalledInEveryOrder(t *testing.T) {
	trDecodeEach(t, [][]string{{trR, trC, trU}, {trU, trR, trC}, {trC, trU, trR}}, trRemoved)
}

// T-4324
func TestAHoldAndARemovalAreAConflictInEveryOrder(t *testing.T) {
	trDecodeEach(t, [][]string{{trR, trC, trN, trU}, {trR, trC, trU, trN}, {trU, trN, trR, trC}, {trN, trC, trU, trR}}, trConflict)
}

// T-4325
func TestVotesOfOneKindGiveThatKind(t *testing.T) {
	n1 := pinComponent("application", "ns-a---shop", "shop", "", "", trProps("CONFIGURATION", "a.yaml", "reliza:devops:integrationType", "NONE"))
	n2 := pinComponent("application", "ns-a---shop", "shop", "", "", trProps("CONFIGURATION", "b.yaml", "reliza:devops:integrationType", "NONE"))
	u1 := pinComponent("application", "ns-a---shop", "shop", "", "", trProps("CONFIGURATION", "a.yaml", "reliza:devops:integrationType", "UNINSTALL"))
	u2 := pinComponent("application", "ns-a---shop", "shop", "", "", trProps("CONFIGURATION", "b.yaml", "reliza:devops:integrationType", "UNINSTALL"))
	t.Run("two holds", func(t *testing.T) {
		trDecodeEach(t, [][]string{{trR, trC, n1, n2}, {trR, trC, n2, n1}}, trHeld)
	})
	t.Run("two removals", func(t *testing.T) {
		trDecodeEach(t, [][]string{{trR, trC, u1, u2}, {trR, trC, u2, u1}}, trRemoved)
	})
}

// T-4326
func TestTwoReleasesOfOneNameAreManaged(t *testing.T) {
	// The type only: the app version follows the later application component,
	// as before; which settings apply is not decided by the type rule.
	first, second := trRelease("ns-a---shop", "2.0.1"), trRelease("ns-a---shop", "2.0.2")
	withAgentState(t)
	for _, seq := range [][]string{{first, second, trC}, {second, first, trC}} {
		d, err := DecodeExport(pinExport(seq...))
		if err != nil {
			t.Fatal(err)
		}
		trManaged(t, d)
	}
}

// T-4327
func TestATargetStubDoesNotVote(t *testing.T) {
	target := trStub("ns-a---shop", "TARGET")
	t.Run("with a hold", func(t *testing.T) {
		trDecodeEach(t, [][]string{{trC, target, trN}, {trC, trN, target}}, trHeld)
	})
	t.Run("with a release alone", func(t *testing.T) {
		trDecodeEach(t, [][]string{{trR, trC, target}}, trManaged)
	})
}

// T-4328
func TestAVoteCountsOnceHoweverOftenItIsCast(t *testing.T) {
	trDecodeEach(t, [][]string{
		{trC, trN, trU, trN},
		{trC, trU, trN, trN},
		{trC, trN, trR, trN, trU},
	}, trConflict)
}

// T-4329
func TestTheKeyIsTheDerivedName(t *testing.T) {
	t.Run("names that derive alike", func(t *testing.T) {
		withAgentState(t)
		d, err := DecodeExport(pinExport(
			trStub("ns-a---My Shop", "NONE"),
			trStub("ns-a---my-shop", "UNINSTALL"),
			trChart("ns-a---My Shop", "registry.example.com/charts/shop")))
		if err != nil || len(d.Deployments) != 0 || len(d.Refused) != 1 || d.Refused[0].Key != "ns-a---my-shop" ||
			!reflect.DeepEqual(d.Refused[0].Rules, []Rule{"TYPE_CONFLICT"}) {
			t.Fatalf("%+v %v", d, err)
		}
	})
	t.Run("entries that do not share a name behave as before", func(t *testing.T) {
		withAgentState(t)
		d, err := DecodeExport(pinExport(
			trRelease("ns-a---shop", "2.0.1"), trChart("ns-a---shop", "registry.example.com/charts/shop"),
			trRelease("ns-a---cart", "2.0.1"), trChart("ns-a---cart", "registry.example.com/charts/cart"),
			trRelease("ns-b---shop", "2.0.1"), trChart("ns-b---shop", "registry.example.com/charts/shop"),
			trStub("ns-a---shop", "UNINSTALL"),
			trStub("ns-b---shop", "NONE")))
		if err != nil || len(d.Refused) != 0 || len(d.Deployments) != 2 {
			t.Fatalf("%+v %v", d, err)
		}
		got := [][2]string{
			{d.Deployments[0].Name.String(), string(d.Deployments[0].IntegrationType)},
			{d.Deployments[1].Name.String(), string(d.Deployments[1].IntegrationType)},
		}
		if want := [][2]string{{"ns-a---shop", "UNINSTALL"}, {"ns-a---cart", ""}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("deployments %q, want %q", got, want)
		}
		if !reflect.DeepEqual(namesOf(d.Seen), []string{"ns-b---shop"}) {
			t.Fatalf("seen %q", namesOf(d.Seen))
		}
	})
}

// T-4330
func TestOneComponentWithBothTypesIsAConflict(t *testing.T) {
	both := pinComponent("application", "ns-a---shop", "shop", "", "", trProps("reliza:devops:integrationType", "NONE", "reliza:devops:integrationType", "UNINSTALL"))
	reversed := pinComponent("application", "ns-a---shop", "shop", "", "", trProps("reliza:devops:integrationType", "UNINSTALL", "reliza:devops:integrationType", "NONE"))
	trDecodeEach(t, [][]string{{trR, trC, both}, {trR, trC, reversed}}, trConflict)
}

// T-4331
func TestAConflictIsRefusedWithThatRuleAlone(t *testing.T) {
	withAgentState(t)
	d, err := DecodeExport(pinExport(trChart("ns-a---shop", "registry.example.com/charts/"), trN, trU))
	if err != nil || len(d.Refused) != 1 || !reflect.DeepEqual(d.Refused[0].Rules, []Rule{"TYPE_CONFLICT"}) {
		t.Fatalf("an address that ends in a slash: %+v %v", d, err)
	}
	d, err = DecodeExport(pinExport(trChart("a b---shop", "registry.example.com/charts/shop"), trStub("a b---shop", "NONE"), trStub("a b---shop", "UNINSTALL")))
	if err != nil || len(d.Refused) != 1 || !reflect.DeepEqual(d.Refused[0].Rules, []Rule{"TYPE_CONFLICT"}) {
		t.Fatalf("a namespace a b: %+v %v", d, err)
	}
	if !reflect.DeepEqual(namesOf(d.Seen), []string{"a-b---shop"}) || len(d.Watch) != 0 {
		t.Fatalf("seen %q watch %v", namesOf(d.Seen), d.Watch)
	}
}

// The agent's own four components, as ReARM writes them: an application
// component without a type, the chart, and two containers.
const (
	trOwnApp       = `{"type":"application","name":"ReARM CD","group":"rearm-cd---ReARM CD","version":"26.12.1","properties":[{"name":"CONFIGURATION","value":"default"}]}`
	trOwnChart     = `{"type":"file","name":"registry.relizahub.com/library/rearm-cd","group":"rearm-cd---ReARM CD","version":"1.2.4","mime-type":"application/vnd.cncf.helm.config.v1+json","hashes":[{"alg":"SHA-256","content":"0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0"}]}`
	trOwnContainer = `{"type":"container","name":"registry.relizahub.com/library/rearm-cd-app","group":"rearm-cd---ReARM CD","version":"26.12.1"}`
	trOwnWatcher   = `{"type":"container","name":"registry.relizahub.com/library/rearm-watcher","group":"rearm-cd---ReARM CD","version":"0.1.25"}`
)

// trHubExport is an export as ReARM writes it: the release components of two
// namespaces, then their stubs, then the agent's own components. extra goes
// at the place given by at: before the agent's components, after them, or
// between its application component and its chart.
func trHubExport(at string, extra ...string) string {
	head := []string{
		`{"type":"application","name":"shop","group":"ns-a---shop","version":"2.0.1","properties":[{"name":"CONFIGURATION","value":"values-prod.yaml"}]}`,
		`{"type":"file","name":"registry.example.com/charts/shop","group":"ns-a---shop","version":"1.2.3","mime-type":"application/vnd.cncf.helm.config.v1+json"}`,
		`{"type":"application","name":"cart","group":"ns-b---cart","version":"3.0.0","properties":[{"name":"CONFIGURATION","value":"default"}]}`,
		`{"type":"file","name":"registry.example.com/charts/cart","group":"ns-b---cart","version":"4.5.6","mime-type":"application/vnd.cncf.helm.config.v1+json"}`,
		`{"type":"application","name":"shop","group":"ns-a---shop","version":"","properties":[{"name":"CONFIGURATION","value":"default"},{"name":"reliza:devops:integrationType","value":"NONE"}]}`,
		`{"type":"application","name":"cart","group":"ns-b---cart","version":"","properties":[{"name":"CONFIGURATION","value":"default"},{"name":"reliza:devops:integrationType","value":"UNINSTALL"}]}`,
	}
	var comps []string
	comps = append(comps, head...)
	switch at {
	case "before":
		comps = append(comps, extra...)
		comps = append(comps, trOwnApp, trOwnChart, trOwnContainer, trOwnWatcher)
	case "between":
		comps = append(comps, trOwnApp)
		comps = append(comps, extra...)
		comps = append(comps, trOwnChart, trOwnContainer, trOwnWatcher)
	default:
		comps = append(comps, trOwnApp, trOwnChart, trOwnContainer, trOwnWatcher)
		comps = append(comps, extra...)
	}
	return pinExport(comps...)
}

// trHubNamesAsBefore checks the two names of the export other than the
// agent's own, as T-4336 has them.
func trHubNamesAsBefore(t *testing.T, d DecodedExport) {
	t.Helper()
	if !reflect.DeepEqual(namesOf(d.Seen), []string{"ns-a---shop"}) || d.Skipped != 1 {
		t.Fatalf("seen %q skipped %d", namesOf(d.Seen), d.Skipped)
	}
	if len(d.Deployments) != 2 || d.Deployments[0].Name.String() != "ns-b---cart" || d.Deployments[0].IntegrationType != "UNINSTALL" {
		t.Fatalf("deployments %+v", d.Deployments)
	}
}

// trOwnManaged checks that the agent's own chart is a managed deployment
// with the chart address and version of the export, neither refused nor seen.
func trOwnManaged(t *testing.T, d DecodedExport) {
	t.Helper()
	own := d.Deployments[len(d.Deployments)-1]
	if own.Name.String() != "rearm-cd---rearm-cd" || own.IntegrationType != "" || own.Namespace.String() != "rearm-cd" ||
		own.ArtUri.String() != "registry.relizahub.com/library/rearm-cd" || own.ArtVersion.String() != "1.2.4" {
		t.Fatalf("the agent's own entry %+v", own)
	}
	if len(d.Refused) != 0 {
		t.Fatalf("refused %+v", d.Refused)
	}
	for _, n := range d.Seen {
		if n.String() == "rearm-cd---rearm-cd" {
			t.Fatal("the agent's own entry is in Seen")
		}
	}
}

// T-4336
func TestTheExportAsReARMWritesItDecodesAsBefore(t *testing.T) {
	withAgentState(t)
	d, err := DecodeExport(trHubExport("after"))
	if err != nil || d.Entries != 3 {
		t.Fatalf("%+v %v", d, err)
	}
	trHubNamesAsBefore(t, d)
	trOwnManaged(t, d)
	if len(d.TypeNotApplied) != 0 {
		t.Fatalf("type not applied %+v", d.TypeNotApplied)
	}
}

// T-4338
func TestNoVoteCountsForTheAgentsOwnEntry(t *testing.T) {
	ownStub := func(group, word string) string {
		return `{"type":"application","name":"ReARM CD","group":"` + group + `","version":"","properties":[{"name":"CONFIGURATION","value":"default"},{"name":"reliza:devops:integrationType","value":"` + word + `"}]}`
	}
	u, n := ownStub("rearm-cd---ReARM CD", "UNINSTALL"), ownStub("rearm-cd---ReARM CD", "NONE")
	check := func(t *testing.T, d DecodedExport) {
		t.Helper()
		trHubNamesAsBefore(t, d)
		trOwnManaged(t, d)
		if len(d.TypeNotApplied) != 1 {
			t.Fatalf("type not applied %+v", d.TypeNotApplied)
		}
		e := d.TypeNotApplied[0]
		if e.Key != "rearm-cd---rearm-cd" || e.Namespace != "rearm-cd" || !reflect.DeepEqual(e.Rules, []Rule{"OWN_CHART_TYPE"}) {
			t.Fatalf("type not applied %+v", e)
		}
	}
	decodeAt := func(t *testing.T, places [][2][]string) {
		t.Helper()
		withAgentState(t)
		var results []DecodedExport
		for _, p := range places {
			d, err := DecodeExport(trHubExport(p[0][0], p[1]...))
			if err != nil {
				t.Fatal(err)
			}
			check(t, d)
			results = append(results, d)
		}
		for i := 1; i < len(results); i++ {
			if !reflect.DeepEqual(results[i], results[0]) {
				t.Fatalf("place %d decodes otherwise than place 0", i)
			}
		}
	}
	t.Run("(a) UNINSTALL", func(t *testing.T) {
		decodeAt(t, [][2][]string{{{"before"}, {u}}, {{"after"}, {u}}, {{"between"}, {u}}})
	})
	t.Run("(b) NONE", func(t *testing.T) {
		decodeAt(t, [][2][]string{{{"before"}, {n}}, {{"after"}, {n}}, {{"between"}, {n}}})
	})
	t.Run("(c) NONE before and UNINSTALL after", func(t *testing.T) {
		withAgentState(t)
		comps := []string{
			`{"type":"application","name":"shop","group":"ns-a---shop","version":"2.0.1","properties":[{"name":"CONFIGURATION","value":"values-prod.yaml"}]}`,
			`{"type":"file","name":"registry.example.com/charts/shop","group":"ns-a---shop","version":"1.2.3","mime-type":"application/vnd.cncf.helm.config.v1+json"}`,
			`{"type":"application","name":"cart","group":"ns-b---cart","version":"3.0.0","properties":[{"name":"CONFIGURATION","value":"default"}]}`,
			`{"type":"file","name":"registry.example.com/charts/cart","group":"ns-b---cart","version":"4.5.6","mime-type":"application/vnd.cncf.helm.config.v1+json"}`,
			`{"type":"application","name":"shop","group":"ns-a---shop","version":"","properties":[{"name":"CONFIGURATION","value":"default"},{"name":"reliza:devops:integrationType","value":"NONE"}]}`,
			`{"type":"application","name":"cart","group":"ns-b---cart","version":"","properties":[{"name":"CONFIGURATION","value":"default"},{"name":"reliza:devops:integrationType","value":"UNINSTALL"}]}`,
			n, trOwnApp, trOwnChart, trOwnContainer, trOwnWatcher, u,
		}
		d, err := DecodeExport(pinExport(comps...))
		if err != nil {
			t.Fatal(err)
		}
		check(t, d)
	})
	t.Run("(d) another spelling of the name", func(t *testing.T) {
		withAgentState(t)
		d, err := DecodeExport(trHubExport("before", ownStub("rearm-cd---rearm cd", "UNINSTALL")))
		if err != nil {
			t.Fatal(err)
		}
		check(t, d)
	})
}

// T-4342
func TestTheAgentsOwnEntryIsTheNameAndTheChartPartTogether(t *testing.T) {
	t.Run("(a) another chart under the agent's name", func(t *testing.T) {
		withAgentState(t)
		thing := `{"type":"file","name":"registry.example.com/charts/thing","group":"rearm-cd---ReARM CD","version":"1.0.0","mime-type":"application/vnd.cncf.helm.config.v1+json"}`
		stub := `{"type":"application","name":"ReARM CD","group":"rearm-cd---ReARM CD","version":"","properties":[{"name":"reliza:devops:integrationType","value":"NONE"}]}`
		d, err := DecodeExport(pinExport(trOwnApp, trOwnChart, thing, stub))
		if err != nil || d.Entries != 2 || len(d.Deployments) != 1 || d.Skipped != 1 || len(d.Refused) != 0 {
			t.Fatalf("%+v %v", d, err)
		}
		own := d.Deployments[0]
		if own.Name.String() != "rearm-cd---rearm-cd" || own.ArtUri.String() != "registry.relizahub.com/library/rearm-cd" || own.IntegrationType != "" {
			t.Fatalf("%+v", own)
		}
		if len(d.TypeNotApplied) != 1 || d.TypeNotApplied[0].Key != "rearm-cd---rearm-cd" {
			t.Fatalf("type not applied %+v", d.TypeNotApplied)
		}
	})
	t.Run("(b) the agent's product and chart part in another namespace", func(t *testing.T) {
		withAgentState(t)
		d, err := DecodeExport(pinExport(
			`{"type":"application","name":"ReARM CD","group":"ns-a---ReARM CD","version":"26.12.1","properties":[{"name":"CONFIGURATION","value":"default"}]}`,
			`{"type":"file","name":"registry.example.com/charts/rearm-cd","group":"ns-a---ReARM CD","version":"1.2.4","mime-type":"application/vnd.cncf.helm.config.v1+json"}`,
			`{"type":"application","name":"ReARM CD","group":"ns-a---ReARM CD","version":"","properties":[{"name":"reliza:devops:integrationType","value":"NONE"}]}`))
		if err != nil || len(d.Deployments) != 0 || len(d.TypeNotApplied) != 0 || !reflect.DeepEqual(namesOf(d.Seen), []string{"ns-a---rearm-cd"}) {
			t.Fatalf("%+v %v", d, err)
		}
	})
}

// The settings of the agent's own entry come from the components that cast
// no vote, wherever a voting one stands (3.5.6 of the design; T-4339 shows it
// on a whole pass).
func TestTheAgentsOwnEntryTakesNoSettingsFromAVotingComponent(t *testing.T) {
	stub := `{"type":"application","name":"ReARM CD","group":"rearm-cd---ReARM CD","version":"","properties":[{"name":"CONFIGURATION","value":"other.yaml"},{"name":"reliza:devops:integrationType","value":"UNINSTALL"}]}`
	withAgentState(t)
	for _, seq := range [][]string{{stub, trOwnApp, trOwnChart}, {trOwnApp, trOwnChart, stub}} {
		d, err := DecodeExport(pinExport(seq...))
		if err != nil || len(d.Deployments) != 1 {
			t.Fatalf("%+v %v", d, err)
		}
		if got := []string{d.Deployments[0].ConfigFile.String(), d.Deployments[0].AppVersion.String()}; !reflect.DeepEqual(got, []string{"values.yaml", "26.12.1"}) {
			t.Fatalf("settings %q", got)
		}
	}
}
