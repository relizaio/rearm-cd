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

// Pins of the sealing certificate check: each condition of a fetch and of a
// confirmation on its own, the schedule after every outcome, the fields of
// every log line, and a copy that cannot be written. They use the rig of
// sealcert_test.go; expected values are literals.

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fieldsOf is every field of a log line, as text.
func fieldsOf(e observer.LoggedEntry) map[string]string {
	out := map[string]string{}
	for k := range e.ContextMap() {
		out[k] = logField(e, k)
	}
	return out
}

func onlyLine(t *testing.T, logs *observer.ObservedLogs, level zapcore.Level, message string) observer.LoggedEntry {
	t.Helper()
	lines := linesOf(logs, level, message)
	if len(lines) != 1 {
		t.Fatalf("%d lines %q at %v: %v", len(lines), message, level, logs.All())
	}
	return lines[0]
}

func b64CertA() string { return encodeBase64([]byte(certA)) }

// sealingCertificateJustChecked makes the check at the head of a pass not due
// for one test, whatever an earlier test left: a recorded pass then runs the
// commands of its export only, in any test order.
func sealingCertificateJustChecked(t *testing.T) {
	t.Helper()
	orig := sealedCertState
	sealedCertState = certCheckState{checked: true, lastAt: time.Now(), lastOutcome: CertConfirmed}
	t.Cleanup(func() { sealedCertState = orig })
}

// ForgetSealingCertificateChecks makes the next pass the first check of the
// process, for one test.
func ForgetSealingCertificateChecks(t *testing.T) {
	t.Helper()
	orig := sealedCertState
	sealedCertState = certCheckState{}
	t.Cleanup(func() { sealedCertState = orig })
}

// A fetch counts only when kubeseal ended well, in time and printed
// something: each condition is checked on its own. Nothing is sent to the hub
// and the copy is untouched.
func TestAFetchCountsOnlyWhenKubesealEndedWellInTimeAndPrintedSomething(t *testing.T) {
	cases := []struct {
		name string
		seal func() (runResult, error)
	}{
		{"status 1 with a certificate printed", func() (runResult, error) { return failWith("PEM-X", "no controller") }},
		{"an error value with status 0 and a certificate printed", func() (runResult, error) {
			return runResult{Stdout: "PEM-X"}, errors.New("broken pipe")
		}},
		{"timed out without an error value", func() (runResult, error) {
			return runResult{Stdout: "PEM-X", TimedOut: true}, nil
		}},
		{"only blanks and line breaks", func() (runResult, error) { return runResult{Stdout: " \n\t\n"}, nil }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := newCertRig(t)
			writeCopy(t, b64PemA)
			g.cli = ok("true")
			g.r.answer = func(cmd command, _ int) (runResult, error) {
				if cmd.program == KubesealApp {
					return c.seal()
				}
				return g.cli()
			}
			if got := CheckSealingCertificate(t0); got != CertFetchFailed {
				t.Fatalf("outcome %v", got)
			}
			assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"))
			if copyText, _ := readCopy(t); copyText != b64PemA {
				t.Fatalf("copy %q", copyText)
			}
			if n := len(linesOf(g.logs, zapcore.WarnLevel, msgNotFetched)); n != 1 {
				t.Fatalf("%d warnings: %v", n, g.logs.All())
			}
		})
	}
}

// An error value alone is not a confirmation, even with status 0 and the
// word true: the runner never gives that today, but the reading does not lean
// on it.
func TestAnErrorValueAloneRefusesTheConfirmation(t *testing.T) {
	g := newCertRig(t)
	g.sealOut = "PEM-B"
	g.cli = func() (runResult, error) { return runResult{Stdout: "true"}, errors.New("connection reset") }
	if got := CheckSealingCertificate(t0); got != CertNotConfirmed {
		t.Fatalf("outcome %v", got)
	}
	if _, found := readCopy(t); found {
		t.Fatal("a copy was written")
	}
}

// After each outcome the next check is due ten minutes after that check: not
// at 9 minutes 59 seconds, at 10 minutes. A check that went wrong does not
// make every pass check again.
func TestTheNextCheckIsDueTenMinutesAfterACheckOfEveryOutcome(t *testing.T) {
	cases := []struct {
		name string
		set  func(g *certRig)
		want CertOutcome
	}{
		{"confirmed", func(g *certRig) { g.sealOut, g.cli = "PEM-A", ok("true") }, CertConfirmed},
		{"not confirmed", func(g *certRig) { g.sealOut, g.cli = "PEM-A", fails("", hubSentence) }, CertNotConfirmed},
		{"fetch failed", func(g *certRig) { g.sealErr, g.cli = true, ok("true") }, CertFetchFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := newCertRig(t)
			c.set(g)
			// The schedule runs from the latest check, so a first check
			// at t0 and the one under test at t1.
			CheckSealingCertificate(t0)
			t1 := t0.Add(25 * time.Minute)
			if got := CheckSealingCertificate(t1); got != c.want {
				t.Fatalf("outcome %v", got)
			}
			if SealingCertificateDue(t1.Add(9*time.Minute + 59*time.Second)) {
				t.Fatal("due after 9 minutes 59 seconds")
			}
			if !SealingCertificateDue(t1.Add(10 * time.Minute)) {
				t.Fatal("not due after 10 minutes")
			}
			g.r.reset()
			CheckSealingCertificateIfDue(t1.Add(time.Minute))
			assertCommands(t, g.r)
		})
	}
}

// A refusal right after a confirmation is warned even when the CLI printed
// nothing at all: the outcome changed, the answer did not.
func TestARefusalWithNoAnswerAfterAConfirmationIsWarned(t *testing.T) {
	g := newCertRig(t)
	g.sealOut, g.cli = "PEM-B", ok("true")
	CheckSealingCertificate(t0)
	g.cli = ok("")
	if got := CheckSealingCertificate(t0.Add(certCheckEvery)); got != CertNotConfirmed {
		t.Fatalf("outcome %v", got)
	}
	warn := onlyLine(t, g.logs, zapcore.WarnLevel, msgRefused)
	if logField(warn, "answer") != "" {
		t.Fatalf("answer %q", logField(warn, "answer"))
	}
}

// Every field of every line: certificate is the fingerprint of the fetched
// certificate, confirmed the fingerprint of the copy before the check, answer
// the CLI's line. Certificate A against a stand-in makes the two differ.
func TestEveryLineCarriesTheFingerprintsOfTheFetchedCertificateAndOfTheCopy(t *testing.T) {
	t.Run("refused, warned", func(t *testing.T) {
		g := newCertRig(t)
		writeCopy(t, b64CertA())
		g.sealOut, g.cli = "PEM-B", fails("", hubSentence)
		CheckSealingCertificate(t0)
		want := map[string]string{"certificate": "unreadable", "confirmed": certAFinger, "answer": hubSentence}
		if got := fieldsOf(onlyLine(t, g.logs, zapcore.WarnLevel, msgRefused)); !reflect.DeepEqual(got, want) {
			t.Fatalf("fields %v", got)
		}
		CheckSealingCertificate(t0.Add(certCheckEvery))
		if got := fieldsOf(onlyLine(t, g.logs, zapcore.DebugLevel, msgRefused)); !reflect.DeepEqual(got, want) {
			t.Fatalf("debug fields %v", got)
		}
	})
	t.Run("refused, the fetched one is certificate A", func(t *testing.T) {
		g := newCertRig(t)
		writeCopy(t, b64PemA)
		g.sealOut, g.cli = certA, fails("", hubSentence)
		CheckSealingCertificate(t0)
		want := map[string]string{"certificate": certAFinger, "confirmed": "unreadable", "answer": hubSentence}
		if got := fieldsOf(onlyLine(t, g.logs, zapcore.WarnLevel, msgRefused)); !reflect.DeepEqual(got, want) {
			t.Fatalf("fields %v", got)
		}
	})
	t.Run("confirmed, written", func(t *testing.T) {
		g := newCertRig(t)
		writeCopy(t, b64PemA)
		g.sealOut, g.cli = certA, ok("true")
		CheckSealingCertificate(t0)
		want := map[string]string{"certificate": certAFinger, "confirmed": "unreadable"}
		if got := fieldsOf(onlyLine(t, g.logs, zapcore.InfoLevel, msgConfirmed)); !reflect.DeepEqual(got, want) {
			t.Fatalf("fields %v", got)
		}
		if copyText, _ := readCopy(t); copyText != b64CertA() {
			t.Fatalf("copy %q", copyText)
		}
	})
	t.Run("confirmed, the copy held it", func(t *testing.T) {
		g := newCertRig(t)
		writeCopy(t, b64CertA())
		g.sealOut, g.cli = certA, ok("true")
		CheckSealingCertificate(t0)
		want := map[string]string{"certificate": certAFinger, "confirmed": certAFinger}
		if got := fieldsOf(onlyLine(t, g.logs, zapcore.DebugLevel, msgConfirmed)); !reflect.DeepEqual(got, want) {
			t.Fatalf("fields %v", got)
		}
	})
}

// A copy that cannot be written is logged as an error and leaves no
// temporary file; the hub's confirmation still stands.
func TestACopyThatCannotBeWrittenLeavesNoTemporaryFile(t *testing.T) {
	g := newCertRig(t)
	// A directory where the copy should be: the rename onto it fails.
	if err := os.MkdirAll(filepath.Join(copyFileOfTest, "held"), 0o755); err != nil {
		t.Fatal(err)
	}
	g.sealOut, g.cli = "PEM-A", ok("true")
	if got := CheckSealingCertificate(t0); got != CertConfirmed {
		t.Fatalf("outcome %v", got)
	}
	if n := len(g.logs.FilterLevelExact(zapcore.ErrorLevel).All()); n != 1 {
		t.Fatalf("%d error lines: %v", n, g.logs.All())
	}
	files, _ := filepath.Glob("workspace/*")
	if !reflect.DeepEqual(files, []string{copyFileOfTest}) {
		t.Fatalf("files in the workspace: %v", files)
	}
	hidden, _ := filepath.Glob("workspace/.sealedCert-*")
	if len(hidden) != 0 {
		t.Fatalf("temporary files left: %v", hidden)
	}
}

// The copy is readable by others, as the file the agent wrote before.
func TestTheCopyIsWrittenWithModeSixFourFour(t *testing.T) {
	g := newCertRig(t)
	g.sealOut, g.cli = "PEM-A", ok("true")
	CheckSealingCertificate(t0)
	info, err := os.Stat(copyFileOfTest)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
}

// The answer goes through the output rule, and its bound counts characters,
// not bytes.
func TestTheAnswerGoesThroughTheOutputRuleAndIsBoundedInCharacters(t *testing.T) {
	if got := certAnswer(runResult{Stderr: "Error: token=abc123 was refused"}); got != "Error: [REDACTED] was refused" {
		t.Fatalf("%q", got)
	}
	long := strings.Repeat("é", 301)
	if got := certAnswer(runResult{Stderr: long}); got != strings.Repeat("é", 300) {
		t.Fatalf("%d characters", len([]rune(got)))
	}
	if got := certAnswer(runResult{Stderr: strings.Repeat("x", 300)}); got != strings.Repeat("x", 300) {
		t.Fatalf("length %d", len(got))
	}
}

// Only a readable certificate under the label CERTIFICATE has a fingerprint;
// blanks alone are no text.
func TestOnlyAReadableCertificateBlockHasAFingerprint(t *testing.T) {
	relabelled := strings.ReplaceAll(certA, "CERTIFICATE", "PUBLIC KEY")
	if got := certFingerprint(encodeBase64([]byte(relabelled))); got != "unreadable" {
		t.Fatalf("relabelled: %q", got)
	}
	junk := "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"
	if got := certFingerprint(encodeBase64([]byte(junk))); got != "unreadable" {
		t.Fatalf("junk block: %q", got)
	}
	if got := certFingerprint(" \n\t"); got != "none" {
		t.Fatalf("blanks: %q", got)
	}
}
