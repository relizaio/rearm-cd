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

// The rules SHARED_NAME and SHARED_RELEASE look at a list: the entries of one
// name, the names of one release. The tests here fix the position: a list of
// 1 to 6, 10 and 17 entries, where only the entry at one position differs, for
// every position, in each field the rule compares, one field at a time. A loop
// that stops at the third entry, skips the last one, or compares an entry only
// with its neighbour gives the same answer as the rule for the short lists of
// the older tests and a different one here.

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// spChart is the chart of one entry: address, version and digest (hex, or empty).
type spChart struct {
	address string
	version string
	hex     string
}

const (
	spHexA = "3a7bd3e2360a3d29eea436fcfb7e44c735d117c42d1c1835420b6b9942dd4f1b"
	spHexB = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

var (
	spAddr     = "registry.example.com/charts/shop"
	spLongPath = strings.Repeat("team-platform-", 20) + "charts"
	spLongVer  = "1.2.3-rc." + strings.Repeat("0123456789", 11) + "+build.5"
)

// spVariants are the pairs (the chart of the entries that agree, the chart of
// the one entry that differs): in each pair only one field differs.
var spVariants = []struct {
	field string
	name  string
	same  spChart
	other spChart
}{
	{"address", "another registry", spChart{spAddr, "1.2.3", spHexA}, spChart{"registry.example.org/mirror/shop", "1.2.3", spHexA}},
	{"address", "capitals in the host", spChart{spAddr, "1.2.3", spHexA}, spChart{"Registry.Example.com/charts/shop", "1.2.3", spHexA}},
	{"address", "a scheme", spChart{spAddr, "1.2.3", spHexA}, spChart{"oci://" + spAddr, "1.2.3", spHexA}},
	{"address", "a port", spChart{spAddr, "1.2.3", spHexA}, spChart{"registry.example.com:5000/charts/shop", "1.2.3", spHexA}},
	{"address", "a long path", spChart{spAddr, "1.2.3", spHexA}, spChart{"registry.example.com/" + spLongPath + "/shop", "1.2.3", spHexA}},
	{"version", "a patch", spChart{spAddr, "1.2.3", spHexA}, spChart{spAddr, "1.2.4", spHexA}},
	{"version", "a v prefix", spChart{spAddr, "1.2.3", spHexA}, spChart{spAddr, "v1.2.3", spHexA}},
	{"version", "build metadata", spChart{spAddr, "1.2.3", spHexA}, spChart{spAddr, "1.2.3+build.7", spHexA}},
	{"version", "a long version", spChart{spAddr, spLongVer, spHexA}, spChart{spAddr, spLongVer + "1", spHexA}},
	{"digest", "another digest", spChart{spAddr, "1.2.3", spHexA}, spChart{spAddr, "1.2.3", spHexB}},
	{"digest", "a digest on the one entry only", spChart{spAddr, "1.2.3", ""}, spChart{spAddr, "1.2.3", spHexA}},
	{"digest", "no digest on the one entry only", spChart{spAddr, "1.2.3", spHexA}, spChart{spAddr, "1.2.3", ""}},
}

// spSizes are the lengths of the lists: around the bounds a loop may have
// (3, 4, 5), a long list and a longer one.
var spSizes = []int{1, 2, 3, 4, 5, 6, 10, 17}

// spSpelling writes the group of the i-th entry of one name: two spellings
// (a capital and a blank, and the derived one) that are the same name.
func spSpelling(i int) string {
	if i%2 == 0 {
		return "ns-a---My Shop"
	}
	return "ns-a---my-shop"
}

func spEntry(group string, c spChart) []string {
	return []string{trRelease(group, "2.0.1"), snChart(group, c.address, c.version, c.hex)}
}

// spEntries is n entries of the name, the one at position k (0 based, -1 for
// none) with the chart other, the rest with the chart same. With noise, an
// entry of another name stands before, between and after them.
func spEntries(n, k int, same, other spChart, noise bool) [][]string {
	var out [][]string
	stray := func(i int) {
		if noise {
			out = append(out, spEntry(fmt.Sprintf("ns-a---Web %d", i), spChart{fmt.Sprintf("registry.example.org/other/web-%d", i), "2.0.0", ""}))
		}
	}
	stray(0)
	for i := 0; i < n; i++ {
		c := same
		if i == k {
			c = other
		}
		out = append(out, spEntry(spSpelling(i), c))
		stray(i + 1)
	}
	return out
}

// spStrays is what the entries of other names make of the answer: they are
// accepted, before and after, each its own name.
func spStrays(n int, noise bool) []string {
	out := []string{}
	if !noise {
		return out
	}
	for i := 0; i <= n; i++ {
		out = append(out, fmt.Sprintf("ns-a---web-%d registry.example.org/other/web-%d 2.0.0", i, i))
	}
	return out
}

// spDecode decodes the entries as given and reversed. As given, the refused
// and the accepted entries must be exactly the wanted ones, in order; reversed,
// the same ones in any order. It reports each difference with the label and
// never stops at the first.
func spDecode(t *testing.T, label string, entries [][]string, wantRefused, wantAccepted []string) {
	t.Helper()
	sorted := func(in []string) []string {
		out := append([]string{}, in...)
		sort.Strings(out)
		return out
	}
	for _, reversed := range []bool{false, true} {
		use := entries
		if reversed {
			use = nil
			for i := len(entries) - 1; i >= 0; i-- {
				use = append(use, entries[i])
			}
		}
		d := snExport(t, use...)
		gotRefused, gotAccepted := snRefused(d), snAccepted(d)
		if reversed {
			gotRefused, gotAccepted = sorted(gotRefused), sorted(gotAccepted)
			wantRefused, wantAccepted = sorted(wantRefused), sorted(wantAccepted)
		}
		if !reflect.DeepEqual(gotRefused, wantRefused) {
			t.Errorf("%s, reversed %v: refused %q, want %q", label, reversed, gotRefused, wantRefused)
		}
		if !reflect.DeepEqual(gotAccepted, wantAccepted) {
			t.Errorf("%s, reversed %v: accepted %q, want %q", label, reversed, gotAccepted, wantAccepted)
		}
	}
}

// Only the entry at one position differs, for every position and every list
// length: every entry of the name is refused with SHARED_NAME alone.
func TestEntryAtAnyPositionOfAListMakesTheWholeNameShared(t *testing.T) {
	withAgentState(t)
	for _, v := range spVariants {
		t.Run(v.field+" "+v.name, func(t *testing.T) {
			for _, noise := range []bool{false, true} {
				for _, n := range spSizes {
					if n < 2 {
						continue
					}
					for k := 0; k < n; k++ {
						want := []string{}
						for i := 0; i < n; i++ {
							want = append(want, "ns-a---my-shop ns-a SHARED_NAME")
						}
						label := fmt.Sprintf("%d entries, entry %d differs in the %s, strays %v", n, k+1, v.field, noise)
						spDecode(t, label, spEntries(n, k, v.same, v.other, noise), want, spStrays(n, noise))
					}
				}
			}
		})
	}
}

// The control: the same lists, every entry the same: nothing is refused, and
// every entry is accepted, in the order of the export.
func TestAListOfEqualEntriesOfOneNameStaysAcceptedAtAnyLength(t *testing.T) {
	withAgentState(t)
	for _, v := range spVariants {
		t.Run(v.field+" "+v.name, func(t *testing.T) {
			for _, c := range []spChart{v.same, v.other} {
				for _, noise := range []bool{false, true} {
					for _, n := range spSizes {
						want := []string{}
						for i := 0; i < n; i++ {
							want = append(want, "ns-a---my-shop "+c.address+" "+c.version)
						}
						if noise {
							strays := spStrays(n, true)
							want = append(strays[:1], interleave(want, strays[1:])...)
						}
						label := fmt.Sprintf("%d equal entries %+v, strays %v", n, c, noise)
						spDecode(t, label, spEntries(n, -1, c, c, noise), []string{}, want)
					}
				}
			}
		})
	}
}

// interleave puts the strays after the entries, one after each.
func interleave(entries []string, strays []string) []string {
	var out []string
	for i, e := range entries {
		out = append(out, e)
		if i < len(strays) {
			out = append(out, strays[i])
		}
	}
	return out
}

// An entry that breaks another rule takes no part in the comparison, at any
// position: its twins stay accepted, whatever the length of the list.
func TestAnEntryRefusedForAnotherRuleTakesNoPartAtAnyPosition(t *testing.T) {
	withAgentState(t)
	same := spChart{spAddr, "1.2.3", spHexA}
	bad := spChart{spAddr, "1.2.3\u00e9", spHexA}
	for _, n := range spSizes {
		for k := 0; k < n; k++ {
			wantAcc := []string{}
			for i := 0; i < n-1; i++ {
				wantAcc = append(wantAcc, "ns-a---my-shop "+spAddr+" 1.2.3")
			}
			label := fmt.Sprintf("%d entries, entry %d has a bad version", n, k+1)
			spDecode(t, label, spEntries(n, k, same, bad, false), []string{"ns-a---my-shop ns-a VERSION"}, wantAcc)
		}
	}
}

// spRelease is n entries of n names with n chart parts; the entry at position
// k takes the chart part of the entry at position j (another registry), so the
// names j and k hold one release and no other pair does.
func spRelease(n, j, k int) [][]string {
	var out [][]string
	for i := 0; i < n; i++ {
		group := fmt.Sprintf("ns-a---Shop %d", i)
		c := spChart{fmt.Sprintf("registry.example.com/charts/chart-%d", i), "1.2.3", ""}
		if i == k {
			c = spChart{fmt.Sprintf("registry.example.org/mirror/chart-%d", j), "1.2.3", ""}
		}
		out = append(out, spEntry(group, c))
	}
	return out
}

// Two names of a list hold one release, at any two positions of a list of any
// length: exactly those two names are refused with SHARED_RELEASE.
func TestTwoNamesAtAnyPositionsOfAListHoldingOneReleaseAreRefused(t *testing.T) {
	withAgentState(t)
	for _, n := range spSizes {
		for j := 0; j < n; j++ {
			for k := j + 1; k < n; k++ {
				wantAcc := []string{}
				for i := 0; i < n; i++ {
					if i != j && i != k {
						wantAcc = append(wantAcc, fmt.Sprintf("ns-a---shop-%d registry.example.com/charts/chart-%d 1.2.3", i, i))
					}
				}
				wantRef := []string{
					fmt.Sprintf("ns-a---shop-%d ns-a SHARED_RELEASE", j),
					fmt.Sprintf("ns-a---shop-%d ns-a SHARED_RELEASE", k),
				}
				label := fmt.Sprintf("%d names, positions %d and %d hold one release", n, j+1, k+1)
				spDecode(t, label, spRelease(n, j, k), wantRef, wantAcc)
			}
		}
	}
}

// The control: n names with n chart parts, no pair shares: all accepted.
func TestNamesWithTheirOwnChartPartsAtAnyLengthStayAccepted(t *testing.T) {
	withAgentState(t)
	for _, n := range spSizes {
		wantAcc := []string{}
		for i := 0; i < n; i++ {
			wantAcc = append(wantAcc, fmt.Sprintf("ns-a---shop-%d registry.example.com/charts/chart-%d 1.2.3", i, i))
		}
		spDecode(t, fmt.Sprintf("%d names with their own chart parts", n), spRelease(n, 0, -1), []string{}, wantAcc)
	}
}

// One release held by n names, at every length: all n are refused.
func TestOneReleaseHeldByManyNamesRefusesEveryOne(t *testing.T) {
	withAgentState(t)
	for _, n := range spSizes {
		if n < 2 {
			continue
		}
		var entries [][]string
		var want []string
		for i := 0; i < n; i++ {
			c := spChart{fmt.Sprintf("registry-%d.example.com/charts/shop", i), "1.2.3", ""}
			entries = append(entries, spEntry(fmt.Sprintf("ns-a---Shop %d", i), c))
			want = append(want, fmt.Sprintf("ns-a---shop-%d ns-a SHARED_RELEASE", i))
		}
		spDecode(t, fmt.Sprintf("%d names on one release", n), entries, want, []string{})
	}
}
