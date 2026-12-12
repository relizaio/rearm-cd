package cli

// T-2 pin of the TPF-363 mutation round 1: isBounded takes a text as already
// bounded only when what follows its count line is boundHalf bytes or less, as
// the bound itself makes it. It uses lineOf and letters of
// secret_bound_pins_test.go.

import "testing"

// A text that holds a count line of its own at the 8 KiB border is a text
// like any other: it is bounded to the first 8 KiB, one line with the count of
// what is not shown and the last 8 KiB, whatever follows the line; only the
// result of the bound itself (a tail of 8192 bytes or less) is left as it is.
func TestATextWithACountLineOfItsOwnIsBoundedLikeAnyOtherAboveASixteenKibTail(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	line := lineOf(5)
	for _, tail := range []int{8191, 8192} {
		in := letters(8192) + line + letters(tail)
		if got := Shown(in); got != in {
			t.Fatalf("a tail of %d: a bounded text was cut again (%d bytes out of %d)", tail, len(got), len(in))
		}
	}
	for _, tail := range []int{8193, 8194, 9000, 12000, 16383, 16384, 16385, 20000, 40000} {
		in := letters(8192) + line + letters(tail)
		want := in[:8192] + lineOf(len(in)-16384) + in[len(in)-8192:]
		got := Shown(in)
		if got != want {
			t.Fatalf("a tail of %d: a text of %d bytes came out as %d bytes and is not the first 8192, the count line and the last 8192", tail, len(in), len(got))
		}
		if len(got) > 16384+len(lineOf(len(in)-16384)) {
			t.Fatalf("a tail of %d: %d bytes out, the bound is 16384 and its line", tail, len(got))
		}
		if again := Shown(got); again != got {
			t.Fatalf("a tail of %d: the output rule applied twice is not the output rule applied once", tail)
		}
	}
}
