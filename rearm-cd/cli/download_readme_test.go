package cli

import (
	"strings"
	"testing"
)

// TestTheReadmeSaysHowAChartIsDownloaded pins review item F-2 of TPF-359: the fixed sentence of
// a refusal points to the README, so the README must hold the section "How a chart is
// downloaded" (design 3.13) with the scratch directory, the name of the stored archive and the
// three limits, and a CHART_ARCHIVE row in the rule table. It fails on a README without them.
func TestTheReadmeSaysHowAChartIsDownloaded(t *testing.T) {
	readme := readmeOrSkip(t)
	i := strings.Index(readme, "\n## How a chart is downloaded\n")
	if i < 0 {
		t.Fatal("the README has no section \"How a chart is downloaded\"")
	}
	section := readme[i+1:]
	if j := strings.Index(section[3:], "\n## "); j >= 0 {
		section = section[:j+3]
	}
	for _, want := range []string{".pull", "<chart>.tgz", "32 MiB", "10,000 entries", "100 MiB", "CHART_ARCHIVE"} {
		if !strings.Contains(section, want) {
			t.Errorf("the section does not mention %q", want)
		}
	}
	if !strings.Contains(readme, "| `CHART_ARCHIVE` |") {
		t.Error("the rule table has no CHART_ARCHIVE row")
	}
}
