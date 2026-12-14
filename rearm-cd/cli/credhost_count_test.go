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

import "testing"

// Every answer with credentials and without the key registryHost adds one to
// the count of the pass, so the figure in the summary line is how many charts
// the host rule does not protect, not only whether there is one. Answers that
// are compared or refused between them add nothing.
func TestEveryAnswerWithoutTheHostKeyAddsOneToTheCount(t *testing.T) {
	addr, err := parseChartAddress("registry.example.com/charts/shop", false)
	if err != nil {
		t.Fatal(err)
	}
	ResetNamedHostCount()
	t.Cleanup(ResetNamedHostCount)
	for i, c := range []struct {
		auth  ComponentAuth
		count int
	}{
		{ComponentAuth{Type: "CREDS"}, 1},
		{ComponentAuth{Type: "NOCREDS"}, 1},
		{ComponentAuth{Type: "ECR"}, 2},
		{ComponentAuth{Type: "CREDS", RegistryHost: NamedHostText("registry.example.com")}, 2},
		{ComponentAuth{Type: "CREDS", RegistryHost: NamedHostNull()}, 2},
		{ComponentAuth{Type: "ECR", RegistryHost: NamedHostText("other.example.net")}, 2},
		{ComponentAuth{Type: "CREDS"}, 3},
	} {
		CheckCredentialHost(addr, c.auth)
		if got := countWithoutNamedHost(); got != c.count {
			t.Errorf("after answer %d (%+v) counted %d, want %d", i, c.auth, got, c.count)
		}
	}
	ResetNamedHostCount()
	CheckCredentialHost(addr, ComponentAuth{Type: "ECR"})
	if got := countWithoutNamedHost(); got != 1 {
		t.Errorf("after a reset and one answer counted %d, want 1", got)
	}
}
