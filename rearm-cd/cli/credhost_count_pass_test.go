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
package cli_test

import (
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

// A pass over several charts reports in its summary line how many answers
// with credentials named no host: here two of four, while the chart whose host
// matches and the chart whose host is null are not counted.
func TestTheSummaryCountsEveryAnswerWithoutTheHostKeyOfThePass(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	a := entry("ns-a---shop", chartAddress)
	a.HashAlg, a.Hash = "SHA-256", cli.GoodShopSha256
	b := entry("ns-a---cart", "registry.example.com/charts/cart")
	b.HashAlg, b.Hash = "SHA-256", cli.DigestOfGoodChart("cart")
	c := entry("ns-a---till", "registry.example.com/charts/till")
	c.HashAlg, c.Hash = "SHA-256", cli.DigestOfGoodChart("till")
	d := entry("ns-a---bank", "registry.example.com/charts/bank")
	d.HashAlg, d.Hash = "SHA-256", cli.DigestOfGoodChart("bank")
	p := cli.RecordPass(t, credsWorldByDigest(cli.ExportJSON(a, b, c, d), map[string]string{
		"sha256:" + cli.GoodShopSha256:            credsAnswer("CREDS", ""),
		"sha256:" + cli.DigestOfGoodChart("cart"): credsAnswer("CREDS", hostField("registry.example.com")),
		"sha256:" + cli.DigestOfGoodChart("till"): credsAnswer("CREDS", ""),
		"sha256:" + cli.DigestOfGoodChart("bank"): credsAnswer("CREDS", nullHost),
	}))
	controller.RunPass()
	if got := noHostEvents(p); len(got) != 1 || got[0].DeploymentName != "ns-a---bank" {
		t.Errorf("events %+v", p.Events())
	}
	for _, key := range []string{"ns-a---shop", "ns-a---till"} {
		if !exists(t, "workspace/"+key+"/reposecret.yaml") {
			t.Errorf("the credentials of %s were not used as before", key)
		}
	}
	if got := summaryCount(t, logs); got != 2 {
		t.Errorf("credentialsWithoutNamedHost %d, want 2", got)
	}
}
