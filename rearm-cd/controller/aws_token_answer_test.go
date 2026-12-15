package controller

// T-4189: tokenFromAnswer, the decoding of AWS's answer. Each broken answer is
// an error and the test process runs on; a good answer gives a Secret.

import (
	"encoding/base64"
	"strings"
	"testing"

	ecr "github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/relizaio/rearm-cd/cli"
)

func answerWith(token *string) *ecr.GetAuthorizationTokenOutput {
	return &ecr.GetAuthorizationTokenOutput{AuthorizationData: []ecrtypes.AuthorizationData{{AuthorizationToken: token}}}
}

func TestTokenFromAnswerRefusesAnAnswerThatHoldsNoUsableToken(t *testing.T) {
	notBase64 := "!MARKER-NOT-BASE64"
	for name, answer := range map[string]*ecr.GetAuthorizationTokenOutput{
		"no answer":                  nil,
		"no entry":                   {},
		"an entry, no token":         {AuthorizationData: []ecrtypes.AuthorizationData{{}}},
		"a token that is not base64": answerWith(&notBase64),
	} {
		t.Run(name, func(t *testing.T) {
			token, err := tokenFromAnswer(answer)
			if err == nil {
				t.Fatal("no error")
			}
			if strings.Contains(err.Error(), "MARKER-NOT-BASE64") {
				t.Fatalf("the error holds the text of the answer: %v", err)
			}
			if token != (cli.Secret{}) {
				t.Fatal("a secret came with the error")
			}
		})
	}
}

func TestTokenFromAnswerGivesTheTokenAfterTheUserAsASecret(t *testing.T) {
	t.Cleanup(func() { cli.ResetPassSecrets() })
	text := base64.StdEncoding.EncodeToString([]byte("AWS:" + testTokenTxt))
	token, err := tokenFromAnswer(answerWith(&text))
	if err != nil || tokenText(t, token) != testTokenTxt {
		t.Fatalf("%v", err)
	}
	if cli.Shown("a "+testTokenTxt+" b") != "a [REDACTED] b" {
		t.Fatal("the token is not a registered Secret")
	}
}
