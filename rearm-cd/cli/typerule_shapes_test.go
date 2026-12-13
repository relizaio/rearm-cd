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

// Shapes of entries and stubs the type rule meets: a type property written
// twice, a stub of an odd shape, a chart without a version, a group that is
// not written as its name is derived, and which namespaces a decoded export
// keeps in the watcher's list. Each result is compared as a whole.

import (
	"reflect"
	"strings"
	"testing"

	cdx "github.com/CycloneDX/cyclonedx-go"
)

const shAddress = "registry.example.com/charts/shop"

// shDecode decodes the components and compares the whole result.
func shDecode(t *testing.T, want DecodedExport, comps ...string) {
	t.Helper()
	withAgentState(t)
	d, err := DecodeExport(pinExport(comps...))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("decoded\n%+v\nwant\n%+v", d, want)
	}
}

// shName is the checked name of the product in the namespace.
func shName(ns string, product string) DeploymentName {
	return DeploymentName{text: ns + "---" + product, ns: ns}
}

// The results of the one entry ns-a---shop.
func shHeld() DecodedExport {
	return DecodedExport{Entries: 1, Skipped: 1, Seen: []DeploymentName{shName("ns-a", "shop")}}
}

func shRemoved() DecodedExport {
	return DecodedExport{Entries: 1, Deployments: []RearmDeployment{{
		Name:            shName("ns-a", "shop"),
		Namespace:       Namespace{text: "ns-a"},
		Product:         ProductName{text: "shop"},
		IntegrationType: TypeUninstall,
	}}}
}

func shRefused(rule Rule) DecodedExport {
	return DecodedExport{
		Entries: 1,
		Refused: []RefusedEntry{{Key: "ns-a---shop", Namespace: "ns-a", Rules: []Rule{rule}, derived: "ns-a---shop"}},
		Seen:    []DeploymentName{shName("ns-a", "shop")},
		Watch:   []Namespace{{text: "ns-a"}},
	}
}

// A component that carries the type property twice casts both: a word written
// twice is still its vote, and a second word adds to the first one.
func TestARepeatedTypePropertyDoesNotCancelTheVote(t *testing.T) {
	for _, c := range []struct {
		words []IntegrationType
		want  typeVotes
	}{
		{[]IntegrationType{TypeNone, TypeNone}, typeVotes{hold: true}},
		{[]IntegrationType{TypeUninstall, TypeUninstall}, typeVotes{remove: true}},
		{[]IntegrationType{TypeNone, TypeUninstall, TypeNone}, typeVotes{hold: true, remove: true}},
		{[]IntegrationType{TypeUninstall, TypeNone, TypeUninstall}, typeVotes{hold: true, remove: true}},
	} {
		var props []cdx.Property
		for _, word := range c.words {
			props = append(props, cdx.Property{Name: integrationTypeProperty, Value: string(word)})
		}
		comp := cdx.Component{Type: cdx.ComponentTypeApplication, Group: "ns-a---shop", Properties: &props}
		if got := componentVotes(comp); got != c.want {
			t.Errorf("%q: %+v, want %+v", c.words, got, c.want)
		}
	}
}

// Every application component of the name votes, also one with a media type
// that is not a chart's, and one without a name.
func TestAStubOfAnOddShapeStillVotes(t *testing.T) {
	chart := trChart("ns-a---shop", shAddress)
	for _, shape := range []struct{ name, mime string }{
		{"shop", "application/octet-stream"},
		{"", ""},
	} {
		stub := func(word string) string {
			return pinComponent("application", "ns-a---shop", shape.name, "", shape.mime, trProps("reliza:devops:integrationType", word))
		}
		shDecode(t, shHeld(), chart, stub("NONE"))
		shDecode(t, shRemoved(), chart, stub("UNINSTALL"))
	}
}

// A chart without a version follows the type of its name as any chart does:
// the version is checked only where the chart is to be installed.
func TestAChartWithoutAVersionFollowsTheTypeOfItsName(t *testing.T) {
	chart := pinComponent("file", "ns-a---shop", shAddress, "", HelmMimeType, "")
	t.Run("a conflict", func(t *testing.T) {
		shDecode(t, shRefused(RuleTypeConflict), chart, trN, trU)
	})
	t.Run("a removal", func(t *testing.T) {
		shDecode(t, shRemoved(), chart, trU)
	})
	t.Run("a hold", func(t *testing.T) {
		shDecode(t, shHeld(), chart, trN)
	})
	t.Run("no vote", func(t *testing.T) {
		shDecode(t, shRefused(RuleVersion), chart)
	})
}

// The shield of the agent's own entry does not depend on what else the entry
// says: without a version it is refused for that, and no type is applied to it.
func TestTheAgentsOwnChartWithoutAVersionTakesNoType(t *testing.T) {
	group := "rearm-cd---ReARM CD"
	chart := pinComponent("file", group, "registry.relizahub.com/library/rearm-cd", "", HelmMimeType, "")
	want := DecodedExport{
		Entries:        1,
		Refused:        []RefusedEntry{{Key: "rearm-cd---rearm-cd", Namespace: "rearm-cd", Rules: []Rule{RuleVersion}, derived: "rearm-cd---rearm-cd"}},
		Seen:           []DeploymentName{shName("rearm-cd", "rearm-cd")},
		Watch:          []Namespace{{text: "rearm-cd"}},
		TypeNotApplied: []RefusedEntry{{Key: "rearm-cd---rearm-cd", Namespace: "rearm-cd", Rules: []Rule{RuleOwnChartType}, derived: "rearm-cd---rearm-cd"}},
	}
	for _, words := range [][]string{{"NONE"}, {"UNINSTALL"}, {"NONE", "UNINSTALL"}} {
		comps := []string{trOwnApp, chart}
		for _, word := range words {
			comps = append(comps, trStub(group, word))
		}
		t.Run(strings.Join(words, " and "), func(t *testing.T) { shDecode(t, want, comps...) })
	}
}

// The refusal of a conflict names the namespace as the export writes it, not
// as the deployment's name is derived from it.
func TestTheNamespaceOfAConflictIsAsTheExportWritesIt(t *testing.T) {
	for _, c := range []struct {
		group string
		want  DecodedExport
	}{
		{"NS-A---Shop", DecodedExport{
			Entries: 1,
			Refused: []RefusedEntry{{Key: "ns-a---shop", Namespace: "NS-A", Rules: []Rule{RuleTypeConflict}, derived: "ns-a---shop"}},
			Seen:    []DeploymentName{shName("ns-a", "shop")},
		}},
		{" ns-a---shop", DecodedExport{
			Entries: 1,
			Refused: []RefusedEntry{{Key: "-ns-a---shop", Namespace: " ns-a", Rules: []Rule{RuleTypeConflict}, derived: "-ns-a---shop"}},
		}},
	} {
		t.Run(c.group, func(t *testing.T) {
			shDecode(t, c.want, trChart(c.group, shAddress), trStub(c.group, "NONE"), trStub(c.group, "UNINSTALL"))
		})
	}
}

// A held entry is marked as seen and nothing else: its namespace does not go
// into the watcher's list, also beside one that does.
func TestTheNamespaceOfAHeldEntryIsNotWatched(t *testing.T) {
	want := shRefused(RuleTypeConflict)
	want.Entries, want.Skipped = 2, 1
	want.Seen = append(want.Seen, shName("ns-b", "cart"))
	shDecode(t, want,
		trChart("ns-a---shop", shAddress), trN, trU,
		trChart("ns-b---cart", "registry.example.com/charts/cart"), trStub("ns-b---cart", "NONE"))
}
