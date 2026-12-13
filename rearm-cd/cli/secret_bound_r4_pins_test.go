package cli

// Round 4 pin of the TPF-363 hop (the mutant tester's T-6): the count of the
// line of the bound has at most 19 digits, so a count line of a program's own
// with a longer number does not make a text bounded already.

import (
	"strings"
	"testing"
)

func TestACountLineWithAVeryLongNumberDoesNotMakeATextBoundedAlready(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	for _, digits := range []int{19, 20, 21, 5000, 100000} {
		line := "\n[" + strings.Repeat("9", digits) + " bytes not shown]\n"
		in := letters(8192) + line + letters(8192)
		wantBounded := digits <= 19
		if len(in) <= 16384 {
			t.Fatalf("%d digits: the text of %d bytes is not above the bound, the case proves nothing", digits, len(in))
		}
		got := Shown(in)
		if wantBounded {
			// a 19-digit count at the border with 8192 after it is the bound's own shape
			if got != in {
				t.Fatalf("%d digits: a count line of the bound's own shape was cut (%d bytes in, %d out)", digits, len(in), len(got))
			}
			continue
		}
		want := in[:8192] + lineOf(len(in)-16384) + in[len(in)-8192:]
		if got != want {
			t.Fatalf("%d digits: a text of %d bytes came out as %d bytes and is not the first 8192, the count line and the last 8192", digits, len(in), len(got))
		}
		if again := Shown(got); again != got {
			t.Fatalf("%d digits: the output rule applied twice is not the output rule applied once", digits)
		}
	}
}
