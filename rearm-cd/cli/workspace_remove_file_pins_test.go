package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// The removal of one file of a deployment directory by name (the old
// repository Secret file of the ECR path): TPF-363 met the helper at
// ResolveEcrCredentials.
func TestOneFileOfADeploymentDirectoryIsRemovedByNameAndNothingBelowIt(t *testing.T) {
	dir, _ := storedIn(t, nil)
	outside := t.TempDir()
	if err := os.WriteFile(outside+"/keep", []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, make := range map[string]func() error{
		"a file": func() error { return os.WriteFile(dir+"f", []byte("x"), 0600) },
		"a link": func() error { return os.Symlink(outside+"/keep", dir+"f") },
		"none":   func() error { return nil },
	} {
		os.RemoveAll(dir + "f")
		if err := make(); err != nil {
			t.Fatal(err)
		}
		if err := removeInDeployment(dir, "f"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Lstat(dir + "f"); !os.IsNotExist(err) {
			t.Errorf("%s: the name is still there", name)
		}
	}
	if _, err := os.Stat(outside + "/keep"); err != nil {
		t.Errorf("the target of the link was removed: %v", err)
	}
	// A directory with something in it is an error, as for os.Remove.
	if err := os.MkdirAll(filepath.Join(dir, "f", "inner"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := removeInDeployment(dir, "f"); err == nil {
		t.Error("a directory that is not empty was removed")
	}
	if _, err := os.Stat(dir + "f/inner"); err != nil {
		t.Errorf("what is below was removed: %v", err)
	}
	// A name that leaves the directory and a directory that is not there.
	if err := removeInDeployment(dir, "../x"); err == nil {
		t.Error("a name that leaves the directory was accepted")
	}
	if err := removeInDeployment(dir+"missing/", "f"); err == nil {
		t.Error("a deployment directory that is not there was accepted")
	}
}
