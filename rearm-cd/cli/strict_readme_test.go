package cli

// TPF-383 (child 1): the README section on strict image mode names the lines
// the code logs and the texts the instance page shows, stands after Debug
// Logging, and holds neither of the two statements the design withdrew. The
// README is outside the image's build context; the test skips there.

import (
	"strings"
	"testing"
)

func TestTheStrictImageModeSectionOfTheReadmeMatchesTheCode(t *testing.T) {
	readme := readmeOrSkip(t)
	section := readmeSection(t, "Strict image mode")
	debug := strings.Index(readme, "\n## Debug Logging\n")
	strict := strings.Index(readme, "\n## Strict image mode\n")
	failed := strings.Index(readme, "\n## Failed writes and where credentials go\n")
	if !(debug < strict && strict < failed) {
		t.Errorf("the section does not stand between Debug Logging and Failed writes: %d %d %d", debug, strict, failed)
	}
	joined := strings.Join(strings.Fields(section), " ")
	for _, want := range []string{
		"`image check refused`",
		"`strict image mode is kept on for the own release`",
		"`strict image mode is on`",
		"`" + cannotStartMessage + "`, reason `" + strictImagesError + "`",
		"`" + checkPlugin + "`",
		"\"could not check\"",
		"NOT_IN_OBOM, NO_DIGEST_IN_REFERENCE, DIGEST_MISMATCH",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("the section does not hold %s", want)
		}
	}
	for _, reason := range []string{"NOT_IN_OBOM", "NO_DIGEST_IN_REFERENCE", "DIGEST_MISMATCH"} {
		if !knownCheckReasons[reason] {
			t.Errorf("%s is no reason of the code", reason)
		}
	}
	if !strings.Contains(checkNotRunMessage, "could not check") {
		t.Error("the message of a check that did not run does not say could not check")
	}
	for _, withdrawn := range []string{"can never turn", "never turn it off", "only a helm upgrade", "only way"} {
		if strings.Contains(strings.ToLower(joined), withdrawn) {
			t.Errorf("the section says %q", withdrawn)
		}
	}
}
