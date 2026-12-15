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

// The fixed order of the reported rules, written out: the rules of the host
// of the credentials, which the base added, stand after the rules of the
// chart, and the two shared rules of this change stand after them. The
// existing tests of the order leave the shared rules and the rules of the host
// out of their lists.

import (
	"reflect"
	"strings"
	"testing"
)

func TestTheSharedRulesStandLastInTheFixedOrderAfterTheRulesOfTheHost(t *testing.T) {
	want := []Rule{"GROUP", "NAMESPACE", "PRODUCT", "NAME", "CHART_ADDRESS", "CHART_PART", "VERSION", "DIGEST",
		"VALUES_FILE", "APP_VERSION", "DIRECTORY_NAME", "RECORD", "LAST_VERSION", "CHART_ARCHIVE",
		"CREDENTIAL_HOST", "CREDENTIAL_NO_HOST", "CHART_DIGEST", "CHART_NO_DIGEST",
		"SHARED_NAME", "SHARED_RELEASE"}
	if !reflect.DeepEqual(ruleOrder, want) {
		t.Fatalf("the order of the rules is %q", ruleOrder)
	}
	var reversed []Rule
	for i := len(want) - 1; i >= 0; i-- {
		reversed = append(reversed, want[i], want[i])
	}
	if got := sortRules(reversed); !reflect.DeepEqual(got, want) {
		t.Fatalf("all rules, reversed and twice: %q", got)
	}
	// Each rule against each later one, as a pair in the wrong order.
	for i := range want {
		for j := i + 1; j < len(want); j++ {
			if got := sortRules([]Rule{want[j], want[i]}); !reflect.DeepEqual(got, []Rule{want[i], want[j]}) {
				t.Errorf("%s and %s: %q", want[i], want[j], got)
			}
		}
	}
}

// A rule that has a sentence of its own has it only alone. A list of rules,
// whichever rule stands first in it, takes the general sentence that names
// them all. The lists of the agent are sorted before they are reported, so
// the lists here are given in every order.
func TestAListOfRulesTakesTheGeneralSentenceWhateverRuleComesFirst(t *testing.T) {
	alone := map[Rule]string{
		RuleTypeConflict:     "refused by rearm-cd before any command, rule TYPE_CONFLICT.",
		RuleOwnChartType:     "not applied by rearm-cd, rule OWN_CHART_TYPE.",
		RuleSharedName:       "refused by rearm-cd before any command, rule SHARED_NAME.",
		RuleSharedRelease:    "refused by rearm-cd before any command, rule SHARED_RELEASE.",
		RuleCredentialHost:   "refused by rearm-cd before any download, rule CREDENTIAL_HOST.",
		RuleCredentialNoHost: "refused by rearm-cd before any download, rule CREDENTIAL_NO_HOST.",
	}
	for rule, prefix := range alone {
		if got := refusalMessage([]Rule{rule}); !strings.HasPrefix(got, prefix) {
			t.Errorf("%s alone: %q", rule, got)
		}
	}
	for first := range alone {
		for second := range alone {
			if first == second {
				continue
			}
			got := refusalMessage([]Rule{first, second})
			want := "refused by rearm-cd before any command, rules " + string(first) + ", " + string(second) +
				". The value does not pass the rule of that name in the rearm-cd README."
			if !strings.HasPrefix(got, want) {
				t.Errorf("%s then %s: %q", first, second, got)
			}
		}
	}
	// The two shared rules together, sorted as the agent reports them.
	got := refusalMessage(sortRules([]Rule{RuleSharedRelease, RuleSharedName}))
	if !strings.HasPrefix(got, "refused by rearm-cd before any command, rules SHARED_NAME, SHARED_RELEASE. The value does not pass") {
		t.Errorf("both shared rules: %q", got)
	}
}
