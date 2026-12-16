package cli

// TPF-383 (child 1): the text the change added for people, line by line. The
// README section "Strict image mode" and the comment of the value strictImages
// are compared whole, so a line that is dropped or changed shows; the chart's
// .helmignore keeps the chart's own tests out of the package. The three files
// are outside the image's build context; the tests skip there.

import (
	"os"
	"strings"
	"testing"
)

func TestTheStrictImageModeSectionOfTheReadmeIsTheTextAsReviewed(t *testing.T) {
	holdsSection(t, "Strict image mode", []string{
		"Off by default. The check works in `mode: STANDALONE`. In an Argo CD mode (`EXISTING_ARGO`,",
		"`NEW_ARGO`) the check is not available: while `strictImages` is true the agent writes no",
		"Application, so no deployment is installed or updated, and each one is shown as failed in",
		"ReARM. Leave the value false in an Argo CD mode.",
		"With `strictImages: true` in the chart values of ReARM CD (mode STANDALONE), a deployment is",
		"installed only when every container image in the manifests Helm is about to apply",
		"- is registered on ReARM for this instance and namespace, and",
		"- is written with its digest (`name@sha256:...` or `name:tag@sha256:...`), and that digest is",
		"  the registered one.",
		"The check runs inside the install itself, as a Helm post-renderer (`rearm devops checkimages`),",
		"so what is checked is exactly what Helm applies: templates, hooks, test hooks and sub-charts.",
		"Files in a chart's `crds/` directory are checked before the install.",
		"When a deployment fails the check, nothing of the chart is installed. The instance page in",
		"ReARM shows a failed deployment that says strict image mode refused it and lists the images",
		"with the reason for each (for example NOT_IN_OBOM, NO_DIGEST_IN_REFERENCE, DIGEST_MISMATCH).",
		"The agent's log has the same lines (`image check refused`). The install is tried again on every",
		"pass and goes through as soon as the images are registered or the chart is fixed. Other",
		"deployments are not affected. A check that could not run (the hub did not answer, the chart",
		"does not render, the agent image has no check) installs nothing either, is shown as",
		"\"could not check\" and is tried again on every pass. A dry run (`DRY_RUN=true`) builds no Helm",
		"command line, so it checks no image and shows no verdict of this mode.",
		"Before you turn it on:",
		"- Third-party images (databases, sidecars, operators, the images of hooks and of `helm test`)",
		"  must be registered on ReARM like your own.",
		"- A chart whose templates cannot write a digest into the image field is refused. Many charts",
		"  build the image from separate repository and tag values; check that yours takes",
		"  `tag@sha256:...` or a digest value.",
		"- A chart that renders no object at all is refused.",
		"- Do not turn it on in an Argo CD mode. The value is not ignored there: the agent writes no",
		"  Application while it is true, every install and update of every deployment waits, and each",
		"  deployment that has one waiting is shown as failed in ReARM with that reason. Applications",
		"  written earlier keep running under Argo CD, unchecked. Installs go ahead again once the value",
		"  is false.",
		"- It needs an agent image that ships the Helm plug-in `rearm-checkimages` and a ReARM CLI with",
		"  `devops checkimages` (see the release notes). On an older image every install is refused",
		"  with \"could not check\".",
		"- The agent's key must be an instance or cluster key (it is, in a standard installation).",
		"When ReARM upgrades the agent itself:",
		"- The values of that install come from ReARM: this chart's defaults and the `CUSTOM_VALUES`",
		"  that ReARM holds for the agent's own deployment. Values given to helm by hand (`--set`,",
		"  `-f`) are not carried over. This is so for every value of the chart, with the mode on or",
		"  off.",
		"- While the mode is on, the agent keeps `strictImages` true in its own install, whatever",
		"  ReARM's values say, and says so in its log (`strict image mode is kept on for the own",
		"  release`). ReARM's values can turn the mode on. Setting `strictImages` to false there does",
		"  not turn it off: run `helm upgrade` by hand on the cluster for that, and for the mode to stay",
		"  off the agent's values on ReARM must not say true. The chart writes every value as one quoted",
		"  text, so no value can add a line to what that install applies. This keeps the mode from being",
		"  lost or dropped through a value. It is not a protection against someone who may change the",
		"  agent's settings on ReARM (see below).",
		"- This holds for an agent installed as the release `rearm-cd`, as the commands in this README",
		"  do. An agent installed under another release name does not keep the mode this way.",
		"- An agent that runs in another namespace than `rearm-cd`: ReARM still installs its ReARM CD",
		"  entry into the namespace `rearm-cd`, as an ordinary deployment. Strict image mode is not",
		"  carried over to that second release.",
		"- ReARM must list a ReARM CD chart that has the `strictImages` value. While it lists an older",
		"  chart, or an older version is planned, the agent does not install it: the agent's own",
		"  deployment is shown as failed in ReARM with that reason, the agent keeps running as it is,",
		"  and other deployments are not affected. Until then a strict agent does not upgrade itself,",
		"  security fixes included: upgrade it by hand with `helm upgrade`, keeping `strictImages`",
		"  true.",
		"- The agent's other settings are not guarded. Anyone who may change the deployment settings",
		"  of this cluster on ReARM (the plan and the properties of the cluster's instance or of the",
		"  agent's namespace) can set the agent's values there, and with them the chart and the image",
		"  of the watcher, which the agent installs unchecked, and the image of the agent itself,",
		"  among the images registered for its namespace. Strict image mode does not protect against",
		"  that party. Give that right on ReARM only to people you would let install software on the",
		"  cluster.",
		"- On ReARM, set `strictImages` to `true` or `false` only. Any other text there stops the",
		"  agent at its next own install, and it then has to be corrected with helm on the cluster.",
		"What it does not cover: images that a workload starts at run time (an operator that creates",
		"pods, for example); the charts the agent installs for itself (the watcher, Argo CD in",
		"`NEW_ARGO`) and Sealed Secrets; deployments that were installed before the mode was switched",
		"on, until their next install; image patterns in policy objects, which are counted and logged,",
		"not judged. A pass means that the images named in the manifests were registered with these",
		"digests when the install ran. It does not say that an image is free of defects.",
		"During a strict install the Helm process holds the agent's ReARM key in its environment, so",
		"that the check can read the list of registered images.",
		"`strictImages` accepts `true` or `false`. With any other text the agent does not start and",
		"says so in its log (`rearm-cd cannot start`, reason `STRICT_IMAGES must be true or false`).",
		"While the mode is on, the agent logs `strict image mode is on` at start.",
	})
}

func TestTheValueStrictImagesKeepsItsCommentAndIsOffByDefault(t *testing.T) {
	want := []string{
		"# Strict image mode. Off by default. The check works in mode STANDALONE.",
		"#",
		"# In an Argo CD mode (EXISTING_ARGO, NEW_ARGO) the check is not available:",
		"# while this value is true no Application is written, so no deployment is",
		"# installed or updated, and each one is shown as failed in ReARM. Leave the",
		"# value false in an Argo CD mode.",
		"#",
		"# When true, ReARM CD installs a deployment only if every container image in",
		"# the manifests Helm is about to apply is registered on ReARM for this",
		"# instance and namespace and is written with that digest",
		"# (name@sha256:... or name:tag@sha256:...). Otherwise nothing is installed",
		"# for that deployment, the failure is shown on the instance in ReARM with the",
		"# images that failed, and the install is tried again on every pass.",
		"#",
		"# Before turning it on, read \"Strict image mode\" in the README: third-party",
		"# images must be registered on ReARM, and a chart that cannot write a digest",
		"# into its image fields is refused.",
		"#",
		"# When ReARM upgrades this agent, the values of that install come from ReARM",
		"# (this chart's defaults and the CUSTOM_VALUES that ReARM holds for the",
		"# agent), not from the values given to helm by hand. While the mode is on the",
		"# agent keeps this value true in its own install, whatever ReARM's values",
		"# say, and it does not install a ReARM CD chart that has no such value. So",
		"# setting it to false on ReARM does not turn the mode off: run helm upgrade",
		"# by hand on the cluster for that. The agent's other values are not guarded",
		"# in this way. See \"Strict image mode\" in the README.",
		"strictImages: false",
	}
	values := chartFileOrSkip(t, "values.yaml")
	if !strings.Contains(values, "\n\n"+strings.Join(want, "\n")+"\n\n") {
		t.Error("values.yaml does not hold the comment of strictImages and the value false as expected")
	}
}

func TestTheChartsOwnTestsAreNotPackaged(t *testing.T) {
	ignore := chartFileOrSkip(t, ".helmignore")
	if !strings.Contains(ignore, "\n# The chart's own tests (tests/run.sh and its cases) are not packaged.\ntests/\n") {
		t.Error(".helmignore does not leave out tests/ under its comment")
	}
}

func chartFileOrSkip(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("../../deploy/rearm-cd-helm/" + name)
	if os.IsNotExist(err) {
		t.Skip(name + " is outside the build context of the agent image; the test runs in a full checkout")
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
