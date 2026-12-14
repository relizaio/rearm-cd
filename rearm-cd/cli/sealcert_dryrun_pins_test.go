package cli

// Pins of the sealing certificate check under DRY_RUN and of the shapes of
// text kubeseal prints (TPF-356, third mutation round). Under a dry run the
// check reads the controller's certificate (that runs), logs one line for the
// registration, sends nothing, writes nothing, and keeps its schedule. Every
// expected value is a literal or built by the test from the text it feeds.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
)

// certShapes are texts kubeseal could print for one certificate: the agent
// sends the bytes it was given, as base64, and never trims or rewrites them.
var certShapes = []struct{ name, out string }{
	{"as kubeseal prints it", certA},
	{"without the last line break", strings.TrimSuffix(certA, "\n")},
	{"with blank lines after it", certA + "\n\n\n"},
	{"with CRLF line ends", strings.ReplaceAll(certA, "\n", "\r\n")},
	{"followed by blanks and a tab", certA + "  \t\n"},
	{"after a comment with capitals, a tab and non-ASCII", "# CERT\tZertifikat \u00fc \u4e2d\n" + certA},
	{"after a comment with a byte that is no UTF-8", "# \xff\xfe broken\n" + certA},
	{"after twenty thousand bytes of comment", strings.Repeat("# Comment, 64 bytes long, as a line of kubeseal output......\n", 320) + certA},
}

const dryRunRegistrationLine = "DRY_RUN: would execute: tools/rearm devops setsecretcert --cert="

func base64Of(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }

func workspaceListing(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob("workspace/.[!.]*")
	if err != nil {
		t.Fatal(err)
	}
	all, err := filepath.Glob("workspace/*")
	if err != nil {
		t.Fatal(err)
	}
	return append(found, all...)
}

// A normal check offers the bytes kubeseal printed, whatever their shape, and
// keeps them as they were sent.
func TestTheCertificateIsOfferedAndKeptAsTheBytesKubesealPrinted(t *testing.T) {
	for _, s := range certShapes {
		t.Run(s.name, func(t *testing.T) {
			g := newCertRig(t)
			g.sealOut, g.cli = s.out, ok("true\n")
			if got := CheckSealingCertificate(t0); got != CertConfirmed {
				t.Fatalf("outcome %v", got)
			}
			sent := base64Of(s.out)
			assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"), cmdOf(RearmCliApp, "devops", "setsecretcert", "--cert="+sent))
			if got, found := readCopy(t); !found || got != sent {
				t.Fatalf("copy %v, %d bytes, want %d", found, len(got), len(sent))
			}
			line := onlyLine(t, g.logs, zapcore.InfoLevel, msgConfirmed)
			if got := fieldsOf(line); !reflect.DeepEqual(got, map[string]string{"certificate": certAFinger, "confirmed": "none"}) {
				t.Fatalf("fields %v", got)
			}
		})
	}
}

// Under a dry run the same texts give one line, with the registration as it
// would be made, and nothing else: no command, no copy, no other line.
func TestUnderDryRunTheCheckReadsTheCertificateAndLogsOneLineAndNothingElse(t *testing.T) {
	for _, s := range certShapes {
		t.Run(s.name, func(t *testing.T) {
			g := newCertRig(t)
			DryRun = true
			g.sealOut, g.cli = s.out, fails("", hubSentence)
			if got := CheckSealingCertificate(t0); got != CertDryRun {
				t.Fatalf("outcome %v", got)
			}
			assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"))
			all := g.logs.All()
			if len(all) != 1 || all[0].Level != zapcore.InfoLevel || all[0].Message != dryRunRegistrationLine+base64Of(s.out) {
				t.Fatalf("log lines %v", all)
			}
			if left := workspaceListing(t); len(left) != 0 {
				t.Fatalf("the workspace holds %v", left)
			}
		})
	}
}

// A dry run leaves a copy that is there as it is, whatever it holds: not
// removed, not emptied, not written, not replaced, no temporary file beside it.
func TestUnderDryRunACopyThatIsThereStaysAsItIs(t *testing.T) {
	cases := []struct{ name, copy string }{
		{"the same certificate", base64Of(certA)},
		{"another certificate", b64PemB},
		{"text with CRLF and non-ASCII", "A\r\nB \u00fc\t\r\n"},
		{"an empty file", ""},
		{"a long text", strings.Repeat("Zm9vYmFy", 4000)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := newCertRig(t)
			DryRun = true
			writeCopy(t, c.copy)
			longAgo := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
			if err := os.Chtimes(copyFileOfTest, longAgo, longAgo); err != nil {
				t.Fatal(err)
			}
			g.sealOut, g.cli = certA, ok("true")
			if got := CheckSealingCertificate(t0); got != CertDryRun {
				t.Fatalf("outcome %v", got)
			}
			if fi, err := os.Lstat(copyFileOfTest); err != nil || fi.Mode() != 0o644 || !fi.ModTime().Equal(longAgo) {
				t.Fatalf("the copy's mode or time changed: %v %v", fi, err)
			}
			if got := readFile(t, copyFileOfTest); got != c.copy {
				t.Fatalf("the copy was changed: %d bytes, was %d", len(got), len(c.copy))
			}
			if left := workspaceListing(t); !reflect.DeepEqual(left, []string{copyFileOfTest}) {
				t.Fatalf("the workspace holds %v", left)
			}
			assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"))
		})
	}
	t.Run("a link", func(t *testing.T) {
		g := newCertRig(t)
		DryRun = true
		if err := os.WriteFile("elsewhere.pem", []byte("kept"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../elsewhere.pem", copyFileOfTest); err != nil {
			t.Fatal(err)
		}
		g.sealOut, g.cli = certA, ok("true")
		CheckSealingCertificate(t0)
		if target, err := os.Readlink(copyFileOfTest); err != nil || target != "../elsewhere.pem" {
			t.Fatalf("the link is %q, %v", target, err)
		}
		if got := readFile(t, "elsewhere.pem"); got != "kept" {
			t.Fatalf("the target holds %q", got)
		}
	})
}

// The next check after a dry-run check is due ten minutes later: not a second
// earlier, and a pass in between does not check.
func TestAfterADryRunCheckTheNextOneIsDueTenMinutesLater(t *testing.T) {
	g := newCertRig(t)
	DryRun = true
	g.sealOut, g.cli = certA, ok("true")
	if !SealingCertificateDue(t0) {
		t.Fatal("a dry run is not due before its first check")
	}
	CheckSealingCertificate(t0)
	for _, c := range []struct {
		after time.Duration
		due   bool
	}{
		{0, false},
		{9*time.Minute + 59*time.Second, false},
		{10 * time.Minute, true},
		{10*time.Minute + time.Second, true},
		{3 * time.Hour, true},
	} {
		if got := SealingCertificateDue(t0.Add(c.after)); got != c.due {
			t.Fatalf("due %v after %v, want %v", got, c.after, c.due)
		}
	}
	g.r.reset()
	g.logs.TakeAll()
	CheckSealingCertificateIfDue(t0.Add(9*time.Minute + 59*time.Second))
	assertCommands(t, g.r)
	CheckSealingCertificateIfDue(t0.Add(10 * time.Minute))
	assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"))
	if n := len(g.logs.FilterMessageSnippet("DRY_RUN: would execute").All()); n != 1 {
		t.Fatalf("%d registration lines at the second check", n)
	}
	g.r.reset()
	CheckSealingCertificateIfDue(t0.Add(19 * time.Minute))
	assertCommands(t, g.r)
}

// A check that finds no certificate is a failed fetch, with DRY_RUN or not:
// the outcome of the failure, no registration, no DRY_RUN line, one warning,
// and then debug lines only.
func TestAFailedFetchIsAFailedFetchWithDryRunOrNot(t *testing.T) {
	for _, dry := range []bool{false, true} {
		for _, c := range []struct {
			name string
			set  func(g *certRig)
		}{
			{"kubeseal fails", func(g *certRig) { g.sealErr = true }},
			{"kubeseal prints blanks and a tab", func(g *certRig) { g.sealOut = " \r\n\t\n" }},
			{"kubeseal prints a line break", func(g *certRig) { g.sealOut = "\n" }},
			{"kubeseal prints nothing", func(g *certRig) { g.sealOut = "" }},
		} {
			t.Run(map[bool]string{false: "no dry run, ", true: "dry run, "}[dry]+c.name, func(t *testing.T) {
				g := newCertRig(t)
				DryRun = dry
				g.cli = ok("true")
				c.set(g)
				if got := CheckSealingCertificate(t0); got != CertFetchFailed {
					t.Fatalf("outcome %v", got)
				}
				assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"))
				if n := len(g.logs.FilterMessageSnippet("DRY_RUN").All()); n != 0 {
					t.Fatalf("%d DRY_RUN lines: %v", n, g.logs.All())
				}
				if n := len(linesOf(g.logs, zapcore.WarnLevel, msgNotFetched)); n != 1 {
					t.Fatalf("%d warnings: %v", n, g.logs.All())
				}
				CheckSealingCertificate(t0.Add(certCheckEvery))
				if n := len(linesOf(g.logs, zapcore.WarnLevel, msgNotFetched)); n != 1 {
					t.Fatalf("%d warnings after the second failure", n)
				}
				if n := len(linesOf(g.logs, zapcore.DebugLevel, msgNotFetched)); n != 1 {
					t.Fatalf("%d debug lines after the second failure", n)
				}
				if left := workspaceListing(t); len(left) != 0 {
					t.Fatalf("the workspace holds %v", left)
				}
			})
		}
	}
}

// The four outcomes are four values: the start stops on a failed fetch only,
// so a dry run that shared a value with it would stop the agent.
func TestTheFourOutcomesOfACheckAreFourDifferentValues(t *testing.T) {
	seen := map[CertOutcome]string{}
	for name, o := range map[string]CertOutcome{"confirmed": CertConfirmed, "not confirmed": CertNotConfirmed, "fetch failed": CertFetchFailed, "dry run": CertDryRun} {
		if other, dup := seen[o]; dup {
			t.Fatalf("%s and %s are the same value %d", name, other, o)
		}
		seen[o] = name
	}
}

// What a dry-run check remembers keeps the next lines honest: a fetch that
// fails after it is warned (it is a change), one that fails after a failure
// is not, and the first refusal of a check that is no dry run is warned.
func TestWhatADryRunCheckRemembersIsNeitherAFailureNorARefusalNorAConfirmation(t *testing.T) {
	t.Run("a failed fetch after a dry run is warned again", func(t *testing.T) {
		g := newCertRig(t)
		DryRun = true
		g.sealErr, g.cli = true, ok("true")
		CheckSealingCertificate(t0)
		g.sealErr, g.sealOut = false, certA
		if got := CheckSealingCertificate(t0.Add(certCheckEvery)); got != CertDryRun {
			t.Fatalf("outcome %v", got)
		}
		g.sealErr = true
		CheckSealingCertificate(t0.Add(2 * certCheckEvery))
		if n := len(linesOf(g.logs, zapcore.WarnLevel, msgNotFetched)); n != 2 {
			t.Fatalf("%d warnings: %v", n, g.logs.All())
		}
	})
	for name, answer := range map[string]func() (runResult, error){
		"with the hub's sentence": fails("", hubSentence),
		"with no answer at all":   ok(""),
		"with the word false":     ok("false"),
	} {
		t.Run("the first refusal after a dry run is warned "+name, func(t *testing.T) {
			g := newCertRig(t)
			DryRun = true
			g.sealOut, g.cli = certA, ok("true")
			CheckSealingCertificate(t0)
			DryRun = false
			g.cli = answer
			if got := CheckSealingCertificate(t0.Add(certCheckEvery)); got != CertNotConfirmed {
				t.Fatalf("outcome %v", got)
			}
			if n := len(linesOf(g.logs, zapcore.WarnLevel, msgRefused)); n != 1 {
				t.Fatalf("%d warnings: %v", n, g.logs.All())
			}
		})
	}
	t.Run("the first confirmation after a dry run writes the copy and says so", func(t *testing.T) {
		g := newCertRig(t)
		DryRun = true
		g.sealOut, g.cli = certA, ok("true")
		CheckSealingCertificate(t0)
		DryRun = false
		if got := CheckSealingCertificate(t0.Add(certCheckEvery)); got != CertConfirmed {
			t.Fatalf("outcome %v", got)
		}
		onlyLine(t, g.logs, zapcore.InfoLevel, msgConfirmed)
		if got := readFile(t, copyFileOfTest); got != base64Of(certA) {
			t.Fatalf("copy %d bytes", len(got))
		}
	})
}

// The agent does not judge a certificate: one that is not yet valid or has
// expired is offered like any other, and has the fingerprint of its bytes. The
// hub decides.
func TestACertificateThatIsExpiredOrNotYetValidIsOfferedAllTheSame(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name        string
		from, until time.Time
	}{
		{"expired", now.Add(-48 * time.Hour), now.Add(-24 * time.Hour)},
		{"not yet valid", now.Add(24 * time.Hour), now.Add(48 * time.Hour)},
		{"valid", now.Add(-24 * time.Hour), now.Add(24 * time.Hour)},
	} {
		t.Run(c.name, func(t *testing.T) {
			key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			tpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "Sealed-Secrets-Key"}, NotBefore: c.from, NotAfter: c.until}
			der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
			if err != nil {
				t.Fatal(err)
			}
			text := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
			sum := sha256.Sum256(der)
			g := newCertRig(t)
			g.sealOut, g.cli = text, ok("true")
			if got := CheckSealingCertificate(t0); got != CertConfirmed {
				t.Fatalf("outcome %v", got)
			}
			assertCommands(t, g.r, cmdOf(KubesealApp, "--fetch-cert"), cmdOf(RearmCliApp, "devops", "setsecretcert", "--cert="+base64Of(text)))
			line := onlyLine(t, g.logs, zapcore.InfoLevel, msgConfirmed)
			if got := logField(line, "certificate"); got != hex.EncodeToString(sum[:])[:16] {
				t.Fatalf("fingerprint %q", got)
			}
		})
	}
}
