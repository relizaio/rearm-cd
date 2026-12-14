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

// The sealing certificate: the agent reads the certificate of the cluster's
// Sealed Secrets controller and offers it to the hub. It records a certificate
// in its copy (workspace/sealedCert.pem) only when the hub confirmed it. A
// refusal is an ordinary state after the controller renewed its key, so it is
// shown once and the agent keeps running.

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// certCheckEvery is the time between two checks of the sealing certificate.
const certCheckEvery = 10 * time.Minute

// sealedCertPath is the agent's record of the last certificate the hub confirmed.
const sealedCertPath = "workspace/sealedCert.pem"

// answerChars is the most the agent shows of the hub's or the CLI's answer.
const answerChars = 300

const (
	fingerprintChars      = 16
	fingerprintNone       = "none"
	fingerprintUnreadable = "unreadable"
)

// CertOutcome is the result of one check of the sealing certificate.
type CertOutcome int

const (
	// CertConfirmed: the hub answered that it holds this certificate.
	CertConfirmed CertOutcome = iota
	// CertNotConfirmed: the hub did not store it, or did not answer.
	CertNotConfirmed
	// CertFetchFailed: the controller gave no certificate; the hub was not asked.
	CertFetchFailed
	// CertDryRun: DRY_RUN is set; the certificate was read, nothing was sent
	// to the hub and nothing was written.
	CertDryRun
)

// certCheckState is what the checks remember of each other, for the schedule
// and for the choice of a log level.
type certCheckState struct {
	checked     bool
	lastAt      time.Time
	lastOutcome CertOutcome
	lastCert    string
	lastAnswer  string
}

var sealedCertState certCheckState

// SealingCertificateDue is true before the first check, then once
// certCheckEvery has passed since the last one.
func SealingCertificateDue(now time.Time) bool {
	return !sealedCertState.checked || now.Sub(sealedCertState.lastAt) >= certCheckEvery
}

// CheckSealingCertificateIfDue is what a pass calls: a check when one is due,
// else nothing.
func CheckSealingCertificateIfDue(now time.Time) {
	if SealingCertificateDue(now) {
		CheckSealingCertificate(now)
	}
}

// CheckSealingCertificate is one check: the controller's certificate is
// fetched and offered to the hub, whatever the copy says, and the copy is
// written only for a certificate the hub confirmed.
func CheckSealingCertificate(now time.Time) CertOutcome {
	prev := sealedCertState
	cert, fetched := fetchSealingCertificate()
	if !fetched {
		sealedCertState = certCheckState{checked: true, lastAt: now, lastOutcome: CertFetchFailed, lastCert: prev.lastCert, lastAnswer: prev.lastAnswer}
		if !prev.checked || prev.lastOutcome != CertFetchFailed {
			sugar.Warn("sealing certificate could not be fetched")
		} else {
			sugar.Debug("sealing certificate could not be fetched")
		}
		return CertFetchFailed
	}

	existing, readErr := os.ReadFile(sealedCertPath)
	held := fingerprintNone
	if readErr == nil && len(existing) > 0 {
		held = certFingerprint(string(existing))
	}
	fp := certFingerprint(cert)

	if DryRun {
		// The fetch is a read and ran. The registration goes through
		// runMutating: one DRY_RUN line, no command, and no copy written.
		_, _ = runMutating(newCommand(RearmCliApp, "devops", "setsecretcert").opt("--cert", cert).quiet().build())
		sealedCertState = certCheckState{checked: true, lastAt: now, lastOutcome: CertDryRun, lastCert: cert}
		return CertDryRun
	}

	res, err := run(newCommand(RearmCliApp, "devops", "setsecretcert").opt("--cert", cert).quiet().build())
	if hubConfirmed(res, err) {
		written := readErr != nil || string(existing) != cert
		if written {
			if werr := writeSealedCertCopy(cert); werr != nil {
				sugar.Error("could not write the sealing certificate copy: ", werr)
			}
			sugar.Infow("sealing certificate confirmed by the hub", "certificate", fp, "confirmed", held)
		} else {
			sugar.Debugw("sealing certificate confirmed by the hub", "certificate", fp, "confirmed", held)
		}
		sealedCertState = certCheckState{checked: true, lastAt: now, lastOutcome: CertConfirmed, lastCert: cert}
		return CertConfirmed
	}

	answer := certAnswer(res)
	changed := !prev.checked || prev.lastOutcome != CertNotConfirmed || prev.lastCert != cert || prev.lastAnswer != answer
	if changed {
		sugar.Warnw("sealing certificate not confirmed by the hub", "certificate", fp, "confirmed", held, "answer", answer)
	} else {
		sugar.Debugw("sealing certificate not confirmed by the hub", "certificate", fp, "confirmed", held, "answer", answer)
	}
	sealedCertState = certCheckState{checked: true, lastAt: now, lastOutcome: CertNotConfirmed, lastCert: cert, lastAnswer: answer}
	return CertNotConfirmed
}

// fetchSealingCertificate reads the controller's certificate, base64 of its
// PEM text as the hub takes it. A failed command or an empty answer is no
// certificate.
func fetchSealingCertificate() (string, bool) {
	res, err := run(newCommand(KubesealApp, "--fetch-cert").quiet().build())
	if err != nil || res.TimedOut || strings.TrimSpace(res.Stdout) == "" {
		return "", false
	}
	return encodeBase64([]byte(res.Stdout)), true
}

// hubConfirmed is true exactly when the CLI ended with status 0, did not time
// out and printed the word true. This reading is right for every CLI version:
// an old CLI answers a refusal with status 0 and false, a new one with status 1.
func hubConfirmed(res runResult, err error) bool {
	return err == nil && !res.TimedOut && res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == "true"
}

// certAnswer is the first non-empty line of the CLI's standard error, else of
// its standard output, through the output rule, at most answerChars long.
func certAnswer(res runResult) string {
	for _, text := range []string{res.Stderr, res.Stdout} {
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			line = shown(line)
			if r := []rune(line); len(r) > answerChars {
				line = string(r[:answerChars])
			}
			return line
		}
	}
	return ""
}

// certFingerprint is what a log line carries in place of a certificate, the
// same as the hub writes: the first 16 characters of the lower-case hex
// SHA-256 of the DER bytes; unreadable for a text that is no certificate; none
// for no text. The text is base64 of a PEM text, as the agent sends it.
func certFingerprint(text string) string {
	if strings.TrimSpace(text) == "" {
		return fingerprintNone
	}
	decoded := decodeBase64Text(text)
	block, _ := pem.Decode([]byte(decoded))
	if block == nil || block.Type != "CERTIFICATE" {
		return fingerprintUnreadable
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return fingerprintUnreadable
	}
	sum := sha256.Sum256(block.Bytes)
	return hex.EncodeToString(sum[:])[:fingerprintChars]
}

// writeSealedCertCopy writes the copy whole: a temporary file in the
// workspace, then a rename.
func writeSealedCertCopy(cert string) error {
	tmp, err := os.CreateTemp(filepath.Dir(sealedCertPath), ".sealedCert-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.WriteString(cert)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, 0o644)
	}
	if werr == nil {
		werr = os.Rename(name, sealedCertPath)
	}
	if werr != nil {
		os.Remove(name)
	}
	return werr
}
