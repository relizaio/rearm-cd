package cli

// TPF-365, mutation round 5 (mutant coder), moved by TPF-372 (TPF-345 S5,
// S24), with TPF-366 (the Application is created, or applied with its
// recorded uid, by ensureObject): the values file of the pass is removed at one place, KeepInstallDue,
// which the controller calls when an install that was due did not succeed.
// The write of the Application removes nothing itself. What the removal
// leaves alone, and that it goes through the workspace helper.

import (
	"os"
	"testing"
)

const applyForbidden = "Error from server (Forbidden): applications.argoproj.io is forbidden: cannot patch resource"

// argoDirectory is a deployment directory with the files of a pass.
func argoDirectory(t *testing.T) string {
	t.Helper()
	dir := t.TempDir() + "/"
	for _, f := range []string{InstallValues, ValuesDiff, ValuesDiffPrev, RecordedDeloyedData, "last_version"} {
		writeFile(t, dir+f, "a: 1\n")
	}
	return dir
}

// A failed write of the Application is its error and removes nothing: the
// install is kept due by the controller (T-4258).
func TestAFailedWriteOfTheApplicationRemovesNothingItself(t *testing.T) {
	withAgentState(t)
	dir := argoDirectory(t)
	r := record(t, func(c command, _ int) (runResult, error) {
		if writesObject(c) {
			return failWith("", applyForbidden)
		}
		return runResult{}, nil
	})
	err := installArgoApplication(dir, goldenDeployment())
	if pe, ok := err.(*PhaseError); !ok || pe.Phase != PhaseHelmInstall || pe.Detail != applyForbidden {
		t.Fatalf("the error %#v", err)
	}
	for _, f := range []string{InstallValues, ValuesDiff, ValuesDiffPrev, RecordedDeloyedData, "last_version", ArgoApplicationManifest} {
		if _, err := os.Lstat(dir + f); err != nil {
			t.Errorf("%s is gone: %v", f, err)
		}
	}
	if last := r.cmds[len(r.cmds)-1]; !isObjectWrite(last) {
		t.Errorf("a command after the failed write: %v", last)
	}
}

// KeepInstallDue removes the values file of the pass and nothing else of the
// directory.
func TestKeepInstallDueRemovesTheValuesFileAloneInTheDirectory(t *testing.T) {
	dir := argoDirectory(t)
	if err := KeepInstallDue(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir + ValuesDiff); !os.IsNotExist(err) {
		t.Errorf("the values file of the pass is still there: %v", err)
	}
	for _, f := range []string{InstallValues, ValuesDiffPrev, RecordedDeloyedData, "last_version"} {
		if got := readFile(t, dir+f); got != "a: 1\n" {
			t.Errorf("%s holds %q", f, got)
		}
	}
}

// A link where the values file of the pass was is removed and not followed:
// what it points to stays.
func TestALinkInPlaceOfTheValuesFileIsRemovedAndNotFollowed(t *testing.T) {
	dir := argoDirectory(t)
	outside := t.TempDir() + "/target"
	writeFile(t, outside, "keep\n")
	os.Remove(dir + ValuesDiff)
	if err := os.Symlink(outside, dir+ValuesDiff); err != nil {
		t.Fatal(err)
	}
	if err := KeepInstallDue(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir + ValuesDiff); !os.IsNotExist(err) {
		t.Errorf("the link is still there: %v", err)
	}
	if got := readFile(t, outside); got != "keep\n" {
		t.Errorf("the target of the link holds %q", got)
	}
}

// A directory that is not there is an error and nothing is made.
func TestKeepInstallDueInADirectoryThatIsNotThereIsAnError(t *testing.T) {
	missing := t.TempDir() + "/missing/"
	if err := KeepInstallDue(missing); err == nil {
		t.Error("no error")
	}
	if _, err := os.Lstat(missing); !os.IsNotExist(err) {
		t.Errorf("the directory was made: %v", err)
	}
}
