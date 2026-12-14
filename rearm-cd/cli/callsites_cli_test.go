package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
)

func TestSealedCertificateIsFetchedEncodedAndSetAsOneArgument(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	os.MkdirAll("workspace", 0755)
	sealedCertState = certCheckState{}
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.program == KubesealApp {
			return runResult{Stdout: "PEM"}, nil
		}
		if c.args[1] == "exportinst" {
			return runResult{Stdout: "{}"}, nil
		}
		return runResult{Stdout: "true\n"}, nil
	})
	cert := encodeBase64([]byte("PEM"))
	if got := CheckSealingCertificate(time.Now()); got != CertConfirmed {
		t.Fatalf("outcome %v", got)
	}
	manifest, err := GetInstanceCycloneDX()
	if err != nil || manifest != "{}" {
		t.Fatalf("export %v %q", err, manifest)
	}
	assertCommands(t, r,
		cmdOf(KubesealApp, "--fetch-cert"),
		cmdOf(RearmCliApp, "devops", "setsecretcert", "--cert="+cert),
		cmdOf(RearmCliApp, "devops", "exportinst"))

	// A certificate is one argument whatever it holds: the stand-in prints
	// the shape, the agent sends its base64.
	for _, s := range shapes {
		t.Run(fmt.Sprintf("%q", s), func(t *testing.T) {
			sealedCertState = certCheckState{}
			r.reset()
			r.answer = func(c command, _ int) (runResult, error) {
				if c.program == KubesealApp {
					return runResult{Stdout: s}, nil
				}
				return runResult{Stdout: "true"}, nil
			}
			CheckSealingCertificate(time.Now())
			assertCommands(t, r, cmdOf(KubesealApp, "--fetch-cert"), cmdOf(RearmCliApp, "devops", "setsecretcert", "--cert="+encodeBase64([]byte(s))))
		})
	}

	// A failed fetch is no certificate: the hub is not asked, and the caller
	// of the check logs, not the runner.
	sealedCertState = certCheckState{}
	r.reset()
	r.answer = func(command, int) (runResult, error) { return failWith("", "no controller") }
	logs := observeLog(t)
	if got := CheckSealingCertificate(time.Now()); got != CertFetchFailed {
		t.Fatalf("on failure the outcome is %v", got)
	}
	assertCommands(t, r, cmdOf(KubesealApp, "--fetch-cert"))
	if errs := logs.FilterLevelExact(zapcore.ErrorLevel).All(); len(errs) != 0 {
		t.Fatalf("expected no error line, got %v", logs.All())
	}
}

func TestDeliverableSecretsAreAskedWithEachValueInItsFlag(t *testing.T) {
	withAgentState(t)
	r := record(t, func(command, int) (runResult, error) {
		return runResult{Stdout: `{"deliverableDownloadSecrets":{"login":"l","password":"p","type":"CREDS"}}`}, nil
	})
	auth, err := GetComponentAuthByDeliverableDigest(goldenDigest, goldenNs)
	if err != nil || auth.Login != "l" || auth.Password != "p" {
		t.Fatalf("%v %+v", err, auth)
	}
	golden := func(digest, ns string) rec {
		return cmdOf(RearmCliApp, "devops", "delsecrets", "--deldigest="+digest, "--namespace="+goldenAgentNs, "--instanceuri="+ns)
	}
	assertCommands(t, r, golden(goldenDigest, goldenNs))
	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		GetComponentAuthByDeliverableDigest(s, goldenNs)
		GetComponentAuthByDeliverableDigest(goldenDigest, s)
		assertCommands(t, r, golden(s, goldenNs), golden(goldenDigest, s))
	})
}

func TestSecretWaitRunsUntilTheSecretIsThereOrTheLimit(t *testing.T) {
	withAgentState(t)
	r := record(t, func(_ command, n int) (runResult, error) {
		if n < 2 {
			return failWith("", "NotFound")
		}
		return runResult{Stdout: "secret"}, nil
	})
	golden := func(name string) rec {
		return cmdOf(KubectlApp, "get", "secret", "--namespace="+goldenAgentNs, "--", name)
	}
	WaitUntilSecretCreated(goldenName, goldenAgentNs)
	assertCommands(t, r, golden(goldenName), golden(goldenName), golden(goldenName))

	forShapes(t, func(t *testing.T, s string) {
		r.reset()
		r.answer = nil
		WaitUntilSecretCreated(s, goldenAgentNs)
		assertCommands(t, r, golden(s))
	})

	origTimeout := commandTimeout
	commandTimeout = func() time.Duration { return 50 * time.Millisecond }
	t.Cleanup(func() { commandTimeout = origTimeout })
	waitBeforeRetry = func(time.Duration) { time.Sleep(time.Millisecond) }
	r.reset()
	r.answer = func(command, int) (runResult, error) { return failWith("", "NotFound") }
	logs := observeLog(t)
	start := time.Now()
	WaitUntilSecretCreated(goldenName, goldenAgentNs)
	if time.Since(start) < 50*time.Millisecond || len(r.cmds) < 2 {
		t.Fatalf("returned after %s and %d tries", time.Since(start), len(r.cmds))
	}
	errs := logs.FilterLevelExact(zapcore.ErrorLevel).All()
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "timed out after") {
		t.Fatalf("expected one error entry, got %v", logs.All())
	}
}

func TestDeployFailuresAreReportedThroughAFileThatExistsDuringTheCall(t *testing.T) {
	DrainDeployFailures()
	seen := false
	r := record(t, func(c command, _ int) (runResult, error) {
		path := strings.TrimPrefix(c.args[2], "--eventsfile=")
		_, err := os.Stat(path)
		seen = err == nil && strings.HasPrefix(c.args[2], "--eventsfile=")
		return runResult{}, nil
	})
	RecordDeployFailure("d", "ns", PhaseHelmInstall, errFor("boom"))
	ReportDeployFailures()
	if len(r.cmds) != 1 || len(r.cmds[0].Args) != 3 || r.cmds[0].Args[0] != "devops" || r.cmds[0].Args[1] != "instevent" || !seen {
		t.Fatalf("recorded %v, file seen %v", r.cmds, seen)
	}
}

type testErr string

func (e testErr) Error() string { return string(e) }

func errFor(s string) error { return testErr(s) }
