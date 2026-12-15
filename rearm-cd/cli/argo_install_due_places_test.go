package cli_test

// TPF-372 (TPF-345 child 1), the places where an install becomes due, each on
// its own: a values change and an absent Application each make the install due
// and keep it due when a later step fails; the chart step makes nothing due
// when it refuses the chart or cannot put it in place, so nothing is removed.

import (
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// failsInstallValues runs pass 1 with the install-values call failing and
// checks that the install stayed due: no write, one TAG_REPLACE failure,
// values-diff.yaml removed, one line NOT_REACHED, the record unchanged.
func failsInstallValues(t *testing.T, d *dueRig, dp *duePasses, record []byte, lines func() []string) {
	t.Helper()
	d.installValuesFails = true
	cmds := dp.run()
	if writesOf(cmds, dueGroup) != 0 || installValuesCalls(cmds) != 1 {
		t.Errorf("pass 1: %v", cmds)
	}
	if got := eventsSince(dp.p, 0, dueGroup); len(got) != 1 || got[0].Phase != "TAG_REPLACE" {
		t.Errorf("pass 1: events %+v", got)
	}
	wantValuesDiff(t, dueGroup, "")
	if got := lines(); strings.Join(got, ",") != "NOT_REACHED" {
		t.Errorf("pass 1: lines %v", got)
	}
	wantRecord(t, dueGroup, record)
	d.installValuesFails = false
}

// The second place: due by a values change at the same version.
func TestAnInstallDueByAValuesChangeStaysDueWhenTheInstallValuesCallFails(t *testing.T) {
	d, record, logs := dueWorld(t, true, "1.2.3", dueTwo)
	dp := startPasses(t, d)
	failsInstallValues(t, d, dp, record, func() []string { return stillDue(logs, 0) })

	logMark := len(logs.All())
	cmds := dp.run()
	if writesOf(cmds, dueGroup) != 1 || !reported(cmds) {
		t.Errorf("pass 2: not one write: %v", cmds)
	}
	wantValuesDiff(t, dueGroup, dueTwo)
	if got := stillDue(logs, logMark); len(got) != 0 {
		t.Errorf("pass 2: lines %v", got)
	}
}

// The third place: the first-install read says absent.
func TestAnInstallDueByAnAbsentApplicationStaysDueWhenTheInstallValuesCallFails(t *testing.T) {
	d, record, logs := dueWorld(t, true, "1.2.3", dueOne)
	d.appState = "absent"
	dp := startPasses(t, d)
	failsInstallValues(t, d, dp, record, func() []string { return stillDue(logs, 0) })
}

// chartStepFails is a new version (1.2.2 in the directory, 1.2.3 planned)
// whose chart step does not put the chart in place: refused, when the pulled
// archive matches no digest ReARM names, or failed, when the pull fails. In
// neither case did an install become due, so nothing is removed and no line
// install stays due is logged, on this pass or the next.
func TestAChartStepThatRefusesOrFailsMakesNoInstallDue(t *testing.T) {
	for _, c := range []struct {
		name    string
		refused bool
	}{{"refused by the digest", true}, {"the pull fails", false}} {
		t.Run(c.name, func(t *testing.T) {
			d, record, logs := dueWorld(t, true, "1.2.2", dueOne)
			if c.refused {
				e := entry(dueGroup, chartAddress)
				e.HashAlg, e.Hash = "SHA-256", cli.DigestOfGoodChart("other")
				d.w.export = cli.ExportJSON(e)
			}
			answer := func(program string, args []string) (string, string, bool) {
				if !c.refused && program == string(cli.HelmApp) && len(args) > 0 && args[0] == "pull" {
					return "", "Error: failed to fetch the chart", true
				}
				return d.answer(program, args)
			}
			p := cli.RecordPassErr(t, answer)
			dp := &duePasses{t: t, p: p, d: d}
			for pass := 1; pass <= 2; pass++ {
				cmds := dp.run()
				if writesOf(cmds, dueGroup) != 0 || installValuesCalls(cmds) != 0 || diffCalls(cmds) != 0 {
					t.Errorf("pass %d: %v", pass, cmds)
				}
				wantValuesDiff(t, dueGroup, dueOne)
				if v, _ := fileText(t, "workspace/"+dueGroup+"/last_version"); strings.TrimSpace(v) != "1.2.2" {
					t.Errorf("pass %d: last_version %q", pass, v)
				}
				wantRecord(t, dueGroup, record)
			}
			if got := stillDue(logs, 0); len(got) != 0 {
				t.Errorf("lines %s: %v", stillDueMsg, got)
			}
		})
	}
}
