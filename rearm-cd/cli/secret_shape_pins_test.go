package cli

// Pins for the shape rules of secret.go: each of the six patterns and the
// patch block, case by case, with the text that is left.

import (
	"strings"
	"testing"
)

type shapeCase struct{ in, want string }

func checkShapes(t *testing.T, cases []shapeCase) {
	t.Helper()
	clearSecretSetsForTest()
	for _, c := range cases {
		if got := maskShapes(c.in); got != c.want {
			t.Fatalf("%q\n got: %q\nwant: %q", c.in, got, c.want)
		}
	}
}

func TestPattern1MasksACredentialWordAndItsValueAndNothingElse(t *testing.T) {
	cases := []shapeCase{
		{"password=abc1 end", "[REDACTED] end"},
		{"PASSWORD: Abc1 end", "[REDACTED] end"},
		{"adminPassword: x1 next", "[REDACTED] next"},
		{"db.passwd=x1 next", "[REDACTED] next"},
		{"the_secret=abc next", "[REDACTED] next"},
		{"SECRET: abc next", "[REDACTED] next"},
		{"my-token: t1 next", "[REDACTED] next"},
		{"TOKEN=t1 next", "[REDACTED] next"},
		{"apiKey=k1 next", "[REDACTED] next"},
		{"api_key=k1 next", "[REDACTED] next"},
		{"api-key=k1 next", "[REDACTED] next"},
		{"apikey=k1 next", "[REDACTED] next"},
		{"accessKey=k1 next", "[REDACTED] next"},
		{"access_key=k1 next", "[REDACTED] next"},
		{"access-key=k1 next", "[REDACTED] next"},
		{"accesskey=k1 next", "[REDACTED] next"},
		{"privateKey=k1 next", "[REDACTED] next"},
		{"private_key: k1 next", "[REDACTED] next"},
		{"private-key=k1 next", "[REDACTED] next"},
		{"privatekey=k1 next", "[REDACTED] next"},
		{"credential=c1 next", "[REDACTED] next"},
		{"credentials: c1 next", "[REDACTED] next"},
		{"tokenValue=abc next", "[REDACTED] next"},
		{"passwordFile=/etc/x next", "[REDACTED] next"},
		{"aws_secret_access_key=ab next", "[REDACTED] next"},
		{"password : x1 next", "[REDACTED] next"},
		{"password   =   x1 next", "[REDACTED] next"},
		{"password:\tx1 next", "[REDACTED] next"},
		{`password: "abc" next`, "[REDACTED] next"},
		{`password="abc" next`, "[REDACTED] next"},
		{`password=ab"cd next`, "[REDACTED]cd next"},
		{"{password: abc, user: bob}", "{[REDACTED], user: bob}"},
		{"{password: abc}", "{[REDACTED]}"},
		{"password=abc,user=bob", "[REDACTED],user=bob"},
		{"a=1 password=x1 b=2", "a=1 [REDACTED] b=2"},
		{"password=", "password="},
		{"the password= ", "the password= "},
		{"password is long", "password is long"},
		{"pass=word", "pass=word"},
		{"tok=en", "tok=en"},
		{"api=key", "api=key"},
		{"access key=x", "access key=x"},
		{"a secret place", "a secret place"},
	}
	checkShapes(t, cases)
}

func TestPattern2MasksPwdAndAuthByTheirWholeWord(t *testing.T) {
	cases := []shapeCase{
		{"pwd=abc1 end", "[REDACTED] end"},
		{"PWD: Abc1 end", "[REDACTED] end"},
		{"auth=tok1 end", "[REDACTED] end"},
		{"AUTH : tok1 end", "[REDACTED] end"},
		{"auth:tok1 end", "[REDACTED] end"},
		{"x auth= tok1 end", "x [REDACTED] end"},
		{`auth: "tok1" end`, "[REDACTED] end"},
		{"{auth: t1, b: 2}", "{[REDACTED], b: 2}"},
		{"xpwd=abc", "xpwd=abc"},
		{"pwdx=abc", "pwdx=abc"},
		{"oauth=abc", "oauth=abc"},
		{"author=bob", "author=bob"},
		{"authority: x1", "authority: x1"},
		{"1pwd=abc", "1pwd=abc"},
		{"pwd=", "pwd="},
		{"auth", "auth"},
	}
	checkShapes(t, cases)
}

func TestPattern3MasksAnAuthorizationHeaderWithItsScheme(t *testing.T) {
	cases := []shapeCase{
		{"Authorization: Bearer abc end", "[REDACTED] end"},
		{"authorization: bearer abc end", "[REDACTED] end"},
		{"AUTHORIZATION = Basic dXNlcjpwYXNz end", "[REDACTED] end"},
		{"authorization=Basic dXNlcjpwYXNz end", "[REDACTED] end"},
		{"Authorization: Bearer aB0._~+/=-x end", "[REDACTED] end"},
		{"Authorization: Bearer a.b end", "[REDACTED] end"},
		{"Authorization: Bearer a_b end", "[REDACTED] end"},
		{"Authorization: Bearer a~b end", "[REDACTED] end"},
		{"Authorization: Bearer a+b end", "[REDACTED] end"},
		{"Authorization: Bearer a/b end", "[REDACTED] end"},
		{"Authorization: Bearer a=b end", "[REDACTED] end"},
		{"Authorization: Bearer a-b end", "[REDACTED] end"},
		{"Authorization: Bearer 12345 end", "[REDACTED] end"},
		{"Authorization: Bearer ABCDE end", "[REDACTED] end"},
		{"Authorization: Bearer abcde end", "[REDACTED] end"},
		{`Authorization: "Bearer abc" end`, "[REDACTED] end"},
		{"Authorization:Bearer abc end", "[REDACTED] end"},
		{"Authorization: tok1 end", "[REDACTED] end"},
		{"Authorization: bearer", "[REDACTED]"},
		{"xauthorization: tok1", "xauthorization: tok1"},
		{"authorizations: tok1", "authorizations: tok1"},
		{"authorization:", "authorization:"},
		{"authorization: ", "authorization: "},
		{"no authorization here", "no authorization here"},
	}
	checkShapes(t, cases)
}

func TestPattern4MasksAPrivateKeyBlockFromEndToEnd(t *testing.T) {
	cases := []shapeCase{
		{"k -----BEGIN PRIVATE KEY-----\nMII\n-----END PRIVATE KEY----- e", "k [REDACTED] e"},
		{"k -----BEGIN RSA PRIVATE KEY-----\nMII\n-----END RSA PRIVATE KEY----- e", "k [REDACTED] e"},
		{"k -----BEGIN ENCRYPTED PRIVATE KEY-----\nMII\n-----END ENCRYPTED PRIVATE KEY----- e", "k [REDACTED] e"},
		{"k -----BEGIN OPENSSH PRIVATE KEY-----\nMII\n\nMII\n-----END OPENSSH PRIVATE KEY----- e", "k [REDACTED] e"},
		{"-----BEGIN PRIVATE KEY----- on one line -----END PRIVATE KEY-----", "[REDACTED]"},
		{"a -----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY----- b -----BEGIN PRIVATE KEY-----\ny\n-----END PRIVATE KEY----- c", "a [REDACTED] b [REDACTED] c"},
		{"a -----BEGIN PRIVATE KEY-----\nx\n-----END PUBLIC KEY-----", "a -----BEGIN PRIVATE KEY-----\nx\n-----END PUBLIC KEY-----"},
		{"-----BEGIN PUBLIC KEY-----\nx\n-----END PUBLIC KEY-----", "-----BEGIN PUBLIC KEY-----\nx\n-----END PUBLIC KEY-----"},
		{"-----BEGIN PRIVATE KEY-----\nunclosed", "-----BEGIN PRIVATE KEY-----\nunclosed"},
		{"a ----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY----- b", "a ----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY----- b"},
		{"a -----BEGIN PRIVATE KEY-----\nx\n----END PRIVATE KEY----- b", "a -----BEGIN PRIVATE KEY-----\nx\n----END PRIVATE KEY----- b"},
		{"a -----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY---- b", "a -----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY---- b"},
		{"a -----BEGIN PRIVATE KEY----\nx\n-----END PRIVATE KEY----- b", "a -----BEGIN PRIVATE KEY----\nx\n-----END PRIVATE KEY----- b"},
	}
	checkShapes(t, cases)
}

func TestPattern5MasksAJwtOfThreePartsOfAtLeastFiveCharacters(t *testing.T) {
	cases := []shapeCase{
		{"t eyJabcde.fghij.klmno e", "t [REDACTED] e"},
		{"t eyJabcd.fghij.klmno e", "t eyJabcd.fghij.klmno e"},
		{"t eyJabcde.fghi.klmno e", "t eyJabcde.fghi.klmno e"},
		{"t eyJabcde.fghij.klmn e", "t eyJabcde.fghij.klmn e"},
		{"t eyJabcdef.fghijk.klmnop e", "t [REDACTED] e"},
		{"t eyJab_cd-e.fg_hi-j.kl_mn-o e", "t [REDACTED] e"},
		{"t eyJab_cdef.fghij.klmno e", "t [REDACTED] e"},
		{"t eyJab-cdef.fghij.klmno e", "t [REDACTED] e"},
		{"t eyJabcde.fg_hij.klmno e", "t [REDACTED] e"},
		{"t eyJabcde.fg-hij.klmno e", "t [REDACTED] e"},
		{"t eyJabcde.fghij.kl_mno e", "t [REDACTED] e"},
		{"t eyJabcde.fghij.kl-mno e", "t [REDACTED] e"},
		{"t eyJAB0Cde.FGH1J.KLM2O e", "t [REDACTED] e"},
		{"t eyJabcde.fghij.klmno- e", "t [REDACTED]- e"},
		{"t eyJabcde.fghij.klmno! e", "t [REDACTED]! e"},
		{"xeyJabcde.fghij.klmno", "xeyJabcde.fghij.klmno"},
		{"1eyJabcde.fghij.klmno", "1eyJabcde.fghij.klmno"},
		{"t eyJabcde.fghij e", "t eyJabcde.fghij e"},
		{"t eyIabcde.fghij.klmno e", "t eyIabcde.fghij.klmno e"},
		{"t eyjabcde.fghij.klmno e", "t eyjabcde.fghij.klmno e"},
	}
	checkShapes(t, cases)
}

func TestPattern6MasksTheUserAndPasswordOfAUrl(t *testing.T) {
	cases := []shapeCase{
		{"pull https://user:pw1@host.example.com/x e", "pull [REDACTED]host.example.com/x e"},
		{"HTTPS://user:pw1@host e", "[REDACTED]host e"},
		{"git-ssh://user:pw1@host e", "[REDACTED]host e"},
		{"git+ssh://user:pw1@host e", "[REDACTED]host e"},
		{"a.b://user:pw1@host e", "[REDACTED]host e"},
		{"s3a://user:pw1@host e", "[REDACTED]host e"},
		{"oci://us.er:pw1@host e", "[REDACTED]host e"},
		{"http://a:b:c@host e", "[REDACTED]host e"},
		{"http://u:p@h", "[REDACTED]h"},
		{"http://:pw1@host e", "http://:pw1@host e"},
		{"http://user:@host e", "http://user:@host e"},
		{"http://user@host e", "http://user@host e"},
		{"http://user:pa/th@host e", "http://user:pa/th@host e"},
		{"http://us er:pw1@host e", "http://us er:pw1@host e"},
		{"http://user:p w@host e", "http://user:p w@host e"},
		{"http://user/x:pw1@host e", "http://user/x:pw1@host e"},
		{"9http://user:pw1@host e", "9http://user:pw1@host e"},
		{"://user:pw1@host e", "://user:pw1@host e"},
		{"http:/user:pw1@host e", "http:/user:pw1@host e"},
		{"http://host/path e", "http://host/path e"},
		{"http://:b:c@host e", "http://:b:c@host e"},
		{"http://u@v:pw1@host e", "http://u@v:pw1@host e"},
		{"http://u:p@ss@host e", "[REDACTED]ss@host e"},
	}
	checkShapes(t, cases)
}

func TestAdjacentMasksAreNotJoined(t *testing.T) {
	checkShapes(t, []shapeCase{
		{"[REDACTED]password=abc1", "[REDACTED][REDACTED]"},
		{"x [REDACTED]auth=abc1 y", "x [REDACTED][REDACTED] y"},
		{"password=a1 password=b2", "[REDACTED] [REDACTED]"},
	})
}

func TestPatchBlocksAreMaskedUpToTheirClosingLine(t *testing.T) {
	cases := []shapeCase{
		{"applying patch:\nSECRETBODY\nto:\nResource: x", "applying patch:\n[REDACTED]\nto:\nResource: x"},
		{"e: applying patch:\nSECRETBODY\nto:\nResource: x", "e: applying patch:\n[REDACTED]\nto:\nResource: x"},
		{"e: applying patch:\nSECRETBODY\n\tto:\nResource: x", "e: applying patch:\n[REDACTED]\n\tto:\nResource: x"},
		{"e: applying patch:\nSECRETBODY\n   to:\nResource: x", "e: applying patch:\n[REDACTED]\n   to:\nResource: x"},
		{"e: applying patch:\nSECRETBODY\nto:\t\nResource: x", "e: applying patch:\n[REDACTED]\nto:\t\nResource: x"},
		{"e: applying patch:\nSECRETBODY\nto:   \nResource: x", "e: applying patch:\n[REDACTED]\nto:   \nResource: x"},
		{"e: applying patch:\nSECRETBODY\nto:", "e: applying patch:\n[REDACTED]\nto:"},
		{"e: applying patch:\nSECRETBODY\nto: LEAK1\nmore\nto:\nResource: x", "e: applying patch:\n[REDACTED]\nto:\nResource: x"},
		{"e: applying patch:\nSECRETBODY\n\nSECOND\nto:\nResource: x", "e: applying patch:\n[REDACTED]\nto:\nResource: x"},
		{"e: applying patch:\nSECRETBODY\nxto:\nmore", "e: applying patch:\n[REDACTED]"},
		{"e: applying patch:\nSECRETBODY\nunclosed", "e: applying patch:\n[REDACTED]"},
		{"e: applying patch:", "e: applying patch:\n[REDACTED]"},
		{"applying patch:\nA1\nto:\nx and applying patch:\nB1\nto:\ny", "applying patch:\n[REDACTED]\nto:\nx and applying patch:\n[REDACTED]\nto:\ny"},
		{"applying patch:\nA1\nto:\nx\nmid\napplying patch:\nB1\nto:\ny\nend", "applying patch:\n[REDACTED]\nto:\nx\nmid\napplying patch:\n[REDACTED]\nto:\ny\nend"},
		{"applied patch:\nSECRETBODY\nto:\nx", "applied patch:\nSECRETBODY\nto:\nx"},
		{"applying patch\nSECRETBODY\nto:\nx", "applying patch\nSECRETBODY\nto:\nx"},
		{"Applying patch:\nSECRETBODY\nto:\nx", "Applying patch:\nSECRETBODY\nto:\nx"},
	}
	clearSecretSetsForTest()
	for _, c := range cases {
		if got := maskPatchBlocks(c.in); got != c.want {
			t.Fatalf("%q\n got: %q\nwant: %q", c.in, got, c.want)
		}
		if c.in == c.want {
			continue
		}
		if got := shown(c.in); strings.Contains(got, "SECRETBODY") || strings.Contains(got, "LEAK1") {
			t.Fatalf("shown left the body: %q", got)
		}
	}
}

// Every digit may stand in the scheme of a URL, and so may a plus, a dot and
// a minus after its first letter; a scheme of one letter is a scheme.
func TestPattern6TakesEveryDigitInTheSchemeOfAUrl(t *testing.T) {
	var cases []shapeCase
	for _, scheme := range []string{"a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8", "a9", "a9b9", "z39.50r", "s3", "x+0", "x.9", "x-9", "Z9", "a", "Z"} {
		cases = append(cases, shapeCase{scheme + "://user:pw1@host e", "[REDACTED]host e"})
	}
	checkShapes(t, cases)
}
