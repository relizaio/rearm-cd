package cli

// Round 3 pin of the TPF-363 mutation hop: a count line counts as the line of
// the bound only at the 8 KiB border, where the bound puts it. It uses lineOf
// and letters of secret_bound_pins_test.go.

import "testing"

// A text that holds a count line of its own somewhere after the border (one
// byte after it, or far in) is a text like any other: the line is not at the
// place the bound puts it, so the text is cut to the first 8192 bytes, the
// count line and the last 8192 bytes, and the result is left as it is by a
// second pass.
func TestACountLineAfterTheBorderDoesNotMakeATextBoundedAlready(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	line := lineOf(5)
	for _, c := range []struct{ gap, tail int }{
		{1, 8192}, {2, 8192}, {1, 8172}, {1, 8180}, {4000, 4192}, {5000, 3192}, {8193, 0}, {8193, 100}, {9000, 0}, {9000, 8192}, {50000, 100}, {50000, 8192},
	} {
		in := letters(8192+c.gap) + line + letters(c.tail)
		if len(in) <= 16384 {
			t.Fatalf("gap %d tail %d: the text of %d bytes is not above the bound, the case proves nothing", c.gap, c.tail, len(in))
		}
		want := in[:8192] + lineOf(len(in)-16384) + in[len(in)-8192:]
		got := Shown(in)
		if got != want {
			t.Fatalf("gap %d tail %d: a text of %d bytes came out as %d bytes and is not the first 8192, the count line and the last 8192", c.gap, c.tail, len(in), len(got))
		}
		if again := Shown(got); again != got {
			t.Fatalf("gap %d tail %d: the output rule applied twice is not the output rule applied once", c.gap, c.tail)
		}
	}
}
