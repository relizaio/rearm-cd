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

// What the type rule reads and hands on: which property of which component is
// a vote, whose settings a name takes, what makes an entry the agent's own,
// and what is noted and logged when a type is set for that entry.

import (
	"reflect"
	"testing"

	cdx "github.com/CycloneDX/cyclonedx-go"
	"go.uber.org/zap/zapcore"
)

func TestOnlyTheTypePropertyOfAnApplicationComponentVotes(t *testing.T) {
	property := func(name, value string) *[]cdx.Property {
		return &[]cdx.Property{{Name: name, Value: value}}
	}
	for _, c := range []struct {
		name string
		comp cdx.Component
	}{
		{"another property with the word NONE", cdx.Component{Type: cdx.ComponentTypeApplication, Properties: property("CONFIGURATION", "NONE")}},
		{"another property with the word UNINSTALL", cdx.Component{Type: cdx.ComponentTypeApplication, Properties: property("HELM_APP_VERSION", "UNINSTALL")}},
		{"a chart", cdx.Component{Type: cdx.ComponentTypeFile, Properties: property(integrationTypeProperty, "UNINSTALL")}},
		{"a container", cdx.Component{Type: cdx.ComponentTypeContainer, Properties: property(integrationTypeProperty, "UNINSTALL")}},
		{"a library", cdx.Component{Type: cdx.ComponentTypeLibrary, Properties: property(integrationTypeProperty, "NONE")}},
	} {
		c.comp.Name, c.comp.Group = "shop", "ns-a---shop"
		got := votesByName([]cdx.Component{c.comp})["ns-a---shop"]
		if want := (typeVotes{}); got != want {
			t.Errorf("%s: %+v, want %+v", c.name, got, want)
		}
	}
}

// A removal cannot be taken back: the word with a blank or in another case is
// no vote for it, as T-4321 has it for NONE.
func TestAWordOfRemovalWrittenOtherwiseDoesNotVote(t *testing.T) {
	for _, word := range []string{" UNINSTALL", "UNINSTALL ", "uninstall", "UNINSTALL\n"} {
		comp := cdx.Component{Type: cdx.ComponentTypeApplication, Group: "ns-a---shop",
			Properties: &[]cdx.Property{{Name: integrationTypeProperty, Value: word}}}
		if got, want := componentVotes(comp), (typeVotes{}); got != want {
			t.Errorf("%q: %+v, want %+v", word, got, want)
		}
	}
}

// A component that casts a vote hands on no settings, also where it has a
// version of its own and stands after the release, and is not reported as a
// component without a version.
func TestAVotingComponentWithAVersionHandsOnNoSettings(t *testing.T) {
	release := pinComponent("application", "rearm-cd---ReARM CD", "ReARM CD", "26.12.1", "", trProps("CONFIGURATION", "own.yaml"))
	for _, words := range [][]string{{"NONE"}, {"UNINSTALL"}, {"NONE", "UNINSTALL"}} {
		for _, version := range []string{"9.9.9", ""} {
			// The type property first, and then after the settings.
			var types []string
			for _, w := range words {
				types = append(types, integrationTypeProperty, w)
			}
			settings := []string{"CONFIGURATION", "other.yaml"}
			pairs := append(append([]string{}, types...), settings...)
			if version == "" {
				pairs = append(append([]string{}, settings...), types...)
			}
			voting := pinComponent("application", "rearm-cd---ReARM CD", "ReARM CD", version, "", trProps(pairs...))
			withAgentState(t)
			logs := observeLog(t)
			d, err := DecodeExport(pinExport(release, trOwnChart, voting))
			if err != nil || len(d.Deployments) != 1 {
				t.Fatalf("%q %q: %+v %v", words, version, d, err)
			}
			got := []string{d.Deployments[0].ConfigFile.String(), d.Deployments[0].AppVersion.String()}
			if want := []string{"own.yaml", "26.12.1"}; !reflect.DeepEqual(got, want) {
				t.Errorf("%q %q: settings %q, want %q", words, version, got, want)
			}
			if lines := logHolding(logs, "No version found"); len(lines) != 0 {
				t.Errorf("%q %q: %v", words, version, lines)
			}
		}
	}
}

func TestBothPartsOfTheAgentsOwnKeyAreComparedExactly(t *testing.T) {
	for _, c := range []struct {
		derived, address string
		want             bool
	}{
		{"rearm-cd---rearm-cd", "registry.relizahub.com/library/rearm-cd", true},
		{"rearm-cd---rearm-cd", "rearm-cd", true},
		{"rearm-cd---rearm-cd", "registry.example.com/charts/my-rearm-cd", false},
		{"rearm-cd---rearm-cd", "registry.example.com/charts/rearm-cd-extra", false},
		{"rearm-cd---rearm-cd", "registry.example.com/charts/ReARM-CD", false},
		{"rearm-cd---rearm-cd", "registry.example.com/rearm-cd/thing", false},
		{"rearm-cd---rearm-cd-2", "registry.relizahub.com/library/rearm-cd", false},
		{"ns-a---rearm-cd", "registry.relizahub.com/library/rearm-cd", false},
		{"rearm-cd---shop", "registry.relizahub.com/library/rearm-cd", false},
	} {
		if got := isOwnEntry(c.derived, c.address); got != c.want {
			t.Errorf("%q %q: %v, want %v", c.derived, c.address, got, c.want)
		}
	}
}

// Two charts of the agent's own name, the one ReARM appends and a planned one,
// with stubs of both types: both are managed and the type is noted once.
func TestATypeForTwoEntriesOfTheAgentsOwnNameIsNotedOnce(t *testing.T) {
	planned := trChart("rearm-cd---ReARM CD", "registry.example.com/charts/rearm-cd")
	stubN := trStub("rearm-cd---ReARM CD", "NONE")
	stubU := trStub("rearm-cd---ReARM CD", "UNINSTALL")
	withAgentState(t)
	d, err := DecodeExport(pinExport(trOwnApp, trOwnChart, planned, stubN, stubU))
	if err != nil || d.Entries != 2 || len(d.Deployments) != 2 || len(d.Refused) != 0 || d.Skipped != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	want := []RefusedEntry{{Key: "rearm-cd---rearm-cd", Namespace: "rearm-cd", Rules: []Rule{RuleOwnChartType}, derived: "rearm-cd---rearm-cd"}}
	if !reflect.DeepEqual(d.TypeNotApplied, want) {
		t.Fatalf("type not applied %+v, want %+v", d.TypeNotApplied, want)
	}
}

// The note carries the namespace as the export writes it, and it stays when
// another rule then refuses the agent's own entry.
func TestTheNoteStaysWithTheNamespaceAsWrittenWhenTheEntryIsRefused(t *testing.T) {
	withAgentState(t)
	d, err := DecodeExport(pinExport(
		trChart("Rearm-CD---ReARM CD", "registry.relizahub.com/library/rearm-cd"),
		trStub("Rearm-CD---ReARM CD", "NONE")))
	if err != nil || len(d.Deployments) != 0 || len(d.Refused) != 1 || d.Skipped != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	want := []RefusedEntry{{Key: "rearm-cd---rearm-cd", Namespace: "Rearm-CD", Rules: []Rule{RuleOwnChartType}, derived: "rearm-cd---rearm-cd"}}
	if !reflect.DeepEqual(d.TypeNotApplied, want) {
		t.Fatalf("type not applied %+v, want %+v", d.TypeNotApplied, want)
	}
}

// The sentence of a rule of the type rule is the answer for that rule alone;
// a list with more names every rule in the general sentence.
func TestASentenceOfATypeRuleIsForThatRuleAlone(t *testing.T) {
	for _, first := range []Rule{RuleTypeConflict, RuleOwnChartType} {
		got := refusalMessage([]Rule{first, RuleVersion})
		if got == typeConflictMessage || got == ownChartTypeMessage {
			t.Errorf("%s with VERSION: %q", first, got)
		}
		if want := "refused by rearm-cd before any command, rules " + string(first) + ", VERSION. "; len(got) < len(want) || got[:len(want)] != want {
			t.Errorf("%s with VERSION: %q", first, got)
		}
	}
}

// The line of a type that is not applied is a warning; its namespace is
// escaped, its key is the escaped one, and the report escapes the name once.
func TestTheLineOfATypeNotAppliedIsAWarningWithEscapedTexts(t *testing.T) {
	DrainDeployFailures()
	logs := observeLog(t)
	ReportTypeNotApplied([]RefusedEntry{{Key: "the key", Namespace: "ns é", Rules: []Rule{RuleOwnChartType}, derived: "name é"}})
	lines := logs.All()
	if len(lines) != 1 || lines[0].Message != "integration type not applied" || lines[0].Level != zapcore.WarnLevel {
		t.Fatalf("lines %+v", lines)
	}
	wantFields := map[string]any{"key": "the key", "namespace": `ns \xc3\xa9`, "rule": "OWN_CHART_TYPE"}
	if got := lines[0].ContextMap(); !reflect.DeepEqual(got, wantFields) {
		t.Fatalf("fields %v, want %v", got, wantFields)
	}
	want := []DeployFailure{{DeploymentName: `name \xc3\xa9`, Namespace: "ns é", Phase: PhaseUnknown, FailureClass: ClassUnknown, Message: ownChartTypeMessage}}
	if got := DrainDeployFailures(); !reflect.DeepEqual(got, want) {
		t.Fatalf("reports %+v, want %+v", got, want)
	}
}
