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
package cli_test

// The ways out that the README gives for each refusal, read out of its list
// "How to end each" and tried on the entries of each line.

import (
	"reflect"
	"strings"
	"testing"
)

// The list "How to end each" of the README: each way out that a line gives is
// tried on the entries of that line, and each "a rename changes nothing" is
// tried as well. A line that no check here knows fails.
func TestTheWaysOutThatTheReadmeGivesEndTheRefusalsAndTheRenamesItSaysDoNot(t *testing.T) {
	section := reSection(t)
	inWorkspace(t)
	const v = "1.2.3"
	shop := func(group string) []string {
		return []string{tpRelease(group), reChart(group, "registry.example.com/charts/shop", v, "")}
	}
	other := func(group string) []string {
		return []string{tpRelease(group), reChart(group, "registry.example.com/charts/other", v, "")}
	}
	sameName := func(group string) []string { // a chart named shop from another registry
		return []string{tpRelease(group), reChart(group, "registry.example.org/mirror/shop", v, "")}
	}
	join := func(parts ...[]string) []string {
		var all []string
		for _, p := range parts {
			all = append(all, p...)
		}
		return all
	}
	count := func(comps []string) (refused, accepted int) {
		r, a := reDecode(t, comps...)
		return len(r), len(a)
	}
	ends := func(what string, comps []string, accepted int) {
		t.Helper()
		if r, a := count(comps); r != 0 || a != accepted {
			t.Errorf("%s: refused %d, accepted %d, want 0 and %d", what, r, a, accepted)
		}
	}
	stays := func(what string, comps []string, refused int) {
		t.Helper()
		if r, a := count(comps); r != refused || a != 0 {
			t.Errorf("%s: refused %d, accepted %d, want %d and 0", what, r, a, refused)
		}
	}
	list := rcBetween(t, section, "**How to end each**\n\n", "\n\nA release of a product")
	lines := strings.Split(list, "\n")
	if len(lines) != 6 {
		t.Fatalf("the README gives %d lines, want 6", len(lines))
	}
	for _, line := range lines {
		key, rest, _ := strings.Cut(strings.TrimPrefix(line, "- "), ": ")
		switch key {
		case "Two products on one name":
			remedies := strings.Split(strings.SplitN(rest, ". ", 2)[0], ", ")
			if !reflect.DeepEqual(remedies, []string{"rename one of them", "move one to another namespace", "or take one off the plan"}) {
				t.Errorf("%s: the README says %q", key, remedies)
			}
			stays("two products on the name shop", join(shop("ns-a---shop"), other("ns-a---shop")), 2)
			ends("rename one of them", join(shop("ns-a---shop"), other("ns-a---shop2")), 2)
			ends("move one to another namespace", join(shop("ns-a---shop"), other("ns-b---shop")), 2)
			ends("take one off the plan", shop("ns-a---shop"), 1)
			if !strings.Contains(rest, "Without Argo CD a rename is not enough where the charts of the two products have the same name: the two then share a release") {
				t.Errorf("%s: the README lacks the clause on a rename and a shared release", key)
			}
			stays("a rename where the charts have the same name", join(shop("ns-a---shop"), sameName("ns-a---shop2")), 2)
		case "One product placed twice in a namespace":
			if !strings.HasPrefix(rest, "keep one of the two entries, or have both deploy the same release of the product. A rename changes nothing.") {
				t.Errorf("%s: the README says %q", key, rest)
			}
			stays("one product placed twice", join(shop("ns-a---shop"), []string{reChart("ns-a---shop", "registry.example.com/charts/shop", "1.2.4", "")}), 2)
			ends("keep one of the two entries", shop("ns-a---shop"), 1)
			ends("both deploy the same release", join(shop("ns-a---shop"), []string{reChart("ns-a---shop", "registry.example.com/charts/shop", v, "")}), 2)
			stays("a rename of both entries", join(shop("ns-a---shop2"), []string{reChart("ns-a---shop2", "registry.example.com/charts/shop", "1.2.4", "")}), 2)
		case "One product whose release brings two Helm charts":
			if !strings.Contains(rest, "A rename or a move changes nothing.") {
				t.Errorf("%s: the README lacks the clause on a rename and a move", key)
			}
			for _, group := range []string{"ns-a---shop", "ns-a---shop2", "ns-b---shop"} {
				stays("two charts of one product in "+group, join([]string{tpRelease(group), reChart(group, "registry.example.com/charts/shop", v, ""), reChart(group, "registry.example.com/charts/other", v, "")}), 2)
			}
		case "Two instances of one cluster that hold the same namespace":
			if rest != "read their plans as one plan." {
				t.Errorf("%s: the README says %q", key, rest)
			}
		case "A shared release":
			if !strings.HasPrefix(rest, "keep one of the two products in the namespace, by moving the other to another namespace or taking it off the plan. A rename changes nothing, because the release is named after the chart.") {
				t.Errorf("%s: the README says %q", key, rest)
			}
			stays("a shared release", join(shop("ns-a---shop"), sameName("ns-a---web")), 2)
			ends("moving the other to another namespace", join(shop("ns-a---shop"), sameName("ns-b---web")), 2)
			ends("taking the other off the plan", shop("ns-a---shop"), 1)
			stays("a rename of one of them", join(shop("ns-a---shop"), sameName("ns-a---web2")), 2)
		case "A product in the namespace of rearm-cd on the chart name of rearm-cd or of its watcher":
			if rest != "move it to another namespace or take it off the plan." {
				t.Errorf("%s: the README says %q", key, rest)
			}
			for _, chart := range []string{"rearm-cd", "rearm-watcher"} {
				mine := []string{tpRelease("rearm-cd---shop"), reChart("rearm-cd---shop", "registry.example.org/mirror/"+chart, v, "")}
				stays("a product on the chart name "+chart, mine, 1)
				ends("move it to another namespace", []string{tpRelease("ns-a---shop"), reChart("ns-a---shop", "registry.example.org/mirror/"+chart, v, "")}, 1)
			}
		default:
			t.Errorf("the README gives a way out for %q and no check here knows it", key)
		}
	}
}
