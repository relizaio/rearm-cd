package controller

// TPF-372 (TPF-345 S24), T-4266: the rule of the install outcomes, and
// KeepInstallDue removes the one file and nothing under it.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

func TestOnlyNotReachedAndApplicationNotWrittenStayDue(t *testing.T) {
	for _, c := range []struct {
		o    installOutcome
		word string
		due  bool
	}{
		{installNotDue, "NOT_DUE", false},
		{installNotReached, "NOT_REACHED", true},
		{installInstalled, "INSTALLED", false},
		{installApplicationNotWritten, "APPLICATION_NOT_WRITTEN", true},
		{installHelmFailed, "HELM_FAILED", false},
		// TPF-383 (T-5217): the three outcomes of strict image mode.
		{installCheckRefused, "CHECK_REFUSED", true},
		{installCheckNotRun, "CHECK_NOT_RUN", true},
		{installInstalledUnchecked, "INSTALLED_UNCHECKED", false},
	} {
		if c.o.staysDue() != c.due || c.o.String() != c.word {
			t.Errorf("%s: staysDue %v", c.o, c.o.staysDue())
		}
	}
	if installOutcomeOf(nil, true) != installInstalled || installOutcomeOf(nil, false) != installInstalled {
		t.Error("a success is not INSTALLED")
	}
	if installOutcomeOf(os.ErrPermission, true) != installApplicationNotWritten || installOutcomeOf(os.ErrPermission, false) != installHelmFailed {
		t.Error("a failure is not judged by the mode")
	}
}

func TestKeepInstallDueRemovesOnlyValuesDiff(t *testing.T) {
	write := func(p, text string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir() + "/"
	write(dir+"values-diff.yaml", "replicas: 1\n")
	write(dir+"values-diff-prev.yaml", "replicas: 0\n")
	if err := cli.KeepInstallDue(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir + "values-diff.yaml"); !os.IsNotExist(err) {
		t.Errorf("values-diff.yaml: %v", err)
	}
	if data, err := os.ReadFile(dir + "values-diff-prev.yaml"); err != nil || string(data) != "replicas: 0\n" {
		t.Errorf("values-diff-prev.yaml: %q %v", data, err)
	}

	if err := cli.KeepInstallDue(t.TempDir() + "/"); err != nil {
		t.Errorf("a directory without the file: %v", err)
	}

	dir = t.TempDir() + "/"
	if err := os.Mkdir(filepath.Join(dir, "values-diff.yaml"), 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dir, "values-diff.yaml", "inside"), "x")
	if err := cli.KeepInstallDue(dir); err == nil {
		t.Error("a directory at the name is no error")
	}
	if _, err := os.Lstat(filepath.Join(dir, "values-diff.yaml", "inside")); err != nil {
		t.Errorf("what lies under the name is gone: %v", err)
	}
}
