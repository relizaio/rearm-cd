package cli

// TPF-373 (TPF-345 child 2), the pins the mutants asked for in the package
// itself: the stream of the stop's plain line, a logger that cannot be built,
// the four lines of advice of the stop without a sealing controller, the
// output rule on the panic text of a backup, and the scheduler that runs the
// guarded backup.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"go.uber.org/zap/zapcore"
)

// processStderr is the standard error stream as the process started: under
// go test -json the testing package points os.Stderr at the standard output
// after package initialization, so the test compares with this value.
var processStderr = os.Stderr

// The plain line of a stop before the logger exists goes to the standard error
// stream, not to another one.
func TestTheStopLineBeforeTheLoggerGoesToTheStandardErrorStream(t *testing.T) {
	// maskedStderr reads os.Stderr when it is called; stopOutput was built at
	// package initialization, so it holds the stream as the process started.
	for name, want := range map[string]struct {
		w      any
		stream *os.File
	}{
		"maskedStderr": {maskedStderr(), os.Stderr},
		"stopOutput":   {stopOutput, processStderr},
	} {
		sink, ok := want.w.(maskedSink)
		if !ok || sink.w != want.stream {
			t.Errorf("%s writes to %v, want the standard error stream through the masked sink", name, want.w)
		}
	}
}

// A logger that cannot be built is a stop at start with the one reason: the
// stop writes the plain line, as no logger exists.
func TestALoggerThatCannotBeBuiltIsAStopAtStartWithItsReason(t *testing.T) {
	x := recordStops(t)
	origSugar, origOut, origErr := sugar, stopOutput, maskedSinkErr
	var buf bytes.Buffer
	sugar, stopOutput, maskedSinkErr = nil, &buf, fmt.Errorf("the sink is not there")
	t.Cleanup(func() { sugar, stopOutput, maskedSinkErr = origSugar, origOut, origErr })
	if !x.run(func() { NewLogger() }) {
		t.Fatal("NewLogger returned: no stop")
	}
	if got := buf.String(); got != "rearm-cd cannot start: the logger of rearm-cd could not be built (the sink is not there)\n" {
		t.Fatalf("line %q", got)
	}
	if len(x.codes) != 1 || x.codes[0] != 1 {
		t.Fatalf("exitProcess codes %v", x.codes)
	}
}

// The registration of the masked sink is made once; when it failed, every
// build answers with its error, as the scheme is then not the agent's own.
func TestARegistrationOfTheSinkThatFailedFailsEveryBuild(t *testing.T) {
	newLoggerTo("stderr", loggerConfig()) // the sink is registered by now
	origErr := maskedSinkErr
	maskedSinkOnce, maskedSinkErr = sync.Once{}, nil
	t.Cleanup(func() {
		maskedSinkOnce, maskedSinkErr = sync.Once{}, origErr
		maskedSinkOnce.Do(func() {})
	})
	// The scheme is registered already, so the registration of this build fails.
	for i := 0; i < 2; i++ {
		if logger, err := newLoggerTo("stderr", loggerConfig()); err == nil || logger != nil {
			t.Fatalf("build %d: logger %v, error %v", i+1, logger, err)
		}
	}
}

// The stop without the sealing controller: four lines of advice in this order,
// then the stop's one line with the reason.
func TestTheStopWithoutTheSealingControllerGivesFourLinesOfAdviceThenStops(t *testing.T) {
	logs := observeLog(t)
	x := recordStops(t)
	if !x.run(StopWithoutSealingController) {
		t.Fatal("no stop")
	}
	all := logs.All()
	if len(all) != 5 {
		t.Fatalf("lines %v", all)
	}
	want := []string{
		"Sealed Secrets controller is not installed in the cluster.",
		"Please install it manually using Helm:",
		"  helm install sealed-secrets -n kube-system --set-string fullnameOverride=sealed-secrets-controller oci://registry.relizahub.com/library/sealed-secrets",
		"For more information, see: https://github.com/bitnami-labs/sealed-secrets#helm-chart",
	}
	for i, line := range want {
		if all[i].Level != zapcore.ErrorLevel || all[i].Message != line {
			t.Errorf("line %d is %q, want %q", i+1, all[i].Message, line)
		}
	}
	if all[4].Message != "rearm-cd cannot start" {
		t.Fatalf("last line %q", all[4].Message)
	}
	if reason, _ := fieldOf(all[4], "reason"); reason != "the sealed-secrets controller was not found; install it and rearm-cd starts again" {
		t.Errorf("reason %q", reason)
	}
	if len(x.codes) != 1 || x.codes[0] != 1 {
		t.Errorf("exitProcess codes %v", x.codes)
	}
}

// The panic text of a backup goes through the output rule, bound included:
// 40,000 bytes are shown as the first and the last 8 KiB.
func TestThePanicTextOfABackupIsShownThroughTheOutputRule(t *testing.T) {
	record(t, nil)
	withBackupPassword(t, "MARKER-373")
	logs := observeLog(t)
	orig := putBackupObject
	putBackupObject = func(context.Context, aws.CredentialsProvider, string, string, string, string) error {
		panic(strings.Repeat("x", 40000))
	}
	t.Cleanup(func() { putBackupObject = orig })
	guardedBackup()
	ended := logs.FilterMessage("backup ended by an internal error").All()
	if len(ended) != 1 {
		t.Fatalf("lines %v", logs.All())
	}
	text, _ := fieldOf(ended[0], "panic")
	if len(text) >= 20000 || !strings.Contains(text, " bytes not shown]") {
		t.Fatalf("the panic text of %d bytes was not bounded", len(text))
	}
}

// The scheduler runs the guarded backup: a backup that panics at its time is
// caught in the cron goroutine, where it would end the process. The test
// starts the test binary again with the backup settings; the child waits for
// the error line and says so.
func TestTheBackupSchedulerCatchesAPanicOfABackupAtItsTime(t *testing.T) {
	if os.Getenv("REARM_CD_TEST_SCHEDULER_CHILD") == "1" {
		record(t, nil)
		logs := observeLog(t)
		panicked := false
		orig := putBackupObject
		putBackupObject = func(context.Context, aws.CredentialsProvider, string, string, string, string) error {
			if !panicked {
				panicked = true
				panic(boomText)
			}
			return nil
		}
		t.Cleanup(func() { putBackupObject = orig })
		StartBackupScheduler()
		deadline := time.Now().Add(30 * time.Second)
		for len(logs.FilterMessage("backup ended by an internal error").All()) == 0 {
			if time.Now().After(deadline) {
				t.Fatal("no backup ended in 30 seconds")
			}
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Println("scheduler-caught=1")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTheBackupSchedulerCatchesAPanicOfABackupAtItsTime$", "-test.count=1")
	cmd.Env = append(os.Environ(),
		"REARM_CD_TEST_SCHEDULER_CHILD=1",
		"BACKUP_ENABLED=true", "BACKUP_SCHEDULE=@every 1s", "AWS_BUCKET=bucket", "AWS_REGION=eu-west-1",
		"ENCRYPTION_PASSWORD=MARKER-373-password")
	out, err := cmd.CombinedOutput()
	if !strings.Contains(string(out), "scheduler-caught=1\n") {
		t.Fatalf("the scheduler did not catch the panic (%v): %.2000s", err, out)
	}
	if err != nil {
		t.Fatalf("the child ended with %v: %.2000s", err, out)
	}
}

// The event of a watcher step without REARM_URI stands in the agent's own
// namespace, whatever the namespace of the secrets is.
func TestTheEventOfTheWatcherStepWithoutRearmUriStandsInTheAgentsNamespace(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	record(t, nil)
	DrainDeployFailures()
	os.Unsetenv("REARM_URI")
	origSecrets := SecretsNamespace
	SecretsNamespace = "argocd-elsewhere"
	t.Cleanup(func() { SecretsNamespace = origSecrets })
	if installWatcherRoutine("ns-a") {
		t.Fatal("the step says Helm was tried")
	}
	events := DrainDeployFailures()
	if len(events) != 1 || events[0].Namespace != RearmCdNamespace || RearmCdNamespace == SecretsNamespace {
		t.Fatalf("events %+v, agent namespace %q, secrets namespace %q", events, RearmCdNamespace, SecretsNamespace)
	}
}

// A panic in a backup does not leave guardedBackup: the catch is an assertion
// of the test, not a crash of it.
func TestAPanicInABackupDoesNotLeaveGuardedBackup(t *testing.T) {
	record(t, nil)
	withBackupPassword(t, "MARKER-373")
	observeLog(t)
	orig := putBackupObject
	putBackupObject = func(context.Context, aws.CredentialsProvider, string, string, string, string) error { panic(boomText) }
	t.Cleanup(func() { putBackupObject = orig })
	defer func() {
		if v := recover(); v != nil {
			t.Errorf("guardedBackup let the panic out: %v", v)
		}
	}()
	guardedBackup()
}
