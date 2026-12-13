package cli

import (
	"os"
	"strings"
	"testing"
)

// readmeOrSkip reads the repository's README.md. The agent image is built from the rearm-cd/
// directory alone (CI's build context, where `go test ./...` runs), and the README is not in it:
// there the README tests skip instead of failing the image build (TPF-364 F-3). They run in a
// full checkout.
func readmeOrSkip(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../README.md")
	if os.IsNotExist(err) {
		t.Skip("README.md is outside the build context of the agent image; the test runs in a full checkout")
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestTheReadmesRestoreCommandKeepsEveryByteOfThePassword pins review item F-1 of TPF-364:
// the README's decrypt command takes its password from a variable, and the line that fills
// the variable must not stop at (and drop) a line break at the end of the configured value.
func TestTheReadmesRestoreCommandKeepsEveryByteOfThePassword(t *testing.T) {
	readme := readmeOrSkip(t)
	if !strings.Contains(readme, "-pass env:BACKUP_PASSWORD") {
		t.Fatal("the README no longer decrypts with -pass env:BACKUP_PASSWORD")
	}
	for _, line := range strings.Split(readme, "\n") {
		if strings.Contains(line, "read -r") && strings.Contains(line, "BACKUP_PASSWORD") &&
			!strings.Contains(line, "-d ''") {
			t.Errorf("the README fills BACKUP_PASSWORD with a read that drops a final line break: %q", line)
		}
	}
	if !strings.Contains(readme, "cat; stty echo; printf x)") ||
		!strings.Contains(readme, "BACKUP_PASSWORD=${BACKUP_PASSWORD%x}") {
		t.Error("the README has no way to fill BACKUP_PASSWORD that keeps every byte of the password")
	}
}

// TestTheReadmesTypedRestoreWayCanBeEndedAtATerminal pins review item F-2 of TPF-364: a live
// (not commented) line that fills BACKUP_PASSWORD with `read -d ''` never ends at a terminal,
// because the read puts the terminal in non-canonical mode and Ctrl-D becomes an ordinary byte.
// The typed way must read in canonical mode (`cat`), where Ctrl-D ends the input.
func TestTheReadmesTypedRestoreWayCanBeEndedAtATerminal(t *testing.T) {
	readme := readmeOrSkip(t)
	for _, line := range strings.Split(readme, "\n") {
		if strings.Contains(line, "-d ''") && strings.Contains(line, "BACKUP_PASSWORD") &&
			!strings.HasPrefix(strings.TrimSpace(line), "#") {
			t.Errorf("the README's typed way is a read -d '' that Ctrl-D cannot end at a terminal: %q", line)
		}
	}
	if !strings.Contains(readme, "stty -echo; cat; stty echo; printf x)") {
		t.Error("the README's typed way is not `cat` with the echo off")
	}
}

// TestTheReadmesTypedRestoreWayGivesTheEchoBackWhenBrokenOff pins review item F-4 of TPF-364:
// a line that switches the echo off must restore it when the operator breaks off with Ctrl-C,
// otherwise the terminal stays blind (the old `stty -echo; ...; stty echo` was dropped by the
// shell on Ctrl-C before its last command ran).
func TestTheReadmesTypedRestoreWayGivesTheEchoBackWhenBrokenOff(t *testing.T) {
	readme := readmeOrSkip(t)
	found := false
	for _, line := range strings.Split(readme, "\n") {
		if !strings.Contains(line, "stty -echo") || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		found = true
		trap := strings.Index(line, "trap 'stty echo")
		off := strings.Index(line, "stty -echo")
		if trap < 0 || !strings.Contains(line[trap:], "INT") || trap > off {
			t.Errorf("the README switches the echo off without restoring it on Ctrl-C first: %q", line)
		}
	}
	if !found {
		t.Error("the README has no typed restore way that switches the echo off")
	}
}
