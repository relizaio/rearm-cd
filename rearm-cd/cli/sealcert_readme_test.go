package cli

// The README's section on the sealing certificate (TPF-356, third mutation
// round): each claim of it is tied to what the code does, so a number, a word
// or a name that changes in one place and not in the other fails here.

import (
	"strings"
	"testing"
	"time"
)

// sealingSection is the README's section "The sealing certificate".
func sealingSection(t *testing.T) string {
	t.Helper()
	readme := readmeOrSkip(t)
	_, rest, found := strings.Cut(readme, "\n## The sealing certificate\n")
	if !found {
		t.Fatal("the README has no section The sealing certificate")
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	return section
}

func TestTheReadmeSaysWhenTheCertificateIsCheckedAsTheCodeDoes(t *testing.T) {
	section := sealingSection(t)
	if certCheckEvery != 10*time.Minute {
		t.Fatalf("the interval is %v", certCheckEvery)
	}
	for _, want := range []string{
		"reads that certificate from the controller when it starts and every ten minutes, and sends it to ReARM.",
		"Within ten minutes ReARM CD logs `" + msgConfirmed + "`.",
		"logs `" + msgRefused + "` once and keeps working.",
		"`" + sealedCertPath + "` holds the last certificate ReARM confirmed to this agent.",
		"you may see the line `" + msgRefused + "` once after the upgrade.",
		"This version asks ReARM at every check,",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the section lacks %q", want)
		}
	}
}

func TestTheReadmeSaysWhatTheCheckDoesUnderDryRun(t *testing.T) {
	section := sealingSection(t)
	want := "Under `DRY_RUN=true` the check reads the controller's certificate but sends nothing to ReARM and writes no `sealedCert.pem`; it logs one `DRY_RUN: would execute` line for the registration."
	paragraphs := strings.Split(section, "\n\n")
	n := 0
	for _, p := range paragraphs {
		if strings.TrimSpace(p) == want {
			n++
		}
	}
	if n != 1 {
		t.Errorf("the section holds the sentence about a dry run %d times, want once", n)
	}
	if !strings.HasPrefix(dryRunRegistrationLine, "DRY_RUN: would execute") {
		t.Errorf("the line the check logs is %q", dryRunRegistrationLine)
	}
	if !strings.HasSuffix(sealedCertPath, "/sealedCert.pem") {
		t.Errorf("the copy is %q", sealedCertPath)
	}
	readme := readmeOrSkip(t)
	if !strings.Contains(readme, "no chart report, no failure or refusal report (one line `DRY_RUN: would report` gives the count), no certificate registration.") {
		t.Error("the dry run section does not say that no certificate registration is made")
	}
}
