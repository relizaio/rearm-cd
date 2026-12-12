package cli

// Pins for the bound and the output rule of secret.go.

import (
	"fmt"
	"strings"
	"testing"
)

func lineOf(n int) string { return fmt.Sprintf("\n[%d bytes not shown]\n", n) }

func letters(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + i%26)
	}
	return string(b)
}

func TestTheBoundCutsAtSixteenKibAndCountsWhatItDrops(t *testing.T) {
	clearSecretSetsForTest()
	same := letters(16384)
	if got := boundOutput(same); got != same {
		t.Fatalf("16384 bytes were cut to %d", len(got))
	}
	if got := Shown(same); got != same {
		t.Fatalf("Shown cut 16384 bytes to %d", len(got))
	}
	for _, n := range []int{16385, 16390, 20000, 100000} {
		in := letters(n)
		want := in[:8192] + lineOf(n-16384) + in[n-8192:]
		got := boundOutput(in)
		if got != want {
			t.Fatalf("%d bytes: %d bytes out\n head %q\n line %q", n, len(got), got[:20], got[8190:8230])
		}
		if len(got) != 16384+len(lineOf(n-16384)) {
			t.Fatalf("%d bytes: the length %d", n, len(got))
		}
		if boundOutput(got) != got || Shown(in) != want || Shown(Shown(in)) != want {
			t.Fatalf("%d bytes: the bound applied twice gives another text", n)
		}
	}
}

func TestATextThatIsAlreadyBoundedIsLeftAsItIs(t *testing.T) {
	clearSecretSetsForTest()
	line := lineOf(77)
	cut := func(in string) string {
		return in[:8192] + lineOf(len(in)-16384) + in[len(in)-8192:]
	}
	for _, tail := range []int{8192, 8191, 8000} {
		in := letters(8192) + line + letters(tail)
		if len(in) <= 16384 {
			continue
		}
		if got := boundOutput(in); got != in {
			t.Fatalf("a bounded text with a tail of %d was cut again", tail)
		}
	}
	for name, in := range map[string]string{
		"a tail of 16385":     letters(8192) + line + letters(16385),
		"a tail of 20000":     letters(8192) + line + letters(20000),
		"the line one late":   letters(8193) + line + letters(8192),
		"the line one early":  letters(8191) + line + letters(8192),
		"no line break after": letters(8192) + strings.TrimSuffix(line, "\n") + "x" + letters(8192),
		"no count":            letters(8192) + "\n[ bytes not shown]\n" + letters(8192),
		"a count of letters":  letters(8192) + "\n[x bytes not shown]\n" + letters(8192),
		"another words":       letters(8192) + "\n[77 bytes shown]\n" + letters(8192),
	} {
		want := cut(in)
		if got := boundOutput(in); got != want || got == in {
			t.Fatalf("%s: the text was left as it is or cut wrongly (%d bytes out of %d)", name, len(got), len(in))
		}
	}
}

func TestTheOutputRuleIsTheValueRuleThenTheShapesThenTheBound(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	NewSecret("VALUE-ZZZ9")
	in := "password=hunter22 and VALUE-ZZZ9 " + letters(20000)
	want := "[REDACTED] and [REDACTED] " + letters(20000)
	want = want[:8192] + lineOf(len(want)-16384) + want[len(want)-8192:]
	if got := Shown(in); got != want {
		t.Fatalf("Shown\n got: %q\nwant: %q", got[:60], want[:60])
	}
	if got := Shown("password=hunter22"); got != "[REDACTED]" {
		t.Fatalf("the shape rule alone: %q", got)
	}
	if got := Shown("a VALUE-ZZZ9 b"); got != "a [REDACTED] b" {
		t.Fatalf("the value rule alone: %q", got)
	}
	// A value with a blank in it is masked before a shape can cut it in two.
	NewSecret("abcdefgh ijklmnop")
	if got := Shown("password=abcdefgh ijklmnop"); got != "[REDACTED]" {
		t.Fatalf("the shape rule came first: %q", got)
	}
	// What the value rule leaves in the place of a text is not a text the
	// shape rules take apart again.
	if got := Shown("Authorization: Bearer VALUE-ZZZ9 end"); got != "[REDACTED] [REDACTED] end" {
		t.Fatalf("the order of the rules: %q", got)
	}
}

// The count of the line between the ends is any number: the output rule
// applied to its own result gives that result, whatever digits the count has.
func TestTheBoundLineIsRecognisedForACountOfAnyDigits(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	for _, dropped := range []int{1, 9, 10, 11, 22, 33, 44, 55, 66, 77, 88, 99, 100, 1000, 90909, 1032192} {
		in := letters(16384 + dropped)
		want := in[:8192] + lineOf(dropped) + in[len(in)-8192:]
		once := Shown(in)
		if once != want || len(once) != 16384+len(lineOf(dropped)) {
			t.Fatalf("a count of %d: %d bytes out of %d", dropped, len(once), len(in))
		}
		if twice := Shown(once); twice != once {
			t.Fatalf("a count of %d: the output rule applied twice is not once (%d bytes, then %d)", dropped, len(once), len(twice))
		}
		if again := boundOutput(once); again != once {
			t.Fatalf("a count of %d: the bound applied twice is not once", dropped)
		}
	}
}
