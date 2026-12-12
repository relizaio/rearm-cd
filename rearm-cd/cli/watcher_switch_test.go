package cli

// The switch enableWatcher: off installs no watcher. A watcher this agent has
// a record of installing is uninstalled once; without the record nothing is
// removed, and the agent looks once per start whether a watcher is there.

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const (
	watcherRecordPath  = "workspace/watcher/lastKnownWatcherHelmVersion"
	watcherValuesPath  = "workspace/watcher/values.json"
	watcherObjectsPath = "workspace/watcher/objects.json"
	objectsText        = `{"objects":["Secret rearm-watcher"]}` + "\n"
)

// theLook is the one read of the watcher's Deployment with the switch off and
// no record.
var theLook = cmdOf(KubectlApp, "get", "deployment", "rearm-watcher-deployment", "--namespace=rearm-cd",
	"--ignore-not-found", "--output=jsonpath={.metadata.uid}")

var theUninstall = cmdOf(HelmApp, "uninstall", "--namespace=rearm-cd", "--ignore-not-found", "--", "rearm-watcher")

// switchedOff runs a test with the switch off, in an empty workspace, as
// after a start.
func switchedOff(t *testing.T) {
	t.Helper()
	inWatcherWorkspace(t)
	withWatcherSwitch(t, false)
	withClusterNamespaces(t, nil, nil)
	listClusterNamespaces = func() (map[string]bool, error) {
		t.Fatal("the namespaces were listed with the switch off")
		return nil, nil
	}
}

// withWatcherRecord puts the record and a values file of an earlier install,
// and a file of another owner, into the watcher's directory.
func withWatcherRecord(t *testing.T) {
	t.Helper()
	writeFile(t, watcherRecordPath, "0.1.25")
	writeFile(t, watcherValuesPath, goldenWatcherValuesFile)
	writeFile(t, watcherObjectsPath, objectsText)
}

func entriesWith(logs *observer.ObservedLogs, message string) []observer.LoggedEntry {
	return logs.FilterMessage(message).All()
}

func assertNoWatcherDirectory(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat("workspace/watcher"); !os.IsNotExist(err) {
		t.Fatalf("something was created under workspace/watcher: %v", err)
	}
}

func assertOneLine(t *testing.T, logs *observer.ObservedLogs, message string, level zapcore.Level, fields map[string]interface{}) {
	t.Helper()
	got := entriesWith(logs, message)
	if len(got) != 1 {
		t.Fatalf("%d lines %q, want 1; all: %v", len(got), message, logs.All())
	}
	if got[0].Level != level || !reflect.DeepEqual(got[0].ContextMap(), fields) {
		t.Fatalf("line %q at %v with %v, want %v with %v", message, got[0].Level, got[0].ContextMap(), level, fields)
	}
}

// T-3958: off installs nothing and removes nothing (no record, no watcher).
func TestSwitchedOffWithNoRecordAndNoWatcherOnlyLooksOnce(t *testing.T) {
	switchedOff(t)
	r := record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theLook)
	assertNoWatcherDirectory(t)
	assertOneLine(t, logs, "watcher is switched off: no watcher is recorded and none is present", zapcore.InfoLevel,
		map[string]interface{}{"namespace": "rearm-cd"})
	if held := logHolding(logs, "DRY_RUN"); len(held) != 0 {
		t.Fatalf("a command reached the dry-run path: %v", held)
	}
}

// T-3959: with the record, the release is uninstalled once; the values file
// and the record go, nothing else; the next pass starts nothing, not even
// the look.
func TestSwitchedOffWithARecordUninstallsTheWatcherOnce(t *testing.T) {
	switchedOff(t)
	withWatcherRecord(t)
	r := record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theUninstall)
	if exists(watcherRecordPath) || exists(watcherValuesPath) {
		t.Fatal("the record or the values file is still there")
	}
	if data, err := os.ReadFile(watcherObjectsPath); err != nil || string(data) != objectsText {
		t.Fatalf("objects.json changed: %q %v", data, err)
	}
	fields := map[string]interface{}{"namespace": "rearm-cd", "release": "rearm-watcher"}
	assertOneLine(t, logs, "watcher is switched off: removing the watcher release this agent installed", zapcore.InfoLevel, fields)
	assertOneLine(t, logs, "watcher is switched off: the watcher release this agent installed was removed", zapcore.InfoLevel, fields)

	r.reset()
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r)
}

// T-3960: a failed uninstall keeps the record, and the next pass tries again.
func TestAFailedUninstallOfTheWatcherIsTriedAgain(t *testing.T) {
	switchedOff(t)
	withWatcherRecord(t)
	r := record(t, func(c command, _ int) (runResult, error) { return failWith("", "cluster unreachable") })
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theUninstall)
	if !exists(watcherRecordPath) || !exists(watcherValuesPath) {
		t.Fatal("the record or the values file went after a failed uninstall")
	}
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theUninstall, theUninstall)
}

// T-3961: under dry run nothing starts and the record is kept.
func TestUnderDryRunTheWatcherIsNotUninstalledAndTheRecordIsKept(t *testing.T) {
	switchedOff(t)
	withWatcherRecord(t)
	DryRun = true
	r := record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r)
	if got := entriesWith(logs, "DRY_RUN: would execute: tools/helm uninstall --namespace=rearm-cd --ignore-not-found -- rearm-watcher"); len(got) != 1 {
		t.Fatalf("dry-run lines %v", logs.All())
	}
	if !exists(watcherRecordPath) {
		t.Fatal("the record went under dry run")
	}
}

// T-3962: switched on again after the removal, the watcher is installed.
func TestSwitchedOnAgainTheWatcherIsInstalled(t *testing.T) {
	switchedOff(t)
	withWatcherRecord(t)
	r := record(t, nil)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theUninstall)

	r.reset()
	enableWatcher = true
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	InstallWatcher(namespaceSet("ns-a"))
	if got := watcherInstalls(r); len(got) != 1 {
		t.Fatalf("installs %v", r.lists())
	}
}

// T-3963: the rule of the switch.
func TestTheWatcherSwitchIsOffOnlyForFalse(t *testing.T) {
	for _, text := range []string{"false", "FALSE", "False"} {
		if parseEnableWatcher(text) {
			t.Errorf("%q leaves the watcher on", text)
		}
	}
	for _, text := range []string{"", "true", "0", "no"} {
		if !parseEnableWatcher(text) {
			t.Errorf("%q switches the watcher off", text)
		}
	}
}

// T-3969: a watcher without a record is named in a warning and left.
func TestSwitchedOffWithNoRecordAWatcherThatIsThereIsNamedAndLeft(t *testing.T) {
	switchedOff(t)
	r := record(t, func(c command, _ int) (runResult, error) { return runResult{Stdout: "uid-marker-1"}, nil })
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theLook)
	assertOneLine(t, logs,
		"watcher is switched off: a watcher is present that this agent has no record of installing; it is left as it is (README, The watcher: removing it by hand)",
		zapcore.WarnLevel, map[string]interface{}{"namespace": "rearm-cd", "deployment": "rearm-watcher-deployment"})
	if held := logHolding(logs, "uid-marker-1"); len(held) != 0 {
		t.Fatalf("the uid was logged: %v", held)
	}
	assertNoWatcherDirectory(t)
}

// T-3970: a look that fails is not repeated in the same start.
func TestSwitchedOffALookThatFailsIsNotRepeated(t *testing.T) {
	switchedOff(t)
	r := record(t, func(c command, _ int) (runResult, error) { return failWith("", "forbidden") })
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theLook)
	assertOneLine(t, logs,
		"watcher is switched off: no watcher is recorded; the cluster could not be asked whether one is present (README, The watcher: removing it by hand)",
		zapcore.WarnLevel, map[string]interface{}{"namespace": "rearm-cd"})
	assertNoWatcherDirectory(t)
}

// T-3971: the look is a read and runs under dry run.
func TestSwitchedOffTheLookRunsUnderDryRun(t *testing.T) {
	switchedOff(t)
	DryRun = true
	r := record(t, func(c command, _ int) (runResult, error) { return runResult{Stdout: "uid-marker-1"}, nil })
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theLook)
	for _, e := range logs.All() {
		if strings.HasPrefix(e.Message, "DRY_RUN: would execute") {
			t.Fatalf("the look was logged as a dry-run command: %v", e)
		}
	}
	assertOneLine(t, logs,
		"watcher is switched off: a watcher is present that this agent has no record of installing; it is left as it is (README, The watcher: removing it by hand)",
		zapcore.WarnLevel, map[string]interface{}{"namespace": "rearm-cd", "deployment": "rearm-watcher-deployment"})
}
