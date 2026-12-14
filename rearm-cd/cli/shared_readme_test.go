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

// The README section "Deployments that share a name or a release" says what
// the two rules do, what the agent does for a refused entry and what it does
// when a product leaves a shared name or a shared release. Each claim that a
// test of the behaviour pins is tied here to its words, so that a change of
// the words, or a change of the code the words name, shows. The README is not
// in the build context of the image, where the tests are skipped.

import (
	"strings"
	"testing"
)

// sharedSection is the README section, from its heading to the next one.
func sharedSection(t *testing.T) string {
	t.Helper()
	readme := readmeOrSkip(t)
	const heading = "\n## Deployments that share a name or a release\n"
	start := strings.Index(readme, heading)
	if start < 0 || strings.Count(readme, heading) != 1 {
		t.Fatalf("the README has the section %d times, want once", strings.Count(readme, heading))
	}
	section := readme[start+len(heading):]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	return section
}

func TestTheReadmeNamesTheTwoSharedRulesWithTheirWhen(t *testing.T) {
	section := sharedSection(t)
	for _, want := range []string{
		"| `" + string(RuleSharedName) + "` | with and without Argo CD |",
		"| `" + string(RuleSharedRelease) + "` | without Argo CD only |",
		"Entries that are equal in all three stay accepted",
		"letter case and a blank against a dash do not make another name",
		"and that is not the chart of rearm-cd itself",
		"every entry of a name that breaks a rule is refused, the one that was there first included",
		"neither does a name of the type `NONE` or `UNINSTALL`",
		"the line `deployment refused` names the rule",
		"a message that begins \"refused by rearm-cd before any command\"",
		"Nothing is remembered between passes",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the section lacks %q", want)
		}
	}
	if !strings.HasPrefix(refusalMessage([]Rule{RuleSharedName}), "refused by rearm-cd before any command") ||
		!strings.HasPrefix(refusalMessage([]Rule{RuleSharedRelease}), "refused by rearm-cd before any command") {
		t.Error("the sentences of the shared rules do not begin as the README says")
	}
}

// The case that is different: a product renamed or moved into a refusal after
// the upgrade, and the rename that ends nothing where two charts share a name.
func TestTheReadmeSaysWhatBecomesOfAProductRenamedOrMovedIntoARefusal(t *testing.T) {
	section := sharedSection(t)
	for _, want := range []string{
		"Nothing is uninstalled, renamed or removed by the refusal, and what runs keeps running.",
		"One case is different: a product that is renamed into a name that another product of the same namespace holds, " +
			"or moved into a namespace where it is refused, is removed under its old name and namespace like any product that left them, " +
			"and is not installed under the new ones while it is refused.",
		"It does not run until the plan is repaired, so do not rename or move a product into a refusal.",
		"Without Argo CD a rename is not enough where the charts of the two products have the same name: the two then share a release",
		"A rename changes nothing, because the release is named after the chart.",
		"One product placed twice in a namespace: keep one of the two entries, or have both deploy the same release of the product. A rename changes nothing.",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the section lacks %q", want)
		}
	}
}

// What the agent does when one product leaves a shared release: the words of
// the paragraph, and the log line and the commands they name.
func TestTheReadmeSaysWhatBecomesOfASharedReleaseWhenOneProductLeaves(t *testing.T) {
	section := sharedSection(t)
	for _, want := range []string{
		"**Taking a product out of a shared release.**",
		"does not uninstall a Helm release that another product on the plan runs: it keeps the release for the product that stays and logs `" + releaseKept + "`",
		"The releases of rearm-cd itself and of its watcher are kept in every case.",
		"So one step ends a shared release: move one of the two products to another namespace or take it off the plan.",
		"The agent keeps the release as it runs. It does not compare it with the plan",
		"`helm list --namespace <namespace>`",
		"`helm history <release> --namespace <namespace>`",
		"`helm get values <release> --namespace <namespace>`",
		"the agent installs that product over it, as an upgrade of the running release, the next time its chart version or its values change on ReARM, and not before.",
		"run `helm uninstall <release> --namespace <namespace>`: the next pass installs the product that stays from its own chart and values, and it is down until then.",
		"run `helm uninstall rearm-watcher --namespace <namespace of rearm-cd>`",
		"A release of a product or of a chart that left a shared name is not removed by the agent.",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the section lacks %q", want)
		}
	}
	if releaseKept != "release kept, another deployment runs it" {
		t.Errorf("the line of a kept release is %q", releaseKept)
	}
}

// The paragraph "Looking before the upgrade" once said that the agent offers
// no dry run for the shared rules; since a dry run downloads and writes
// nothing and decides the refusals in the decode, it says that they are
// decided and logged under DRY_RUN. The old claim must not come back.
func TestTheReadmeSaysTheSharedRefusalsAreDecidedAndLoggedUnderDryRun(t *testing.T) {
	section := sharedSection(t)
	const want = "Under `DRY_RUN` the refusals of shared names and releases are decided and logged as in every pass " +
		"(the line `deployment refused` names the rule), and nothing is written and nothing is reported to ReARM (see \"Dry Run Mode\")."
	if !strings.Contains(section, want) {
		t.Errorf("the section lacks %q", want)
	}
	for _, old := range []string{"does not offer a dry run", "a dry run still downloads and unpacks charts"} {
		if strings.Contains(section, old) {
			t.Errorf("the section still says %q", old)
		}
	}
}
