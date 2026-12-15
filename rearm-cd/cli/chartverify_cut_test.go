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
	"strings"
	"testing"
)

// T-5920: the sentence of CHART_DIGEST shows the first eight and the last
// eight characters of each digest. When the two cuts are equal it shows the
// archive's cut once and says that the named digest differs between these
// ends, so a refusal never shows two equal digest texts.
func TestTheSentenceShowsBothEndsOfEachDigestAndSaysWhenTheyAgree(t *testing.T) {
	const computed = "de7066b94a3dfa104329ecfc8b35508bdb92424e0e964cee61fab7b67bdc12e9"
	const head = "refused by rearm-cd before install, rule CHART_DIGEST. The chart archive that was pulled has sha256 de7066b9...7bdc12e9. "
	const tail = " The deployment is left as it runs and nothing of this archive was installed. Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again."
	for _, c := range []struct {
		name, named, want string
		digestTexts       int
	}{
		{"the last character", "de7066b94a3dfa104329ecfc8b35508bdb92424e0e964cee61fab7b67bdc12e8",
			"refused by rearm-cd before install, rule CHART_DIGEST. The chart archive that was pulled has sha256 de7066b9...7bdc12e9. ReARM names sha256 de7066b9...7bdc12e8 for it (first of 1 usable). The deployment is left as it runs and nothing of this archive was installed. Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again.", 2},
		{"the first character", "ee7066b94a3dfa104329ecfc8b35508bdb92424e0e964cee61fab7b67bdc12e9",
			"refused by rearm-cd before install, rule CHART_DIGEST. The chart archive that was pulled has sha256 de7066b9...7bdc12e9. ReARM names sha256 ee7066b9...7bdc12e9 for it (first of 1 usable). The deployment is left as it runs and nothing of this archive was installed. Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again.", 2},
		{"the last character in capitals", "DE7066B94A3DFA104329ECFC8B35508BDB92424E0E964CEE61FAB7B67BDC12E8",
			"refused by rearm-cd before install, rule CHART_DIGEST. The chart archive that was pulled has sha256 de7066b9...7bdc12e9. ReARM names sha256 de7066b9...7bdc12e8 for it (first of 1 usable). The deployment is left as it runs and nothing of this archive was installed. Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again.", 2},
		{"a character between the ends", "de7066b94a3dfa104329ecfc8b35518bdb92424e0e964cee61fab7b67bdc12e9",
			"refused by rearm-cd before install, rule CHART_DIGEST. The chart archive that was pulled has sha256 de7066b9...7bdc12e9. ReARM names a sha256 that differs between these ends for it (first of 1 usable). The deployment is left as it runs and nothing of this archive was installed. Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again.", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := chartDigestMessage(&digestMismatchError{algorithm: "sha256", computed: computed,
				named: []Digest{uncheckedDigest("sha256", c.named)}})
			if got != c.want {
				t.Errorf("\n got %q\nwant %q", got, c.want)
			}
			if !strings.HasPrefix(got, head) || !strings.HasSuffix(got, tail) {
				t.Errorf("the words around the digests changed: %q", got)
			}
			if len(got) > 400 || strings.ContainsAny(got, ":=") {
				t.Errorf("%d characters, or a colon or an equals sign", len(got))
			}
			if n := strings.Count(got, "..."); n != c.digestTexts {
				t.Errorf("%d digest texts, want %d", n, c.digestTexts)
			}
		})
	}
}
