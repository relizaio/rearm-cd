package cli

import (
	"os"
	"strings"
	"testing"
)

// TestTheReadmesRestoreCommandKeepsEveryByteOfThePassword pins review item F-1 of TPF-364:
// the README's decrypt command takes its password from a variable, and the line that fills
// the variable must not stop at (and drop) a line break at the end of the configured value.
func TestTheReadmesRestoreCommandKeepsEveryByteOfThePassword(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(raw)
	if !strings.Contains(readme, "-pass env:BACKUP_PASSWORD") {
		t.Fatal("the README no longer decrypts with -pass env:BACKUP_PASSWORD")
	}
	for _, line := range strings.Split(readme, "\n") {
		if strings.Contains(line, "read -r") && strings.Contains(line, "BACKUP_PASSWORD") &&
			!strings.Contains(line, "-d ''") {
			t.Errorf("the README fills BACKUP_PASSWORD with a read that drops a final line break: %q", line)
		}
	}
	if !strings.Contains(readme, "IFS= read -r -s -d '' BACKUP_PASSWORD") {
		t.Error("the README has no read that keeps every byte of the password")
	}
}
