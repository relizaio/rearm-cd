package cli

// The rest of the README lines that TPF-367 added or changed, held whole (item
// T-8 of the mutant tester's run 3): with chartverify_readme_sections_test.go
// every such line is compared as a whole, the added sentences of the dry run
// bullet included, so no word of them can be dropped or changed unnoticed. The
// limits, the directories and the rule names are the code's.

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTheReadmeSectionOnHowAChartIsDownloadedSaysOnlyThis(t *testing.T) {
	// The limit of the refused pull stands in words.
	wait := map[time.Duration]string{10 * time.Minute: "ten minutes"}[refusedPullWait]
	holdsSection(t, "How a chart is downloaded", []string{
		"- The chart is pulled into a scratch directory of its own, `workspace/<name>/" + downloadDirName + "/` (the destination is two levels below it, `" + downloadDestination + "`). " +
			"It is made empty before every pull and removed after it, and it is removed with the deployment directory. The name of the file the repository offers is never used as a name in the deployment directory.",
		"- After a successful pull the agent checks that exactly one regular file ending in `.tgz` was left, of at most " + mib(maxArchiveBytes) + ", and nothing else. " +
			"Anything else is a failed download with the rule `" + string(RuleChartArchive) + "`; nothing of the deployment directory has changed at that point.",
		"- The file is read once into memory and compared with the digests ReARM names (see \"How the agent verifies a chart\"). " +
			"An archive that matches none is refused with the rule `" + string(RuleChartDigest) + "`.",
		"- The agent then unpacks those same bytes itself, without starting `tar`, beside the chart directory into `workspace/<name>/" + unpackDirName + "/<chart>/`. " +
			"The unpacking accepts directories and regular files only, all under `<chart>/`, at most " + thousands(maxArchiveEntries) + " entries and at most " + mib(maxUnpackedBytes) + " unpacked (a pax global header entry is passed over and counts as no file). " +
			"Files are written with mode 0600 and directories with 0700. A link, a device, an absolute path, a `..` or any other entry refuses the whole archive with the rule `" + string(RuleChartArchive) + "` and the deployment fails for the pass.",
		"- Only then is the file stored as `<chart>.tgz` in the deployment directory (mode 0600, replacing the earlier archive; other `.tgz` files there are removed), the unpacked chart takes the place of the chart directory and `last_version` is written. " +
			"`" + downloadDirName + "/` and `" + unpackDirName + "/` are removed on every way out.",
		"- So a failed pull, a file that fails the check, an archive that matches no named digest and an archive that the unpacking refuses each leave the stored archive, the chart directory and `last_version` as they were. " +
			"A release that is already installed keeps running. A pulled archive that was refused, by its digest or by the unpacking, is pulled again only after " + wait + ", or sooner when the digests ReARM names or the version change; the refusal is reported on every pass.",
		"- A chart larger than these limits does not install; the limits are fixed.",
	})
}

func TestTheReadmeBulletsOnTheCountsAndOnADryRunSayOnlyThis(t *testing.T) {
	readme := readmeOrSkip(t)
	for name, want := range map[string]string{
		"the line export checked": "- On the first pass after a start, and whenever one of its numbers changes, the agent logs one line `export checked` with the counts " +
			"`entries`, `accepted`, `skipped`, `refused`, `unknownDirectories`, `credentialsWithoutNamedHost`, " +
			"`withoutDigest` (charts refused with `" + string(RuleChartNoDigest) + "`) and `digestMismatch` (charts refused with `" + string(RuleChartDigest) + "`). " +
			"The line is written after the deployments of the pass have been processed. After an upgrade of the agent, `refused 0` and `unknownDirectories 0` mean there is nothing to do.",
		"what reaches ReARM under a dry run": "- Nothing reaches ReARM: no chart report, no failure or refusal report (one line `DRY_RUN: would report` gives the count), no certificate registration. " +
			"The instance's page in ReARM stands still, as if the agent were stopped. " +
			fmt.Sprintf("A dry run does not evaluate the chart rules `%s` and `%s`: it pulls no chart and compares none. ", RuleChartNoDigest, RuleChartDigest) +
			"For a chart that a pass without `DRY_RUN` would refuse it logs the same one of the three lines above as for any other chart: " +
			fmt.Sprintf("`%s` when the recorded version is not the planned one or the unpacked chart is absent, and otherwise `%s` or the `chart version unchanged` line. ",
				previewDownloadAndInstallLine, previewInstallLine) +
			"No `chart refused` line appears, and `withoutDigest` and `digestMismatch` of the line `export checked` are 0 in a dry run whatever the charts are. " +
			"So a dry run is no preview of these refusals. " +
			"Read those refusals from a pass without `DRY_RUN`.",
	} {
		if !strings.Contains(readme, "\n"+want+"\n") {
			t.Errorf("%s: the README lacks the line %q", name, want)
		}
	}
}
