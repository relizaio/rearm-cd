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

// Real-shaped values for the rule SHARED_NAME: the entries of one name are
// the same chart only when their address, version and digest are the same
// text (the algorithm of the digest in the agent's spelling). The values of
// the first tests are short and plain; these have a port, a scheme, capitals,
// a v-prefix, build metadata and a digest of full length.

import (
	"strings"
	"testing"
)

const (
	srAddress = "registry.example.com:5000/charts/shop"
	srVersion = "v1.2.3+build.5"
	srHex     = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
)

// srChart is the chart of an entry with a digest in the spelling of the export.
func srChart(group, address, version, algorithm, hex string) string {
	return pinComponent("file", group, address, version, HelmMimeType,
		`,"hashes":[{"alg":"`+algorithm+`","content":"`+hex+`"}]`)
}

func srEntry(group, address, version, algorithm, hex string) []string {
	return []string{trRelease(group, "2.0.1"), srChart(group, address, version, algorithm, hex)}
}

func TestWhatIsTheSameChartForOneNameWithRealShapedValues(t *testing.T) {
	for _, mode := range []string{"standalone", "argo"} {
		t.Run(mode, func(t *testing.T) {
			withAgentState(t)
			if mode == "argo" {
				WithArgo(t)
			}
			// The entry that every row is set against.
			base := srEntry("ns-a---Shop Front", srAddress, srVersion, "SHA-256", srHex)
			key := "ns-a---shop-front"
			twin := func(row []string) {
				t.Helper()
				accepted := key + " " + srAddress + " " + srVersion
				d := snExport(t, base, row)
				if got := snAccepted(d); len(got) != 2 || got[0] != accepted || got[1] != accepted {
					t.Errorf("twins: accepted %q, refused %q", got, snRefused(d))
				}
			}
			other := func(name string, row []string) {
				t.Helper()
				d := snExport(t, base, row)
				want := key + " ns-a SHARED_NAME"
				if got := snRefused(d); len(got) != 2 || got[0] != want || got[1] != want || len(d.Deployments) != 0 {
					t.Errorf("%s: accepted %q, refused %q", name, snAccepted(d), got)
				}
			}
			// The same text, spelled as another entry of the name: capitals, a blank and a dash.
			twin(srEntry("ns-a---SHOP FRONT", srAddress, srVersion, "SHA-256", srHex))
			twin(srEntry("ns-a---shop-front", srAddress, srVersion, "SHA-256", srHex))
			// The algorithm of the digest in another spelling is the same digest.
			twin(srEntry("ns-a---Shop Front", srAddress, srVersion, "sha256", srHex))
			twin(srEntry("ns-a---Shop Front", srAddress, srVersion, "SHA256", srHex))
			// Another text is another chart, however small the difference.
			g := "ns-a---Shop Front"
			other("a scheme", srEntry(g, "oci://"+srAddress, srVersion, "SHA-256", srHex))
			other("a capital in the host", srEntry(g, "Registry.example.com:5000/charts/shop", srVersion, "SHA-256", srHex))
			other("another port", srEntry(g, "registry.example.com:5001/charts/shop", srVersion, "SHA-256", srHex))
			other("no port", srEntry(g, "registry.example.com/charts/shop", srVersion, "SHA-256", srHex))
			other("another path", srEntry(g, "registry.example.com:5000/mirror/shop", srVersion, "SHA-256", srHex))
			other("no v-prefix", srEntry(g, srAddress, strings.TrimPrefix(srVersion, "v"), "SHA-256", srHex))
			other("a capital v", srEntry(g, srAddress, "V1.2.3+build.5", "SHA-256", srHex))
			other("other build metadata", srEntry(g, srAddress, "v1.2.3+build.6", "SHA-256", srHex))
			other("no build metadata", srEntry(g, srAddress, "v1.2.3", "SHA-256", srHex))
			other("a hex in capitals", srEntry(g, srAddress, srVersion, "SHA-256", strings.ToUpper(srHex)))
			other("the last hex digit", srEntry(g, srAddress, srVersion, "SHA-256", srHex[:len(srHex)-1]+"9"))
			other("the first hex digit", srEntry(g, srAddress, srVersion, "SHA-256", "8"+srHex[1:]))
			other("a shorter hex", srEntry(g, srAddress, srVersion, "SHA-256", srHex[:len(srHex)-1]))
			other("another algorithm", srEntry(g, srAddress, srVersion, "SHA-512", srHex))
			other("no digest", []string{trRelease(g, "2.0.1"), snChart(g, srAddress, srVersion, "")})
		})
	}
}

// The limits of a name and of a chart part, one under, at and one over: an
// entry over a limit is refused by that rule alone and takes no part in the
// shared rules; at the limit the entries are refused by the shared rules, and
// the name that is reported and kept is the whole name.
func TestTheLimitsOfANameAndAChartPartMeetTheSharedRules(t *testing.T) {
	withAgentState(t)
	// ns-a--- is 7 characters: a product of n characters makes a name of n+7.
	for _, n := range []int{54, 55, 56, 57} {
		product := "Shop " + strings.Repeat("P", n-5)
		name := "ns-a---" + strings.ToLower(strings.ReplaceAll(product, " ", "-"))
		first := snEntry("ns-a---"+product, snAddrA, "1.2.3")
		second := snEntry("ns-a---"+product, snAddrB, "1.2.3")
		d := snExport(t, first, second)
		if len(name) <= 63 {
			want := name + " ns-a SHARED_NAME"
			if got := snRefused(d); len(got) != 2 || got[0] != want || got[1] != want {
				t.Errorf("name of %d characters: refused %q", len(name), got)
			}
			if got := namesOf(d.Seen); len(got) == 0 || got[0] != name {
				t.Errorf("name of %d characters: seen %q", len(name), got)
			}
		} else {
			for _, r := range d.Refused {
				if ruleNames(r.Rules) != "NAME" {
					t.Errorf("name of %d characters: refused with %s", len(name), ruleNames(r.Rules))
				}
			}
			if len(d.Refused) != 2 || len(d.Deployments) != 0 {
				t.Errorf("name of %d characters: %+v", len(name), d)
			}
		}
	}
	// A chart part of 52, 53 and 54 characters: two names on one release.
	for _, n := range []int{52, 53, 54} {
		part := strings.Repeat("c", n)
		shop := snEntry("ns-a---shop", "registry.example.com/charts/"+part, "1.2.3")
		web := snEntry("ns-a---web", "registry.example.org/mirror/"+part, "1.2.3")
		d := snExport(t, shop, web)
		got := snRefused(d)
		if n <= 53 {
			if len(got) != 2 || got[0] != "ns-a---shop ns-a SHARED_RELEASE" || got[1] != "ns-a---web ns-a SHARED_RELEASE" {
				t.Errorf("part of %d characters: refused %q", n, got)
			}
		} else if len(got) != 2 || got[0] != "ns-a---shop ns-a CHART_PART" || got[1] != "ns-a---web ns-a CHART_PART" {
			t.Errorf("part of %d characters: refused %q", n, got)
		}
	}
}

// An entry that its own value refuses takes no part in the shared rules: the
// other entry of the name stays accepted and the refused one is refused by its
// own rule alone. The refused values are real-shaped: a letter outside ASCII, a
// chart address one over its limit, a version one over its limit.
func TestAnEntryRefusedForItsOwnValueTakesNoPartInTheSharedRules(t *testing.T) {
	longAddress := "registry.example.com/charts/" + strings.Repeat("a", 512-len("registry.example.com/charts/")+1)
	if len(longAddress) != 513 {
		t.Fatalf("the long address has %d characters", len(longAddress))
	}
	atLimit := longAddress[:512]
	for _, mode := range []string{"standalone", "argo"} {
		for _, c := range []struct {
			name  string
			other []string
			rule  string
		}{
			{"a letter outside ASCII in the host", snEntry("ns-a---shop", "registry.ex\u00e4mple.com/charts/shop", "1.2.3"), "CHART_ADDRESS"},
			{"an address of 513 characters", snEntry("ns-a---shop", longAddress, "1.2.3"), "CHART_ADDRESS"},
			{"a version of 129 characters", snEntry("ns-a---shop", snAddrB, strings.Repeat("1", 129)), "VERSION"},
			{"a version with a blank", snEntry("ns-a---shop", snAddrB, "1.2.3 beta"), "VERSION"},
		} {
			t.Run(mode+" "+c.name, func(t *testing.T) {
				withAgentState(t)
				if mode == "argo" {
					WithArgo(t)
				}
				d := snExport(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), c.other)
				snExpect(t, d, []string{"ns-a---shop " + snAddrA + " 1.2.3"}, []string{"ns-a---shop ns-a " + c.rule})
			})
		}
		t.Run(mode+" an address of 512 characters is accepted and is another chart", func(t *testing.T) {
			withAgentState(t)
			if mode == "argo" {
				WithArgo(t)
			}
			d := snExport(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), snEntry("ns-a---shop", atLimit, "1.2.3"))
			// The chart part of 512-28 characters is over its limit in both modes:
			// refused by CHART_PART, and the other entry stays accepted.
			snExpect(t, d, []string{"ns-a---shop " + snAddrA + " 1.2.3"}, []string{"ns-a---shop ns-a CHART_PART"})
		})
	}
	// A product name with a letter outside ASCII is refused by PRODUCT and is no name.
	withAgentState(t)
	d := snExport(t, snEntry("ns-a---shop", snAddrA, "1.2.3"), snEntry("ns-a---Sh\u00f6p", snAddrB, "1.2.3"))
	if got := snAccepted(d); len(got) != 1 || got[0] != "ns-a---shop "+snAddrA+" 1.2.3" || len(d.Refused) != 1 || ruleNames(d.Refused[0].Rules) != "PRODUCT" {
		t.Errorf("accepted %q, refused %q", got, snRefused(d))
	}
}
