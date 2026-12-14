package cli

// TPF-359 mutation round 9: the cleanup of an obsolete name whose directory is GONE, under dry run.
// The cleanup only OPENS the directory (openDeployment); a directory that is not there is the same as
// one with no record, and under DRY_RUN the volume must stay as it was: no new directory (not the name's,
// not "workspace"), no file, no command, and the line "DRY_RUN: would remove the directory" is the last
// one logged. The same cleanup without dry run is the control: the three repository objects go, the
// directory is still not there. A name whose directory is a dangling link is left alone in both modes.

import (
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

const dryLine = "DRY_RUN: would remove the directory"

// goneNames are real-shaped names of obsolete deployments: a namespace, the separator and a product
// as the agent derives it (lower case, blanks as dashes): "Web Shop.v2 EU" in the namespace "team-1" is
// the second one; the last is 63 bytes, so the name of its ECR secret is too long and is skipped.
var goneNames = []string{
	"ns-a---web-shop",
	"team-1---web-shop.v2-eu",
	"prod-2024---my.chart-2.0",
	"a---b",
	strings.Repeat("n", 20) + "---" + strings.Repeat("p", 40),
}

// goneLayouts puts the workspace as it can be when the name's directory is gone.
var goneLayouts = []struct {
	label string
	make  func(t *testing.T, root string)
}{
	{"no workspace directory at all", func(t *testing.T, root string) {}},
	{"an empty workspace directory", func(t *testing.T, root string) {
		must(t, os.Mkdir(root+"/workspace", 0700))
	}},
	{"a workspace with other directories and a file", func(t *testing.T, root string) {
		put(t, root+"/workspace/ns-b---api/last_version", "1.0.0", 0600)
		put(t, root+"/workspace/ns-b---api/sub/deep/file", "x", 0600)
		put(t, root+"/workspace/stray-file", "x", 0644)
	}},
}

func expectedDeletes(name string) []rec {
	selector := func(v string) string { return "--selector=reliza.io/type=cdresource,reliza.io/name=" + v }
	want := []rec{cmdOf(KubectlApp, "delete", "sealedsecret", selector(name), "--namespace=rearm-cd")}
	if len("ecr-"+name) <= 63 {
		want = append(want, cmdOf(KubectlApp, "delete", "sealedsecret", selector("ecr-"+name), "--namespace=rearm-cd"))
	}
	return append(want, cmdOf(KubectlApp, "delete", "secret", selector(name), "--namespace=rearm-cd"))
}

func goneName(t *testing.T, text string) DeploymentName {
	t.Helper()
	name, err := ParseDirectoryName(text)
	if err != nil {
		t.Fatalf("%q is not a directory name: %v", text, err)
	}
	return name
}

func TestTheDryRunOfTheCleanupOfANameWhoseDirectoryIsGoneChangesNothingAndEndsOnTheDryRunLine(t *testing.T) {
	for _, text := range goneNames {
		for _, layout := range goneLayouts {
			t.Run(layout.label+"/"+text, func(t *testing.T) {
				withAgentState(t)
				root := t.TempDir()
				t.Chdir(root)
				t.Cleanup(func() { unlockAll(root) })
				layout.make(t, root)
				name := goneName(t, text)
				if _, err := os.Lstat(name.Dir()); !os.IsNotExist(err) {
					t.Fatalf("the directory is there before the cleanup: %v", err)
				}
				before := snapshot(root)

				DryRun = true
				r := record(t, nil)
				logs := observeLog(t)
				err := DeleteObsoleteDeployment(name, ReleaseOwners{})
				DryRun = false
				if err != nil {
					t.Fatal(err)
				}

				assertCommands(t, r)
				after := snapshot(root)
				if strings.Join(before, "\n") != strings.Join(after, "\n") {
					t.Errorf("the dry run changed the volume:\nbefore %q\n after %q", before, after)
				}
				if _, err := os.Lstat(name.Dir()); !os.IsNotExist(err) {
					t.Errorf("the dry run left the directory %s: %v", name.Dir(), err)
				}
				if layout.label == "no workspace directory at all" {
					if _, err := os.Lstat(root + "/workspace"); !os.IsNotExist(err) {
						t.Errorf("the dry run made the workspace directory: %v", err)
					}
				}

				all := logs.All()
				if len(all) == 0 {
					t.Fatal("nothing was logged")
				}
				last := all[len(all)-1]
				if last.Message != dryLine || last.Level != zapcore.InfoLevel ||
					len(last.ContextMap()) != 1 || last.ContextMap()["directory"] != text {
					t.Errorf("the last line is %q %v %v; all: %v", last.Message, last.Level, last.ContextMap(), all)
				}
				if n := len(logs.FilterMessage(dryLine).All()); n != 1 {
					t.Errorf("%d lines of the directory: %v", n, all)
				}
				wantWould := len(expectedDeletes(text))
				if n := len(logHolding(logs, "DRY_RUN: would execute")); n != wantWould {
					t.Errorf("%d lines of a command that would run, want %d: %v", n, wantWould, all)
				}
				if len(logs.FilterLevelExact(zapcore.WarnLevel).All()) != 1 ||
					!strings.Contains(logs.FilterLevelExact(zapcore.WarnLevel).All()[0].Message, "Recorded deployment data not found") {
					t.Errorf("want one warning, the missing record: %v", all)
				}
				for _, e := range all {
					if e.Level >= zapcore.ErrorLevel {
						t.Errorf("an error line: %v", e)
					}
				}
			})
		}
	}
}

// The control: without dry run the same cleanup removes the three objects, runs nothing else and still
// has no directory afterwards; the whole volume is as it was.
func TestTheCleanupOfANameWhoseDirectoryIsGoneRunsTheThreeDeletesWithoutDryRun(t *testing.T) {
	for _, text := range goneNames {
		for _, layout := range goneLayouts {
			t.Run(layout.label+"/"+text, func(t *testing.T) {
				withAgentState(t)
				root := t.TempDir()
				t.Chdir(root)
				t.Cleanup(func() { unlockAll(root) })
				layout.make(t, root)
				name := goneName(t, text)
				before := snapshot(root)

				r := record(t, nil)
				logs := observeLog(t)
				if err := DeleteObsoleteDeployment(name, ReleaseOwners{}); err != nil {
					t.Fatal(err)
				}

				assertCommands(t, r, expectedDeletes(text)...)
				if _, err := os.Lstat(name.Dir()); !os.IsNotExist(err) {
					t.Errorf("a directory is at %s afterwards: %v", name.Dir(), err)
				}
				if n := len(logs.FilterMessage(dryLine).All()) + len(logHolding(logs, "DRY_RUN")); n != 0 {
					t.Errorf("%d lines of a dry run without dry run: %v", n, logs.All())
				}
				// Nothing is made and nothing is removed: the volume is as it was, the workspace directory
				// included (the cleanup only opens the directory of the name).
				if after := snapshot(root); strings.Join(before, "\n") != strings.Join(after, "\n") {
					t.Errorf("the volume changed:\nbefore %q\n after %q", before, after)
				}
			})
		}
	}
}

// A dangling link in the place of the directory is not a directory that is gone: it is not usable, the
// entry is left for a person with one warning, nothing runs and nothing changes, with or without dry run,
// and no dry-run line is logged because the cleanup ended before the last step.
func TestADanglingLinkInThePlaceOfTheDirectoryIsLeftWithOneWarningInBothModes(t *testing.T) {
	for _, dry := range []bool{true, false} {
		for _, text := range goneNames {
			t.Run(map[bool]string{true: "dry run/", false: "no dry run/"}[dry]+text, func(t *testing.T) {
				withAgentState(t)
				root := t.TempDir()
				t.Chdir(root)
				t.Cleanup(func() { unlockAll(root) })
				put(t, root+"/workspace/ns-b---api/last_version", "1.0.0", 0600)
				name := goneName(t, text)
				must(t, os.Symlink("../gone-target-"+text, root+"/workspace/"+text))
				before := snapshot(root)

				DryRun = dry
				r := record(t, nil)
				logs := observeLog(t)
				err := DeleteObsoleteDeployment(name, ReleaseOwners{})
				DryRun = false
				if err != nil {
					t.Fatal(err)
				}

				assertCommands(t, r)
				if after := snapshot(root); strings.Join(before, "\n") != strings.Join(after, "\n") {
					t.Errorf("the volume changed:\nbefore %q\n after %q", before, after)
				}
				all := logs.All()
				if len(all) != 1 || all[0].Level != zapcore.WarnLevel || all[0].Message != "obsolete deployment directory is not usable" ||
					all[0].ContextMap()["key"] != text {
					t.Errorf("want the one warning that the directory is not usable: %v", all)
				}
			})
		}
	}
}

// The two looks the controller takes before the cleanup, HasRecord (is there a record to read) and
// OwnersOfPass (the marked directories that hold one), only OPEN a directory: a name whose directory is gone
// has no record and no owner, and neither look makes the directory (or the workspace), under dry run or not.
func TestTheLooksAtAGoneDirectoryBeforeTheCleanupMakeNothing(t *testing.T) {
	for _, dry := range []bool{true, false} {
		for _, text := range goneNames {
			for _, layout := range goneLayouts {
				t.Run(map[bool]string{true: "dry run/", false: "no dry run/"}[dry]+layout.label+"/"+text, func(t *testing.T) {
					withAgentState(t)
					root := t.TempDir()
					t.Chdir(root)
					t.Cleanup(func() { unlockAll(root) })
					layout.make(t, root)
					name := goneName(t, text)
					before := snapshot(root)

					DryRun = dry
					r := record(t, nil)
					has := HasRecord(name)
					owners := OwnersOfPass(nil, []DeploymentName{name})
					DryRun = false

					if has {
						t.Errorf("HasRecord of a gone directory is true")
					}
					for _, o := range owners.list {
						if o.name == text {
							t.Errorf("the gone directory %s is an owner of a release: %v", text, o)
						}
					}
					assertCommands(t, r)
					if after := snapshot(root); strings.Join(before, "\n") != strings.Join(after, "\n") {
						t.Errorf("a look changed the volume:\nbefore %q\n after %q", before, after)
					}
					if _, err := os.Lstat(name.Dir()); !os.IsNotExist(err) {
						t.Errorf("a look made the directory %s: %v", name.Dir(), err)
					}
				})
			}
		}
	}
}
