package controller

// TPF-365, T-4189 whole: each broken answer of AWS has its own fixed sentence,
// which is the detail of the failed deployment, and none of them panics.

import (
	"testing"

	ecr "github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/relizaio/rearm-cd/cli"
)

func TestEachBrokenAnswerOfAwsSaysWhatIsWrongWithIt(t *testing.T) {
	const noToken = "the answer of AWS holds no authorization token"
	notBase64 := "!MARKER-NOT-BASE64"
	for name, row := range map[string]struct {
		answer *ecr.GetAuthorizationTokenOutput
		want   string
	}{
		"no answer":                  {nil, noToken},
		"no entry":                   {&ecr.GetAuthorizationTokenOutput{}, noToken},
		"an entry, no token":         {&ecr.GetAuthorizationTokenOutput{AuthorizationData: []ecrtypes.AuthorizationData{{}}}, noToken},
		"a token that is not base64": {answerWith(&notBase64), "the authorization token of AWS is not base64"},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("the answer stopped the process: %v", p)
				}
			}()
			token, err := tokenFromAnswer(row.answer)
			if err == nil || err.Error() != row.want || token != (cli.Secret{}) {
				t.Fatalf("the error %v, want %q", err, row.want)
			}
		})
	}
}
