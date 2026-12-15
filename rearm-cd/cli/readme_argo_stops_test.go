package cli

// TPF-372 (TPF-345 child 1), tester F-2: the README's sentence on the stops at
// start holds for each of the nine stop sentences. A3 (the install did not
// bring Argo CD up) and A7 (the value is no namespace name) name no value to
// set, and A2 and A9 name a right, so the README says that the reason says
// why the start stops, and not that it says what to set.

import (
	"sort"
	"strings"
	"testing"
)

func TestTheReadmeSentenceOnTheStopsAtStartHoldsForEveryStop(t *testing.T) {
	const says = "Every stop at start is one log line `rearm-cd cannot start` whose field `reason` says why it stops."
	section := readmeSection(t, "Argo CD modes")
	if strings.Count(section, says) != 1 {
		t.Fatalf("the section on the Argo CD modes does not hold %q once", says)
	}
	stops := map[string]string{
		"A1": argoStopA1, "A2": argoStopA2, "A3": argoStopA3,
		"A4": argoStopA4, "A5": argoStopA5, "A6": argoStopA6,
		"A7": argoStopA7, "A8": argoStopA8, "A9": argoStopA9,
	}
	var nothingToSet []string
	for id, stop := range stops {
		if stop == "" || !strings.HasSuffix(stop, ".") {
			t.Errorf("%s gives no reason: %q", id, stop)
		}
		lower := strings.ToLower(stop)
		if !strings.Contains(lower, "set the chart value") && !strings.Contains(lower, "set argonamespace") {
			nothingToSet = append(nothingToSet, id)
		}
	}
	sort.Strings(nothingToSet)
	if len(nothingToSet) > 0 && strings.Contains(section, "says what to set") {
		t.Errorf("the stops %v name nothing to set and the README says every stop says what to set", nothingToSet)
	}
}
