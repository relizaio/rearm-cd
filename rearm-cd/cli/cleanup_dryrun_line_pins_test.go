package cli

// TPF-359 mutation round 8: the last step of the cleanup of an obsolete directory under dry run, the line
// "would remove the directory" (the return before RemoveDeploymentDirectory): its level, its text, its one
// field and what it names, over names of the shapes the agent holds; and that nothing on the volume changes.

import (
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

func TestTheDryRunLineOfTheDirectoryIsOneInfoLineWithTheNameAndNothingChanges(t *testing.T) {
	long := strings.Repeat("a", 20) + "---" + strings.Repeat("b", 40) // 63 bytes
	for _, name := range []string{"ns-a---gone", "a-b---c.d", "a---b", long} {
		for _, kind := range []string{"with a record", "without a record", "with a link as the directory's file"} {
			withAgentState(t)
			root := t.TempDir()
			t.Chdir(root)
			t.Cleanup(func() { unlockAll(root) })
			n := uncheckedName(name)
			ns, _, _ := strings.Cut(name, "---")
			put(t, n.Dir()+"last_version", "1.2.3", 0600)
			put(t, n.Dir()+"sub/deep/file", "x", 0600)
			switch kind {
			case "with a record":
				RecordDeployedData(n.Dir(), uncheckedDeployment(name, ns, "p", "registry.example.com/charts/gone", goldenVersion, goldenValues, goldenAppVer))
			case "with a link as the directory's file":
				must(t, os.Symlink("nowhere", n.Dir()+"link"))
			}
			before := snapshot(root)
			DryRun = true
			r := record(t, nil)
			logs := observeLog(t)
			if err := DeleteObsoleteDeployment(n, ReleaseOwners{}); err != nil {
				t.Fatalf("%s, %s: %v", name, kind, err)
			}
			DryRun = false
			assertCommands(t, r)
			if after := snapshot(root); strings.Join(before, "\n") != strings.Join(after, "\n") {
				t.Errorf("%s, %s: the volume changed:\nbefore %q\n after %q", name, kind, before, after)
			}
			lines := logs.FilterMessage("DRY_RUN: would remove the directory").All()
			if len(lines) != 1 {
				t.Fatalf("%s, %s: %d lines of the directory: %v", name, kind, len(lines), logs.All())
			}
			e := lines[0]
			if e.Level != zapcore.InfoLevel || len(e.ContextMap()) != 1 || e.ContextMap()["directory"] != name {
				t.Errorf("%s, %s: the line is %v %v", name, kind, e.Level, e.ContextMap())
			}
			all := logs.All()
			if all[len(all)-1].Message != "DRY_RUN: would remove the directory" {
				t.Errorf("%s, %s: the line is not the last one: %v", name, kind, all)
			}
		}
	}
}
