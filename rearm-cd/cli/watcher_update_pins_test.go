package cli

// Pins of the update check of the watcher (second mutation round): when the
// agent runs Helm in a pass, for each state of the record, each version of
// the chart and each shape of the running watcher's list, and the lines it
// writes.

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

// answerWithLive makes the recorded cluster answer the read of the watcher's
// Deployment with the list live.
func answerWithLive(t *testing.T, live string) *recorder {
	t.Helper()
	return record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer(live), nil
		}
		return runResult{}, nil
	})
}

// The decision for each state of the record, for versions of real shapes and
// for lists of real shapes: only the same version text and the same list, in
// any order, are up to date.
func TestTheUpdateCheckForEachStateOfTheRecordTheVersionAndTheList(t *testing.T) {
	const absent, unreadable = "\x00absent", "\x00unreadable"
	for _, c := range []struct {
		version, recorded, live, desired string
		updated                          bool
	}{
		{"0.1.25", absent, "ns-a", "ns-a", true},
		{"0.1.25", "0.1.25", "ns-a", "ns-a", false},
		{"0.1.25", "0.1.24", "ns-a", "ns-a", true},
		{"0.1.25", "0.1.26", "ns-a", "ns-a", true},
		{"0.1.25", "0.1.250", "ns-a", "ns-a", true},
		{"0.1.25", "0.1.2", "ns-a", "ns-a", true},
		{"0.1.25", "0.1.25\n", "ns-a", "ns-a", true},
		{"0.1.25", " 0.1.25", "ns-a", "ns-a", true},
		{"0.1.25", "0.1.25 ", "ns-a", "ns-a", true},
		{"0.1.25", "v0.1.25", "ns-a", "ns-a", true},
		{"0.1.25", "0.1.25+build", "ns-a", "ns-a", true},
		{"0.1.25", "", "ns-a", "ns-a", true},
		{"0.1.25", unreadable, "ns-a", "ns-a", false},
		{"0.1.25", unreadable, "ns-a", "ns-b", true},
		{"1.0.0-RC.1+Build.5", "1.0.0-RC.1+Build.5", "ns-a", "ns-a", false},
		{"1.0.0-RC.1+Build.5", "1.0.0-rc.1+build.5", "ns-a", "ns-a", true},
		{"1.0.0-RC.1+Build.5", "1.0.0-RC.1+Build.6", "ns-a", "ns-a", true},
		{"V1.2.3", "v1.2.3", "ns-a", "ns-a", true},
		{"V1.2.3", "V1.2.3", "ns-a", "ns-a", false},
		{"0.1.25", "0.1.25", "", "", false},
		{"0.1.25", absent, "", "", true},
		{"0.1.25", "0.1.25", "ns-a", "", true},
		{"0.1.25", "0.1.25", "", "ns-a", true},
		{"0.1.25", "0.1.25", "NS-A", "ns-a", true},
		{"0.1.25", "0.1.25", "ns-a", "NS-A", true},
		{"0.1.25", "0.1.25", "ns-a, ns-b", "ns-a,ns-b", true},
		{"0.1.25", "0.1.25", "ns-a,ns-b ", "ns-a,ns-b", true},
		{"0.1.25", "0.1.25", "ns-a\n", "ns-a", true},
		{"0.1.25", "0.1.25", "ns-a,ns-a", "ns-a", true},
		{"0.1.25", "0.1.25", "ns-a", "ns-a,ns-a", true},
		{"0.1.25", "0.1.25", "ns-a,,ns-b", "ns-a,ns-b", true},
		{"0.1.25", "0.1.25", "ns-a,ns-b", "ns-a,ns-b,", true},
		{"0.1.25", "0.1.25", "ns-c,ns-b,ns-a", "ns-a,ns-b,ns-c", false},
		{"0.1.25", "0.1.25", "ns-a,ns-b,ns-c", "ns-c,ns-a,ns-b", false},
		{"0.1.25", "0.1.25", "A,b,1", "b,1,A", false},
		{"0.1.25", "0.1.25", ",,ns-a", ",ns-a", true},
		{"0.1.25", "0.1.25", ",ns-a", ",,ns-a", true},
		{"0.1.25", "0.1.25", ",ns-a,", "ns-a", true},
		{"0.1.25", "0.1.25", "ns-a", " ns-a", true},
		{"0.1.25", "0.1.25", "ns-a", "ns-a ", true},
		{"0.1.25", "0.1.25", "ns-a", "\nns-a", true},
		{"0.1.25", "0.1.25", ",ns-a", ",ns-a", false},
		{"0.1.25", "0.1.25", "ns-a", "ns-b", true},
		{"0.1.25", "0.1.25", "ns-a,ns-b", "ns-a", true},
	} {
		inWatcherWorkspace(t)
		withWatcherConfig(t, "", c.version, goldenWatcherChart)
		switch c.recorded {
		case absent:
		case unreadable:
			if err := os.MkdirAll(watcherRecordPath, 0o700); err != nil {
				t.Fatal(err)
			}
		default:
			writeFile(t, watcherRecordPath, c.recorded)
		}
		answerWithLive(t, c.live)
		logs := observeLog(t)
		if got := isWatcherConfigUpdated(c.desired); got != c.updated {
			t.Errorf("version %q recorded %q live %q desired %q: updated %v, want %v", c.version, c.recorded, c.live, c.desired, got, c.updated)
		}
		errorLines := logs.FilterLevelExact(zapcore.ErrorLevel).All()
		if c.recorded == unreadable && c.live == c.desired {
			if len(errorLines) != 1 || errorLines[0].Message != "read "+watcherRecordPath+": is a directory" {
				t.Errorf("an unreadable record: error lines %v", logs.All())
			}
		} else if len(errorLines) != 0 {
			t.Errorf("version %q recorded %q live %q desired %q: error lines %v", c.version, c.recorded, c.live, c.desired, errorLines)
		}
	}
}

// An empty list that the running watcher has already is up to date: no
// install in the pass, whatever made the list empty; and none of an
// unreadable record.
func TestAnEmptyListThatIsUpToDateStartsNoInstall(t *testing.T) {
	for what, set := range map[string]*map[string]bool{
		"nothing wanted":           namespaceSet(),
		"only refused elements":    namespaceSet("A", "a b", ","),
		"only missing namespaces":  namespaceSet("not-there", "nor-this"),
		"a pointer to no map":      nil,
		"only the reserved word":   namespaceSet("allnamespaces"),
		"a refused and a missing":  namespaceSet("A", "not-there"),
		"elements of blanks only ": namespaceSet(" ", "\t"),
	} {
		inWatcherWorkspace(t)
		withClusterNamespaces(t, []string{"ns-a"}, nil)
		writeFile(t, watcherRecordPath, "0.1.25")
		r := answerWithLive(t, "")
		InstallWatcher(set)
		if got := watcherInstalls(r); len(got) != 0 {
			t.Errorf("%s: installs %v", what, got)
		}
		if exists(watcherValuesPath) {
			t.Errorf("%s: a values file was written", what)
		}
	}
}

// A record that cannot be read is not an update: no install, one error line
// with the cause, whatever the cluster answers about the list.
func TestAnUnreadableRecordStartsNoInstallAndIsOneErrorLine(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	if err := os.MkdirAll(watcherRecordPath+"/x", 0o700); err != nil {
		t.Fatal(err)
	}
	r := answerWithLive(t, "ns-a")
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	if got := helmOnly(r); len(got) != 0 {
		t.Fatalf("helm commands %v", got)
	}
	assertOneLine(t, logs, "read "+watcherRecordPath+": is a directory", zapcore.ErrorLevel, map[string]interface{}{})
	if exists(watcherValuesPath) {
		t.Fatal("a values file was written")
	}
}

// The lines of an update: the change of the list with the two lists, then the
// line of the install; a change of the version alone has no line of its own.
func TestTheLinesOfAnUpdateAreWrittenWhole(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a", "ns-b"}, nil)
	writeFile(t, watcherRecordPath, "0.1.25")
	answerWithLive(t, "ns-a")
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a", "ns-b"))
	var got []string
	for _, e := range logs.All() {
		got = append(got, fmt.Sprintf("%v %s %v", e.Level, e.Message, e.ContextMap()))
	}
	want := []string{
		"info watcher namespaces checked map[given:2 notExisting:0 refused:0 watched:2]",
		"info Watcher namespace config changed map[current:ns-a desired:ns-a,ns-b]",
		"info Watcher config was updated, proceeding with install map[]",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lines\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	writeFile(t, watcherRecordPath, "0.1.24")
	answerWithLive(t, "ns-a,ns-b")
	logs = observeLog(t)
	InstallWatcher(namespaceSet("ns-a", "ns-b"))
	got = nil
	for _, e := range logs.All() {
		got = append(got, fmt.Sprintf("%v %s", e.Level, e.Message))
	}
	if want := "info Watcher config was updated, proceeding with install"; strings.Join(got, "\n") != want {
		t.Fatalf("lines %q, want %q", got, want)
	}
}

// The running watcher's list is read as it stands: capitals and blanks stay,
// the first of two containers that has the variable gives it, a container
// without it is passed over, and a text that is no JSON is no list, with one
// error line.
func TestTheRunningWatchersListIsReadAsItStands(t *testing.T) {
	two := func(first, second string) string {
		return `{"spec":{"template":{"spec":{"containers":[{"env":[` + first + `]},{"env":[` + second + `]}]}}}}`
	}
	env := func(name, value string) string { return `{"name":"` + name + `","value":"` + value + `"}` }
	for _, c := range []struct{ json, want string }{
		{two(env("NAMESPACE", "Alpha-NS"), ""), "Alpha-NS"},
		{two(env("NAMESPACE", " a, b "), ""), " a, b "},
		{two(env("NAMESPACE", ",a,"), ""), ",a,"},
		{two(env("NAMESPACE", "a\\n"), ""), "a\n"},
		{two(env("OTHER", "x"), env("NAMESPACE", "from-second")), "from-second"},
		{two(env("NAMESPACE", "first"), env("NAMESPACE", "second")), "first"},
		{two(env("namespace", "lower"), env("Namespace", "mixed")), ""},
		{two(env("OTHER", "x")+","+env("NAMESPACE", "late"), ""), "late"},
		{`{"spec":{"template":{"spec":{"containers":[]}}}}`, ""},
		{`{}`, ""},
	} {
		if got := parseWatcherNamespacesFromJson(c.json); got != c.want {
			t.Errorf("%s: got %q, want %q", c.json, got, c.want)
		}
	}
	logs := observeLog(t)
	if got := parseWatcherNamespacesFromJson("not json"); got != "" {
		t.Fatalf("a text that is no JSON gave %q", got)
	}
	got := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if logs.Len() != 1 || len(got) != 1 || !strings.HasPrefix(got[0].Message, "Failed to parse watcher deployment JSON: invalid character") {
		t.Fatalf("lines %v", logs.All())
	}
}

// A watcher that cannot be read is no watcher: the line that says so is at
// debug level, once, with its fixed text.
func TestAWatcherThatCannotBeReadIsOneDebugLine(t *testing.T) {
	inWatcherWorkspace(t)
	record(t, func(command, int) (runResult, error) { return failWith("stdout-marker", "stderr-marker") })
	logs := observeLog(t)
	if got := GetWatcherCurrentNamespaces(); got != "" {
		t.Fatalf("namespaces %q", got)
	}
	got := entriesWith(logs, "Watcher deployment not found or not readable, treating as not installed")
	if len(got) != 1 || got[0].Level != zapcore.DebugLevel || len(got[0].Context) != 0 {
		t.Fatalf("lines %v", logs.All())
	}
}

// The record is made with the version as it is, in a directory that is made
// when it is missing; a record that cannot be made is one error line and no
// panic.
func TestTheRecordHoldsTheVersionAsItIsAndAFailedRecordIsOneErrorLine(t *testing.T) {
	inWatcherWorkspace(t)
	for _, v := range []string{"0.1.25", "1.0.0-RC.1+Build.5", "V1.2.3"} {
		withWatcherConfig(t, "", v, goldenWatcherChart)
		os.RemoveAll("workspace")
		recordWatcherConfig()
		if got := readFile(t, watcherRecordPath); got != v {
			t.Errorf("record %q, want %q", got, v)
		}
		assertMode(t, "workspace/watcher", 0o700)
	}
	os.RemoveAll("workspace")
	if err := os.MkdirAll(watcherRecordPath, 0o700); err != nil {
		t.Fatal(err)
	}
	logs := observeLog(t)
	recordWatcherConfig()
	assertOneLine(t, logs, "open "+watcherRecordPath+": is a directory", zapcore.ErrorLevel, map[string]interface{}{})
}
