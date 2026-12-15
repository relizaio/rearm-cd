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

// TPF-343 child 1, mutation round: the digests of an entry as a value (the
// hashes of the export with fewer values than algorithms, empty values at any
// position, the copy that All gives), the place of the two new rules in the
// fixed order, and the one fixed sentence of a rule that is the only one.

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// More algorithms than values: the pairs that have both are looked at, the
// others are left out, for N of 1 to 6 and 10 algorithms and every number of
// values from none to N+1. A panic is a failed assertion here.
func TestAnEntryWithMoreAlgorithmsThanValuesKeepsTheCompletePairs(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 6, 10} {
		var algs, vals []string
		for j := 1; j <= n+1; j++ {
			algs = append(algs, []string{"SHA-256", "sha-384", "SHA-512"}[(j-1)%3])
			vals = append(vals, notTheDigest(positionAlgorithms[(j-1)%3], j))
		}
		for have := 0; have <= n+1; have++ {
			t.Run(fmt.Sprintf("n=%d values=%d", n, have), func(t *testing.T) {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("a panic: %v", r)
					}
				}()
				ds, err := parseDigests(algs[:n], vals[:have])
				want := min(n, have)
				if err != nil || ds.Len() != want {
					t.Errorf("%d digests, %v, want %d", ds.Len(), err, want)
				}
				for j, d := range ds.All() {
					if d.Hex() != vals[j] {
						t.Errorf("digest %d is %s", j+1, d.Hex())
					}
				}
			})
		}
	}
}

// A hash with no value is no digest, wherever it stands: it is left out and
// does not count towards the sixteen that are kept; the first of the entry may
// be one of them.
func TestAnEmptyHashAtAnyPositionIsLeftOutAndDoesNotCountTowardsSixteen(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 6, 10, 16, 17, 18} {
		var algs, vals []string
		for j := 1; j <= n; j++ {
			algs = append(algs, "SHA-256")
			vals = append(vals, notTheDigest("sha256", j))
		}
		for k := 1; k <= n; k++ {
			empty := append([]string(nil), vals...)
			empty[k-1] = ""
			ds, err := parseDigests(algs, empty)
			var want []string
			for j := 1; j <= n && len(want) < 16; j++ {
				if j != k {
					want = append(want, vals[j-1])
				}
			}
			if err != nil || ds.Len() != len(want) {
				t.Errorf("N=%d k=%d: %d kept, %v, want %d", n, k, ds.Len(), err, len(want))
				continue
			}
			for j, d := range ds.All() {
				if d.IsZero() || d.Hex() != want[j] {
					t.Errorf("N=%d k=%d: kept[%d] is %q", n, k, j, d.Hex())
				}
			}
		}
	}
}

// All gives a copy: writing into it does not change the digests.
func TestWhatAllGivesIsACopyOfTheDigests(t *testing.T) {
	ds := uncheckedDigests("sha256", strings.Repeat("a", 64), "sha384", strings.Repeat("b", 96))
	got := ds.All()
	got[0] = uncheckedDigest("sha512", strings.Repeat("c", 128))
	got = append(got[:1], got[1:]...)
	if again := ds.All(); again[0].Algorithm() != "sha256" || again[0].Hex() != strings.Repeat("a", 64) || len(again) != 2 {
		t.Errorf("the digests are %v", again)
	}
}

// The fixed order of the reported rules holds the two rules of this task last,
// the one about an archive before the one about no digest, after the
// credential rules, and every pair of neighbours is in it.
func TestTheFixedOrderOfAllTheRulesEndsWithTheTwoDigestRules(t *testing.T) {
	want := []Rule{"GROUP", "NAMESPACE", "PRODUCT", "NAME", "CHART_ADDRESS", "CHART_PART", "VERSION", "DIGEST",
		"VALUES_FILE", "APP_VERSION", "DIRECTORY_NAME", "RECORD", "LAST_VERSION", "CHART_ARCHIVE",
		"CREDENTIAL_HOST", "CREDENTIAL_NO_HOST", "CHART_DIGEST", "CHART_NO_DIGEST"}
	var reversed []Rule
	for i := len(want) - 1; i >= 0; i-- {
		reversed = append(reversed, want[i], want[i])
	}
	if got := sortRules(reversed); !reflect.DeepEqual(got, want) {
		t.Fatalf("all rules, reversed and twice: %q", got)
	}
	for i := 0; i+1 < len(want); i++ {
		if got := sortRules([]Rule{want[i+1], want[i]}); !reflect.DeepEqual(got, []Rule{want[i], want[i+1]}) {
			t.Errorf("%s and %s: %q", want[i], want[i+1], got)
		}
	}
}

// The sentence of CHART_NO_DIGEST is the one of an entry that broke that rule
// alone; with another rule before it or after it the entry gets the sentence
// of the rules, in the fixed order, naming both.
func TestTheSentenceOfNoDigestIsGivenOnlyToAnEntryThatBrokeNothingElse(t *testing.T) {
	alone := refusalMessage([]Rule{RuleChartNoDigest})
	if !strings.HasPrefix(alone, "refused by rearm-cd before any download, rule CHART_NO_DIGEST.") {
		t.Fatalf("alone: %q", alone)
	}
	for _, other := range []Rule{RuleGroup, RuleVersion, RuleChartArchive, RuleCredentialHost, RuleChartDigest} {
		for _, rules := range [][]Rule{{RuleChartNoDigest, other}, {other, RuleChartNoDigest}} {
			got := refusalMessage(rules)
			if !strings.HasPrefix(got, "refused by rearm-cd before any command, rules "+string(rules[0])+", "+string(rules[1])+".") {
				t.Errorf("%v: %q", rules, got)
			}
		}
	}
}

// A deployment written as JSON holds its fields and not the list of digests of
// the chart (that list is what the entry names, and the records and reports of
// the agent are made from the fields).
func TestADeploymentAsJsonHoldsNoListOfDigests(t *testing.T) {
	rd := fixtureDeployment("1.2.3", "sha256", firstSha256, "sha384", strings.Repeat("a", 96))
	b, err := json.Marshal(rd)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		t.Fatal(err)
	}
	var got []string
	for k := range keys {
		got = append(got, k)
	}
	sortStrings(got)
	want := []string{"AppVersion", "ArtHash", "ArtUri", "ArtVersion", "ConfigFile", "IntegrationType", "Name", "Namespace", "Product"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the fields are %v, want %v", got, want)
	}
}
