package cli_test

import (
	"reflect"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// T-5921: a chart that a real pass refuses, standing at its recorded version,
// logs under DRY_RUN the same one preview line as any other chart: the
// unchanged line, or the install line when the first install is not done.
// Neither digest rule is evaluated, nothing is pulled or installed, no event
// is sent, both counts read 0 and the deployment directory is left byte for
// byte. The same fixture without DRY_RUN is refused, which is the control.
// The case of a version change is TestADryRunEvaluatesNeitherDigestRuleAndARealPassRefuses.
func TestADryRunAtTheRecordedVersionLogsTheSameLineForAChartARealPassRefuses(t *testing.T) {
	const (
		unchanged = "DRY_RUN: chart version unchanged; a change of values is not looked at under dry run"
		install   = "DRY_RUN: would install, no release yet"
		download  = "DRY_RUN: would download and install"
	)
	for _, c := range []struct {
		name            string
		digest          string
		released        bool
		preview         string
		rule            string
		withoutDigest   int64
		digestMismatch  int64
		pullsOfRealPass int
	}{
		{"(i) no digest", "", true, unchanged, "CHART_NO_DIGEST", 1, 0, 0},
		{"(ii) digest of other bytes", cvOtherSha256, true, unchanged, "CHART_DIGEST", 0, 1, 1},
		{"(iii) no digest, first install not done", "", false, install, "CHART_NO_DIGEST", 1, 0, 0},
	} {
		for _, dry := range []bool{true, false} {
			name := c.name + " in a real pass"
			if dry {
				name = c.name + " under dry run"
			}
			t.Run(name, func(t *testing.T) {
				inWorkspace(t)
				cvInstalled(t, "shop.tgz", cvFixture(t, cvFirst), "1.2.3")
				cvPut(t, cvDir+"shop/Chart.yaml", []byte("apiVersion: v2\nname: shop\nversion: 1.2.3\n"))
				before := cvTree(t, cvDir)
				logs := cli.ObserveLog(t)
				cli.DryRun = dry
				t.Cleanup(func() { cli.DryRun = false })

				p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", c.digest)), pull: cvFixture(t, cvFirst), values: cvChangedValues, released: c.released})

				type outcome struct {
					Unchanged, Install, Download  int
					Refused, Pulls, Upgrades      int
					Events                        int
					WithoutDigest, DigestMismatch any
					Rule                          any
				}
				got := outcome{
					Unchanged: logs.FilterMessage(unchanged).Len(),
					Install:   logs.FilterMessage(install).Len(),
					Download:  logs.FilterMessage(download).Len(),
					Pulls:     pullsIn(p.Commands()),
					Upgrades:  len(upgradesIn(p.Commands())),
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

				want := outcome{WithoutDigest: int64(0), DigestMismatch: int64(0)}
				if c.preview == unchanged {
					want.Unchanged = 1
				} else {
					want.Install = 1
				}
				if !dry {
					want = outcome{Refused: 1, Pulls: c.pullsOfRealPass, Events: 1,
						WithoutDigest: c.withoutDigest, DigestMismatch: c.digestMismatch, Rule: c.rule}
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("got %+v, want %+v", got, want)
				}
				if !dry && c.pullsOfRealPass == 0 {
					if mine := ofTheDeployment(p.Commands()); len(mine) != 0 {
						t.Errorf("commands for the refused entry: %v", mine)
					}
				}
				if after := cvTree(t, cvDir); dry && !reflect.DeepEqual(after, before) {
					t.Errorf("a dry run changed the deployment directory: %v", after)
				}
			})
		}
	}
}
