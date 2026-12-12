package cli

// Pins for NewPhaseError of deployfailure.go: which stream the detail is,
// that the output rule comes first, and the cut at 4096 bytes.

import (
	"errors"
	"strings"
	"testing"
)

func phaseDetail(t *testing.T, stdout, stderr string) string {
	t.Helper()
	err := NewPhaseError(PhaseHelmInstall, errors.New("exit status 1"), stdout, stderr)
	pe, ok := err.(*PhaseError)
	if !ok {
		t.Fatalf("%T", err)
	}
	if pe.Phase != PhaseHelmInstall || pe.Err == nil || pe.Error() != "exit status 1" {
		t.Fatalf("the phase error %+v", pe)
	}
	return pe.Detail
}

func TestThePhaseErrorHoldsTheShownStderrOrTheShownStdoutOfABlankStderr(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("MARKER-PF-1")
	NewSecret("  PADDED-8")
	if NewPhaseError("p", nil, "o", "e") != nil {
		t.Fatal("no error gave an error")
	}
	for _, c := range []struct{ stdout, stderr, want string }{
		{"out1", "err1", "err1"},
		{"out1", "  err1 \n", "err1"},
		{"out1", "", "out1"},
		{"out1", "e", "e"},
		{"out1", " e ", "e"},
		{"  out1\n", " \t\n ", "out1"},
		{"out1", "\n\n", "out1"},
		{"", "", ""},
		{"  ", "\n", ""},
		{"out MARKER-PF-1", "", "out [REDACTED]"},
		{"", "err MARKER-PF-1 password=abc1", "err [REDACTED] [REDACTED]"},
		{"out", "x MARKER-PF-1", "x [REDACTED]"},
		{"password=abc1 MARKER-PF-1", "  ", "[REDACTED] [REDACTED]"},
		{"o", "  PADDED-8", "[REDACTED]"},
		{"  PADDED-8", "", "[REDACTED]"},
	} {
		if got := phaseDetail(t, c.stdout, c.stderr); got != c.want {
			t.Fatalf("stdout %q stderr %q: %q, want %q", c.stdout, c.stderr, got, c.want)
		}
	}
}

func TestThePhaseErrorCutsAfterTheOutputRuleAtFourThousandAndNinetySixBytes(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("MARKER-CUT-SECRET")
	for _, n := range []int{4095, 4096} {
		if got := phaseDetail(t, "", letters(n)); got != letters(n) {
			t.Fatalf("%d bytes were changed", n)
		}
	}
	for _, n := range []int{4097, 4100, 9000} {
		if got := phaseDetail(t, "", letters(n)); got != letters(4096) {
			t.Fatalf("%d bytes gave %d: the first 4096 are kept", n, len(got))
		}
		if got := phaseDetail(t, letters(n), ""); got != letters(4096) {
			t.Fatalf("a stdout of %d bytes gave %d: the first 4096 are kept", n, len(got))
		}
	}
	// A secret that stands over the cut is masked first, so no half of it stays.
	got := phaseDetail(t, "", letters(4090)+"MARKER-CUT-SECRET")
	if got != letters(4090)+"[REDAC" {
		t.Fatalf("a secret over the cut: ...%q", got[4080:])
	}
	// Blanks inside the text at the cut are kept; only the ends of the whole are trimmed first.
	got = phaseDetail(t, "", letters(4090)+strings.Repeat(" ", 10)+letters(100))
	if len(got) != 4096 || !strings.HasSuffix(got, "      ") || strings.HasSuffix(got, "       ") {
		t.Fatalf("the cut through blanks: %d bytes ending %q", len(got), got[4086:])
	}
	got = phaseDetail(t, "", "  "+letters(5000)+"  ")
	if got != letters(4096) {
		t.Fatalf("a long text with blanks at both ends: %d bytes", len(got))
	}
}
