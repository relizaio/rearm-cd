package cli

// Round 5 pins of the TPF-363 mutation hop (the mutant tester's T-7): the
// output rule is applied ONCE, the value rule, the shape rules and the bound
// last. The rules run again over the result of the bound are not a no-op: they
// read a text the bound has cut, so a patch block whose closing line was cut
// away is masked to the end of the text, a word glued before a shape token
// at the start of the kept half is no longer glued, and a registered text that
// is part of the mask changes the mask. These tests give the exact text of one
// application. They use lineOf and letters of secret_bound_pins_test.go.

import (
	"strings"
	"testing"
)

// shownOnceFiller is a filler of short words with blanks: a long run of word
// characters makes the first shape rule quadratic.
func shownOnceFiller(n int) string {
	const w = "alpha beta gamma delta "
	return strings.Repeat(w, n/len(w)+1)[:n]
}

// A patch block of kubectl whose start is in the first half of a long output
// and whose closing line is not: the first pass keeps the start and masks the
// body, the closing line follows within 31 bytes of the start, and the border
// at 8192 falls inside them. The bound keeps the start, drops the closing
// line and leaves the last 8 KiB visible; a second pass over the result would
// read a block with no closing line and mask everything to the end.
func TestTheOutputRuleAppliedOnceKeepsTheLastHalfWhenTheBorderFallsInAPatchBlock(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	const block = "applying patch:\nSECRETDATA\nto:\n"
	const masked = "applying patch:\n[REDACTED]\nto:\n"
	for _, start := range []int{8172, 8160, 8161, 8166, 8176, 8180, 8190, 8191, 8192, 8193, 8200} {
		tail := shownOnceFiller(20000)
		in := shownOnceFiller(start) + block + tail
		pre := shownOnceFiller(start) + masked + tail
		if len(in) != len(pre) || len(in) <= 16384 {
			t.Fatalf("start %d: the texts are %d and %d bytes, not the same length above the bound", start, len(in), len(pre))
		}
		want := pre[:8192] + lineOf(len(pre)-16384) + pre[len(pre)-8192:]
		got := Shown(in)
		if got != want {
			t.Fatalf("start %d: %d bytes in, %d bytes out, want %d: the last half is %q, the first half ends %q",
				start, len(in), len(got), len(want), got[len(got)-24:], got[8160:8192])
		}
		if !strings.HasSuffix(got, tail[len(tail)-8192:]) || strings.Contains(got, "SECRETDATA") {
			t.Fatalf("start %d: the last 8 KiB are not shown or the body of the patch is", start)
		}
	}
}

// A word glued before a shape token is not a match of the first pass. When the
// border falls so that the kept half starts at the token, the text of the
// first pass is the text shown: the rules are not run again over the half.
func TestTheOutputRuleAppliedOnceLeavesAShapeTokenGluedToAWordAtTheStartOfTheKeptHalf(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	for _, token := range []string{"pwd=1abc ", "auth: abcdef ", "eyJabcdef.ghijkl.mnopqr "} {
		for _, n := range []int{16385, 16386, 17085, 20000, 28203} {
			b := []byte(shownOnceFiller(n))
			at := n - 8192
			b[at-1] = 'x'
			copy(b[at:], token)
			in := string(b)
			want := in[:8192] + lineOf(n-16384) + in[n-8192:]
			got := Shown(in)
			if got != want {
				t.Fatalf("%q at the start of the kept half of %d bytes: %d bytes out, want %d, the kept half starts %q",
					token, n, len(got), len(want), got[8192+len(lineOf(n-16384)):][:24])
			}
		}
	}
}

// A registered text that is part of the mask: the value rule replaces it by
// the mask once, and the mask is not read again.
func TestTheOutputRuleAppliedOnceMasksARegisteredTextThatIsPartOfTheMaskOnce(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	registerStandingText("REDACTED")
	if got, want := Shown("a REDACTED b"), "a [REDACTED] b"; got != want {
		t.Fatalf("a text that is part of the mask: got %q, want %q", got, want)
	}
	in := shownOnceFiller(8180) + "REDACTED" + shownOnceFiller(9000)
	want := shownOnceFiller(8180) + "[REDACTED]" + shownOnceFiller(9000)
	want = want[:8192] + lineOf(len(want)-16384) + want[len(want)-8192:]
	if got := Shown(in); got != want {
		t.Fatalf("a text that is part of the mask at the border: %d bytes out, want %d", len(Shown(in)), len(want))
	}
}
