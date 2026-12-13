package cli

// Pins of the switch (mutation round): what the removal does when a file of
// the removed watcher cannot be removed, the whole texts and fields of the
// failure lines, a record that cannot be read, the look's quiet failure and
// its trimmed answer, the dry run, and the rule of the switch read at start.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
)

const (
	fileNotRemoved = "watcher is switched off: a file of the removed watcher could not be removed"
	notRemoved     = "watcher is switched off: the watcher release could not be removed; it is tried again on the next pass"
	removed        = "watcher is switched off: the watcher release this agent installed was removed"
	recordUnread   = "watcher is switched off: the watcher's record cannot be read; nothing is removed in this pass"
)

func removeFailure(path string) string { return "remove " + path + ": directory not empty" }

// A record without a values file (an older agent wrote none) is removed
// without an error line; the removal is settled for the start.
func TestARecordWithoutAValuesFileIsRemovedWithoutAnErrorLine(t *testing.T) {
	switchedOff(t)
	writeFile(t, watcherRecordPath, "0.1.25")
	r := record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theUninstall)
	if exists(watcherRecordPath) {
		t.Fatal("the record is still there")
	}
	if got := logs.FilterLevelExact(zapcore.ErrorLevel).All(); len(got) != 0 {
		t.Fatalf("error lines %v", got)
	}
	assertOneLine(t, logs, removed, zapcore.InfoLevel, map[string]interface{}{"namespace": "rearm-cd", "release": "rearm-watcher"})
	r.reset()
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r)
}

// A values file that cannot be removed is reported with its path and the
// cause; the record is removed all the same and the line of the removal is
// still written; the next pass starts nothing.
func TestAValuesFileThatCannotBeRemovedIsReportedAndTheRecordGoes(t *testing.T) {
	switchedOff(t)
	writeFile(t, watcherRecordPath, "0.1.25")
	writeFile(t, watcherValuesPath+"/keep", "x")
	r := record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theUninstall)
	if exists(watcherRecordPath) || !exists(watcherValuesPath+"/keep") {
		t.Fatal("the record must go and the directory in the way must stay")
	}
	assertOneLine(t, logs, fileNotRemoved, zapcore.ErrorLevel,
		map[string]interface{}{"file": watcherValuesPath, "error": removeFailure(watcherValuesPath)})
	assertOneLine(t, logs, removed, zapcore.InfoLevel, map[string]interface{}{"namespace": "rearm-cd", "release": "rearm-watcher"})
	r.reset()
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r)
}

// A record that cannot be removed is reported; the values file went first;
// the release is uninstalled again on the next pass, since the record is
// still there.
func TestARecordThatCannotBeRemovedIsReportedAndTheUninstallIsRepeated(t *testing.T) {
	switchedOff(t)
	writeFile(t, watcherValuesPath, goldenWatcherValuesFile)
	writeFile(t, watcherRecordPath+"/keep", "x")
	r := record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theUninstall)
	if exists(watcherValuesPath) {
		t.Fatal("the values file is still there")
	}
	assertOneLine(t, logs, fileNotRemoved, zapcore.ErrorLevel,
		map[string]interface{}{"file": watcherRecordPath, "error": removeFailure(watcherRecordPath)})
	assertOneLine(t, logs, removed, zapcore.InfoLevel, map[string]interface{}{"namespace": "rearm-cd", "release": "rearm-watcher"})
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theUninstall, theUninstall)
}

// When both cannot be removed the values file is tried first, the record
// second, each in its own line, and nothing else is removed.
func TestTheValuesFileIsRemovedBeforeTheRecordAndEachFailureHasItsLine(t *testing.T) {
	switchedOff(t)
	writeFile(t, watcherValuesPath+"/keep", "x")
	writeFile(t, watcherRecordPath+"/keep", "x")
	writeFile(t, watcherObjectsPath, objectsText)
	record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	got := entriesWith(logs, fileNotRemoved)
	if len(got) != 2 || got[0].ContextMap()["file"] != watcherValuesPath || got[1].ContextMap()["file"] != watcherRecordPath {
		t.Fatalf("lines %v", got)
	}
	if data, err := os.ReadFile(watcherObjectsPath); err != nil || string(data) != objectsText {
		t.Fatalf("objects.json %q %v", data, err)
	}
	for _, d := range []string{watcherValuesPath, watcherRecordPath} {
		if !exists(d + "/keep") {
			t.Fatalf("%s was removed with what is in it", d)
		}
	}
}

// A failed uninstall is one error line with its text and fields, at error
// level, and the line of the removal is not written; each pass writes it
// again.
func TestAFailedUninstallIsOneWholeErrorLineEachPass(t *testing.T) {
	switchedOff(t)
	withWatcherRecord(t)
	record(t, func(c command, _ int) (runResult, error) { return failWith("", "cluster unreachable") })
	logs := observeLog(t)
	fields := map[string]interface{}{"namespace": "rearm-cd", "release": "rearm-watcher", "error": "exit status 1"}
	InstallWatcher(namespaceSet("ns-a"))
	assertOneLine(t, logs, notRemoved, zapcore.ErrorLevel, fields)
	assertOneLine(t, logs, "watcher is switched off: removing the watcher release this agent installed", zapcore.InfoLevel,
		map[string]interface{}{"namespace": "rearm-cd", "release": "rearm-watcher"})
	if got := entriesWith(logs, removed); len(got) != 0 {
		t.Fatalf("the removal was reported: %v", got)
	}
	InstallWatcher(namespaceSet("ns-a"))
	if got := entriesWith(logs, notRemoved); len(got) != 2 {
		t.Fatalf("%d lines, want one per pass", len(got))
	}
}

// Under dry run the values file stays as well as the record, the uninstall
// is only named, and the next real pass removes both.
func TestUnderDryRunTheValuesFileStaysAndTheNextRealPassRemovesBoth(t *testing.T) {
	switchedOff(t)
	withWatcherRecord(t)
	DryRun = true
	r := record(t, nil)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r)
	if !exists(watcherRecordPath) || !exists(watcherValuesPath) {
		t.Fatal("the record or the values file went under dry run")
	}
	DryRun = false
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theUninstall)
	if exists(watcherRecordPath) || exists(watcherValuesPath) {
		t.Fatal("the record or the values file is still there")
	}
}

// A record that cannot be read for another reason than its absence is one
// whole error line in each pass, with no command started and nothing
// settled: when the cause is gone the look is made.
func TestARecordThatCannotBeReadIsOneErrorLineEachPassAndNothingIsDone(t *testing.T) {
	switchedOff(t)
	writeFile(t, "workspace/watcher", "not a directory")
	r := record(t, nil)
	logs := observeLog(t)
	fields := map[string]interface{}{"error": "stat " + watcherRecordPath + ": not a directory"}
	InstallWatcher(namespaceSet("ns-a"))
	assertOneLine(t, logs, recordUnread, zapcore.ErrorLevel, fields)
	InstallWatcher(namespaceSet("ns-a"))
	if got := entriesWith(logs, recordUnread); len(got) != 2 {
		t.Fatalf("%d lines, want one per pass", len(got))
	}
	if logs.Len() != 2 {
		t.Fatalf("other lines: %v", logs.All())
	}
	assertCommands(t, r)
	if err := os.Remove("workspace/watcher"); err != nil {
		t.Fatal(err)
	}
	InstallWatcher(namespaceSet("ns-a"))
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theLook)
}

// A look that fails writes the fixed warning and nothing else: no line of the
// failed command, and none of its output.
func TestALookThatFailsWritesOnlyTheFixedWarning(t *testing.T) {
	switchedOff(t)
	record(t, func(c command, _ int) (runResult, error) { return failWith("stdout-marker", "stderr-marker") })
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	if logs.Len() != 1 {
		t.Fatalf("lines %v", logs.All())
	}
	if held := logHolding(logs, "-marker"); len(held) != 0 {
		t.Fatalf("the output was logged: %v", held)
	}
}

// The look reads the answer without its blanks.
func TestTheLooksAnswerIsReadWithoutItsBlanks(t *testing.T) {
	for _, c := range []struct {
		answer  string
		present bool
	}{
		{"", false}, {"\n", false}, {" ", false}, {"\t\n ", false}, {"\r\n", false},
		{"u", true}, {" uid-1\n", true}, {"uid-1", true}, {"\nuid-1", true}, {"<none>", true},
	} {
		switchedOff(t)
		record(t, func(command, int) (runResult, error) { return runResult{Stdout: c.answer}, nil })
		logs := observeLog(t)
		InstallWatcher(namespaceSet("ns-a"))
		if c.present {
			if got := entriesWith(logs, "watcher is switched off: a watcher is present that this agent has no record of installing; it is left as it is (README, The watcher: removing it by hand)"); len(got) != 1 {
				t.Errorf("answer %q: lines %v, want the warning of a present watcher", c.answer, logs.All())
			}
		} else {
			assertOneLine(t, logs, "watcher is switched off: no watcher is recorded and none is present", zapcore.InfoLevel,
				map[string]interface{}{"namespace": "rearm-cd"})
		}
	}
}

// The rule of the switch for every class of text: only the word false, in
// any case of its letters, switches the watcher off.
func TestTheWatcherSwitchForEveryClassOfText(t *testing.T) {
	for _, text := range []string{"false", "False", "FALSE", "fAlSe", "faLSE"} {
		if parseEnableWatcher(text) {
			t.Errorf("%q leaves the watcher on", text)
		}
	}
	for _, text := range []string{"", " ", " false", "false ", "false\n", "\tfalse", "falsey", "xfalse", "falsa", "abcde", "00000", "fals ", "not false", "fals", "0", "no", "off",
		"true", "TRUE", "1", "yes", "f", "fal\xc5\xbfe", "FALSE.", "false,true"} {
		if !parseEnableWatcher(text) {
			t.Errorf("%q switches the watcher off", text)
		}
	}
}

// The agent reads ENABLE_WATCHER once, when it starts: the test starts the
// test binary again, with the variable set to each text, and asks for the
// switch it holds.
func TestTheSwitchIsReadFromTheVariableWhenTheAgentStarts(t *testing.T) {
	if os.Getenv("REARM_CD_TEST_PRINT_SWITCH") == "1" {
		fmt.Printf("switch=%v\n", enableWatcher)
		return
	}
	type start struct {
		value string
		set   bool
		want  string
	}
	for _, c := range []start{
		{"", false, "true"}, {"", true, "true"}, {"true", true, "true"}, {"false", true, "false"}, {"FALSE", true, "false"},
		{"False", true, "false"}, {" false", true, "true"}, {"0", true, "true"}, {"no", true, "true"}, {"falsey", true, "true"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTheSwitchIsReadFromTheVariableWhenTheAgentStarts$", "-test.count=1")
		var env []string
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "ENABLE_WATCHER=") {
				env = append(env, kv)
			}
		}
		env = append(env, "REARM_CD_TEST_PRINT_SWITCH=1")
		if c.set {
			env = append(env, "ENABLE_WATCHER="+c.value)
		}
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("value %q: %v: %s", c.value, err, out)
		}
		if !strings.Contains(string(out), "switch="+c.want+"\n") {
			t.Errorf("ENABLE_WATCHER %q (set %v): output %q, want switch=%s", c.value, c.set, out, c.want)
		}
	}
}

// A pass that comes while another is asking the cluster for the watcher waits
// for it: the look is made once, and the second pass does not go on before it
// is over.
func TestAPassThatComesWhileTheLookIsRunningWaitsForIt(t *testing.T) {
	switchedOff(t)
	var once sync.Once
	inLook, release := make(chan struct{}), make(chan struct{})
	r := record(t, func(command, int) (runResult, error) {
		once.Do(func() { close(inLook) })
		<-release
		return runResult{}, nil
	})
	first, second := make(chan struct{}), make(chan struct{})
	go func() {
		InstallWatcher(namespaceSet("ns-a"))
		close(first)
	}()
	select {
	case <-inLook:
	case <-time.After(30 * time.Second):
		close(release)
		t.Fatal("the look did not start")
	}
	go func() {
		InstallWatcher(namespaceSet("ns-a"))
		close(second)
	}()
	select {
	case <-second:
		close(release)
		t.Fatal("a second pass went on while the first was looking")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	<-first
	<-second
	assertCommands(t, r, theLook)
}

// A record in a directory the agent may not read is not an absent record:
// one error line and nothing done, as for any other reason.
func TestADirectoryTheAgentMayNotReadIsNotAnAbsentRecord(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the rights of a directory do not bind this user")
	}
	switchedOff(t)
	writeFile(t, watcherRecordPath, "0.1.25")
	if err := os.Chmod("workspace/watcher", 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod("workspace/watcher", 0o700) })
	r := record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a"))
	assertOneLine(t, logs, recordUnread, zapcore.ErrorLevel,
		map[string]interface{}{"error": "stat " + watcherRecordPath + ": permission denied"})
	assertCommands(t, r)
}

// A dry-run pass removes nothing and settles nothing: when the record is gone
// by the next pass, the look is made then.
func TestADryRunUninstallDoesNotSettleTheLook(t *testing.T) {
	switchedOff(t)
	withWatcherRecord(t)
	DryRun = true
	r := record(t, nil)
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r)
	if err := os.Remove(watcherRecordPath); err != nil {
		t.Fatal(err)
	}
	InstallWatcher(namespaceSet("ns-a"))
	assertCommands(t, r, theLook)
}

// The look answers for itself: a failed look is no watcher and carries the
// error; an answer with a uid is a watcher; an empty answer is none.
func TestTheLookAnswersForItself(t *testing.T) {
	inWatcherWorkspace(t)
	for _, c := range []struct {
		stdout  string
		failed  bool
		present bool
	}{
		{"uid-1", false, true}, {"", false, false}, {"\n", false, false}, {"uid-1", true, false}, {"", true, false},
	} {
		record(t, func(command, int) (runResult, error) {
			if c.failed {
				return failWith(c.stdout, "forbidden")
			}
			return runResult{Stdout: c.stdout}, nil
		})
		present, err := watcherDeploymentPresent()
		if present != c.present || (err != nil) != c.failed {
			t.Errorf("answer %q failed %v: present %v error %v", c.stdout, c.failed, present, err)
		}
	}
}
