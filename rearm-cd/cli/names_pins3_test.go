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

// Pins that the first rounds of pins leave open: the rule that refuses an
// address with a line end, the length of a refusal event, an empty app version
// that leaves the chart as it is, and a record with a field of the wrong type.

import (
	"os"
	"strings"
	"testing"
)

func TestAnAddressWithALineEndIsRefusedByTheAddressRuleAndNotByItsChartPart(t *testing.T) {
	for _, standalone := range []bool{true, false} {
		for _, s := range []string{
			"registry.example.com/charts/shop\n", "registry.example.com/charts/shop\n\n", "oci://registry.example.com/charts/shop\n",
			"registry.example.com/charts/shop\r\n", "\nregistry.example.com/charts/shop", "registry.example.com/charts\n/shop",
		} {
			if _, err := parseChartAddress(s, standalone); ruleOfPin(err) != RuleChartAddress {
				t.Errorf("%q standalone %v: rule %q", s, standalone, ruleOfPin(err))
			}
		}
		// A part that breaks its own rule only is refused by that rule.
		for _, s := range []string{"registry.example.com/charts/shop.tgz", "registry.example.com/charts/-shop", "registry.example.com/charts/last_version"} {
			if _, err := parseChartAddress(s, standalone); ruleOfPin(err) != RuleChartPart {
				t.Errorf("%q standalone %v: rule %q", s, standalone, ruleOfPin(err))
			}
		}
	}
}

func TestARefusalEventIsOneLineOfAtMost500Bytes(t *testing.T) {
	withAgentState(t)
	DrainDeployFailures()
	rules := make([]Rule, 80)
	for i := range rules {
		rules[i] = RuleChartAddress
	}
	RecordRefusal("ns-a---shop", "ns-a", PhaseUnknown, rules)
	events := DrainDeployFailures()
	if len(events) != 1 {
		t.Fatalf("events %+v", events)
	}
	msg := events[0].Message
	if len(msg) != 500 || strings.ContainsAny(msg, "\r\n") || !strings.HasPrefix(msg, "refused by rearm-cd before any command, rules CHART_ADDRESS, CHART_ADDRESS") {
		t.Errorf("%d bytes: %q", len(msg), msg)
	}
	DrainDeployFailures()
	RecordRefusal("ns-a---shop", "ns-a", PhaseUnknown, []Rule{RuleName})
	if events = DrainDeployFailures(); len(events) != 1 || events[0].Message != pinSentence("rule", "NAME") {
		t.Errorf("a short message: %+v", events)
	}
}

func TestAnEmptyAppVersionLeavesTheChartAsItIs(t *testing.T) {
	withAgentState(t)
	record(t, nil)
	dir := t.TempDir() + "/"
	chartFile := dir + goldenChart + "/Chart.yaml"
	const content = "name: shop\nappVersion: 0.0.1\nversion: 1.0.0\n"
	writeFile(t, chartFile, content)
	rd := goldenDeployment()
	rd.AppVersion = AppVersion{}
	if err := SetHelmChartAppVersion(dir, rd); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(chartFile); err != nil || string(got) != content {
		t.Errorf("the chart: %q %v", got, err)
	}
	// The same call with an app version changes the line.
	rd.AppVersion = uncheckedAppVersion("2.0.1")
	if err := SetHelmChartAppVersion(dir, rd); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(chartFile); string(got) != "name: shop\nappVersion: \"2.0.1\"\nversion: 1.0.0\n" {
		t.Errorf("the chart: %q", got)
	}
}

func TestARecordWithAFieldOfTheWrongTypeIsRefused(t *testing.T) {
	for what, record := range map[string]string{
		"a hash that is text":       strings.Replace(goldenRecord, `"ArtHash":{"alg":"SHA-256","content":"abc123"}`, `"ArtHash":"abc123"`, 1),
		"a version that is a count": strings.Replace(goldenRecord, `"ArtVersion":"1.2.3"`, `"ArtVersion":5`, 1),
		"an integration type list":  strings.Replace(goldenRecord, `"IntegrationType":""`, `"IntegrationType":[1]`, 1),
		"a product that is a flag":  strings.Replace(goldenRecord, `"Product":"shop"`, `"Product":true`, 1),
	} {
		if cmds, events, _, lines := pinCleanup(t, false, record); len(cmds) != 0 || len(events) != 1 || lines != 1 {
			t.Errorf("%s: commands %v events %+v lines %d", what, cmds, events, lines)
		}
	}
}
