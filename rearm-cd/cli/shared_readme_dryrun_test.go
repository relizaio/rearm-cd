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

// The sentence of the README paragraph "Looking before the upgrade" that says
// what a dry run does with the shared rules, pinned as a sentence: where it
// stands, what stands beside it, what it leans on, and that no other place of
// the section says anything about a dry run. A test that pins some phrases of
// a sentence leaves the rest of it and its surroundings free to change.

import (
	"strings"
	"testing"
)

// lookingParagraph is the paragraph "Looking before the upgrade" of the
// section, without its closing line break.
func lookingParagraph(t *testing.T) string {
	t.Helper()
	section := sharedSection(t)
	const open = "**Looking before the upgrade.** "
	if strings.Count(section, open) != 1 {
		t.Fatalf("the section has the paragraph %d times, want once", strings.Count(section, open))
	}
	para := section[strings.Index(section, open):]
	if end := strings.Index(para, "\n\n"); end >= 0 {
		para = para[:end]
	}
	return strings.TrimRight(para, "\n")
}

// sentencesOf cuts a paragraph into its sentences at a full stop and a blank,
// which no sentence of this paragraph holds inside a quote or a name.
func sentencesOf(para string) []string {
	return strings.SplitAfter(para, ". ")
}

// The dry-run sentence is the last of the paragraph, and what comes first is
// the sentence about a product with two charts.
func TestTheDryRunSentenceEndsTheParagraphAndNothingFollowsIt(t *testing.T) {
	para := lookingParagraph(t)
	sentences := sentencesOf(para)
	last := strings.TrimSpace(sentences[len(sentences)-1])
	if !strings.HasPrefix(last, "Under `DRY_RUN` the refusals of shared names and releases ") {
		t.Errorf("the last sentence of the paragraph is %q", last)
	}
	if !strings.HasSuffix(para, " (see \"Dry Run Mode\").") {
		t.Errorf("the paragraph ends with %q", para[len(para)-40:])
	}
	if got := strings.Count(para, "\n"); got != 0 {
		t.Errorf("the paragraph has %d line breaks", got)
	}
	if len(sentences) < 2 || !strings.HasSuffix(strings.TrimSpace(sentences[len(sentences)-2]), "is looked for as described above.") {
		t.Errorf("the sentence before it is %q", sentences[len(sentences)-2])
	}
}

// No other word of the section speaks of a dry run, so that the old claim, in
// the old words or in others, does not stand beside the new sentence: the
// section holds the name DRY_RUN once and the words "dry run" once, in the
// reference to the section "Dry Run Mode".
func TestTheSectionSaysNothingElseAboutADryRun(t *testing.T) {
	section := sharedSection(t)
	if got := strings.Count(section, "DRY_RUN"); got != 1 {
		t.Errorf("the section has DRY_RUN %d times, want 1", got)
	}
	lower := strings.ToLower(section)
	if got := strings.Count(lower, "dry run"); got != 1 {
		t.Errorf("the section has the words dry run %d times, want 1", got)
	}
	if got := strings.Count(lower, "dry-run") + strings.Count(lower, "dryrun") + strings.Count(lower, "dry_run"); got != 1 {
		t.Errorf("the section has another spelling of dry run (%d with DRY_RUN)", got)
	}
	for _, word := range []string{"downloads and unpacks", "offer a dry run", "offers no dry run", "no dry run"} {
		if strings.Contains(lower, word) {
			t.Errorf("the section says %q", word)
		}
	}
}

// The other sentences of the paragraph, each as its own claim.
func TestTheParagraphLookingBeforeTheUpgradeKeepsItsOtherClaims(t *testing.T) {
	para := lookingParagraph(t)
	for _, want := range []string{
		"**Looking before the upgrade.** Read the plan of the instance on ReARM, namespace by namespace; where two instances of one cluster hold the same namespace, read their plans as one. ",
		"A product name that occurs twice in one namespace, read as above, is refused when the two bring different charts or chart versions. ",
		"Without Argo CD, two products of one namespace whose chart addresses end in the same name are refused, and `helm list --namespace <namespace>` shows one release where the plan has two such products. ",
		"A product planned into the namespace of rearm-cd with a chart named `rearm-cd` or `rearm-watcher` is refused. ",
		"A product that brings two Helm charts by itself is looked for as described above. ",
	} {
		if !strings.Contains(para, want) {
			t.Errorf("the paragraph lacks %q", want)
		}
	}
	if !strings.HasPrefix(para, "**Looking before the upgrade.** Read the plan") {
		t.Errorf("the paragraph begins %q", para[:60])
	}
}

// The section "Dry Run Mode" is what the sentence refers to, and its lines
// are what the sentence leans on: nothing is written and nothing reaches
// ReARM. It no longer says that every refusal is in the log: the two chart
// digest rules are not evaluated under dry run (TPF-367), and the section
// names that exception. That the shared refusals are logged is said by the
// referring sentence itself.
func TestTheSectionTheDryRunSentenceReferToSaysWhatItLeansOn(t *testing.T) {
	readme := readmeOrSkip(t)
	const heading = "\n## Dry Run Mode\n"
	if strings.Count(readme, heading) != 1 {
		t.Fatalf("the README has the section Dry Run Mode %d times, want once", strings.Count(readme, heading))
	}
	section := readme[strings.Index(readme, heading)+len(heading):]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	for _, want := range []string{
		"set the `DRY_RUN` environment variable to `true`",
		"In this mode ReARM CD changes nothing: it writes nothing to its volume (`workspace/`)",
		"and sends nothing to ReARM.",
		"Nothing reaches ReARM: no chart report, no failure or refusal report (one line `DRY_RUN: would report` gives the count)",
		"A dry run does not evaluate the chart rules `CHART_NO_DIGEST` and `CHART_DIGEST`",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the section Dry Run Mode lacks %q", want)
		}
	}
	if !strings.Contains(sharedSection(t), "(see \"Dry Run Mode\")") {
		t.Error("the section does not refer to Dry Run Mode by that name")
	}
}
