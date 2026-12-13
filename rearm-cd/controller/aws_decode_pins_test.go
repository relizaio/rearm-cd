package controller

// Round 5 pin of the TPF-363 mutation hop, for the third log line of
// getEcrToken: the error of the decoding of the token is logged after the
// output rule like the two lines before it. The text of that error is fixed
// words and a position; a registered text that is part of those words is
// masked in the line.

import (
	"net/http"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"go.uber.org/zap"
)

func TestTheErrorOfTheDecodingOfTheTokenIsLoggedAfterTheOutputRule(t *testing.T) {
	t.Cleanup(func() { cli.ResetPassSecrets() })
	cli.NewSecret("base64 data")
	body := `{"authorizationData":[{"authorizationToken":"!NOT-BASE64","expiresAt":1893456000,"proxyEndpoint":"https://` + testEcrHost + `"}]}`
	fakeEcr(t, http.StatusOK, body)
	logs := observeController(t)
	getEcrToken(testKeyID, cli.NewSecret(testKeyText), testEcrHost)
	if logs.Len() != 1 || logs.All()[0].Level != zap.ErrorLevel || logs.All()[0].Message != "illegal [REDACTED] at input byte 0" {
		t.Fatalf("the log %v", logs.All())
	}
}
