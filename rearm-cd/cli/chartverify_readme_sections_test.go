package cli

// The README text that TPF-367 added, held whole (item T-6 of the mutant
// tester's run 2): an operator reads it to decide what a refused chart does,
// which digest to register and what a dry run shows. The behaviour it states is
// pinned by the tests of the code; these tie the words to it, so a sentence
// that is dropped, changed or added fails. Names, numbers, reasons and log lines
// that the code has are taken from the code.

import (
	"fmt"
	"strings"
	"testing"
)

// readmeSection is what stands under a "## " heading, up to the next one.
func readmeSection(t *testing.T, heading string) string {
	t.Helper()
	_, rest, found := strings.Cut(readmeOrSkip(t), "\n## "+heading+"\n")
	if !found {
		t.Fatalf("the README has no section %q", heading)
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	return section
}

// holdsSection compares the lines of a section, blank ones aside, with want.
func holdsSection(t *testing.T, heading string, want []string) {
	t.Helper()
	var got []string
	for _, line := range strings.Split(readmeSection(t, heading), "\n") {
		if line != "" {
			got = append(got, line)
		}
	}
	for i := 0; i < len(got) || i < len(want); i++ {
		g, w := "", ""
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("section %q, line %d is\n%q\nwant\n%q", heading, i+1, g, w)
		}
	}
}

func TestTheReadmeSectionOnHowTheAgentVerifiesAChartSaysOnlyThis(t *testing.T) {
	holdsSection(t, "How the agent verifies a chart", []string{
		"- **Which digest.** ReARM names one or more digests for each chart release. The agent compares the chart archive, the whole `.tgz` file, with them. " +
			fmt.Sprintf("A digest is usable when it is the SHA-256 (%d hexadecimal characters), SHA-384 (%d) or SHA-512 (%d) of the file; `md5` and `sha1` are never used. ",
				usableLengths["sha256"], usableLengths["sha384"], usableLengths["sha512"]) +
			"The archive matches when at least one usable digest equals the digest of the file in its algorithm; letters are compared without regard to case.",
		"- **How to compute it.** It is what `sha256sum` prints for the `.tgz` file that `helm package` makes. It is **not** the digest `helm push` prints, which belongs to the registry's manifest. " +
			"Register each chart release with `--odeldigests sha256:<what sha256sum prints for the .tgz>`; the official helm action does this by itself.",
		"- **When.** The stored archive of a deployment is compared on every pass in which the recorded version is the planned one, before anything else of the chart is used; " +
			"when the planned version differs, the pulled archive is compared instead and the old stored archive is not, and the pulled archive is compared before anything of the deployment directory changes. " +
			"The chart directory is only ever what the running agent unpacked from compared bytes: a new agent process unpacks every chart afresh from its stored archive, and a chart directory that was changed is unpacked again. " +
			"None of this installs anything by itself: an install is due when the version changed, when other bytes replaced the stored archive, when the values changed or when the first install is not done.",
		"- **A refusal.** A chart whose pulled archive matches no named digest is refused with the rule `" + string(RuleChartDigest) + "`. " +
			"It keeps running and is not uninstalled; it is not upgraded and takes no values change; it is not cleaned up; it shows as a failed deployment on the instance's page with the first eight and the last eight characters of both digests (when the two agree in those, the row says that the named digest differs between these ends). " +
			"The agent logs one line `chart refused` with the name, the namespace, the rule and both digests in full. The refusal is not an error of the pass.",
		"- **To check one chart by hand**, pull it at the planned version as the agent does. " +
			"An address that starts with `http://` or `https://`, or that holds `/chartrepo/`, is a classic repository: `helm repo add <name> <the address without its last part>` (with `https://` in front if it has no scheme), then `helm pull <name>/<chart> --version <version>`. " +
			"Any other address without a scheme gets `oci://` in front: `helm pull oci://<chart address> --version <version>`; an address that starts with `oci://` is used as it is. " +
			"Log in first where the registry needs it (`helm registry login <host>`; a classic repository takes `--username` with `helm repo add`). " +
			"When the pull fails in one form the agent tries the other, and so can you. " +
			"Then run `sha256sum`, `sha384sum` or `sha512sum` on the `.tgz`, the one of an algorithm the release is registered with on ReARM, and compare the output with that digest without regard to letter case. " +
			"One usable digest that is equal is enough: the agent accepts the chart, and it refuses the chart only when none of them is equal.",
		"- **With Argo CD** (the modes `" + string(ExistingArgoMode) + "` and `" + string(NewArgoMode) + "`) the agent applies these rules to its own copy of the chart, which it pulls for the values, and it does not create or change the Application of a refused chart. " +
			"Argo CD then pulls the chart itself, by version; the agent does not compare that pull with the digest.",
	})
}

func TestTheReadmeSectionOnAChartWithoutADigestSaysOnlyThis(t *testing.T) {
	holdsSection(t, "A chart without a digest is refused", []string{
		"- A chart for which ReARM names no usable digest (none at all, only `md5` or `sha1`, or a value of the wrong length) is refused with the rule `" + string(RuleChartNoDigest) + "`, " +
			"before anything else is done for it: ReARM is not asked for credentials, no directory is made, no file is written, no program is started and nothing is pulled. There is no setting and no exception, also not for public charts.",
		"- The deployment keeps running as it runs. It is not upgraded, no values change reaches it, it is not cleaned up, and it shows as a failed deployment on the instance's page on every pass. A chart that was never installed is not installed. " +
			"The agent logs one line `chart refused` with the name, the namespace, the rule and the reason: `" + reasonNoneNamed + "`, `" + reasonWeakOnly + "` or `" + reasonWrongLength + "`.",
		"- It is still uninstalled by the agent, both ways, as before: when its entry is given the integration type `" + string(TypeUninstall) + "`, and when its product is taken off the plan. An uninstall reads no chart.",
		"- It is upgraded again once a release of the chart that was registered with the digest of its `.tgz` file is on the plan. A release that exists cannot be given a digest afterwards, so this means the chart's next version.",
		"- The agent's own chart always names a digest, and the watcher's chart is no entry of the plan; neither is refused by this rule.",
	})
}

func TestTheReadmeSaysInFullWhatADryRunLeavesOfTheDigestRules(t *testing.T) {
	want := "A dry run does not evaluate the chart rules `" + string(RuleChartNoDigest) + "` and `" + string(RuleChartDigest) + "`: it pulls no chart and compares none. " +
		"For a chart that a pass without `DRY_RUN` would refuse it logs the same one of the three lines above as for any other chart: " +
		"`" + previewDownloadAndInstallLine + "` when the recorded version is not the planned one or the unpacked chart is absent, " +
		"and otherwise `" + previewInstallLine + "` or the `chart version unchanged` line. " +
		"No `chart refused` line appears, and `withoutDigest` and `digestMismatch` of the line `export checked` are 0 in a dry run whatever the charts are. " +
		"So a dry run is no preview of these refusals. " +
		"Read those refusals from a pass without `DRY_RUN`."
	// The sentences end the bullet, so one added after them fails too.
	if !strings.Contains(readmeSection(t, "Dry Run Mode"), " "+want+"\n") {
		t.Errorf("the section Dry Run Mode does not end its bullet with %q", want)
	}
}

func TestTheReadmeRuleTableRowsOfTheChartRulesSayWhatTheCodeDoes(t *testing.T) {
	readme := readmeOrSkip(t)
	for name, want := range map[string]string{
		"the digest": "| `" + string(RuleDigest) + "` | the first hash of the Helm component | algorithm `md5`, `sha1`, `sha256`, `sha384` or `sha512` (written in any case, with or without a dash); value `^[A-Fa-f0-9]{1,128}$`. No hash means no digest. " +
			fmt.Sprintf("Further hashes of the component that pass this rule are kept too, in their order, at most %d; the first is the one the agent asks ReARM for credentials with |", maxDigests),
		"the comparison": "| `" + string(RuleChartDigest) + "` | the chart archive, the `.tgz` file the agent pulled | its SHA-256, SHA-384 or SHA-512 equals at least one usable digest ReARM names for the chart. See \"How the agent verifies a chart\" |",
		"no digest": "| `" + string(RuleChartNoDigest) + "` | the digests ReARM names for the chart | " +
			fmt.Sprintf("at least one is usable: `sha256` with %d, `sha384` with %d or `sha512` with %d hexadecimal characters. ", usableLengths["sha256"], usableLengths["sha384"], usableLengths["sha512"]) +
			"`md5` and `sha1` are not usable. See \"A chart without a digest is refused\" |",
		"the registry host": "| `" + string(RuleCredentialHost) + "` | the registry host ReARM names for a chart's credentials | the host and port of the chart address, as whole texts in lower case. See \"Registry credentials go only to the host ReARM names\" |",
	} {
		if !strings.Contains(readme, "\n"+want+"\n") {
			t.Errorf("%s: the README lacks the row %q", name, want)
		}
	}
}
