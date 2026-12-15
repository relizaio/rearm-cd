package cli

import (
	"strings"
	"testing"
)

// TestTheReadmeSaysThatDryRunDoesNotEvaluateTheDigestRules pins the defect D-1 and D-2 of the mutant
// coder's return of TPF-367: under DRY_RUN the controller only previews and pulls no chart, so
// CHART_NO_DIGEST and CHART_DIGEST are never evaluated, and the old sentence "Refusals are in
// the agent's log, as in every pass" was false for them. The stored archive is compared only when the
// recorded version is the planned one.
func TestTheReadmeSaysThatDryRunDoesNotEvaluateTheDigestRules(t *testing.T) {
	readme := readmeOrSkip(t)
	if strings.Contains(readme, "Refusals are in the agent's log, as in every pass.") {
		t.Error("the README still claims that every refusal is logged under DRY_RUN")
	}
	for _, want := range []string{
		"A dry run does not evaluate the chart rules `CHART_NO_DIGEST` and `CHART_DIGEST`",
		"when the planned version differs, the pulled archive is compared instead and the old stored archive is not",
		"a pax global header entry is passed over",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("the README lacks %q", want)
		}
	}
}
