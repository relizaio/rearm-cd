package cli

// Round 4 pins of the TPF-363 mutation hop, for the line of the bound
// (boundLine and isBounded): which texts at the 8 KiB border are the bound's
// own line and which are not. It uses lineOf and letters of
// secret_bound_pins_test.go.

import "testing"

// Only the bound's own line, a line break, an ASCII count of one to nineteen
// digits, the words, a line break, makes a text bounded already. Each text
// below is 16385 bytes long, one above the bound, with a line at the border
// that is not the bound's own: it is cut like any other text, and the result
// is left as it is by a second pass.
func TestALineThatIsNotTheBoundsOwnAtTheBorderDoesNotMakeATextBoundedAlready(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	forms := []struct{ name, form string }{
		{"a carriage return before", "\r\n[5 bytes not shown]\n"},
		{"a carriage return after", "\n[5 bytes not shown]\r\n"},
		{"a blank before", " \n[5 bytes not shown]\n"},
		{"blanks before", "   \n[5 bytes not shown]\n"},
		{"a tab for the first break", "\t[5 bytes not shown]\n"},
		{"a blank for the first break", " [5 bytes not shown]\n"},
		{"a blank for the last break", "\n[5 bytes not shown] "},
		{"a blank after the last break", "\n[5 bytes not shown] \n"},
		{"no last break, a letter after", "\n[5 bytes not shown]x"},
		{"no last break, a count after", "\n[5 bytes not shown]7"},
		{"no first break", "[5 bytes not shown]\n"},
		{"two first breaks", "\n\n[5 bytes not shown]\n"},
		{"a break and the line", "\n" + lineOf(5)},
		{"a gap with a break and the line", "x\n" + lineOf(5)},
		{"a gap and the line", "x" + lineOf(5)},
		{"another opening bracket", "\n(5 bytes not shown]\n"},
		{"a letter for the opening bracket", "\nX5 bytes not shown]\n"},
		{"another closing bracket", "\n[5 bytes not shown)\n"},
		{"a letter for the closing bracket", "\n[5 bytes not shownX\n"},
		{"no closing bracket", "\n[5 bytes not shown\n"},
		{"no opening bracket", "\n5 bytes not shown]\n"},
		{"byte for bytes", "\n[5 byte not shown]\n"},
		{"other words in place of bytes", "\n[5 bits not shown]\n"},
		{"two blanks before the words", "\n[5  bytes not shown]\n"},
		{"no blank before the words", "\n[5bytes not shown]\n"},
		{"show for shown", "\n[5 bytes not show]\n"},
		{"more words after shown", "\n[5 bytes not shown, 7 more]\n"},
		{"words after the closing bracket", "\n[5 bytes not shown] more\n"},
		{"a hexadecimal letter in the count", "\n[5a bytes not shown]\n"},
		{"a hexadecimal count of letters", "\n[ff bytes not shown]\n"},
		{"a letter a for the count", "\n[a bytes not shown]\n"},
		{"a letter f for the count", "\n[f bytes not shown]\n"},
		{"a hexadecimal prefix", "\n[0x5 bytes not shown]\n"},
		{"a minus sign", "\n[-5 bytes not shown]\n"},
		{"a plus sign", "\n[+5 bytes not shown]\n"},
		{"a decimal point", "\n[5.0 bytes not shown]\n"},
		{"a blank in the count", "\n[5 0 bytes not shown]\n"},
		{"a blank before the count", "\n[ 5 bytes not shown]\n"},
		{"a digit of another script", "\n[\uff15 bytes not shown]\n"},
		{"an Arabic-Indic digit", "\n[\u0665 bytes not shown]\n"},
		{"a count of twenty digits", "\n[99999999999999999999 bytes not shown]\n"},
	}
	for _, c := range forms {
		name, form := c.name, c.form
		in := letters(8192) + form + letters(16385-8192-len(form))
		if len(in) != 16385 {
			t.Fatalf("%s: the text has %d bytes, not 16385, the case proves nothing", name, len(in))
		}
		want := in[:8192] + lineOf(1) + in[len(in)-8192:]
		got := boundOutput(in)
		if got == in || got != want {
			t.Fatalf("%s: a text of 16385 bytes came out as %d bytes and is not the first 8192, the count line and the last 8192", name, len(got))
		}
		if again := boundOutput(got); again != got {
			t.Fatalf("%s: the bound applied twice is not the bound applied once", name)
		}
	}
}

// The bound's own line with a count of every length from one to nineteen
// digits (zeros and nines among them) at the border, with the text after it
// as short as that makes the text one byte above the bound and as long as 8192
// bytes: the text is the bound's own result and is left as it is, at the
// first byte above the bound and at the longest tail.
func TestTheBoundsOwnLineOfAnyCountOfOneToNineteenDigitsIsLeftAsItIs(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	const digits = "9081726354908172635"
	for n := 1; n <= 19; n++ {
		line := "\n[" + digits[:n] + " bytes not shown]\n"
		for _, tail := range []int{16385 - 8192 - len(line), 8191, 8192} {
			in := letters(8192) + line + letters(tail)
			if len(in) <= 16384 {
				t.Fatalf("%d digits, tail %d: the text of %d bytes is not above the bound, the case proves nothing", n, tail, len(in))
			}
			if got := boundOutput(in); got != in {
				t.Fatalf("%d digits, tail %d: the bound's own line was not taken as it is (%d bytes out of %d)", n, tail, len(got), len(in))
			}
			if got := Shown(in); got != in {
				t.Fatalf("%d digits, tail %d: Shown cut the bound's own line (%d bytes out of %d)", n, tail, len(got), len(in))
			}
		}
		in := letters(8192) + line + letters(8193)
		want := in[:8192] + lineOf(len(in)-16384) + in[len(in)-8192:]
		if got := boundOutput(in); got != want {
			t.Fatalf("%d digits, tail 8193: a text of %d bytes came out as %d bytes and is not the first 8192, the count line and the last 8192", n, len(in), len(got))
		}
	}
}
