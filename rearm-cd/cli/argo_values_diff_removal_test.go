package cli

// TPF-365, mutation round 5 (mutant coder): the removal of the values file of
// the pass after a failed write of the Application (installArgoApplication)
// goes through the workspace helper. Where it happens, in what order, what it
// leaves alone and what a removal that fails does.

import (
	"os"
	"strings"
	"testing"
)

const (
	applyForbidden = "Error from server (Forbidden): applications.argoproj.io is forbidden: cannot patch resource"
	removalLog     = "Failed to remove the values diff file"
)

// argoDirectory is a deployment directory with the files of a pass.
func argoDirectory(t *testing.T) string {
	t.Helper()
	dir := t.TempDir() + "/"
	for _, f := range []string{InstallValues, ValuesDiff, ValuesDiffPrev, RecordedDeloyedData, "last_version"} {
		writeFile(t, dir+f, "a: 1\n")
	}
	return dir
}

// The values file of the pass is removed after the failed apply and not
// before it, and nothing else of the directory is.
func TestTheValuesFileOfThePassGoesAfterTheFailedApplyAndAloneInTheDirectory(t *testing.T) {
	withAgentState(t)
	dir := argoDirectory(t)
	var presentAtApply bool
	r := record(t, func(c command, _ int) (runResult, error) {
		if len(c.args) > 0 && c.args[0] == "apply" {
			_, err := os.Lstat(dir + ValuesDiff)
			presentAtApply = err == nil
			return failWith("", applyForbidden)
		}
		return runResult{}, nil
	})
	err := installArgoApplication(dir, goldenDeployment(), "argocd")
	if pe, ok := err.(*PhaseError); !ok || pe.Phase != PhaseHelmInstall || pe.Detail != applyForbidden {
		t.Fatalf("the error %#v", err)
	}
	if !presentAtApply {
		t.Error("the values file of the pass was removed before the apply")
	}
	if _, err := os.Lstat(dir + ValuesDiff); !os.IsNotExist(err) {
		t.Errorf("the values file of the pass is still there: %v", err)
	}
	for _, f := range []string{InstallValues, ValuesDiffPrev, RecordedDeloyedData, "last_version", ArgoApplicationManifest} {
		if _, err := os.Lstat(dir + f); err != nil {
			t.Errorf("%s is gone: %v", f, err)
		}
	}
	last := r.cmds[len(r.cmds)-1]
	if last.Args[0] != "apply" {
		t.Errorf("a command after the failed apply: %v", last)
	}
}

// A link where the values file of the pass was is removed and not followed:
// what it points to stays.
func TestALinkInPlaceOfTheValuesFileIsRemovedAndNotFollowed(t *testing.T) {
	withAgentState(t)
	dir := argoDirectory(t)
	outside := t.TempDir() + "/target"
	writeFile(t, outside, "keep\n")
	os.Remove(dir + ValuesDiff)
	if err := os.Symlink(outside, dir+ValuesDiff); err != nil {
		t.Fatal(err)
	}
	record(t, func(c command, _ int) (runResult, error) {
		if len(c.args) > 0 && c.args[0] == "apply" {
			return failWith("", applyForbidden)
		}
		return runResult{}, nil
	})
	if err := installArgoApplication(dir, goldenDeployment(), "argocd"); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Lstat(dir + ValuesDiff); !os.IsNotExist(err) {
		t.Errorf("the link is still there: %v", err)
	}
	if got := readFile(t, outside); got != "keep\n" {
		t.Errorf("the target of the link holds %q", got)
	}
}

// A removal that fails (the name holds a directory that is not empty) is
// logged once, with the error, and the failure of the deployment is still the
// failed apply: the same error, the same phase, no further command.
func TestAFailedRemovalOfTheValuesFileIsLoggedAndTheFailedApplyIsStillTheError(t *testing.T) {
	withAgentState(t)
	dir := argoDirectory(t)
	os.Remove(dir + ValuesDiff)
	if err := os.MkdirAll(dir+ValuesDiff+"/inside", 0700); err != nil {
		t.Fatal(err)
	}
	logs := observeLog(t)
	r := record(t, func(c command, _ int) (runResult, error) {
		if len(c.args) > 0 && c.args[0] == "apply" {
			return failWith("", applyForbidden)
		}
		return runResult{}, nil
	})
	err := installArgoApplication(dir, goldenDeployment(), "argocd")
	pe, ok := err.(*PhaseError)
	if !ok || pe.Phase != PhaseHelmInstall || pe.Detail != applyForbidden {
		t.Fatalf("the error %#v", err)
	}
	held := logHolding(logs, removalLog)
	if len(held) != 1 || held[0].Level.String() != "error" || !strings.HasPrefix(held[0].Message, removalLog+": ") || !strings.Contains(held[0].Message, "not empty") {
		t.Fatalf("the log lines %v", held)
	}
	if _, err := os.Lstat(dir + ValuesDiff + "/inside"); err != nil {
		t.Errorf("what the name held is gone: %v", err)
	}
	if last := r.cmds[len(r.cmds)-1]; last.Args[0] != "apply" {
		t.Errorf("a command after the failed apply: %v", last)
	}
}

// A good write removes nothing and logs no removal; a directory that is not
// there fails before the apply and the removal is not tried.
func TestAGoodWriteOfTheApplicationRemovesNothingAndATornDirectoryIsNoRemoval(t *testing.T) {
	withAgentState(t)
	dir := argoDirectory(t)
	logs := observeLog(t)
	record(t, nil)
	if err := installArgoApplication(dir, goldenDeployment(), "argocd"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{InstallValues, ValuesDiff, ValuesDiffPrev} {
		if _, err := os.Lstat(dir + f); err != nil {
			t.Errorf("%s is gone after a good write: %v", f, err)
		}
	}
	missing := t.TempDir() + "/missing/"
	r := record(t, nil)
	if err := installArgoApplication(missing, goldenDeployment(), "argocd"); err == nil {
		t.Fatal("a directory that is not there installed")
	}
	if len(r.cmds) != 0 {
		t.Errorf("commands for a directory that is not there: %v", r.cmds)
	}
	if held := logHolding(logs, removalLog); len(held) != 0 {
		t.Errorf("%v", held)
	}
}
