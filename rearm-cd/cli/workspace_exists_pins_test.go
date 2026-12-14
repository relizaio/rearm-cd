package cli

// TPF-359 mutation round 8: deploymentDir.exists tells "not there" (and only that) from every other
// answer of the look: a directory that cannot be searched, a name below a file, a link loop, a name that
// leaves the directory. Every other answer is "may be there", so a caller goes on to the read, which fails
// and refuses, and never takes a thing it cannot look at for nothing. Each test names the change of the
// code that fails it.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"go.uber.org/zap/zapcore"
)

// unlockAll gives every directory below root the mode 0700 again, so that the temporary directory can go.
func unlockAll(root string) {
	for i := 0; i < 6; i++ {
		filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if info != nil && info.IsDir() {
				os.Chmod(p, 0700)
			}
			return nil
		})
	}
}

// inScratchWorkspace runs in a new temporary directory that holds workspace/ns-a---shop (mode 0700); the
// modes are given back at the end of the test.
func inScratchWorkspace(t *testing.T) string {
	t.Helper()
	withAgentState(t)
	root := t.TempDir()
	t.Chdir(root)
	t.Cleanup(func() { unlockAll(root) })
	if err := os.MkdirAll(goldenDir, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}

func put(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// asked calls exists and turns a panic into a failure of the test.
func asked(t *testing.T, label string, d *deploymentDir, name string) (got bool) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: exists(%q) panicked: %v", label, name, r)
		}
	}()
	return d.exists(name)
}

// existsRow is a thing that stands at the name n of a deployment directory, and what exists says of the
// names n, n/x and n/x/y when the directory can be searched: only ENOENT is false.
type existsRow struct {
	label string
	make  func(t *testing.T, dir, outside string)
	want  [3]bool
}

var existsNames = [3]string{"n", "n/x", "n/x/y"}

func existsRows() []existsRow {
	return []existsRow{
		{"nothing", func(t *testing.T, dir, outside string) {}, [3]bool{false, false, false}},
		{"a file", func(t *testing.T, dir, outside string) { put(t, dir+"/n", "x", 0600) }, [3]bool{true, true, true}},
		{"an empty file", func(t *testing.T, dir, outside string) { put(t, dir+"/n", "", 0600) }, [3]bool{true, true, true}},
		{"a file of mode 0", func(t *testing.T, dir, outside string) { put(t, dir+"/n", "x", 0) }, [3]bool{true, true, true}},
		{"a file of mode 0400", func(t *testing.T, dir, outside string) { put(t, dir+"/n", "x", 0400) }, [3]bool{true, true, true}},
		{"a file of mode 0755", func(t *testing.T, dir, outside string) { put(t, dir+"/n", "x", 0755) }, [3]bool{true, true, true}},
		{"a directory with x", func(t *testing.T, dir, outside string) { must(t, os.MkdirAll(dir+"/n/x", 0700)) }, [3]bool{true, true, false}},
		{"an empty directory", func(t *testing.T, dir, outside string) { must(t, os.MkdirAll(dir+"/n", 0700)) }, [3]bool{true, false, false}},
		{"a directory of mode 0", func(t *testing.T, dir, outside string) {
			must(t, os.MkdirAll(dir+"/n/x", 0700))
			must(t, os.Chmod(dir+"/n", 0))
		}, [3]bool{true, true, true}},
		{"a directory of mode 0400", func(t *testing.T, dir, outside string) {
			must(t, os.MkdirAll(dir+"/n/x", 0700))
			must(t, os.Chmod(dir+"/n", 0400))
		}, [3]bool{true, true, true}},
		{"a directory of mode 0500", func(t *testing.T, dir, outside string) {
			must(t, os.MkdirAll(dir+"/n/x", 0700))
			must(t, os.Chmod(dir+"/n", 0500))
		}, [3]bool{true, true, false}},
		{"a link to a file", func(t *testing.T, dir, outside string) {
			put(t, dir+"/t", "x", 0600)
			must(t, os.Symlink("t", dir+"/n"))
		}, [3]bool{true, true, true}},
		{"a link to a directory", func(t *testing.T, dir, outside string) {
			must(t, os.MkdirAll(dir+"/t/x", 0700))
			must(t, os.Symlink("t", dir+"/n"))
		}, [3]bool{true, true, false}},
		{"a dangling link", func(t *testing.T, dir, outside string) { must(t, os.Symlink("nowhere", dir+"/n")) }, [3]bool{true, false, false}},
		{"a link to itself", func(t *testing.T, dir, outside string) { must(t, os.Symlink("n", dir+"/n")) }, [3]bool{true, true, true}},
		{"a link to a file outside", func(t *testing.T, dir, outside string) {
			put(t, outside+"/f", "x", 0600)
			must(t, os.Symlink(outside+"/f", dir+"/n"))
		}, [3]bool{true, true, true}},
		{"a link to a directory outside", func(t *testing.T, dir, outside string) {
			must(t, os.MkdirAll(outside+"/d/x", 0700))
			must(t, os.Symlink(outside+"/d", dir+"/n"))
		}, [3]bool{true, true, true}},
		{"a relative link to a directory outside", func(t *testing.T, dir, outside string) {
			must(t, os.MkdirAll("outsided/x", 0700))
			must(t, os.Symlink("../../outsided", dir+"/n"))
		}, [3]bool{true, true, true}},
		{"a pipe", func(t *testing.T, dir, outside string) { must(t, syscall.Mkfifo(dir+"/n", 0600)) }, [3]bool{true, true, true}},
	}
}

// With a directory that can be searched only a name that is not there is absent. Fails when ENOTDIR (a name
// below a file or a pipe), ELOOP (below a link to itself) or EACCES (below a directory of mode 0 or 0400) is
// taken for absent, when a name that leaves the directory by a link is, when a link is followed (a dangling
// link is there) and when only the last or the first part of a name is looked at.
func TestAThingAtANameIsAbsentOnlyWhenItIsNotThereForEveryKindOfThingAndName(t *testing.T) {
	notRoot(t)
	for _, mode := range []os.FileMode{0700, 0500} {
		for _, row := range existsRows() {
			root := inScratchWorkspace(t)
			outside := t.TempDir()
			row.make(t, filepath.Join(root, "workspace/ns-a---shop"), outside)
			must(t, os.Chmod(goldenDir, mode))
			d, err := openDeployment(goldenDir)
			if err != nil {
				t.Fatalf("%s, mode %o: %v", row.label, mode, err)
			}
			for i, name := range existsNames {
				if got := asked(t, row.label, d, name); got != row.want[i] {
					t.Errorf("%s, mode %o: exists(%q) is %v, want %v", row.label, mode, name, got, row.want[i])
				}
			}
			d.Close()
		}
	}
}

// A name that is no name inside the directory (empty, absolute, leaving it) cannot be looked at: it is not
// absent either, the caller goes on to the read, which refuses it. Fails when such a name is taken for absent.
func TestANameThatLeavesTheDirectoryOrIsEmptyCannotBeLookedAtAndIsNotAbsent(t *testing.T) {
	notRoot(t)
	root := inScratchWorkspace(t)
	put(t, root+"/outside", "x", 0600)
	d, err := openDeployment(goldenDir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, name := range []string{"", "..", "../n", "../../outside", "/n", root + "/outside"} {
		if !asked(t, "outside", d, name) {
			t.Errorf("exists(%q) is false for a name that cannot be looked at", name)
		}
	}
}

// A directory that opens but cannot be searched (modes 0400 and 0600) cannot be looked into: whatever stands
// at the name, and whether anything does, the answer is "may be there", never "absent". Fails when an error
// of the look other than not-exist, or a permission error, counts as absent.
func TestAnUnsearchableDirectoryHasEverythingAndNothingMaybeThere(t *testing.T) {
	notRoot(t)
	for _, mode := range []os.FileMode{0400, 0600} {
		for _, row := range existsRows() {
			root := inScratchWorkspace(t)
			outside := t.TempDir()
			row.make(t, filepath.Join(root, "workspace/ns-a---shop"), outside)
			must(t, os.Chmod(goldenDir, mode))
			d, err := openDeployment(goldenDir)
			if err != nil {
				t.Fatalf("%s, mode %o: the directory does not open: %v", row.label, mode, err)
			}
			for _, name := range existsNames {
				if !asked(t, row.label, d, name) {
					t.Errorf("%s, mode %o: exists(%q) is false for a directory that cannot be searched", row.label, mode, name)
				}
			}
			d.Close()
		}
	}
	// A directory that cannot even be opened is the open's refusal, a permission error, not an absent one.
	for _, mode := range []os.FileMode{0000, 0100, 0200, 0300} {
		inScratchWorkspace(t)
		must(t, os.Chmod(goldenDir, mode))
		if _, err := openDeployment(goldenDir); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("mode %o: the open gave %v", mode, err)
		}
	}
}

// HasRecord and the owners of a pass over every mode of the directory and every kind of thing at the name of
// the record. A directory that cannot be searched (0400, 0600) holds a record that may be there, with no
// record too (the answer is "cannot look"), a directory that cannot be opened (0000, 0100, 0200, 0300) holds
// none. Only a record that is a good file of a directory that can be searched is an owner. Fails when
// exists takes a failed look for absent.
func TestHasRecordAndTheOwnersOfAPassForEveryModeOfTheDirectoryAndEveryKindOfRecord(t *testing.T) {
	notRoot(t)
	type want struct{ has, owner bool }
	modes := []struct {
		mode os.FileMode
		kind map[string]want
	}{
		{0700, map[string]want{"file": {true, true}, "directory": {true, false}, "dangling": {true, false}, "none": {false, false}}},
		{0500, map[string]want{"file": {true, true}, "directory": {true, false}, "dangling": {true, false}, "none": {false, false}}},
		{0600, map[string]want{"file": {true, false}, "directory": {true, false}, "dangling": {true, false}, "none": {true, false}}},
		{0400, map[string]want{"file": {true, false}, "directory": {true, false}, "dangling": {true, false}, "none": {true, false}}},
		{0300, map[string]want{"file": {false, false}, "directory": {false, false}, "dangling": {false, false}, "none": {false, false}}},
		{0200, map[string]want{"file": {false, false}, "directory": {false, false}, "dangling": {false, false}, "none": {false, false}}},
		{0100, map[string]want{"file": {false, false}, "directory": {false, false}, "dangling": {false, false}, "none": {false, false}}},
		{0000, map[string]want{"file": {false, false}, "directory": {false, false}, "dangling": {false, false}, "none": {false, false}}},
	}
	for _, m := range modes {
		for _, kind := range []string{"file", "directory", "dangling", "none"} {
			inScratchWorkspace(t)
			name := obsoleteWithRecord(t, goldenName, goldenNs, goldenChartUri)
			rp := name.Dir() + RecordedDeloyedData
			switch kind {
			case "directory":
				must(t, os.Remove(rp))
				must(t, os.MkdirAll(rp+"/x", 0700))
			case "dangling":
				must(t, os.Remove(rp))
				must(t, os.Symlink("nowhere", rp))
			case "none":
				must(t, os.Remove(rp))
			}
			must(t, os.Chmod(name.Dir(), m.mode))
			w := m.kind[kind]
			if got := HasRecord(name); got != w.has {
				t.Errorf("mode %o, %s: HasRecord is %v, want %v", m.mode, kind, got, w.has)
			}
			owners := triples(OwnersOfPass(nil, []DeploymentName{name}))
			own := "ns-a---shop|ns-a|shop"
			found := false
			for _, o := range owners {
				found = found || o == own
			}
			if found != w.owner {
				t.Errorf("mode %o, %s: the owners are %q, the directory is an owner: %v, want %v", m.mode, kind, owners, found, w.owner)
			}
		}
	}
}

// The cleanup of a directory that cannot be searched refuses whatever is at the name of the record, or
// nothing: one warning "record refused", one failure event, no program, the directory and what it holds stay.
// The same directory with its mode given back and no record is cleaned (the control: the refusal is the mode's).
// Fails when exists takes a failed look for absent (the repository objects are deleted and the directory goes).
func TestTheCleanupRefusesAnUnsearchableDirectoryWhateverIsAtTheNameOfTheRecord(t *testing.T) {
	notRoot(t)
	for _, mode := range []os.FileMode{0400, 0600} {
		for _, kind := range []string{"file", "garbage", "directory", "dangling", "none"} {
			inScratchWorkspace(t)
			name := obsoleteWithRecord(t, goldenName, goldenNs, goldenChartUri)
			rp := name.Dir() + RecordedDeloyedData
			switch kind {
			case "garbage":
				put(t, rp, "not json", 0600)
			case "directory":
				must(t, os.Remove(rp))
				must(t, os.MkdirAll(rp+"/x", 0700))
			case "dangling":
				must(t, os.Remove(rp))
				must(t, os.Symlink("nowhere", rp))
			case "none":
				must(t, os.Remove(rp))
			}
			put(t, name.Dir()+"other", "x", 0600)
			must(t, os.Chmod(name.Dir(), mode))
			logs := observeLog(t)
			DrainDeployFailures()
			r := record(t, nil)
			if err := DeleteObsoleteDeployment(name, ReleaseOwners{}); err != nil {
				t.Errorf("mode %o, %s: the cleanup gave %v", mode, kind, err)
			}
			assertCommands(t, r)
			lines := logs.FilterLevelExact(zapcore.WarnLevel).All()
			if len(lines) != 1 || lines[0].Message != "record refused" || lines[0].ContextMap()["key"] != goldenName {
				t.Errorf("mode %o, %s: the warning lines are %v", mode, kind, lines)
			}
			if events := DrainDeployFailures(); len(events) != 1 {
				t.Errorf("mode %o, %s: events: %+v", mode, kind, events)
			}
			must(t, os.Chmod(name.Dir(), 0700))
			if !exists(goldenDir+"other") || (kind == "file" && !exists(rp)) {
				t.Errorf("mode %o, %s: the directory lost something", mode, kind)
			}
		}
	}
	// The control: the mode given back, no record: the objects go and the directory goes.
	inScratchWorkspace(t)
	name := obsoleteWithRecord(t, goldenName, goldenNs, goldenChartUri)
	must(t, os.Remove(name.Dir()+RecordedDeloyedData))
	logs := observeLog(t)
	r := record(t, nil)
	if err := DeleteObsoleteDeployment(name, ReleaseOwners{}); err != nil {
		t.Fatal(err)
	}
	if len(r.lists()) != 3 || exists(goldenDir) {
		t.Errorf("the control: %d commands, the directory is there: %v", len(r.lists()), exists(goldenDir))
	}
	if len(logs.FilterMessageSnippet("Recorded deployment data not found").All()) != 1 {
		t.Errorf("the control: the lines are %v", logs.All())
	}
}
