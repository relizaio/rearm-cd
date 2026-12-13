package cli

// Pins for the value rule of secret.go: the two sets, their forms, the log
// escape and the aligned runs.

import (
	"fmt"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

func passText(i int) string { return fmt.Sprintf("PASS-%05d", i) }

func TestThePassSetKeepsTheNewestFiveHundredAndTwelveTexts(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	for i := 0; i < 512; i++ {
		registerPassText(passText(i))
	}
	if len(passTexts) != 512 {
		t.Fatalf("%d texts", len(passTexts))
	}
	for i := 0; i < 512; i++ {
		if maskValues(passText(i)) != "[REDACTED]" {
			t.Fatalf("%s is not masked with 512 in the set", passText(i))
		}
	}
	// A text that is in the set is not added again and costs no other text.
	registerPassText(passText(5))
	if len(passTexts) != 512 || maskValues(passText(0)) != "[REDACTED]" {
		t.Fatalf("a text given twice pushed one out: %d texts, first %q", len(passTexts), maskValues(passText(0)))
	}
	registerPassText(passText(512))
	if len(passTexts) != 512 {
		t.Fatalf("%d texts after the 513th", len(passTexts))
	}
	if got := maskValues(passText(0)); got != passText(0) {
		t.Fatalf("the oldest text is still masked: %q", got)
	}
	for _, i := range []int{1, 5, 511, 512} {
		if got := maskValues(passText(i)); got != "[REDACTED]" {
			t.Fatalf("%s left the set: %q", passText(i), got)
		}
	}
	clearSecretSetsForTest()
	for i := 0; i < 600; i++ {
		registerPassText(passText(i))
	}
	for i := 0; i < 600; i++ {
		want := "[REDACTED]"
		if i < 88 {
			want = passText(i)
		}
		if got := maskValues(passText(i)); got != want {
			t.Fatalf("after 600 texts %s gave %q, want %q", passText(i), got, want)
		}
	}
}

func TestATextGivenTwiceIsOneEntryOfItsSet(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	registerStandingText("STANDING-ONE")
	registerStandingText("STANDING-ONE")
	registerPassText("PASSING-ONE")
	registerPassText("PASSING-ONE")
	if len(standingTexts) != 1 || len(passTexts) != 1 {
		t.Fatalf("standing %d, pass %d", len(standingTexts), len(passTexts))
	}
	// A text in the standing set is still kept by the pass set that is reset.
	registerPassText("STANDING-ONE")
	ResetPassSecrets()
	if maskValues("STANDING-ONE") != "[REDACTED]" || maskValues("PASSING-ONE") != "PASSING-ONE" {
		t.Fatal("the reset did not leave exactly the standing set")
	}
}

func TestATextThatHoldsAnotherTextIsRegisteredAsItsOwn(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for name, register := range map[string]func(string){"standing": registerStandingText, "pass": registerPassText} {
		clearSecretSetsForTest()
		register("ABCDEFGH")
		register("ABCDEFGHIJ")
		register("xxABCDEFGHxx")
		register("abcdefgh")
		register("PREFIX-ABCDEFGH-SUFFIX")
		n := len(standingTexts) + len(passTexts)
		if n != 5 {
			t.Fatalf("%s: %d texts registered of 5", name, n)
		}
		for _, in := range []string{"ABCDEFGHIJ", "xxABCDEFGHxx", "abcdefgh", "PREFIX-ABCDEFGH-SUFFIX"} {
			if got := maskValues("a " + in + " b"); got != "a [REDACTED] b" {
				t.Fatalf("%s: %q gave %q", name, in, got)
			}
		}
	}
}

func TestTheFormsFollowEveryChangeOfEitherSet(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	if got := maskValues("warm STAND-TWO PASS-ONE-X"); got != "warm STAND-TWO PASS-ONE-X" {
		t.Fatalf("empty sets mask %q", got)
	}
	registerStandingText("STAND-TWO")
	if got := maskValues("a STAND-TWO PASS-ONE-X"); got != "a [REDACTED] PASS-ONE-X" {
		t.Fatalf("a standing text added after a mask: %q", got)
	}
	registerPassText("PASS-ONE-X")
	if got := maskValues("a STAND-TWO PASS-ONE-X"); got != "a [REDACTED] [REDACTED]" {
		t.Fatalf("a pass text added after a mask: %q", got)
	}
	ResetPassSecrets()
	if got := maskValues("a STAND-TWO PASS-ONE-X"); got != "a [REDACTED] PASS-ONE-X" {
		t.Fatalf("after the reset: %q", got)
	}
}

func TestEqualFormsAreMaskedInTheOrderOfTheirText(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	registerStandingText("efghijkl")
	registerStandingText("abcdefgh")
	if got := maskValues("abcdefghijkl"); got != "[REDACTED]ijkl" {
		t.Fatalf("overlapping texts of one length: %q", got)
	}
	clearSecretSetsForTest()
	registerStandingText("ABCDEFGH")
	want := []string{"QUJDREVGR0g=", "QUJDREVGR0g", "BQkNERUZHS", "FCQ0RFRkdI", "QUJDREVGR0", "ABCDEFGH"}
	if got := currentForms(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("the forms\n got: %q\nwant: %q", got, want)
	}
}

func TestTheFormsOfATextAreTheTextItsLogFormAndItsBase64(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	text := "ESC\"q\\u\x01\x1f\n"
	forms := maskForms(text)
	if len(forms) < 3 || forms[0] != text || forms[1] != `ESC\"q\\u\u0001\u001f\n` {
		t.Fatalf("the first forms %q", forms)
	}
	if got := maskForms("ABCDEFGH"); strings.Join(got, " ") != "ABCDEFGH QUJDREVGR0g= QUJDREVGR0g QUJDREVGR0 FCQ0RFRkdI BQkNERUZHS" {
		t.Fatalf("the forms of ABCDEFGH %q", got)
	}
	if got := maskForms("PLAINTEXT"); got[0] != "PLAINTEXT" || len(got) < 2 || got[1] == "PLAINTEXT" {
		t.Fatalf("a text with no escape lists no log form: %q", got)
	}
	for _, text := range []string{"ABCDEFGH", "ABCDEFGHI", "ABCDEFGHIJ", "ABCDEFGHIJK", "??>>??>>"} {
		clearSecretSetsForTest()
		registerStandingText(text)
		seen := map[string]bool{}
		for _, f := range currentForms() {
			if seen[f] {
				t.Fatalf("%q: the form %q is listed twice", text, f)
			}
			seen[f] = true
		}
	}
}

func TestTheBase64FormsAreTheStandardAlphabetNotTheUrlOne(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	registerStandingText("??>>??>>")
	if got := maskValues("a Pz8+Pj8/Pj4= b Pz8+Pj8/Pj4 c"); got != "a [REDACTED] b [REDACTED] c" {
		t.Fatalf("the standard forms: %q", got)
	}
	if got := maskValues("a Pz8-Pj8_Pj4= b"); got != "a Pz8-Pj8_Pj4= b" {
		t.Fatalf("the url form is not one of the forms: %q", got)
	}
	if got := alignedRun("??>>??>>", 0); got != "Pz8+Pj8/Pj" {
		t.Fatalf("the run at 0 is %q", got)
	}
}

func TestAnAlignedRunIsTheCharactersTheTextAloneDetermines(t *testing.T) {
	for filler, want := range []string{"QUJDREVGR0", "FCQ0RFRkdI", "BQkNERUZHS"} {
		if got := alignedRun("ABCDEFGH", filler); got != want {
			t.Fatalf("filler %d: %q, want %q", filler, got, want)
		}
	}
	// Very short texts have no run; they are never registered, but the
	// function answers for them without a failure.
	for _, c := range []struct {
		text   string
		filler int
		want   string
	}{{"", 0, ""}, {"", 1, ""}, {"", 2, ""}, {"a", 0, "Y"}, {"a", 1, ""}, {"a", 2, "h"}, {"ab", 0, "YW"}, {"ab", 1, "Fi"}, {"ab", 2, "hY"}, {"abc", 0, "YWJj"}, {"abc", 1, "FiY"}, {"abc", 2, "hYm"}} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("alignedRun(%q, %d) failed: %v", c.text, c.filler, r)
				}
			}()
			if got := alignedRun(c.text, c.filler); got != c.want {
				t.Errorf("alignedRun(%q, %d) = %q, want %q", c.text, c.filler, got, c.want)
			}
		}()
	}
}

func TestATextInsideALongerEncodedTextIsMaskedAtEveryOffset(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	suffixes := []string{"\xff\xfe\xfd", "\xff\xfe\xfd\xfc", "\xff\xfe\xfd\xfc\xfb"}
	for _, text := range []string{"ALIGNED-08", "ALIGNED-009", "ALIGNED-0010", "??>>??>>", "~~~~~~~~~"} {
		clearSecretSetsForTest()
		registerStandingText(text)
		for p := 0; p <= 8; p++ {
			prefix := make([]byte, p)
			for i := range prefix {
				prefix[i] = byte(0x41 + i*37)
			}
			for _, s := range suffixes {
				enc := b64(string(prefix) + text + s)
				lead := (8*p + 5) / 6
				end := 8 * (p + len(text)) / 6
				want := enc[:lead] + "[REDACTED]" + enc[end:]
				if got := maskValues(enc); got != want {
					t.Fatalf("%q at offset %d, %d bytes after\n got: %s\nwant: %s", text, p, len(s), got, want)
				}
			}
		}
	}
}

func TestTheLogEscapeIsTheOneOfTheLoggersEncoder(t *testing.T) {
	enc := zapcore.NewJSONEncoder(zapcore.EncoderConfig{MessageKey: "m"})
	for c := 0; c < 0x80; c++ {
		text := "a" + string(rune(c)) + "b"
		buf, err := enc.EncodeEntry(zapcore.Entry{Message: text}, nil)
		if err != nil {
			t.Fatal(err)
		}
		line := buf.String()
		buf.Free()
		want := strings.TrimSuffix(strings.TrimPrefix(line, `{"m":"`), "\"}\n")
		if got := logEscaped(text); got != want {
			t.Fatalf("byte 0x%02x: %q, the encoder writes %q", c, got, want)
		}
	}
	for text, want := range map[string]string{
		"a\"b":          `a\"b`,
		`a\b`:           `a\\b`,
		"a\nb":          `a\nb`,
		"a\rb":          `a\rb`,
		"a\tb":          `a\tb`,
		"a\x00b":        `a\u0000b`,
		"a\x0bb":        `a\u000bb`,
		"a\x1fb":        `a\u001fb`,
		"a\x1ab":        `a\u001ab`,
		"a\x7fb":        "a\x7fb",
		"a/b<c>d&e f":   "a/b<c>d&e f",
		"caf\u00e9":     "caf\u00e9",
		"\u2028x\u2029": "\u2028x\u2029",
	} {
		if got := logEscaped(text); got != want {
			t.Fatalf("%q gave %q, want %q", text, got, want)
		}
	}
}

func TestAMaskedTextSurvivesTheLoggerInItsEscapedForm(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	text := "MARK\"ER\\-\n\r\t\x01\x1f-END"
	NewSecret(text)
	logger, buf := bufferLogger(t)
	logger.Info("value " + text + " end")
	logger.Infow("field", "k", text)
	out := buf.String()
	if strings.Count(out, "[REDACTED]") != 2 || strings.Contains(out, "MARK") || strings.Contains(out, "END") {
		t.Fatalf("the lines hold the text: %q", out)
	}
}

func TestALongerTextRegisteredFirstDoesNotHideAShorterOne(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for name, register := range map[string]func(string){"standing": registerStandingText, "pass": registerPassText} {
		clearSecretSetsForTest()
		register("ABCDEFGHIJ")
		register("xxABCDEFGHxx")
		register("ABCDEFGH")
		if got := maskValues("a ABCDEFGH b"); got != "a [REDACTED] b" {
			t.Fatalf("%s: the shorter text is not masked: %q", name, got)
		}
		if n := len(standingTexts) + len(passTexts); n != 3 {
			t.Fatalf("%s: %d texts registered of 3", name, n)
		}
	}
}

func TestTheManifestOfAPlainSecretIsExactJsonAndIsNotRegistered(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	m, err := plainSecretManifest(secretMeta{}, nil, nil)
	if err != nil || m.reveal() != `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"","namespace":""},"data":{}}` {
		t.Fatalf("an empty manifest: %v %q", err, m.reveal())
	}
	m, err = plainSecretManifest(
		secretMeta{Name: "the-name", Namespace: "the-ns", Type: "Opaque", Labels: map[string]string{"b": "2", "a": "1"}},
		map[string]string{"plain": "p v"},
		map[string]Secret{"secret": NewSecret("MARKER-MF-0001")})
	want := `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"the-name","namespace":"the-ns","labels":{"a":"1","b":"2"}},"type":"Opaque","data":{"plain":"` +
		b64("p v") + `","secret":"` + b64("MARKER-MF-0001") + `"}}`
	if err != nil || m.reveal() != want {
		t.Fatalf("the manifest\n got: %q\nwant: %q", m.reveal(), want)
	}
	if m.String() != "[REDACTED]" {
		t.Fatalf("the manifest prints as %q", m.String())
	}
	// A pass that makes many manifests does not push the secrets out of the set.
	clearSecretSetsForTest()
	NewSecret("MARKER-MF-KEPT-1")
	for i := 0; i < 600; i++ {
		plainSecretManifest(secretMeta{Name: passText(i)}, map[string]string{"k": passText(i)}, nil)
	}
	if got := maskValues("a MARKER-MF-KEPT-1 b"); got != "a [REDACTED] b" {
		t.Fatalf("manifests pushed a secret out of the set: %q", got)
	}
}
