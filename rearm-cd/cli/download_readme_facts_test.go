package cli

import (
	"fmt"
	"strings"
	"testing"
)

// The README of the download (section "How a chart is downloaded" and the row CHART_ARCHIVE of the
// rule table) says what the code does. The first test of the section (TestTheReadmeSaysHowAChartIsDownloaded)
// looks for a few words anywhere in the section; these look for every statement of it, and the
// numbers are the ones of the code, so that a limit that is changed in the code or in the text
// fails here.

func mib(n int64) string { return fmt.Sprintf("%d MiB", n/(1024*1024)) }

// thousands writes n with a comma between the groups of three digits (10000 is 10,000).
func thousands(n int) string {
	s := fmt.Sprintf("%d", n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// downloadSection is the text from the heading of the section to the next heading of its level.
func downloadSection(t *testing.T, readme string) string {
	t.Helper()
	i := strings.Index(readme, "\n## How a chart is downloaded\n")
	if i < 0 {
		t.Fatal("the README has no section \"How a chart is downloaded\" at its own level")
	}
	section := readme[i+1:]
	if j := strings.Index(section[3:], "\n## "); j >= 0 {
		section = section[:j+3]
	}
	return section
}

func TestTheReadmeStatesEveryStepOfTheDownloadAndItsNumbersAreTheCodes(t *testing.T) {
	section := downloadSection(t, readmeOrSkip(t))
	limits := fmt.Sprintf("at most %s entries", thousands(maxArchiveEntries))
	for _, want := range []string{
		// the scratch directory
		"`workspace/<name>/" + downloadDirName + "/`",
		"`" + downloadDestination + "`",
		"two levels below it",
		"It is made empty before every pull and removed after it",
		"and it is removed with the deployment directory",
		"The name of the file the repository offers is never used as a name in the deployment directory",
		// the check
		"exactly one regular file ending in `.tgz` was left, of at most " + mib(maxArchiveBytes) + ", and nothing else",
		"Anything else is a failed download with the rule `CHART_ARCHIVE`",
		"nothing of the deployment directory has changed at that point",
		// the comparison, the unpacking beside, the store and the swap (TPF-343)
		"The file is read once into memory and compared with the digests ReARM names",
		"An archive that matches none is refused with the rule `CHART_DIGEST`",
		"unpacks those same bytes itself, without starting `tar`, beside the chart directory into `workspace/<name>/" + unpackDirName + "/<chart>/`",
		"the file stored as `<chart>.tgz` in the deployment directory (mode 0600, replacing the earlier archive; other `.tgz` files there are removed)",
		"`" + downloadDirName + "/` and `" + unpackDirName + "/` are removed on every way out",
		// the unpacking
		"accepts directories and regular files only, all under `<chart>/`, " + limits + " and at most " + mib(maxUnpackedBytes) + " unpacked",
		"Files are written with mode 0600 and directories with 0700",
		"A link, a device, an absolute path, a `..` or any other entry refuses the whole archive",
		"refuses the whole archive with the rule `CHART_ARCHIVE` and the deployment fails for the pass",
		"each leave the stored archive, the chart directory and `last_version` as they were. A release that is already installed keeps running",
		"is pulled again only after ten minutes",
		"A chart larger than these limits does not install; the limits are fixed.",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the section does not say %q", want)
		}
	}
}

func TestTheReadmeRowOfTheRuleChartArchiveHasTheLimitsOfTheCode(t *testing.T) {
	readme := readmeOrSkip(t)
	var row string
	for _, line := range strings.Split(readme, "\n") {
		if strings.HasPrefix(line, "| `CHART_ARCHIVE` |") {
			row = line
		}
	}
	if row == "" {
		t.Fatal("the rule table has no CHART_ARCHIVE row")
	}
	for _, want := range []string{
		"the file a chart download leaves, and the entries of the chart archive",
		"the download leaves exactly one regular file whose name ends in `.tgz`, at most " + mib(maxArchiveBytes) + ", and nothing else",
		"directories and regular files only",
		"every entry under `<chart>/`",
		"no absolute path and no `..`",
		"at most " + thousands(maxArchiveEntries) + " entries",
		"at most " + mib(maxUnpackedBytes) + " unpacked",
		fmt.Sprintf("(%d bytes are counted for every entry)", entryHeaderBytes),
		`See "How a chart is downloaded"`,
	} {
		if !strings.Contains(row, want) {
			t.Errorf("the CHART_ARCHIVE row does not say %q", want)
		}
	}
}
