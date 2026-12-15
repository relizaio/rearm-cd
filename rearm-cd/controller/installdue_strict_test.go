package controller

// TPF-383 (child 1), T-5217: the kind of a strict install step's error gives
// the outcome; MODE_NOT_SUPPORTED is the existing APPLICATION_NOT_WRITTEN and
// OWN_CHART_WITHOUT_MODE is CHECK_REFUSED.

import (
	"fmt"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

func TestTheKindOfAStrictInstallErrorGivesTheOutcome(t *testing.T) {
	for _, c := range []struct {
		kind cli.CheckErrorKind
		want string
		due  bool
	}{
		{cli.CheckRefused, "CHECK_REFUSED", true},
		{cli.CheckNotRun, "CHECK_NOT_RUN", true},
		{cli.InstalledUnchecked, "INSTALLED_UNCHECKED", false},
		{cli.ModeNotSupported, "APPLICATION_NOT_WRITTEN", true},
		{cli.OwnChartWithoutMode, "CHECK_REFUSED", true},
	} {
		for _, argo := range []bool{false, true} {
			for _, err := range []error{&cli.CheckError{Kind: c.kind}, fmt.Errorf("wrapped: %w", &cli.CheckError{Kind: c.kind})} {
				o := installOutcomeOf(err, argo)
				if o.String() != c.want || o.staysDue() != c.due {
					t.Errorf("%v (argo %v, %v): %s, stays due %v", c.kind, argo, err, o, o.staysDue())
				}
			}
		}
	}
}
