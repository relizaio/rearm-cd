package cli

// Pins for the type of secret.go: each verb of Format, the trim set, the floor
// of the sets, the base64 door, the doors and the manifest, one value at a
// time. The helpers each test needs are in the test that names the kill.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestASecretPrintsTheMaskForEveryVerbFlagAndWidth(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	s := NewSecret("MARKER-02")
	var zero Secret
	empty := NewSecret("")
	for name, v := range map[string]any{"text": s, "pointer": &s, "zero": zero, "empty": empty} {
		if got := fmt.Sprintf(strings.Join([]string{"%", "w"}, ""), v); strings.Contains(got, "MARKER-02") {
			t.Fatalf("%s with %%w printed the text: %s", name, got)
		}
		for _, verb := range "vsdxXtceEfFgGbBoOUq" {
			got := fmt.Sprintf("%"+string(verb), v)
			want := "[REDACTED]"
			if verb == 'q' {
				want = `"[REDACTED]"`
			}
			if got != want {
				t.Fatalf("%s with %%%c gave %q, want %q", name, verb, got, want)
			}
		}
		for _, form := range []string{"%+v", "%#v", "%+s", "%+q", "%#q", "% x", "%#x", "%+d", "%12s", "%-12s", "%.3s", "%012d", "%5.1v", "%[1]s"} {
			got := fmt.Sprintf(form, v)
			want := "[REDACTED]"
			if strings.HasSuffix(form, "q") {
				want = `"[REDACTED]"`
			}
			if got != want {
				t.Fatalf("%s with %s gave %q, want %q", name, form, got, want)
			}
		}
		if got := fmt.Sprint(v); got != "[REDACTED]" {
			t.Fatalf("%s through Sprint gave %q", name, got)
		}
		if got := fmt.Sprintln(v); got != "[REDACTED]\n" {
			t.Fatalf("%s through Sprintln gave %q", name, got)
		}
	}
	if fmt.Sprintf("%v %v", s, zero) != "[REDACTED] [REDACTED]" {
		t.Fatal("two secrets in one format")
	}
}

func TestASecretIsExactlyTheQuotedMaskInJsonAndTheMaskAsText(t *testing.T) {
	s := NewSecret("MARKER-02")
	type holder struct {
		Pub  Secret
		Name string
	}
	cases := map[string]any{"alone": s, "pointer": &s, "zero": Secret{}}
	for name, v := range cases {
		out, err := json.Marshal(v)
		if err != nil || string(out) != `"[REDACTED]"` {
			t.Fatalf("%s: json %s %v", name, out, err)
		}
	}
	out, err := json.Marshal(holder{Pub: s, Name: "n"})
	if err != nil || string(out) != `{"Pub":"[REDACTED]","Name":"n"}` {
		t.Fatalf("a field: %s %v", out, err)
	}
	out, err = json.Marshal(map[string]Secret{"k": s})
	if err != nil || string(out) != `{"k":"[REDACTED]"}` {
		t.Fatalf("a map: %s %v", out, err)
	}
	for name, v := range map[string]Secret{"alone": s, "zero": {}} {
		text, err := v.MarshalText()
		if err != nil || string(text) != "[REDACTED]" {
			t.Fatalf("%s: text %q %v", name, text, err)
		}
		if got, err := v.MarshalJSON(); err != nil || string(got) != `"[REDACTED]"` {
			t.Fatalf("%s: json %q %v", name, got, err)
		}
		if v.String() != "[REDACTED]" || v.GoString() != "[REDACTED]" {
			t.Fatalf("%s: String %q GoString %q", name, v.String(), v.GoString())
		}
	}
}

func TestTrimmedKeepsEveryOtherByteAndRegistersOnlyWhatItChanged(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	for _, c := range []struct{ in, want string }{
		{"\vMARKER-04\f", "\vMARKER-04\f"},
		{"\x00MARKER-04\x00", "\x00MARKER-04\x00"},
		{"\u00a0MARKER-04\u2003", "\u00a0MARKER-04\u2003"},
		{" \t \r\n\tMARKER-04\n\r \t ", "MARKER-04"},
		{" MARKER 04 ", "MARKER 04"},
		{"\n \n", ""},
		{"x", "x"},
	} {
		if got := NewSecret(c.in).Trimmed().reveal(); got != c.want {
			t.Fatalf("%q gave %q, want %q", c.in, got, c.want)
		}
	}

	clearSecretSetsForTest()
	s := NewSecret(" MARKER-04 \n")
	if maskValues("MARKER-04") != "MARKER-04" {
		t.Fatal("the text without its blanks is not registered before Trimmed")
	}
	trimmed := s.Trimmed()
	if trimmed.reveal() != "MARKER-04" || maskValues("a MARKER-04 b") != "a [REDACTED] b" {
		t.Fatalf("the trimmed text is registered: %q %q", trimmed.reveal(), maskValues("a MARKER-04 b"))
	}
	ResetPassSecrets()
	if maskValues("MARKER-04") != "MARKER-04" {
		t.Fatal("the trimmed text is registered for the pass, not for life")
	}

	clearSecretSetsForTest()
	t.Setenv("SECRET_PINS_A", "MARKER-08")
	e := secretFromEnv("SECRET_PINS_A")
	secretSetsMu.Lock()
	before := len(passTexts)
	secretSetsMu.Unlock()
	if got := e.Trimmed(); got.reveal() != "MARKER-08" {
		t.Fatalf("an unchanged text: %q", got.reveal())
	}
	secretSetsMu.Lock()
	after := len(passTexts)
	secretSetsMu.Unlock()
	if before != 0 || after != 0 {
		t.Fatalf("a text that Trimmed did not change was registered for the pass: %d then %d", before, after)
	}
}

func TestABlankSecretIsNotEmptyAndAnEmptyOneIs(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for _, c := range []struct {
		s    Secret
		want bool
	}{
		{Secret{}, true}, {NewSecret(""), true}, {NewSecret(" "), false}, {NewSecret("\n"), false},
		{NewSecret("\x00"), false}, {NewSecret("x"), false}, {NewSecret(" \t\r\n").Trimmed(), true},
	} {
		if got := c.s.IsEmpty(); got != c.want {
			t.Fatalf("%q: IsEmpty %v, want %v", c.s.reveal(), got, c.want)
		}
	}
	t.Setenv("SECRET_PINS_B", " ")
	if s := secretFromEnv("SECRET_PINS_B"); s.reveal() != " " || s.IsEmpty() {
		t.Fatalf("a variable that is one blank is set: %q", s.reveal())
	}
}

func TestEverySourceOfASecretKeepsTheFloorOfEightBytes(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	// Eight bytes are registered and seven are not, by every way in; the length
	// is counted in bytes, with the blanks that stand in the text.
	eight := []string{"EIGHT-08", "abcdefg ", " bcdefgh", "\u00e9\u00e9\u00e9\u00e9", "ab\u00e9\u00e9\u00e9"}
	seven := []string{"SEVEN-7", "abcdef ", "\u00e9\u00e9\u00e9a", "ab\u00e9\u00e9"}
	ways := map[string]func(text string){
		"NewSecret":        func(text string) { NewSecret(text) },
		"maskInLogs":       func(text string) { maskInLogs(text) },
		"maskInLogsAlways": func(text string) { maskInLogsAlways(text) },
		"secretFromEnv":    func(text string) { t.Setenv("SECRET_PINS_C", text); secretFromEnv("SECRET_PINS_C") },
		"secretFromBase64": func(text string) { secretFromBase64(NewSecret(b64(text))) },
	}
	for name, register := range ways {
		for _, text := range eight {
			clearSecretSetsForTest()
			register(text)
			if got := maskValues("a " + text + " b"); got != "a [REDACTED] b" {
				t.Fatalf("%s: %q (%d bytes) is not masked: %q", name, text, len(text), got)
			}
		}
		for _, text := range seven {
			clearSecretSetsForTest()
			register(text)
			if got := maskValues("a " + text + " b"); got != "a "+text+" b" {
				t.Fatalf("%s: %q (%d bytes) is masked: %q", name, text, len(text), got)
			}
		}
	}
	clearSecretSetsForTest()
	NewSecret("\nabcdefg\n").Trimmed()
	if got := maskValues("a abcdefg b"); got != "a abcdefg b" {
		t.Fatalf("a trimmed text of seven bytes is masked: %q", got)
	}
}

func TestTheBase64DoorDecodesTheStandardAlphabetAndTrimsOnlyItsEnds(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	for _, c := range []struct{ in, want string }{
		{"TUFSS0VSLTA0", "MARKER-04"},
		{"\tTUFSS0VSLTA0 \t", "MARKER-04"},
		{"TUFSS0VSLTA0 ", "MARKER-04"},
		{" \r\nTUFSS0VSLTA0\r\n ", "MARKER-04"},
		{"+/8=", "\xfb\xff"},
		{b64("  MARKER-04 \n"), "  MARKER-04 \n"},
		{b64("MARKER-04\n"), "MARKER-04\n"},
		{"", ""},
	} {
		s, err := secretFromBase64(NewSecret(c.in))
		if err != nil || s.reveal() != c.want {
			t.Fatalf("%q: %v %q, want %q", c.in, err, s.reveal(), c.want)
		}
	}
	for _, bad := range []string{"-_8=", "TUFSS0VSLTA", "TUFSS0VS LTA0", "TUFS\tS0VSLTA0", "TUFSS0VSLTA0=", "***", "MARKER-04 is not base64"} {
		s, err := secretFromBase64(NewSecret(bad))
		if err == nil || !s.IsEmpty() {
			t.Fatalf("%q was accepted: %q", bad, s.reveal())
		}
		if err != errNotBase64 || !errors.Is(err, errNotBase64) || err.Error() != "the value is not base64" {
			t.Fatalf("%q: the error is %q", bad, err)
		}
	}
	got, err := secretFromBase64(NewSecret(b64("MARKER-04\n")))
	if err != nil || got.reveal() != "MARKER-04\n" || maskValues("MARKER-04\n") != "[REDACTED]" {
		t.Fatalf("the decoded text is registered whole: %v %q", err, got.reveal())
	}
	clearSecretSetsForTest()
}

func TestTheDoorsHandOnEveryByteOfTheText(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for _, text := range []string{"MARKER-04", " a b \n", "\n", "\tx\t", "line one\r\nline two\r\n", "a\x00b"} {
		data, err := io.ReadAll(secretReader(NewSecret(text)))
		if err != nil || string(data) != text {
			t.Fatalf("secretReader gave %q for %q: %v", data, text, err)
		}
		if got := secretEnvEntry("X_PASS", NewSecret(text)); got != "X_PASS="+text {
			t.Fatalf("secretEnvEntry gave %q for %q", got, text)
		}
		creds, err := AWSCredentials("KEYID-0001", NewSecret(text)).Retrieve(context.Background())
		if err != nil || creds.AccessKeyID != "KEYID-0001" || creds.SecretAccessKey != text || creds.SessionToken != "" {
			t.Fatalf("AWSCredentials gave %+v for %q: %v", creds, text, err)
		}
	}
	if got := secretEnvEntry("a", Secret{}); got != "a=" {
		t.Fatalf("an empty secret gave %q", got)
	}
	if data, _ := io.ReadAll(secretReader(Secret{})); len(data) != 0 {
		t.Fatalf("an empty secret read %q", data)
	}
	creds, err := AWSCredentials("KEYID-0001", NewSecret("KEY-0002")).Retrieve(context.Background())
	if err != nil || creds.AccessKeyID != "KEYID-0001" || creds.SecretAccessKey != "KEY-0002" {
		t.Fatalf("%+v %v", creds, err)
	}
}

func TestAKeyGivenTwiceIsRefusedByNameWithoutTheText(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	_, err := plainSecretManifest(secretMeta{Name: "ns-a---shop", Namespace: "rearm-cd"},
		map[string]string{"password": "plain"}, map[string]Secret{"password": NewSecret("MARKER-02")})
	if err == nil || err.Error() != "the key password of the Secret ns-a---shop is given twice" {
		t.Fatalf("%v", err)
	}
	m, err := plainSecretManifest(secretMeta{Name: "x", Namespace: "y"}, map[string]string{"a": "1"}, map[string]Secret{"b": NewSecret("MARKER-02")})
	if err != nil || m.IsEmpty() {
		t.Fatalf("two keys: %v", err)
	}
	var decoded struct {
		Data map[string][]byte `json:"data"`
	}
	if err := json.Unmarshal([]byte(m.reveal()), &decoded); err != nil || string(decoded.Data["a"]) != "1" || string(decoded.Data["b"]) != "MARKER-02" || len(decoded.Data) != 2 {
		t.Fatalf("%v %v", err, decoded.Data)
	}
}
