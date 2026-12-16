package cli_test

import (
	"reflect"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// TestADryRunEvaluatesNeitherDigestRuleAndARealPassRefuses pins what the README's "Dry Run Mode"
// says (the D-1 return of TPF-367): under DRY_RUN a chart that a real pass refuses is previewed as
// an install. Nothing is pulled, no chart is refused and the summary counts no refusal. The same
// entry without DRY_RUN is refused, which is the control.
func TestADryRunEvaluatesNeitherDigestRuleAndARealPassRefuses(t *testing.T) {
	for _, c := range []struct {
		name            string
		digest          string
		rule            string
		withoutDigest   int64
		digestMismatch  int64
		pullsOfRealPass int
	}{
		{"no digest", "", "CHART_NO_DIGEST", 1, 0, 0},
		{"digest of other bytes", cvOtherSha256, "CHART_DIGEST", 0, 1, 1},
	} {
		for _, dry := range []bool{true, false} {
			name := c.name + " in a real pass"
			if dry {
				name = c.name + " under dry run"
			}
			t.Run(name, func(t *testing.T) {
				inWorkspace(t)
				cvInstalled(t, "shop.tgz", cvFixture(t, cvFirst), "1.2.2")
				before := cvTree(t, cvDir)
				logs := cli.ObserveLog(t)
				cli.DryRun = dry
				t.Cleanup(func() { cli.DryRun = false })

				p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", c.digest)), pull: cvFixture(t, cvFirst), values: cvChangedValues, released: true})

				type outcome struct {
					Refused, Previewed, Pulls, Events int
					WithoutDigest, DigestMismatch     any
					Rule                              any
				}
				got := outcome{
					Previewed: logs.FilterMessage("DRY_RUN: would download and install").Len(),
					Pulls:     pullsIn(p.Commands()),
					Events:    len(p.Events()),
				}
				for _, l := range logs.FilterMessage("chart refused").All() {
					got.Refused++
					got.Rule = l.ContextMap()["rule"]
				}
				summaries := logs.FilterMessage("export checked").All()
				if len(summaries) != 1 {
					t.Fatalf("export checked lines: %d", len(summaries))
				}
				got.WithoutDigest = summaries[0].ContextMap()["withoutDigest"]
				got.DigestMismatch = summaries[0].ContextMap()["digestMismatch"]

				want := outcome{Previewed: 1, WithoutDigest: int64(0), DigestMismatch: int64(0)}
				if !dry {
					want = outcome{Refused: 1, Pulls: c.pullsOfRealPass, Events: 1,
						WithoutDigest: c.withoutDigest, DigestMismatch: c.digestMismatch, Rule: c.rule}
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("got %+v, want %+v", got, want)
				}
				if after := cvTree(t, cvDir); dry && !reflect.DeepEqual(after, before) {
					t.Errorf("a dry run changed the deployment directory: %v", after)
				}
			})
		}
	}
}
