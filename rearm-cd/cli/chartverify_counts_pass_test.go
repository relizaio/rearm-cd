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

// TPF-343 child 1, mutation round: the counts of the line "export checked"
// are the counts of the pass that logged it, not of the passes before. Each
// case runs one pass with a entries without a usable digest and b entries
// whose chart matches no digest named, and then a pass with b and a (one more
// of the first kind when they are equal), for a and b of 0 to 6 and 10; each
// line shows its own pass.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

func countedEntries(without, mismatch int) (string, []cli.TestEntry) {
	var names []string
	var entries []cli.TestEntry
	for i := 1; i <= without+mismatch; i++ {
		ns := fmt.Sprintf("ns-c%02d", i)
		names = append(names, ns)
		e := entry(ns+"---shop", chartAddress)
		if i <= without {
			e.HashAlg, e.Hash = "", ""
		} else {
			e.HashAlg, e.Hash = "SHA-256", cvOtherSha256
		}
		entries = append(entries, e)
	}
	return strings.Join(names, " "), entries
}

func TestTheCountsOfTheSummaryAreThoseOfTheOnePassThatLoggedIt(t *testing.T) {
	for _, c := range []struct{ a, b int }{{1, 0}, {0, 1}, {1, 1}, {2, 3}, {3, 2}, {4, 4}, {5, 1}, {1, 5}, {6, 6}, {10, 3}, {3, 10}} {
		t.Run(fmt.Sprintf("a=%d b=%d", c.a, c.b), func(t *testing.T) {
			inWorkspace(t)
			logs := cli.ObserveLog(t)
			passes := [][2]int{{c.a, c.b}, {c.b, c.a}}
			if c.a == c.b {
				passes[1] = [2]int{c.a + 1, c.b}
			}
			for n, p := range passes {
				namespaces, entries := countedEntries(p[0], p[1])
				before := len(logs.FilterMessage("export checked").All())
				cvPass(t, cvWorld{export: cli.ExportJSON(entries...), pull: cvFixture(t, cvFirst), values: cvValues, namespaces: namespaces})
				lines := logs.FilterMessage("export checked").All()
				if len(lines) != before+1 {
					t.Fatalf("pass %d: %d summary lines, want %d", n+1, len(lines), before+1)
				}
				ctx := lines[len(lines)-1].ContextMap()
				if ctx["withoutDigest"] != int64(p[0]) || ctx["digestMismatch"] != int64(p[1]) {
					t.Errorf("pass %d: withoutDigest %v, digestMismatch %v, want %d and %d", n+1, ctx["withoutDigest"], ctx["digestMismatch"], p[0], p[1])
				}
			}
		})
	}
}
