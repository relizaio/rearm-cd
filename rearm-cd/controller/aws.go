/*
The MIT License (MIT)

Copyright (c) 2022-2023 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package controller

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/config"
	ecr "github.com/aws/aws-sdk-go-v2/service/ecr"
	"github.com/relizaio/rearm-cd/cli"
)

// getEcrToken asks AWS for a registry token with the ECR key pair, in the
// region the caller computed from the entry's chart address. The key pair
// reaches the AWS library through cli.AWSCredentials only. The token is a
// Secret from the moment the answer is decoded. An error of the library is
// returned, and the caller makes it a failure of the entry: it never stops
// the agent.
func getEcrToken(region string, keyID string, key cli.Secret) (cli.Secret, error) {
	var none cli.Secret
	cfg, err := config.LoadDefaultConfig(context.TODO(),
		config.WithRegion(region),
		config.WithCredentialsProvider(cli.AWSCredentials(keyID, key)))
	if err != nil {
		return none, err
	}

	client := ecr.NewFromConfig(cfg)
	var authParams ecr.GetAuthorizationTokenInput

	auth, err := client.GetAuthorizationToken(context.TODO(), &authParams)
	if err != nil {
		return none, err
	}
	return tokenFromAnswer(auth)
}

// tokenFromAnswer decodes the token of AWS's answer: an answer without an
// entry, an entry without a token and a token that is not base64 are errors,
// and no text of the answer is in them.
func tokenFromAnswer(answer *ecr.GetAuthorizationTokenOutput) (cli.Secret, error) {
	var none cli.Secret
	if answer == nil || len(answer.AuthorizationData) == 0 || answer.AuthorizationData[0].AuthorizationToken == nil {
		return none, errors.New("the answer of AWS holds no authorization token")
	}
	// token is in form AWS:token, all base64-d
	decodedAuthToken, err := base64.StdEncoding.DecodeString(*answer.AuthorizationData[0].AuthorizationToken)
	if err != nil {
		return none, errors.New("the authorization token of AWS is not base64")
	}
	return cli.NewSecret(strings.Replace(string(decodedAuthToken), "AWS:", "", -1)), nil
}
