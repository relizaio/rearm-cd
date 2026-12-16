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

// More pins for cli/names.go: the values file setting, the app version, and
// the three text helpers that make a value safe for a report and a log line.
// Expected texts are written out here.

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEveryByteAtEveryPositionOfAValuesFileSetting(t *testing.T) {
	accepts := func(s string) bool { _, err := parseValuesFiles(s); return err == nil }
	alnum := pinLower + pinUpper + pinDigit
	pinEveryByte(t, "VALUES_FILE", accepts, []pinForm{
		{"first", func(s string) string { return s + "a.yaml" }, alnum + "._-"},
		{"inside", func(s string) string { return "a" + s + "b.yaml" }, alnum + "._-/,"},
		{"last", func(s string) string { return "a.yaml" + s }, alnum + "._-"},
		{"first of the second path", func(s string) string { return "a.yaml," + s + "b.yaml" }, alnum + "._-"},
	})
	pinNoUnicode(t, "VALUES_FILE", accepts, func(u string) string { return "a" + u + "b.yaml" })
	for _, s := range []string{"values.yaml", ".hidden", "a", "a/b/c.yaml", "./a", "a,b", "Default", "default,a.yaml", "a.yaml,default", "a..b", "..a", "a..", "-", "_"} {
		if _, err := parseValuesFiles(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{".", "./.", "././a", "a/./b", "a/.", "./a/../b", "a/..", "a//b", "a/", "/a", "a,", ",a", ",", "a.yaml\n", "\na.yaml",
		"a.yaml,b.yaml\n", ".//a", "a b", "a;b", "a\\b", "~a", "a*", "${x}", "a?b"} {
		if _, err := parseValuesFiles(s); ruleOfPin(err) != RuleValuesFile {
			t.Errorf("%q: rule %q", s, ruleOfPin(err))
		}
	}
	// The whole setting is at most 512 bytes, each path at most 255, at most eight paths.
	three := func(a, b, c int) string {
		return strings.Join([]string{strings.Repeat("a", a), strings.Repeat("b", b), strings.Repeat("c", c)}, ",")
	}
	for _, s := range []string{three(170, 170, 170), three(255, 127, 128), three(100, 100, 100)} {
		if _, err := parseValuesFiles(s); err != nil {
			t.Errorf("%d bytes: %v", len(s), err)
		}
	}
	for _, s := range []string{three(171, 170, 170), three(255, 128, 128), three(255, 255, 255)} {
		if _, err := parseValuesFiles(s); ruleOfPin(err) != RuleValuesFile {
			t.Errorf("%d bytes: rule %q", len(s), ruleOfPin(err))
		}
	}
	for _, n := range []int{254, 255} {
		if _, err := parseValuesFiles(strings.Repeat("a", n)); err != nil {
			t.Errorf("one path of %d: %v", n, err)
		}
	}
	for _, n := range []int{256, 257} {
		if _, err := parseValuesFiles(strings.Repeat("a", n)); ruleOfPin(err) != RuleValuesFile {
			t.Errorf("one path of %d: %v", n, err)
		}
	}
	for _, n := range []int{1, 7, 8} {
		if _, err := parseValuesFiles(strings.TrimSuffix(strings.Repeat("a,", n), ",")); err != nil {
			t.Errorf("%d paths: %v", n, err)
		}
	}
	for _, n := range []int{9, 10} {
		if _, err := parseValuesFiles(strings.TrimSuffix(strings.Repeat("a,", n), ",")); ruleOfPin(err) != RuleValuesFile {
			t.Errorf("%d paths: %v", n, err)
		}
	}
	for _, c := range []struct{ in, want string }{{"", "values.yaml"}, {"default", "values.yaml"}, {"Default", "Default"}, {"./values.yaml", "./values.yaml"}} {
		if v, err := parseValuesFiles(c.in); err != nil || v.String() != c.want {
			t.Errorf("%q: %q %v", c.in, v.String(), err)
		}
	}
}

func TestEveryByteAtEveryPositionOfAnAppVersion(t *testing.T) {
	accepts := func(s string) bool { _, err := parseAppVersion(s); return err == nil }
	printable, nonBlank := pinBytes(0x20, 0x7e), pinBytes(0x21, 0x7e)
	pinEveryByte(t, "APP_VERSION", accepts, []pinForm{
		{"alone", func(s string) string { return s }, nonBlank},
		{"first", func(s string) string { return s + "b" }, nonBlank},
		{"last", func(s string) string { return "a" + s }, nonBlank},
		{"inside", func(s string) string { return "a" + s + "b" }, printable},
	})
	pinNoUnicode(t, "APP_VERSION", accepts, func(u string) string { return "a" + u + "b" })
	if v, err := parseAppVersion(""); err != nil || v.String() != "" {
		t.Errorf("empty: %q %v", v.String(), err)
	}
	for _, s := range []string{" ", "  ", "a b ", " a b"} {
		if _, err := parseAppVersion(s); ruleOfPin(err) != RuleAppVersion {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"a  b", "~", "a~", strings.Repeat("a", 127), strings.Repeat("a", 128), "a" + strings.Repeat(" ", 126) + "b"} {
		if v, err := parseAppVersion(s); err != nil || v.String() != s {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, n := range []int{129, 130, 1000} {
		if _, err := parseAppVersion(strings.Repeat("a", n)); ruleOfPin(err) != RuleAppVersion {
			t.Errorf("%d characters: %v", n, err)
		}
	}
}

func TestEscapeTextTurnsEveryUnsafeByteIntoAnEscape(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""}, {"abc XYZ 019 ~", "abc XYZ 019 ~"}, {"a\\b", `a\\b`}, {"\\", `\\`}, {"\\x41", `\\x41`},
		{"a\nb", `a\x0ab`}, {"a\rb", `a\x0db`}, {"a\x1bb", `a\x1bb`}, {"\x00", `\x00`}, {"\x1f", `\x1f`}, {"\x7f", `\x7f`},
		{"\x80\xff", `\x80\xff`}, {"\u00e9", `\xc3\xa9`}, {"\u212a", `\xe2\x84\xaa`}, {"a\"b'c", `a"b'c`}, {"\x7e\x7f", `~\x7f`},
		{"a\u2028b", `a\xe2\x80\xa8b`}, {"\x1a", `\x1a`}, {"\xab", `\xab`}, {"\xf0", `\xf0`}, {"\x0f\x10", `\x0f\x10`},
	} {
		if got := escapeText(c.in); got != c.want {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
	for c := 0; c < 256; c++ {
		got := escapeText(string([]byte{byte(c)}))
		for i := 0; i < len(got); i++ {
			if got[i] < 0x20 || got[i] > 0x7e {
				t.Errorf("byte 0x%02x: the escape %q holds a raw byte", c, got)
			}
		}
	}
}

func TestCutEscapedNeverCutsAnEscapeInTwo(t *testing.T) {
	for _, c := range []struct {
		in   string
		max  int
		want string
	}{
		{"", 5, ""}, {"abc", 3, "abc"}, {"abcd", 3, "abc"}, {"abc", 0, ""}, {"abcd", 0, ""}, {"abc", 10, "abc"}, {"abcd", 1, "a"},
		{`ab\x0acd`, 8, `ab\x0acd`}, {`ab\x0acd`, 7, `ab\x0ac`}, {`ab\x0acd`, 6, `ab\x0a`}, {`ab\x0acd`, 5, "ab"},
		{`ab\x0acd`, 4, "ab"}, {`ab\x0acd`, 3, "ab"}, {`ab\x0acd`, 2, "ab"}, {`ab\x0acd`, 1, "a"},
		{`a\\b`, 4, `a\\b`}, {`a\\bc`, 3, `a\\`}, {`a\\bc`, 2, "a"}, {`a\\bc`, 1, "a"},
		{`\\x41`, 5, `\\x41`}, {`\\x41z`, 2, `\\`}, {`\\x41z`, 3, `\\x`}, {`\\x41z`, 4, `\\x4`}, {`\\x41z`, 1, ""},
		{`\x0a\x0b\x0c`, 11, `\x0a\x0b`}, {`\x0a\x0b\x0c`, 12, `\x0a\x0b\x0c`}, {`\x0a\x0b\x0c`, 8, `\x0a\x0b`}, {`\x0a\x0b\x0c`, 7, `\x0a`},
	} {
		if got := cutEscaped(c.in, c.max); got != c.want {
			t.Errorf("%q cut to %d: %q, want %q", c.in, c.max, got, c.want)
		}
	}
	long := strings.Repeat("a", 300)
	for _, max := range []int{252, 253, 254} {
		if got := cutEscaped(long, max); len(got) != max {
			t.Errorf("300 characters cut to %d: %d", max, len(got))
		}
	}
}

func TestAsWrittenTextKeepsOnlyCleanUtf8(t *testing.T) {
	for _, c := range []struct {
		in   string
		max  int
		want string
	}{
		{"", 253, ""}, {"ns-a", 253, "ns-a"}, {"Ns A", 253, "Ns A"}, {"Ns \u00e9 \u212a", 253, "Ns \u00e9 \u212a"}, {"a\u00a0b", 253, "a\u00a0b"},
		{"a\u2028b", 253, "a\u2028b"}, {"a\u00ffb", 253, "a\u00ffb"}, {"a\u00a1b", 253, "a\u00a1b"}, {"~", 253, "~"}, {" ", 253, " "},
		{"a\x00b", 253, ""}, {"a\x01b", 253, ""}, {"a\nb", 253, ""}, {"a\tb", 253, ""}, {"a\x1fb", 253, ""}, {"a\x7fb", 253, ""},
		{"a\u0080b", 253, ""}, {"a\u0085b", 253, ""}, {"a\u009fb", 253, ""}, {"a\xffb", 253, ""}, {"\xc3", 253, ""}, {"a\xe2\x82", 253, ""},
		{"abcdef", 6, "abcdef"}, {"abcdefg", 6, "abcdef"}, {"abcdefgh", 6, "abcdef"}, {"abc\u00e9", 5, "abc\u00e9"}, {"abc\u00e9", 4, "abc"},
		{"abc\u00e9f", 5, "abc\u00e9"}, {"abc\u00e9f", 4, "abc"}, {"abc\u00e9f", 3, "abc"}, {"\u00e9\u00e9\u00e9", 5, "\u00e9\u00e9"}, {"\u00e9\u00e9\u00e9", 6, "\u00e9\u00e9\u00e9"},
		{"\U0001F600x", 4, "\U0001F600"}, {"\U0001F600x", 3, ""}, {"\U0001F600x", 5, "\U0001F600x"},
	} {
		if got := asWrittenText(c.in, c.max); got != c.want {
			t.Errorf("%q cut to %d: %q, want %q", c.in, c.max, got, c.want)
		}
	}
	for _, n := range []int{252, 253} {
		if got := asWrittenText(strings.Repeat("a", n), 253); got != strings.Repeat("a", n) {
			t.Errorf("%d characters: %d kept", n, len(got))
		}
	}
	for _, n := range []int{254, 300} {
		if got := asWrittenText(strings.Repeat("a", n), 253); got != strings.Repeat("a", 253) {
			t.Errorf("%d characters: %d kept", n, len(got))
		}
	}
	// A cut never leaves half a character.
	text := strings.Repeat("a", 251) + "\u00e9\u00e9"
	for _, max := range []int{250, 251, 252, 253, 254, 255} {
		if got := asWrittenText(text, max); !utf8.ValidString(got) || len(got) > max {
			t.Errorf("cut to %d: %d bytes, valid %v", max, len(got), utf8.ValidString(got))
		}
	}
}
