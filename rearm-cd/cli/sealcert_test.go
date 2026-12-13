/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

// Tests of the sealing certificate check (TPF-356, T-4450 to T-4459). Expected
// values are literals: the sentences, argument lists and texts a test compares
// with are written here, none is computed by the code under test. The stand-in
// texts PEM-A, PEM-B and PEM-C are what the fake kubeseal prints; their base64
// is UEVNLUE=, UEVNLUI= and UEVNLUM=.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const (
	hubSentence    = "Error: A different sealed secrets certificate is stored for this instance."
	msgConfirmed   = "sealing certificate confirmed by the hub"
	msgRefused     = "sealing certificate not confirmed by the hub"
	msgNotFetched  = "sealing certificate could not be fetched"
	b64PemA        = "UEVNLUE="
	b64PemB        = "UEVNLUI="
	b64PemC        = "UEVNLUM="
	certAFinger    = "064d9e5d415ae634"
	oldSetLogLine  = "Set Bitnami Sealed Certificate on ReARM"
	copyFileOfTest = "workspace/sealedCert.pem"
)

// certA is a throwaway certificate (the public part only), the same as the
// hub's tests hold; certAFinger is its fingerprint as openssl gives it.
const certA = "-----BEGIN CERTIFICATE-----\n" +
	"MIIC4TCCAcmgAwIBAgIUDaEgbMjzgNiKUPwRxGyhasPC3mYwDQYJKoZIhvcNAQEL\n" +
	"BQAwADAeFw0yNjA3MTMwMDA1MzBaFw0zNjA3MTAwMDA1MzBaMAAwggEiMA0GCSqG\n" +
	"SIb3DQEBAQUAA4IBDwAwggEKAoIBAQDddxsOREcbaDo5/o3ESMzCEbAB0Y0Aa8qw\n" +
	"tLNvWm0yVYkGYEPl9HzOSsIWmIAbDIsIUDXZHx8CDm5aA92DPdE0PKyF0qbixQnz\n" +
	"ZCgGC1b3NJIvN0phL9V/fBXnZ8EvgDFUSaMIinaQ868UWIuTfCZ3YAd29jbJRev+\n" +
	"w6KiYmrinC91ftqLlNcb3SKHQ9wj/d5aSnw9RNvKWlhD+m4VQK7KpfthAiCYt3Pe\n" +
	"E0nmicx0wsfPht3o02Gj8KuWmghKAHmUcROoW/9/Vz4yiQ/hAjDlg79oalMu66dc\n" +
	"wM1x5s9lwOGMMUy0BDaTb7unl3LLE6znoEmV0UMy/KPMsw+bir+vAgMBAAGjUzBR\n" +
	"MB0GA1UdDgQWBBTZugcbnYgBXA/6hdY+8yeWpfwbUTAfBgNVHSMEGDAWgBTZugcb\n" +
	"nYgBXA/6hdY+8yeWpfwbUTAPBgNVHRMBAf8EBTADAQH/MA0GCSqGSIb3DQEBCwUA\n" +
	"A4IBAQDBYeYlr4U/E/WUK6c9zYebM7AFI2cggz/e27HQUpaDLjsiicKY8b+jnGkW\n" +
	"Mg6jJMBHd/OP/FeOjUZT98sQ/1rZZkGtV3JNbH8vujX1FbvQkOOR2ghBOKHppygC\n" +
	"Z2ecs05EcmLkbw4ABrSmvbAcw6YeRDRFktSYI79UlMOevTfOVLNvkcVM49vFKrWE\n" +
	"w4sSe3uHMP5zXA/iFUejKufwb1Hag7cCFZIF/vn5p+TA/cfOIWzFu1/TrmsXHbXV\n" +
	"lGqk8jVSPbjGzwbY0C3ZP4nwpsUYeE4T7GOczLTYwzEd7u/iMhfmsj4XtLuv+VQW\n" +
	"iSQErJQhH3XSgy4qnWnt2i5PT+dC\n" +
	"-----END CERTIFICATE-----\n"

// certRig is one test's agent: a workspace, the recorder in place of the
// runner and an observer on the logger. kubeseal prints sealOut (or fails when
// sealErr is set); the CLI answers cli.
type certRig struct {
	r       *recorder
	logs    *observer.ObservedLogs
	sealOut string
	sealErr bool
	cli     func() (runResult, error)
}

func newCertRig(t *testing.T) *certRig {
	t.Helper()
	withAgentState(t)
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("workspace", 0o755); err != nil {
		t.Fatal(err)
	}
	sealedCertState = certCheckState{}
	t.Cleanup(func() { sealedCertState = certCheckState{} })
	rig := &certRig{}
	rig.r = record(t, func(c command, _ int) (runResult, error) {
		if c.program == KubesealApp {
			if rig.sealErr {
				return failWith("", "no controller")
			}
			return runResult{Stdout: rig.sealOut}, nil
		}
		return rig.cli()
	})
	rig.logs = observeLog(t)
	return rig
}

func ok(stdout string) func() (runResult, error) {
	return func() (runResult, error) { return runResult{Stdout: stdout}, nil }
}

func fails(stdout, stderr string) func() (runResult, error) {
	return func() (runResult, error) { return failWith(stdout, stderr) }
}

func readCopy(t *testing.T) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(copyFileOfTest)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func writeCopy(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(copyFileOfTest, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func logField(e observer.LoggedEntry, name string) string {
	return fmt.Sprint(e.ContextMap()[name])
}

func linesOf(logs *observer.ObservedLogs, level zapcore.Level, message string) []observer.LoggedEntry {
	var out []observer.LoggedEntry
	for _, e := range logs.FilterLevelExact(level).All() {
		if e.Message == message {
			out = append(out, e)
		}
	}
	return out
}

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func TestT4450TheCopyIsWrittenAfterTheHubConfirmed(t *testing.T) {
	g := newCertRig(t)
	g.sealOut, g.cli = "PEM-A", ok("true\n")
	if got := CheckSealingCertificate(t0); got != CertConfirmed {
		t.Fatalf("outcome %v", got)
	}
	assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"), cmdOf(RearmCliApp, "devops", "setsecretcert", "--cert="+b64PemA))
	if c, found := readCopy(t); !found || c != b64PemA {
		t.Fatalf("copy %q %v", c, found)
	}
	infos := linesOf(g.logs, zapcore.InfoLevel, msgConfirmed)
	if len(infos) != 1 || logField(infos[0], "confirmed") != "none" || logField(infos[0], "certificate") != "unreadable" {
		t.Fatalf("lines %v", g.logs.All())
	}
	files, _ := filepath.Glob("workspace/*")
	if len(files) != 1 || files[0] != copyFileOfTest {
		t.Fatalf("files left in the workspace: %v", files)
	}
}

func TestT4451TheCopyIsUnchangedAfterARefusal(t *testing.T) {
	g := newCertRig(t)
	writeCopy(t, b64PemA)
	g.sealOut, g.cli = "PEM-B", fails("", hubSentence+"\n")
	if got := CheckSealingCertificate(t0); got != CertNotConfirmed {
		t.Fatalf("outcome %v", got)
	}
	if c, _ := readCopy(t); c != b64PemA {
		t.Fatalf("copy %q", c)
	}
	warns := linesOf(g.logs, zapcore.WarnLevel, msgRefused)
	if len(warns) != 1 || logField(warns[0], "answer") != hubSentence {
		t.Fatalf("lines %v", g.logs.All())
	}
	if len(logHolding(g.logs, oldSetLogLine)) != 0 {
		t.Fatalf("the old line is back: %v", g.logs.All())
	}
	if len(g.logs.FilterLevelExact(zapcore.ErrorLevel).All()) != 0 {
		t.Fatalf("the runner logged the refusal as an error: %v", g.logs.All())
	}
}

func TestT4452AnOldCliAnswersFalseWithStatusZero(t *testing.T) {
	g := newCertRig(t)
	writeCopy(t, b64PemA)
	g.sealOut, g.cli = "PEM-B", ok("false\n")
	if got := CheckSealingCertificate(t0); got != CertNotConfirmed {
		t.Fatalf("outcome %v", got)
	}
	if c, _ := readCopy(t); c != b64PemA {
		t.Fatalf("copy %q", c)
	}
	warns := linesOf(g.logs, zapcore.WarnLevel, msgRefused)
	if len(warns) != 1 || logField(warns[0], "answer") != "false" {
		t.Fatalf("lines %v", g.logs.All())
	}
}

func TestT4453AnOldCliPrintsTheSentenceOnStandardOutput(t *testing.T) {
	g := newCertRig(t)
	writeCopy(t, b64PemA)
	g.sealOut, g.cli = "PEM-B", fails(hubSentence+"\n", "")
	if got := CheckSealingCertificate(t0); got != CertNotConfirmed {
		t.Fatalf("outcome %v", got)
	}
	if c, _ := readCopy(t); c != b64PemA {
		t.Fatalf("copy %q", c)
	}
	warns := linesOf(g.logs, zapcore.WarnLevel, msgRefused)
	if len(warns) != 1 || logField(warns[0], "answer") != hubSentence {
		t.Fatalf("lines %v", g.logs.All())
	}
}

func TestT4454OnlyStatusZeroAndTheWordTrueConfirm(t *testing.T) {
	cases := []struct {
		name    string
		answer  func() (runResult, error)
		confirm bool
	}{
		{"true with a line break and blanks", ok("true\n  \t\n"), true},
		{"True", ok("True"), false},
		{"true false", ok("true false"), false},
		{"nothing", ok(""), false},
		{"status 1 with true", fails("true", ""), false},
		{"timed out with true", func() (runResult, error) {
			return runResult{Stdout: "true", TimedOut: true, ExitCode: -1}, fmt.Errorf("command timed out")
		}, false},
		{"timed out without an error value", func() (runResult, error) {
			return runResult{Stdout: "true", TimedOut: true}, nil
		}, false},
		{"a non-zero code without an error value", func() (runResult, error) {
			return runResult{Stdout: "true", ExitCode: 2}, nil
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := newCertRig(t)
			g.sealOut, g.cli = "PEM-B", c.answer
			got := CheckSealingCertificate(t0)
			copyText, found := readCopy(t)
			if c.confirm {
				if got != CertConfirmed || !found || copyText != b64PemB {
					t.Fatalf("outcome %v copy %q %v", got, copyText, found)
				}
				return
			}
			if got != CertNotConfirmed || found {
				t.Fatalf("outcome %v, copy %q %v", got, copyText, found)
			}
		})
	}
}

func TestT4455AWarningIsWrittenOncePerChange(t *testing.T) {
	g := newCertRig(t)
	g.sealOut, g.cli = "PEM-B", fails("", hubSentence)
	for i := 0; i < 3; i++ {
		CheckSealingCertificate(t0.Add(time.Duration(i) * certCheckEvery))
	}
	if n := len(linesOf(g.logs, zapcore.WarnLevel, msgRefused)); n != 1 {
		t.Fatalf("after three refusals %d warnings", n)
	}
	if n := len(linesOf(g.logs, zapcore.DebugLevel, msgRefused)); n != 2 {
		t.Fatalf("after three refusals %d debug lines", n)
	}
	g.sealOut = "PEM-C"
	CheckSealingCertificate(t0.Add(3 * certCheckEvery))
	if n := len(linesOf(g.logs, zapcore.WarnLevel, msgRefused)); n != 2 {
		t.Fatalf("after a new certificate %d warnings", n)
	}
	g.cli = ok("true")
	CheckSealingCertificate(t0.Add(4 * certCheckEvery))
	if n := len(linesOf(g.logs, zapcore.WarnLevel, msgRefused)); n != 2 {
		t.Fatalf("after the confirmation %d warnings", n)
	}
	if n := len(linesOf(g.logs, zapcore.InfoLevel, msgConfirmed)); n != 1 {
		t.Fatalf("%d info lines", n)
	}
	if c, _ := readCopy(t); c != b64PemC {
		t.Fatalf("copy %q", c)
	}
}

func TestT4455bANewAnswerIsWarnedAgain(t *testing.T) {
	g := newCertRig(t)
	g.sealOut, g.cli = "PEM-B", ok("false")
	CheckSealingCertificate(t0)
	g.cli = fails("", hubSentence)
	CheckSealingCertificate(t0.Add(certCheckEvery))
	if n := len(linesOf(g.logs, zapcore.WarnLevel, msgRefused)); n != 2 {
		t.Fatalf("%d warnings", n)
	}
}

func TestT4455cARefusalAfterAConfirmationIsWarned(t *testing.T) {
	g := newCertRig(t)
	g.sealOut, g.cli = "PEM-B", ok("true")
	CheckSealingCertificate(t0)
	g.cli = ok("false")
	CheckSealingCertificate(t0.Add(certCheckEvery))
	if n := len(linesOf(g.logs, zapcore.WarnLevel, msgRefused)); n != 1 {
		t.Fatalf("%d warnings", n)
	}
	CheckSealingCertificate(t0.Add(2 * certCheckEvery))
	if n := len(linesOf(g.logs, zapcore.WarnLevel, msgRefused)); n != 1 {
		t.Fatalf("%d warnings after the same refusal again", n)
	}
}

func TestT4456TheCopyDoesNotDecideWhetherTheHubIsAsked(t *testing.T) {
	g := newCertRig(t)
	writeCopy(t, b64PemA)
	g.sealOut, g.cli = "PEM-A", ok("true")
	if got := CheckSealingCertificate(t0); got != CertConfirmed {
		t.Fatalf("outcome %v", got)
	}
	assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"), cmdOf(RearmCliApp, "devops", "setsecretcert", "--cert="+b64PemA))
	if n := len(g.logs.FilterLevelExact(zapcore.InfoLevel).All()); n != 0 {
		t.Fatalf("%d info lines for an unchanged certificate", n)
	}
	if n := len(linesOf(g.logs, zapcore.DebugLevel, msgConfirmed)); n != 1 {
		t.Fatalf("%d debug lines", n)
	}
	if c, _ := readCopy(t); c != b64PemA {
		t.Fatalf("copy %q", c)
	}

	g2 := newCertRig(t)
	writeCopy(t, b64PemA)
	g2.sealOut, g2.cli = "PEM-A", fails("", hubSentence)
	if got := CheckSealingCertificate(t0); got != CertNotConfirmed {
		t.Fatalf("outcome %v", got)
	}
	assertCommands(t, g2.r, cmdOf(KubesealApp, "--fetch-cert"), cmdOf(RearmCliApp, "devops", "setsecretcert", "--cert="+b64PemA))
	if n := len(linesOf(g2.logs, zapcore.WarnLevel, msgRefused)); n != 1 {
		t.Fatalf("%d warnings", n)
	}
	if c, _ := readCopy(t); c != b64PemA {
		t.Fatalf("copy %q", c)
	}
}

func TestT4457TheCheckIsDueAtStartAndEveryTenMinutes(t *testing.T) {
	g := newCertRig(t)
	g.sealOut, g.cli = "PEM-A", ok("true")
	if !SealingCertificateDue(t0) {
		t.Fatal("not due before the first check")
	}
	CheckSealingCertificate(t0)
	if SealingCertificateDue(t0.Add(9*time.Minute + 59*time.Second)) {
		t.Fatal("due after 9 minutes 59 seconds")
	}
	if !SealingCertificateDue(t0.Add(10 * time.Minute)) {
		t.Fatal("not due after 10 minutes")
	}
	g.r.reset()
	CheckSealingCertificateIfDue(t0.Add(5 * time.Minute))
	assertCommands(t, g.r)
	CheckSealingCertificateIfDue(t0.Add(10 * time.Minute))
	assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"), cmdOf(RearmCliApp, "devops", "setsecretcert", "--cert="+b64PemA))
	// The ten minutes run from the last check, not from the first.
	g.r.reset()
	CheckSealingCertificateIfDue(t0.Add(19 * time.Minute))
	assertCommands(t, g.r)
}

func TestT4458AFailedFetchAsksNobodyAndIsWarnedOnce(t *testing.T) {
	g := newCertRig(t)
	g.sealErr = true
	g.cli = ok("true")
	CheckSealingCertificate(t0)
	g.sealErr, g.sealOut = false, ""
	var outcomes []CertOutcome
	outcomes = append(outcomes, CheckSealingCertificate(t0.Add(certCheckEvery)))
	g.sealErr = true
	outcomes = append(outcomes, CheckSealingCertificate(t0.Add(2*certCheckEvery)))
	for _, o := range outcomes {
		if o != CertFetchFailed {
			t.Fatalf("outcomes %v", outcomes)
		}
	}
	if n := len(linesOf(g.logs, zapcore.WarnLevel, msgNotFetched)); n != 1 {
		t.Fatalf("%d warnings", n)
	}
	for _, c := range g.r.cmds {
		if c.Program == RearmCliApp {
			t.Fatalf("the hub was asked: %v", g.r.cmds)
		}
	}
	if _, found := readCopy(t); found {
		t.Fatal("a copy was written")
	}
	if n := len(g.logs.FilterLevelExact(zapcore.ErrorLevel).All()); n != 0 {
		t.Fatalf("error lines: %v", g.logs.All())
	}
}

func TestT4458bAFetchFailureAfterAConfirmationIsWarned(t *testing.T) {
	g := newCertRig(t)
	g.sealOut, g.cli = "PEM-A", ok("true")
	CheckSealingCertificate(t0)
	g.sealErr = true
	CheckSealingCertificate(t0.Add(certCheckEvery))
	if n := len(linesOf(g.logs, zapcore.WarnLevel, msgNotFetched)); n != 1 {
		t.Fatalf("%d warnings", n)
	}
	if c, _ := readCopy(t); c != b64PemA {
		t.Fatalf("copy %q", c)
	}
}

func TestT4459TheFingerprintIsTheHubs(t *testing.T) {
	if got := certFingerprint(encodeBase64([]byte(certA))); got != certAFinger {
		t.Fatalf("certificate A: %q", got)
	}
	if got := certFingerprint(b64PemA); got != "unreadable" {
		t.Fatalf("stand-in: %q", got)
	}
	if got := certFingerprint(""); got != "none" {
		t.Fatalf("empty: %q", got)
	}
	if got := certFingerprint("not base64 !"); got != "unreadable" {
		t.Fatalf("junk: %q", got)
	}
}

func TestTheAnswerIsTheFirstLineOfErrorOutputElseOutputAndIsBounded(t *testing.T) {
	if got := certAnswer(runResult{Stderr: "\n  first\nsecond\n", Stdout: "out"}); got != "first" {
		t.Fatalf("%q", got)
	}
	if got := certAnswer(runResult{Stdout: "\n\nout line\nmore"}); got != "out line" {
		t.Fatalf("%q", got)
	}
	if got := certAnswer(runResult{}); got != "" {
		t.Fatalf("%q", got)
	}
	if got := certAnswer(runResult{Stderr: strings.Repeat("x", 301)}); got != strings.Repeat("x", 300) {
		t.Fatalf("length %d", len(got))
	}
}

func TestTheRegistrationRunsWithDryRunSetAsToday(t *testing.T) {
	g := newCertRig(t)
	DryRun = true
	g.sealOut, g.cli = "PEM-A", ok("true")
	CheckSealingCertificate(t0)
	assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"), cmdOf(RearmCliApp, "devops", "setsecretcert", "--cert="+b64PemA))
}

func TestTheCopyIsWrittenWholeThroughATemporaryFile(t *testing.T) {
	g := newCertRig(t)
	writeCopy(t, "old text that is longer than the new one........")
	g.sealOut, g.cli = "PEM-A", ok("true")
	CheckSealingCertificate(t0)
	if c, _ := readCopy(t); c != b64PemA {
		t.Fatalf("copy %q", c)
	}
	if n := len(linesOf(g.logs, zapcore.InfoLevel, msgConfirmed)); n != 1 {
		t.Fatalf("%d info lines", n)
	}
	if logField(linesOf(g.logs, zapcore.InfoLevel, msgConfirmed)[0], "confirmed") != "unreadable" {
		t.Fatalf("lines %v", g.logs.All())
	}
}

func TestAFailedFetchedCommandIsNotLoggedByTheRunner(t *testing.T) {
	g := newCertRig(t)
	g.sealErr = true
	CheckSealingCertificate(t0)
	if n := len(g.logs.FilterLevelExact(zapcore.ErrorLevel).All()); n != 0 {
		t.Fatalf("%v", g.logs.All())
	}
}
