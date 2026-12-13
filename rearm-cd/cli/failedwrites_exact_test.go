package cli

// TPF-365, what each failed step says and what stops after it: the whole
// error of every read and write, the limit of the wait, the steps of the ECR
// path and the host names that are not ECR's.

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// wantPhaseError compares the whole of a failure: phase, message and detail.
func wantPhaseError(t *testing.T, err error, phase, message, detail string) {
	t.Helper()
	pe, ok := err.(*PhaseError)
	if !ok {
		t.Fatalf("not a PhaseError: %#v", err)
	}
	if pe.Phase != phase || pe.Error() != message || pe.Detail != detail {
		t.Fatalf("the failure\n got %q %q %q\nwant %q %q %q", pe.Phase, pe.Error(), pe.Detail, phase, message, detail)
	}
}

// A read that fails ends at that read, says that the Secret could not be read
// and keeps kubectl's standard error as the detail; a password that is not
// base64 says that it could not be decoded and holds nothing of the text.
func TestEachFailedReadSaysSoAndNothingIsReadAfterIt(t *testing.T) {
	const forbidden = "Error from server (Forbidden): secrets is forbidden"
	const unread = "the repository secret could not be read"
	for name, row := range map[string]struct {
		field           string
		answer          func() (runResult, error)
		message, detail string
		reads           int
	}{
		"the login":    {".data.username", func() (runResult, error) { return failWith("", forbidden) }, unread, forbidden, 1},
		"the password": {".data.password", func() (runResult, error) { return failWith("", forbidden) }, unread, forbidden, 2},
		"a password that is not base64": {".data.password", func() (runResult, error) { return runResult{Stdout: "!MARKER-NOT-BASE64"}, nil },
			"the repository secret could not be decoded", "", 2},
	} {
		t.Run(name, func(t *testing.T) {
			withAgentState(t)
			t.Cleanup(clearSecretSetsForTest)
			r := record(t, func(c command, _ int) (runResult, error) {
				if strings.Contains(c.args[2], row.field) {
					return row.answer()
				}
				return runResult{Stdout: b64("user")}, nil
			})
			_, err := ResolveHelmAuthSecret(goldenName, CredentialsCreds, uncheckedAddress(goldenChartUri))
			wantPhaseError(t, err, PhaseSecrets, row.message, row.detail)
			if len(r.cmds) != row.reads {
				t.Fatalf("%d reads: %v", len(r.cmds), r.cmds)
			}
		})
	}
}

// The detail of a failed write is kubectl's standard error, and its standard
// output when the error stream is empty.
func TestTheDetailOfAFailedWriteIsTheErrorStreamOrTheOutput(t *testing.T) {
	for name, row := range map[string]struct{ stdout, stderr, detail string }{
		"both":            {"out-text", "err-text", "err-text"},
		"the output only": {"out-text", "", "out-text"},
	} {
		t.Run(name, func(t *testing.T) {
			withAgentState(t)
			record(t, func(command, int) (runResult, error) { return failWith(row.stdout, row.stderr) })
			wantPhaseError(t, KubectlApply("workspace/x/reposecret.yaml"), "", "exit status 1", row.detail)
		})
	}
}

// The wait is not longer than the limit of a command when that is shorter than
// 60 seconds.
func TestTheWaitForTheSecretIsNeverLongerThanTheCommandLimit(t *testing.T) {
	withAgentState(t)
	origTimeout := commandTimeout
	commandTimeout = func() time.Duration { return 5 * time.Second }
	t.Cleanup(func() { commandTimeout = origTimeout })
	r := record(t, func(command, int) (runResult, error) { return failWith("", "NotFound") })
	FakeWaitClock(t)
	err := WaitUntilSecretCreated(goldenName, goldenAgentNs)
	wantPhaseError(t, err, PhaseSecrets, "timed out after 5s waiting for the sealed-secrets controller", "")
	if len(r.cmds) != 5 {
		t.Fatalf("%d tries", len(r.cmds))
	}
}

// runUntil keeps the limit of a command, not the limit of the wait for a
// Secret, and each try gets what is left of it.
func TestAWaitOfTheCommandLimitGivesEachTryWhatIsLeft(t *testing.T) {
	withAgentState(t)
	origTimeout := commandTimeout
	commandTimeout = func() time.Duration { return 3 * time.Second }
	t.Cleanup(func() { commandTimeout = origTimeout })
	var limits []time.Duration
	record(t, func(c command, _ int) (runResult, error) {
		limits = append(limits, c.timeout)
		return failWith("", "NotFound")
	})
	FakeWaitClock(t)
	err := runUntil(newCommand(KubectlApp, "get", "secret").values(goldenName).build(), succeeded, "a test")
	if err == nil || err.Error() != "timed out after 3s waiting for a test" {
		t.Fatalf("the error %v", err)
	}
	want := []time.Duration{3 * time.Second, 2 * time.Second, time.Second}
	if len(limits) != len(want) || limits[0] != want[0] || limits[1] != want[1] || limits[2] != want[2] {
		t.Fatalf("the limits of the tries %v", limits)
	}
}

// A limit of whole seconds is written in seconds, any other as Go writes it.
func TestALimitIsWrittenInSecondsWhenItIsWholeSeconds(t *testing.T) {
	for limit, want := range map[time.Duration]string{
		60 * time.Second:        "60s",
		10 * time.Minute:        "600s",
		1500 * time.Millisecond: "1.5s",
		20 * time.Millisecond:   "20ms",
	} {
		if got := limitText(limit); got != want {
			t.Errorf("%s: %q, want %q", limit, got, want)
		}
	}
}

// withPhase gives any error its phase; a PhaseError keeps its detail.
func TestWithPhaseGivesEveryErrorThePhase(t *testing.T) {
	wantPhaseError(t, withPhase(errors.New("boom"), PhaseHelmInstall), PhaseHelmInstall, "boom", "")
	wantPhaseError(t, withPhase(&PhaseError{Detail: "d", Err: errors.New("boom")}, PhaseHelmInstall), PhaseHelmInstall, "boom", "d")
}

// Host names that only look like a registry of ECR are refused: each part of
// the name is held to its place, and every dot is a dot.
func TestAHostThatOnlyLooksLikeAnEcrRegistryIsRefused(t *testing.T) {
	for _, address := range []string{
		"cdn.123456789012.dkr.ecr.us-east-1.amazonaws.com/shop",
		"123456789012.dkr-ecr.us-east-1.amazonaws.com/shop",
		"123456789012.dkr.ecr.us-east-1.amazonaws-com/shop",
		"123456789012.dkr.ecr.us-east-1.example.amazonaws.com/shop",
		"123456789012xdkr.ecr.us-east-1.amazonaws.com/shop",
		"123456789012.dks.ecr.us-east-1.amazonaws.com/shop",
		"123456789012.dkr.ecrxus-east-1.amazonaws.com/shop",
		"123456789012.dkr.ecs.us-east-1.amazonaws.com/shop",
		"123456789012.dkr.ecr.us-east-1xamazonaws.com/shop",
		"123456789012.dkr.ecr.us-east-1.amazonaws.comxcn/shop",
		"123456789012.dkr.ecr.us-east-1.amazonaws.com.de/shop",
		"123456789012.dkr.ecr.us-east-1.amazonaws.com.co/shop",
		"123456789012.dkr.ecr.us-east-1.amazonaws.com.cn.cn/shop",
		"123456789012.dkr.ecr.us-east-1.amazonaws.org/shop",
		"123456789012.dkr.ecr.us-east-1.amazonxyz.com/shop",
		"1234567890123.dkr.ecr.us-east-1.amazonaws.com/shop",
		"12345678901a.dkr.ecr.us-east-1.amazonaws.com/shop",
		"123456789012.dkr.ecr-dualstack.us-east-1.amazonaws.com/shop",
		"123456789012.dkr.ecr-fipz.us-east-1.amazonaws.com/shop",
		"123456789012.dkr.ecr-fips-fips.us-east-1.amazonaws.com/shop",
		"123456789012.dkr.ecr..amazonaws.com/shop",
		"123456789012.dkr.ecr.us_east-1.amazonaws.com/shop",
	} {
		region, err := ecrRegion(uncheckedAddress(address))
		if re, ok := err.(*RuleError); !ok || re.Rule != RuleEcrAddress || region != "" {
			t.Errorf("%q: %q %v", address, region, err)
		}
	}
}

// The ECR path ends at the step that fails: the write of the sealed Secret,
// the wait for its Secret, the read of the key pair or the write of the plain
// Secret. Nothing is started after it, and after the first three no token is
// asked for.
func TestTheEcrPathEndsAtTheStepThatFails(t *testing.T) {
	name := "ecr-" + goldenName
	for _, row := range []struct {
		step, message string
		fails         func(c command) bool
		tokens        int
	}{
		{"the sealed Secret", "exit status 1", func(c command) bool {
			return c.args[0] == "apply" && c.args[1] != "--filename=-"
		}, 0},
		{"the wait", "timed out after 60s waiting for the sealed-secrets controller", func(c command) bool {
			return c.args[0] == "get" && !strings.HasPrefix(c.args[2], "--output=")
		}, 0},
		{"the read", "the repository secret could not be read", func(c command) bool {
			return c.args[0] == "get" && strings.HasPrefix(c.args[2], "--output=")
		}, 0},
		{"the plain Secret", "exit status 1", func(c command) bool {
			return c.args[0] == "apply" && c.args[1] == "--filename=-"
		}, 1},
	} {
		t.Run(row.step, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			t.Cleanup(clearSecretSetsForTest)
			clearSecretSetsForTest()
			rd := ecrDeployment()
			good := ecrAnswers(name)
			failedAt := -1
			r := record(t, func(c command, n int) (runResult, error) {
				if row.fails(c) {
					failedAt = n
					return failWith("", "Error from server (Forbidden): is forbidden")
				}
				return good(c, n)
			})
			FakeWaitClock(t)
			var calls []tokenCall
			creds, err := ResolveEcrCredentials(rd, ComponentAuth{Login: "sealed-login", Password: "sealed-password", Type: "ECR"},
				GetHelmRepoInfoFromDeployment(rd), markerToken(&calls))
			pe, ok := err.(*PhaseError)
			if !ok || pe.Error() != row.message {
				t.Fatalf("the error %#v", err)
			}
			if failedAt != len(r.cmds)-1 {
				t.Fatalf("commands after the failed step: %v", r.cmds[failedAt+1:])
			}
			if len(calls) != row.tokens || creds.Login != "" || !creds.Password.IsEmpty() {
				t.Fatalf("%d token calls, credentials %q", len(calls), creds.Login)
			}
		})
	}
}

// A failed write of the Application with no values file of the pass to remove
// logs no failed removal.
func TestAMissingValuesFileOfThePassIsNoFailedRemoval(t *testing.T) {
	withAgentState(t)
	dir := t.TempDir() + "/"
	writeFile(t, dir+InstallValues, "a: 1\n")
	record(t, func(c command, _ int) (runResult, error) {
		if c.args[0] == "apply" {
			return failWith("", "is forbidden")
		}
		return runResult{}, nil
	})
	logs := observeLog(t)
	if err := installArgoApplication(dir, goldenDeployment(), "argocd"); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Stat(dir + ValuesDiff); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if held := logHolding(logs, "Failed to remove the values diff file"); len(held) != 0 {
		t.Fatalf("%v", held)
	}
}
