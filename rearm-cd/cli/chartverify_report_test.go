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

// TPF-343 child 1, mutation round: the two lines "chart refused" and the
// sentence of CHART_DIGEST for entries that name N = 1 to 6, 10 and 16 digests
// (the first of them is the one the sentence shows, all of them are in the
// line, in their order and in lower case), and for a key and a namespace that
// are not what the rules let through (the layer that escapes them is pinned
// on its own).

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// distinctNamed gives n usable digests of the three algorithms in turn, each
// with a value of its own, written in capitals as the hub may write them.
func distinctNamed(n int) []string {
	var pairs []string
	for j := 1; j <= n; j++ {
		alg := positionAlgorithms[(j-1)%3]
		pairs = append(pairs, alg, strings.ToUpper(notTheDigest(alg, 100+j)))
	}
	return pairs
}

// cutEnds is what the sentence of CHART_DIGEST shows of a whole digest: the
// first eight characters, three full stops and the last eight, in lower case.
// It builds only the expected text of a test.
func cutEnds(digest string) string {
	digest = strings.ToLower(digest)
	return digest[:8] + "..." + digest[len(digest)-8:]
}

func TestTheRefusalNamesTheFirstOfNDigestsInTheSentenceAndAllOfThemInTheLine(t *testing.T) {
	archive := positionArchive(t)
	for _, n := range positionSizes {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			withAgentState(t)
			DrainDeployFailures()
			t.Cleanup(func() { DrainDeployFailures() })
			logs := observeLog(t)
			pairs := distinctNamed(n)
			_, err := compareArchive(archive, uncheckedDigests(pairs...))
			var mismatch *digestMismatchError
			if !errors.As(err, &mismatch) {
				t.Fatalf("%v", err)
			}
			reportChartDigestRefusal(uncheckedName("ns-a---shop"), uncheckedNamespace("ns-a"), mismatch)
			var named []any
			for i := 0; i < len(pairs); i += 2 {
				named = append(named, pairs[i]+":"+strings.ToLower(pairs[i+1]))
			}
			lines := logs.FilterMessage("chart refused").All()
			if len(lines) != 1 {
				t.Fatalf("%d lines", len(lines))
			}
			first := lines[0].ContextMap()
			wantComputed := pairs[0] + ":" + stdDigest(pairs[0], archive)
			if first["computed"] != wantComputed || !reflect.DeepEqual(first["named"], named) {
				t.Errorf("computed %v, named %v\nwant %v, %v", first["computed"], first["named"], wantComputed, named)
			}
			events := DrainDeployFailures()
			wantSentence := fmt.Sprintf("refused by rearm-cd before install, rule CHART_DIGEST. The chart archive that was pulled has %s %s. ReARM names %s %s for it (first of %d usable). The deployment is left as it runs and nothing of this archive was installed. Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again.",
				pairs[0], cutEnds(stdDigest(pairs[0], archive)), pairs[0], cutEnds(pairs[1]), n)
			if len(events) != 1 || events[0].Message != wantSentence {
				t.Errorf("the events are %+v\nwant the sentence %q", events, wantSentence)
			}
		})
	}
}

// The line of a refusal escapes the key and the namespace by itself, whatever
// the rules before it let through, in both rules; the controls are the names
// the rules allow, which stay as they are.
func TestTheLinesOfBothRefusalsEscapeTheKeyAndTheNamespaceThemselves(t *testing.T) {
	for _, c := range []struct{ name, namespace, key, ns string }{
		{"ns-a---shop", "ns-a", "ns-a---shop", "ns-a"},
		{"ns-a---Caf\u00e9 Shop", "ns-\u00e9", `ns-a---Caf\xc3\xa9 Shop`, `ns-\xc3\xa9`},
		{"ns-a---sh\nop", "ns\x1b[31m-a", `ns-a---sh\x0aop`, `ns\x1b[31m-a`},
		{`ns-a---back\slash`, "ns\tb", `ns-a---back\\slash`, `ns\x09b`},
	} {
		t.Run(c.key, func(t *testing.T) {
			withAgentState(t)
			DrainDeployFailures()
			t.Cleanup(func() { DrainDeployFailures() })
			logs := observeLog(t)
			_, err := compareArchive([]byte("abc"), uncheckedDigests("sha256", emptySha256))
			var mismatch *digestMismatchError
			if !errors.As(err, &mismatch) {
				t.Fatalf("%v", err)
			}
			reportChartDigestRefusal(uncheckedName(c.name), uncheckedNamespace(c.namespace), mismatch)
			rd := uncheckedDeployment(c.name, c.namespace, "Shop", "registry.example.com/charts/shop", "1.2.3", "", "")
			if !CheckChartDigest(rd) {
				t.Fatal("an entry without a digest was not refused")
			}
			lines := logs.FilterMessage("chart refused").All()
			if len(lines) != 2 {
				t.Fatalf("%d lines", len(lines))
			}
			for i, line := range lines {
				m := line.ContextMap()
				if m["key"] != c.key || m["namespace"] != c.ns {
					t.Errorf("line %d: key %q namespace %q, want %q %q", i+1, m["key"], m["namespace"], c.key, c.ns)
				}
			}
		})
	}
}
