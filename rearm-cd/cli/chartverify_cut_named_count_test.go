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

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// The second form of the CHART_DIGEST sentence does not depend on how many
// usable digests ReARM names: when the first one agrees with the archive's
// digest at both ends, the sentence says that it differs between these ends
// for two, three and the most digests that are kept, as for one. The other
// named digests are digests of other charts, in the same algorithm or, as a
// release registered with a SHA-256 and a SHA-512 may be, in another.
func TestTheSecondFormOfTheSentenceHoldsForEveryCountOfNamedDigests(t *testing.T) {
	archive := positionArchive(t)
	for _, alg := range positionAlgorithms {
		for _, n := range []int{2, 3, maxDigests} {
			for _, mixed := range []bool{false, true} {
				t.Run(alg+"/"+strconv.Itoa(n)+"/mixed="+strconv.FormatBool(mixed), func(t *testing.T) {
					full := stdDigest(alg, archive)
					swap := byte('0')
					if full[40] == '0' {
						swap = '1'
					}
					pairs := []string{alg, full[:40] + string(swap) + full[41:]}
					for i := 1; i < n; i++ {
						other := alg
						if mixed {
							other = positionAlgorithms[(i+1)%len(positionAlgorithms)]
						}
						pairs = append(pairs, other, notTheDigest(other, i))
					}
					_, err := compareArchive(archive, uncheckedDigests(pairs...))
					var mismatch *digestMismatchError
					if !errors.As(err, &mismatch) {
						t.Fatalf("not a mismatch: %v", err)
					}
					want := fmt.Sprintf("refused by rearm-cd before install, rule CHART_DIGEST."+
						" The chart archive that was pulled has %s %s...%s."+
						" ReARM names a %s that differs between these ends for it (first of %d usable)."+
						" The deployment is left as it runs and nothing of this archive was installed."+
						" Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again.",
						alg, full[:8], full[len(full)-8:], alg, n)
					if got := chartDigestMessage(mismatch); got != want {
						t.Errorf("\n got %q\nwant %q", got, want)
					}
					if strings.Count(chartDigestMessage(mismatch), full[:8]+"..."+full[len(full)-8:]) != 1 {
						t.Errorf("the same text is shown twice: %q", chartDigestMessage(mismatch))
					}
				})
			}
		}
	}
}
