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

import (
	"reflect"
	"testing"
)

func namesOf(names []DeploymentName) []string {
	out := []string{}
	for _, n := range names {
		out = append(out, n.String())
	}
	return out
}

func TestAGoodEntryIsDecodedAsBefore(t *testing.T) {
	withAgentState(t)
	d, err := DecodeExport(exportJSON(goldenEntry()))
	if err != nil || len(d.Deployments) != 1 || len(d.Refused) != 0 || d.Entries != 1 || d.Skipped != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	rd := d.Deployments[0]
	got := []string{rd.Name.String(), rd.Namespace.String(), rd.Product.String(), rd.ArtUri.String(),
		rd.ArtVersion.String(), rd.ArtHash.String(), rd.ConfigFile.String(), rd.AppVersion.String()}
	want := []string{"ns-a---shop", "ns-a", "shop", "registry.example.com/charts/shop", "1.2.3", "sha256:93fe2885bcdc703ec8f350225d9589f236595b833a06e32b81d42f6a390e45c9", "values-prod.yaml", "2.0.1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestOneBadEntryDoesNotStopTheOthers(t *testing.T) {
	withAgentState(t)
	first, second, third := goldenEntry(), goldenEntry(), goldenEntry()
	first.Group, second.Group, third.Group = "ns-a---one", "ns-a---two", "ns-a---three"
	first.Address, third.Address = "registry.example.com/charts/one", "registry.example.com/charts/three"
	second.Address = "registry.example.com/../two"
	d, err := DecodeExport(exportJSON(first, second, third))
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{d.Deployments[0].Name.String(), d.Deployments[1].Name.String()}; len(d.Deployments) != 2 || !reflect.DeepEqual(got, []string{"ns-a---one", "ns-a---three"}) {
		t.Fatalf("deployments %+v", d.Deployments)
	}
	if len(d.Refused) != 1 || !reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleChartAddress}) || d.Refused[0].Key != "ns-a---two" {
		t.Fatalf("refused %+v", d.Refused)
	}
	if !reflect.DeepEqual(namesOf(d.Seen), []string{"ns-a---two"}) {
		t.Fatalf("seen %q", namesOf(d.Seen))
	}
}

func TestEveryBrokenRuleIsNamedInTheFixedOrder(t *testing.T) {
	withAgentState(t)
	e := goldenEntry()
	e.Group = "a b---shop"
	e.Version = "a/b"
	e.Values = "../values.yaml"
	d, err := DecodeExport(exportJSON(e))
	if err != nil || len(d.Refused) != 1 || len(d.Deployments) != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	if !reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleNamespace, RuleVersion, RuleValuesFile}) {
		t.Fatalf("rules %q", d.Refused[0].Rules)
	}
	if d.Refused[0].Namespace != "a b" {
		t.Fatalf("namespace %q", d.Refused[0].Namespace)
	}
	if !reflect.DeepEqual(namesOf(d.Seen), []string{"a-b---shop"}) || len(d.Watch) != 0 {
		t.Fatalf("seen %q watch %v", namesOf(d.Seen), d.Watch)
	}
}

func TestASkippedEntryIsNotChecked(t *testing.T) {
	withAgentState(t)
	none, target := goldenEntry(), goldenEntry()
	none.Group, none.Integration, none.Address = "ns-a---none", "NONE", "registry.example.com/charts/"
	target.Group, target.Integration, target.Version = "ns-a---target", "TARGET", ""
	d, err := DecodeExport(exportJSON(none, target))
	if err != nil || len(d.Deployments) != 0 || d.Skipped != 1 || d.Entries != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	// TARGET is no vote, so an entry of that type without a chart version is
	// no longer skipped: it is refused by VERSION like any other entry.
	if len(d.Refused) != 1 || d.Refused[0].Key != "ns-a---target" || !reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleVersion}) {
		t.Fatalf("refused %+v", d.Refused)
	}
	if !reflect.DeepEqual(namesOf(d.Seen), []string{"ns-a---none", "ns-a---target"}) {
		t.Fatalf("seen %q", namesOf(d.Seen))
	}
}

func TestAnEntryToUninstallNeedsItsNameOnly(t *testing.T) {
	withAgentState(t)
	good, bad := goldenEntry(), goldenEntry()
	good.Integration, good.Address = "UNINSTALL", "registry.example.com/charts/"
	bad.Group, bad.Integration = "ns-a---a'b", "UNINSTALL"
	d, err := DecodeExport(exportJSON(good, bad))
	if err != nil || len(d.Deployments) != 1 || d.Deployments[0].Name.String() != "ns-a---shop" || d.Deployments[0].IntegrationType != "UNINSTALL" {
		t.Fatalf("%+v %v", d, err)
	}
	if len(d.Refused) != 1 || !reflect.DeepEqual(d.Refused[0].Rules, []Rule{RuleProduct}) {
		t.Fatalf("refused %+v", d.Refused)
	}
	for _, n := range d.Seen {
		if n.String() == "ns-a---shop" {
			t.Fatal("an entry to uninstall must not be marked as seen")
		}
	}
}

func TestTheAgentsOwnChartIsAccepted(t *testing.T) {
	withAgentState(t)
	e := goldenEntry()
	e.Group, e.Address = "rearm-cd---ReARM CD", "registry.relizahub.com/library/rearm-cd"
	d, err := DecodeExport(exportJSON(e))
	if err != nil || len(d.Deployments) != 1 || d.Deployments[0].Name.String() != "rearm-cd---rearm-cd" || d.Deployments[0].Product.String() != "ReARM CD" {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestCustomValuesAreAskedForTheWholeProductName(t *testing.T) {
	withAgentState(t)
	r := record(t, func(command, int) (runResult, error) { return runResult{Stdout: `{"properties":[]}`}, nil })
	e := goldenEntry()
	e.Group = "ns-a---a---b"
	d, err := DecodeExport(exportJSON(e))
	if err != nil || len(d.Deployments) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	resolveCustomValuesFromHub(t.TempDir()+"/", &d.Deployments[0])
	assertCommands(t, r, cmdOf(RearmCliApp, "devops", "instprops", "--property=CUSTOM_VALUES", "--usenamespaceproduct=true", "--namespace=ns-a", "--product=a---b"))
}

func TestTheFirstInstallPatternQuotesTheChartPart(t *testing.T) {
	withAgentState(t)
	r := record(t, nil)
	e := goldenEntry()
	e.Address = "registry.example.com/charts/a.b"
	d, err := DecodeExport(exportJSON(e))
	if err != nil || len(d.Deployments) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	IsFirstHelmInstallDone(&d.Deployments[0])
	assertCommands(t, r, cmdOf(HelmApp, "list", `--filter=^a\.b$`, "--namespace=ns-a"))
}
