package cli

// Pins of the watcher's install (mutation round): the three tries, the dry
// run, the order of the Secret step and the values file, what a values file
// that cannot be written leaves behind, the bytes of the file for each class
// of setting, and the comparison with the running watcher.

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

const goldenInstallDryLine = "DRY_RUN: would execute: tools/helm upgrade --install --namespace=rearm-cd " +
	"--values=workspace/watcher/values.json -- rearm-watcher workspace/watcher/rearm-watcher.tgz"

// The install is tried three times and no more; the try is recorded after
// three failures, with the version of the chart.
func TestAnInstallThatFailsThreeTimesIsTriedThreeTimesAndRecorded(t *testing.T) {
	for _, force := range []bool{false, true} {
		inWatcherWorkspace(t)
		withClusterNamespaces(t, []string{"ns-a"}, nil)
		ForceConflicts = force
		r := record(t, func(c command, _ int) (runResult, error) {
			if c.program == HelmApp {
				return failWith("", "conflict")
			}
			return runResult{}, nil
		})
		InstallWatcher(namespaceSet("ns-a"))
		w := watcherUpgradeOf(force)
		if got := helmOnly(r); !reflect.DeepEqual(got, []rec{watcherPullOf("0.1.25", goldenWatcherChart), w, w, w}) {
			t.Fatalf("force %v: helm commands\n got: %v\nwant three of: %v", force, got, w)
		}
		if got := readFile(t, watcherRecordPath); got != "0.1.25" {
			t.Fatalf("record %q after three failures", got)
		}
	}
}

// Under dry run the install is only named, once, and starts no Helm; no
// values file and no record are written (TPF-346: a dry run writes nothing).
// The chart is not pulled (TPF-371): the line names the archive a real pass
// installs from.
func TestUnderDryRunTheWatcherInstallIsNamedAndNotStarted(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a", "ns-b"}, nil)
	DryRun = true
	r := record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-b", "ns-a"))
	if got := helmOnly(r); len(got) != 0 {
		t.Fatalf("helm was started: %v", got)
	}
	if got := entriesWith(logs, goldenInstallDryLine); len(got) != 1 {
		t.Fatalf("dry-run lines %v", logs.All())
	}
	if exists(watcherValuesPath) || exists(watcherRecordPath) || exists("workspace/watcher") {
		t.Fatal("a file of the watcher was written under dry run")
	}
}

// A values file that cannot be written (the file is a directory that cannot
// be replaced) starts no Helm, after the Secret step, leaves no temporary
// file, writes no record, logs one whole error line, and the next pass tries
// again.
func TestAValuesFileThatCannotBeReplacedLeavesNothingAndIsTriedAgain(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	writeFile(t, "workspace/watcher/values.json/keep", "x")
	r := record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer("ns-b"), nil
		}
		return runResult{}, nil
	})
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	var steps []rec
	for _, c := range r.lists() {
		if !(c.Program == KubectlApp && c.Args[0] == "get") {
			steps = append(steps, c)
		}
	}
	if want := []rec{createFromInput, watcherPullOf("0.1.25", goldenWatcherChart)}; !reflect.DeepEqual(steps, want) {
		t.Fatalf("commands %v: want the create of the Secret, the pull of the chart, and no install", steps)
	}
	if exists(watcherRecordPath) {
		t.Fatal("a record was written for a pass that did not start Helm")
	}
	if got := dirNames(t, "workspace/watcher"); !reflect.DeepEqual(got, []string{"objects.json", "rearm-watcher.tgz", "values.json"}) {
		t.Fatalf("files %q: a temporary file is left", got)
	}
	if !exists("workspace/watcher/values.json/keep") {
		t.Fatal("what was in the way was removed")
	}
	got := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(got) != 1 || got[0].Message != "could not write the watcher's values file; the watcher is not installed in this pass" {
		t.Fatalf("error lines %v", got)
	}
	ctx := got[0].ContextMap()
	text, _ := ctx["error"].(string)
	if len(ctx) != 1 || !regexp.MustCompile(`^rename workspace/watcher/\.values-[0-9]+\.json workspace/watcher/values\.json: file exists$`).MatchString(text) {
		t.Fatalf("fields %v", ctx)
	}
	if err := os.RemoveAll("workspace/watcher/values.json"); err != nil {
		t.Fatal(err)
	}
	r.reset()
	InstallWatcher(namespaceSet("ns-a"))
	if got := watcherInstalls(r); len(got) != 1 {
		t.Fatalf("the next pass did not try again: %v", r.lists())
	}
	if got := readFile(t, watcherRecordPath); got != "0.1.25" {
		t.Fatalf("record %q", got)
	}
}

// writeWatcherValues alone: a failed rename and an unwritable directory
// return an error, change nothing and leave no temporary file.
func TestWritingTheValuesFileFailsCleanly(t *testing.T) {
	inWatcherWorkspace(t)
	writeFile(t, watcherValuesPath, goldenWatcherValuesFile)
	if err := os.Chmod("workspace/watcher", 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod("workspace/watcher", 0o700) })
	if os.Geteuid() != 0 {
		if err := writeWatcherValues("ns-x", "https://other.example.com"); err == nil {
			t.Fatal("no error for a directory that cannot be written")
		}
		if got := readFile(t, watcherValuesPath); got != goldenWatcherValuesFile {
			t.Fatalf("values file %q", got)
		}
		if got := dirNames(t, "workspace/watcher"); !reflect.DeepEqual(got, []string{"values.json"}) {
			t.Fatalf("files %q", got)
		}
	}
	os.Chmod("workspace/watcher", 0o700)
	os.Remove(watcherValuesPath)
	writeFile(t, "workspace/watcher/values.json/keep", "x")
	if err := writeWatcherValues("ns-x", "https://other.example.com"); err == nil {
		t.Fatal("no error for a values file that cannot be replaced")
	}
	if got := dirNames(t, "workspace/watcher"); !reflect.DeepEqual(got, []string{"values.json"}) {
		t.Fatalf("files %q", got)
	}
}

// The temporary file lives in the watcher's directory, not in the system's
// temporary directory: the file is written where the system's one is not
// available, the old file is replaced whole, with the rights of a new file.
func TestTheValuesFileIsWrittenNextToItsTargetWithTheRightsOfANewFile(t *testing.T) {
	inWatcherWorkspace(t)
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	writeFile(t, watcherValuesPath, strings.Repeat("old content of a longer file\n", 20))
	if err := os.Chmod(watcherValuesPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeWatcherValues("ns-a,ns-b", goldenWatcherUri); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, watcherValuesPath); got != strings.Replace(goldenWatcherValuesFile, "https://rearm.example.com", goldenWatcherUri, 1) {
		t.Fatalf("values file %q", got)
	}
	assertMode(t, watcherValuesPath, 0o600)
	if got := dirNames(t, "workspace/watcher"); !reflect.DeepEqual(got, []string{"values.json"}) {
		t.Fatalf("files %q", got)
	}
}

// The file for each class of setting: an empty list and an empty address keep
// their keys, a one-character or blank image is an image, no image has no
// key, and the file ends with one line break.
func TestTheValuesFileForEachClassOfSetting(t *testing.T) {
	inWatcherWorkspace(t)
	for _, c := range []struct {
		namespaces, uri, image, want string
	}{
		{"", "", "", "{\n  \"namespace\": \"\",\n  \"rearmUri\": \"\"\n}\n"},
		{"a", "u", "x", "{\n  \"namespace\": \"a\",\n  \"rearmUri\": \"u\",\n  \"image\": {\n    \"repository\": \"x\"\n  }\n}\n"},
		{"a", "u", " ", "{\n  \"namespace\": \"a\",\n  \"rearmUri\": \"u\",\n  \"image\": {\n    \"repository\": \" \"\n  }\n}\n"},
		{"a", "u", "Reg.Example.com/A:1", "{\n  \"namespace\": \"a\",\n  \"rearmUri\": \"u\",\n  \"image\": {\n    \"repository\": \"Reg.Example.com/A:1\"\n  }\n}\n"},
		{"a", " u ", "", "{\n  \"namespace\": \"a\",\n  \"rearmUri\": \" u \"\n}\n"},
		{"a", "https://h/p/", "", "{\n  \"namespace\": \"a\",\n  \"rearmUri\": \"https://h/p/\"\n}\n"},
	} {
		watcherImage = c.image
		if err := writeWatcherValues(c.namespaces, c.uri); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, watcherValuesPath); got != c.want {
			t.Errorf("namespaces %q uri %q image %q: file %q, want %q", c.namespaces, c.uri, c.image, got, c.want)
		}
	}
}

// The agent's address reaches the file as it was given, without trimming.
func TestTheAddressReachesTheValuesFileAsItWasGiven(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	r := record(t, nil)
	for _, uri := range []string{"https://rearm.example.com/", " https://rearm.example.com "} {
		os.RemoveAll("workspace")
		r.cluster = newFakeCluster(t)
		t.Setenv("REARM_URI", uri)
		InstallWatcher(namespaceSet("ns-a"))
		if got := readWatcherValues(t)["rearmUri"]; got != uri {
			t.Fatalf("address %q, want %q", got, uri)
		}
	}
}

// A list that is nil, a pointer to a nil map, and a map with a false value:
// the keys are the names, and nothing panics.
func TestTheWatcherListMayBeNilOrCarryFalseValues(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a", "ns-b"}, nil)
	r := record(t, nil)
	defer func() {
		if x := recover(); x != nil {
			t.Errorf("panic: %v", x)
		}
	}()
	var nilMap map[string]bool
	for _, c := range []struct {
		list *map[string]bool
		want string
	}{
		{nil, ""},
		{&nilMap, ""},
		{&map[string]bool{"ns-a": false, "ns-b": true}, "ns-a,ns-b"},
		{&map[string]bool{}, ""},
	} {
		os.RemoveAll("workspace")
		r.cluster = newFakeCluster(t)
		InstallWatcher(c.list)
		if got := readWatcherValues(t)["namespace"]; got != c.want {
			t.Fatalf("list %v: namespace %v, want %q", c.list, got, c.want)
		}
	}
}

// The comparison with the running watcher changes no text: a backslash and a
// comma are what they are, on both sides, and the order does not matter.
func TestTheRunningWatchersListIsComparedAsItIs(t *testing.T) {
	inWatcherWorkspace(t)
	writeFile(t, watcherRecordPath, "0.1.25")
	live := "ns-a,ns-b"
	record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer(live), nil
		}
		return runResult{}, nil
	})
	for _, c := range []struct {
		live, desired string
		updated       bool
	}{
		{"ns-a,ns-b", "ns-a,ns-b", false},
		{"ns-a,ns-b", "ns-b,ns-a", false},
		{"ns-b,ns-a", "ns-a,ns-b", false},
		{"ns-a,ns-b", `ns-a\,ns-b`, true},
		{`ns-a\,ns-b`, "ns-a,ns-b", true},
		{`ns-a\,ns-b`, `ns-a\,ns-b`, false},
		{"ns-a,ns-b", "ns-a", true},
		{"", "", false},
		{"", "ns-a", true},
	} {
		live = c.live
		if got := isWatcherConfigUpdated(c.desired); got != c.updated {
			t.Errorf("live %q desired %q: updated %v, want %v", c.live, c.desired, got, c.updated)
		}
	}
}

// An install that succeeds starts Helm once, and not again; the guard in the
// answer stops a loop that would not end.
func TestASuccessfulInstallStartsHelmExactlyOnce(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	helm := 0
	record(t, func(c command, _ int) (runResult, error) {
		if c.program == HelmApp {
			helm++
			if helm > 3 {
				t.Fatalf("helm was started %d times for one install", helm)
			}
		}
		return runResult{}, nil
	})
	InstallWatcher(namespaceSet("ns-a"))
	if helm != 1 {
		t.Fatalf("helm was started %d times, want 1", helm)
	}
}

// The error of a directory that cannot be made is the one of the making, not
// the one of the file that would have been made in it.
func TestAWatcherDirectoryThatCannotBeMadeIsReportedAsThat(t *testing.T) {
	inWatcherWorkspace(t)
	writeFile(t, "workspace/watcher", "a file")
	err := writeWatcherValues("ns-a", "u")
	if err == nil || err.Error() != "mkdir workspace/watcher/: file exists" {
		t.Fatalf("error %v", err)
	}
	if got := readFile(t, "workspace/watcher"); got != "a file" {
		t.Fatalf("the file in the way is %q", got)
	}
}

// Blanks in the list, a long image and an image that is not valid text are
// written as they are, with no error.
func TestTheValuesFileKeepsBlanksALongImageAndBytesThatAreNoText(t *testing.T) {
	inWatcherWorkspace(t)
	long := "registry.example.com/" + strings.Repeat("l", 300) + ":1"
	for _, c := range []struct{ namespaces, image, want string }{
		{" a ", "", "{\n  \"namespace\": \" a \",\n  \"rearmUri\": \"u\"\n}\n"},
		{"a", long, "{\n  \"namespace\": \"a\",\n  \"rearmUri\": \"u\",\n  \"image\": {\n    \"repository\": \"" + long + "\"\n  }\n}\n"},
		{"a", "\xff", "{\n  \"namespace\": \"a\",\n  \"rearmUri\": \"u\",\n  \"image\": {\n    \"repository\": \"\\ufffd\"\n  }\n}\n"},
	} {
		watcherImage = c.image
		if err := writeWatcherValues(c.namespaces, "u"); err != nil {
			t.Fatalf("namespaces %q image %q: %v", c.namespaces, c.image, err)
		}
		if got := readFile(t, watcherValuesPath); got != c.want {
			t.Errorf("namespaces %q: file %q, want %q", c.namespaces, got, c.want)
		}
	}
}

// The list in the values file is in the order of the names, whatever order
// the pass collected them in: with ten names the chance that a map hands them
// over in order is one in 3628800.
func TestTheValuesFileHoldsTenNamesInOrder(t *testing.T) {
	inWatcherWorkspace(t)
	names := []string{"ns-j", "ns-d", "ns-a", "ns-h", "ns-c", "ns-i", "ns-b", "ns-f", "ns-e", "ns-g"}
	withClusterNamespaces(t, names, nil)
	record(t, nil)
	InstallWatcher(namespaceSet(names...))
	want := "ns-a,ns-b,ns-c,ns-d,ns-e,ns-f,ns-g,ns-h,ns-i,ns-j"
	if got := readWatcherValues(t)["namespace"]; got != want {
		t.Fatalf("namespace %v, want %q", got, want)
	}
}
