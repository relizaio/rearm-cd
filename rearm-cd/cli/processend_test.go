package cli

// TPF-373 (TPF-345 child 2): the one door (T-4238, and the stop before the
// logger exists), the backup's catch (T-4234), the watcher's step without
// REARM_URI (T-4235), and the reads found safe in 3.4 (T-4241).

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"go.uber.org/zap/zapcore"
)

// T-4238: StopAtStart logs exactly one error line, "rearm-cd cannot start"
// with the field reason, and calls exitProcess once with 1.
func TestStopAtStartLogsOneLineAndExitsWithOne(t *testing.T) {
	logs := observeLog(t)
	x := recordStops(t)
	if !x.run(func() { StopAtStart("r") }) {
		t.Fatal("StopAtStart returned")
	}
	if len(x.codes) != 1 || x.codes[0] != 1 {
		t.Fatalf("exitProcess codes %v", x.codes)
	}
	all := logs.All()
	if len(all) != 1 || all[0].Level != zapcore.ErrorLevel || all[0].Message != "rearm-cd cannot start" {
		t.Fatalf("lines %v", all)
	}
	if len(all[0].Context) != 1 {
		t.Fatalf("fields %v", all[0].Context)
	}
	if reason, ok := fieldOf(all[0], "reason"); !ok || reason != "r" {
		t.Fatalf("reason %q", reason)
	}
}

// Before the logger exists (it could not be built) the stop writes one plain
// line with the reason through the output rule, and exits with 1.
func TestStopAtStartWithoutALoggerWritesOnePlainLine(t *testing.T) {
	x := recordStops(t)
	origSugar, origOut := sugar, stopOutput
	var buf bytes.Buffer
	sugar, stopOutput = nil, &buf
	t.Cleanup(func() { sugar, stopOutput = origSugar, origOut })
	if !x.run(func() { StopAtStart("the logger of rearm-cd could not be built (x)", "field", "value") }) {
		t.Fatal("StopAtStart returned")
	}
	if got := buf.String(); got != "rearm-cd cannot start: the logger of rearm-cd could not be built (x)\n" {
		t.Fatalf("line %q", got)
	}
	if len(x.codes) != 1 || x.codes[0] != 1 {
		t.Fatalf("exitProcess codes %v", x.codes)
	}
}

// The plain line goes through the output rule like every log line.
func TestTheStopLineBeforeTheLoggerIsMasked(t *testing.T) {
	registerPassText("MARKER-373")
	t.Cleanup(ResetPassSecrets)
	var buf bytes.Buffer
	if _, err := (maskedSink{w: &buf}).Write([]byte("reason MARKER-373\n")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "MARKER-373") {
		t.Fatalf("the sink let the value through: %q", buf.String())
	}
	if _, ok := maskedStderr().(maskedSink); !ok {
		t.Fatal("the stop's output is not the masked sink")
	}
	if _, ok := stopOutput.(maskedSink); !ok {
		t.Fatal("stopOutput is not the masked standard error stream")
	}
}

// T-4234: the upload panics inside the backup job; guardedBackup returns, logs
// one error line, does not end the process, and the next backup runs.
func TestAPanicInTheBackupIsCaughtAndTheNextBackupRuns(t *testing.T) {
	record(t, nil)
	withBackupPassword(t, "MARKER-373")
	x := recordStops(t)
	logs := observeLog(t)
	uploads := 0
	orig := putBackupObject
	putBackupObject = func(_ context.Context, _ aws.CredentialsProvider, _, _, _, _ string) error {
		uploads++
		if uploads == 1 {
			panic(boomText)
		}
		return nil
	}
	t.Cleanup(func() { putBackupObject = orig })

	guardedBackup()
	ended := logs.FilterMessage("backup ended by an internal error").All()
	if len(ended) != 1 || ended[0].Level != zapcore.ErrorLevel {
		t.Fatalf("lines %v", logs.All())
	}
	if p, _ := fieldOf(ended[0], "panic"); p != boomText {
		t.Errorf("panic field %q", p)
	}
	if s, _ := fieldOf(ended[0], "stack"); !strings.Contains(s, "goroutine") {
		t.Errorf("stack field %q", s)
	}
	if len(logs.FilterMessage("Backup completed successfully").All()) != 0 {
		t.Error("the first backup completed")
	}

	guardedBackup()
	if uploads != 2 || len(logs.FilterMessage("Backup completed successfully").All()) != 1 {
		t.Fatalf("the second backup did not run: %d uploads, %v", uploads, logs.All())
	}
	if len(logs.FilterMessage("backup ended by an internal error").All()) != 1 {
		t.Error("a second error line")
	}
	if len(x.codes) != 0 {
		t.Errorf("exitProcess was called: %v", x.codes)
	}
}

const boomText = "boom-marker"

// T-4235: the watcher's step with REARM_URI unset runs no command, writes no
// file, logs one error line and records one event; the agent runs on.
func TestTheWatcherStepWithoutRearmUriInstallsNothingAndRunsOn(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	x := recordStops(t)
	logs := observeLog(t)
	DrainDeployFailures()
	os.Unsetenv("REARM_URI")
	r := record(t, nil)

	if installWatcherRoutine("ns-a") {
		t.Fatal("the step says Helm was tried")
	}
	if len(r.cmds) != 0 {
		t.Fatalf("commands %v", r.cmds)
	}

	r.reset()
	InstallWatcher(namespaceSet("ns-a"))
	for _, c := range r.cmds {
		if c.Program == HelmApp || (c.Program == KubectlApp && len(c.Args) > 0 && c.Args[0] != "get") {
			t.Fatalf("a command of the watcher's install: %v", c)
		}
	}
	if _, err := os.Lstat(watcherHelmLastKnownVersion); !os.IsNotExist(err) {
		t.Fatalf("the version file: %v", err)
	}
	if _, err := os.Lstat(watcherValuesFile); !os.IsNotExist(err) {
		t.Fatalf("the values file: %v", err)
	}
	if errs := logs.FilterMessage("REARM_URI is not set, the watcher is not installed").All(); len(errs) != 2 ||
		errs[0].Level != zapcore.ErrorLevel || errs[1].Level != zapcore.ErrorLevel {
		t.Fatalf("error lines %v", logs.All())
	}
	events := DrainDeployFailures()
	if len(events) != 2 {
		t.Fatalf("events %+v", events)
	}
	for _, ev := range events {
		if ev.DeploymentName != "rearm-watcher" || ev.Namespace != goldenAgentNs || ev.Phase != "WATCHER_INSTALL" ||
			ev.Message != "REARM_URI is not set, the watcher is not installed" {
			t.Fatalf("event %+v", ev)
		}
	}
	if len(x.codes) != 0 {
		t.Errorf("exitProcess was called: %v", x.codes)
	}
}

// T-4241: the reads found safe in 3.4 take outside text without a panic: a
// directory name with no separator is refused by the rule, a chart address
// with no stroke is its own chart part, and a report detail is cut at 4,096
// bytes.
func TestTheReadsFoundSafeTakeShortTextsWithoutAPanic(t *testing.T) {
	defer func() {
		if v := recover(); v != nil {
			t.Fatalf("a panic: %v", v)
		}
	}()
	if _, err := ParseDirectoryName("x"); err == nil {
		t.Error("the directory name x was taken")
	}
	if got := lastPart("shop"); got != "shop" {
		t.Errorf("chart part %q", got)
	}
	err := NewPhaseError(PhaseHelmInstall, errors.New("failed"), "", strings.Repeat("e", 5000))
	var pe *PhaseError
	if !errors.As(err, &pe) || len(pe.Detail) != 4096 {
		t.Fatalf("detail of %d bytes", len(pe.Detail))
	}
}
