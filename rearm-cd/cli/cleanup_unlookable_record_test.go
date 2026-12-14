package cli

import (
	"os"
	"testing"

	"go.uber.org/zap/zapcore"
)

// TestARecordThatCannotBeLookedAtIsRefusedAndNotTakenForAbsent: a directory that opens but cannot be
// searched (read permission and no search permission, modes 0400 and 0600) has a record the agent
// cannot look at. The cleanup before TPF-359 (os.Stat, then the read) and TPF-398's own tests
// treat every look that fails for another reason than "not there" as a record that cannot be read:
// the record is refused, nothing is uninstalled or deleted, the directory stays and is reported (the
// README: "or it cannot be read"). At the head deploymentDir.exists answers false for any error, so
// the cleanup says "recorded deployment data not found", deletes the repository objects and tries to
// remove the directory. Found in mutation round 7 (mutants M-8118 and M-8119 are the remedy); the
// task went back to the coder. Remove the Skip when exists tells "not there" from "cannot look".
func TestARecordThatCannotBeLookedAtIsRefusedAndNotTakenForAbsent(t *testing.T) {
	t.Skip("TPF-359 round 7 defect, with the coder: deploymentDir.exists takes any error for an absent record")
	notRoot(t)
	for _, mode := range []os.FileMode{0400, 0600} {
		withAgentState(t)
		t.Chdir(t.TempDir())
		name := obsoleteWithRecord(t, goldenName, goldenNs, goldenChartUri)
		if err := os.Chmod(name.Dir(), mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(name.Dir(), 0700) })
		logs := observeLog(t)
		DrainDeployFailures()
		r := record(t, nil)
		if err := DeleteObsoleteDeployment(name, ReleaseOwners{}); err != nil {
			t.Errorf("mode %o: the cleanup gave %v", mode, err)
		}
		assertCommands(t, r)
		lines := logs.FilterLevelExact(zapcore.WarnLevel).All()
		if len(lines) != 1 || lines[0].Message != "record refused" || lines[0].ContextMap()["key"] != goldenName {
			t.Errorf("mode %o: the warning lines are %v", mode, lines)
		}
		if events := DrainDeployFailures(); len(events) != 1 {
			t.Errorf("mode %o: events: %+v", mode, events)
		}
		os.Chmod(name.Dir(), 0700)
		if !exists(goldenDir + RecordedDeloyedData) {
			t.Errorf("mode %o: the record went", mode)
		}
	}
}
