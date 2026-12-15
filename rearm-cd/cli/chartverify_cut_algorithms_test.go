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
	"strings"
	"testing"
)

// When the two cuts are equal, the second form of the CHART_DIGEST sentence
// names the algorithm of the first usable digest, for sha384 and sha512 as
// for sha256. The archive is compared for real and the named digest differs
// from the archive's only in one character between the ends, written in
// capitals as the hub may write it.
func TestTheSecondFormOfTheSentenceNamesTheAlgorithmOfTheNamedDigest(t *testing.T) {
	archive := positionArchive(t)
	for _, alg := range []string{"sha384", "sha512"} {
		t.Run(alg, func(t *testing.T) {
			full := stdDigest(alg, archive)
			swap := byte('0')
			if full[40] == '0' {
				swap = '1'
			}
			named := strings.ToUpper(full[:40] + string(swap) + full[41:])
			_, err := compareArchive(archive, uncheckedDigests(alg, named))
			var mismatch *digestMismatchError
			if !errors.As(err, &mismatch) {
				t.Fatalf("not a mismatch: %v", err)
			}
			want := fmt.Sprintf("refused by rearm-cd before install, rule CHART_DIGEST."+
				" The chart archive that was pulled has %s %s...%s."+
				" ReARM names a %s that differs between these ends for it (first of 1 usable)."+
				" The deployment is left as it runs and nothing of this archive was installed."+
				" Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again.",
				alg, full[:8], full[len(full)-8:], alg)
			if got := chartDigestMessage(mismatch); got != want {
				t.Errorf("\n got %q\nwant %q", got, want)
			}
		})
	}
}
