package cli

// TPF-383 (child 1), mutation round: the edges of the strict install step that
// the main tests leave open: the directory that cannot be made, the force
// conflicts flags, a dry run whose command the builder refuses, the log of a
// refusal of the crds files, what a check that could not run reports, and the
// exit status and result of the crds check taken one at a time.

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func notRunDetail(t *testing.T, err error) string {
	t.Helper()
	var ce *CheckError
	if !errors.As(err, &ce) || ce.Kind != CheckNotRun {
		t.Fatalf("not a CHECK_NOT_RUN: %v", err)
	}
	return ce.detail
}

func TestADirectoryForTheResultThatCannotBeMadeMeansNoCheckAndNoCommand(t *testing.T) {
	withAgentState(t)
	withStrictImages(t, exampleHub)
	makeCheckDir = func() (string, error) { return "", errors.New("no space left") }
	r := record(t, (&strictRig{}).answer)
	err := InstallHelmChart(goldenDir, goldenDeployment())
	if checkErrorKind(err) != CheckNotRun || len(r.cmds) != 0 {
		t.Errorf("%v, commands %v", err, r.cmds)
	}
}

func TestTheForceConflictsFlagsComeRightAfterInstallInAStrictInstall(t *testing.T) {
	withAgentState(t)
	ForceConflicts = true
	dirs := withStrictImages(t, exampleHub)
	r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
	if err := InstallHelmChart(goldenDir, goldenDeployment()); err != nil {
		t.Fatal(err)
	}
	want := strictUpgradeOf(goldenDir, goldenNs, goldenChart, dirs.paths[0]+"/"+checkResultFile, exampleHub, false)
	want.Args = append([]string{"upgrade", "--install", "--server-side=true", "--force-conflicts"}, want.Args[2:]...)
	got := r.cmds[len(r.cmds)-1]
	if got.Program != want.Program || !reflect.DeepEqual(got.Args, want.Args) {
		t.Errorf("\n got %v\nwant %v", got.Args, want.Args)
	}
}

func TestADryRunWhoseCommandTheBuilderRefusesChecksNothingAndIsNotRun(t *testing.T) {
	withAgentState(t)
	withStrictImages(t, "https://hub.example.com/"+secretMask)
	DryRun = true
	r := record(t, (&strictRig{result: textOf(checkPassText)}).answer)
	err := InstallHelmChart(goldenDir, goldenDeployment())
	if checkErrorKind(err) != CheckNotRun || len(r.cmds) != 0 {
		t.Errorf("%v, commands %v", err, r.cmds)
	}
}

func TestOnlyARefusalOfTheCrdsFilesIsLoggedAsARefusal(t *testing.T) {
	crds := "---\nkind: CustomResourceDefinition\n"
	for _, c := range []struct {
		name  string
		rig   strictRig
		lines int
	}{
		{"a refusal", strictRig{crds: crds, plainStatus: 3, plainOut: oneCheckFailure}, 1},
		{"no verdict", strictRig{crds: crds, plainStatus: 1, plainOut: "Error: the hub did not answer"}, 0},
		{"helm show fails", strictRig{crdsFails: true}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			withAgentState(t)
			withStrictImages(t, exampleHub)
			logs := observeLog(t)
			record(t, c.rig.answer)
			if err := InstallHelmChart(goldenDir, goldenDeployment()); err == nil {
				t.Fatal("installed")
			}
			held := logHolding(logs, "image check refused")
			if len(held) != c.lines {
				t.Fatalf("%d lines image check refused", len(held))
			}
			if c.lines == 1 && !strings.Contains(held[0].ContextMap()["checked"].(string), "the crds directory of the chart") {
				t.Errorf("the line: %v", held[0].ContextMap())
			}
		})
	}
}

func TestACheckThatGaveNoVerdictReportsTheErrorTextThenTheOutputOfItsProgram(t *testing.T) {
	crds := "---\nkind: CustomResourceDefinition\n"
	upgrade := func(stdout, stderr string) func(*strictRig, command, int) (runResult, error) {
		return func(s *strictRig, c command, n int) (runResult, error) {
			if c.program == HelmApp && c.args[0] == "upgrade" {
				return runResult{Stdout: stdout, Stderr: stderr, ExitCode: 1}, errors.New("exit status 1")
			}
			return s.answer(c, n)
		}
	}
	plain := func(stdout, stderr string) func(*strictRig, command, int) (runResult, error) {
		return func(s *strictRig, c command, n int) (runResult, error) {
			if c.program == RearmCliApp {
				return runResult{Stdout: stdout, Stderr: stderr, ExitCode: 1}, errors.New("exit status 1")
			}
			return s.answer(c, n)
		}
	}
	for _, c := range []struct {
		name   string
		rig    strictRig
		answer func(*strictRig, command, int) (runResult, error)
		want   string
	}{
		{"install, both texts", strictRig{}, upgrade("HELM-OUT", "HELM-ERR"), "HELM-ERR"},
		{"install, output only", strictRig{}, upgrade("HELM-OUT", ""), "HELM-OUT"},
		{"install, error text only", strictRig{}, upgrade("", "HELM-ERR"), "HELM-ERR"},
		{"crds step, helm show fails", strictRig{crdsFails: true}, nil, "Error: chart not readable"},
		{"crds step, both texts", strictRig{crds: crds}, plain("PLAIN-OUT", "PLAIN-ERR"), "PLAIN-ERR"},
		{"crds step, output only", strictRig{crds: crds}, plain("PLAIN-OUT", ""), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			withAgentState(t)
			withStrictImages(t, exampleHub)
			rig := c.rig
			answer := rig.answer
			if c.answer != nil {
				answer = func(cmd command, n int) (runResult, error) { return c.answer(&rig, cmd, n) }
			}
			record(t, answer)
			if got := notRunDetail(t, InstallHelmChart(goldenDir, goldenDeployment())); got != c.want {
				t.Errorf("%q, want %q", got, c.want)
			}
		})
	}
}

func TestTheCrdsCheckPassesOnlyOnExitZeroWithAPassAndRefusesOnlyOnExitThreeWithARefusal(t *testing.T) {
	crds := "---\nkind: CustomResourceDefinition\n"
	for _, c := range []struct {
		name string
		res  runResult
		err  error
		want CheckErrorKind
	}{
		{"exit 0 and a pass", runResult{Stdout: checkPassText}, nil, 0},
		{"exit 1 and a pass", runResult{Stdout: checkPassText, ExitCode: 1}, errors.New("exit status 1"), CheckNotRun},
		{"exit 3 and a pass", runResult{Stdout: checkPassText, ExitCode: 3}, errors.New("exit status 3"), CheckNotRun},
		{"exit 0 and a refusal", runResult{Stdout: oneCheckFailure}, nil, CheckNotRun},
		{"exit 3 and a refusal", runResult{Stdout: oneCheckFailure, ExitCode: 3}, errors.New("exit status 3"), CheckRefused},
		{"exit 1 and a refusal", runResult{Stdout: oneCheckFailure, ExitCode: 1}, errors.New("exit status 1"), CheckNotRun},
		{"no error and status 3 with a refusal", runResult{Stdout: oneCheckFailure, ExitCode: 3}, nil, CheckNotRun},
	} {
		t.Run(c.name, func(t *testing.T) {
			withAgentState(t)
			withStrictImages(t, exampleHub)
			rig := strictRig{crds: crds, result: textOf(checkPassText)}
			record(t, func(cmd command, n int) (runResult, error) {
				if cmd.program == RearmCliApp {
					return c.res, c.err
				}
				return rig.answer(cmd, n)
			})
			if got := checkErrorKind(InstallHelmChart(goldenDir, goldenDeployment())); got != c.want {
				t.Errorf("kind %v, want %v", got, c.want)
			}
		})
	}
}
