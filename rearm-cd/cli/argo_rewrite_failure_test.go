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

// TPF-366, tester run 5 F-8: a poll whose read is cut by the end of the wait
// (the read got the time that was left, 3.6) ends the wait as the limit does:
// TIMEOUT, with the warning of D21 when the last whole poll saw the status
// behind. A read that fails with time left is still the read's error.

// TPF-366: the manifest of the Application is written a second time, with the
// uid read from the cluster. When that write fails, the error is the step's:
// the Application is not applied and the install is not taken as done.

import (
	"errors"
	"io/fs"
	"os"
	"testing"
)

func TestAManifestThatCannotBeWrittenAgainWithTheUidIsTheStepsError(t *testing.T) {
	withAgentState(t)
	dir := argoDirectory(t)
	name := goldenDeployment().Name.String()
	writeRecordText(t, dir, `{"version":1,"objects":[{"kind":"APPLICATION","namespace":"`+SecretsNamespace+
		`","name":"`+name+`","uid":"11111111-1111-4111-8111-111111111111","origin":"CREATED","at":"x"}]}`)
	r := record(t, func(c command, _ int) (runResult, error) {
		if c.args[0] == "get" && c.args[1] == appRes {
			// The values file is gone between the two writes of the manifest.
			if err := os.Remove(dir + InstallValues); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Error(err)
			}
			return runResult{Stdout: `{"metadata":{"name":"` + name + `","namespace":"` + SecretsNamespace + `","uid":"11111111-1111-4111-8111-111111111111"}}`}, nil
		}
		return runResult{}, nil
	})
	err := installArgoApplication(dir, goldenDeployment())
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the error %#v", err)
	}
	for _, c := range r.cmds {
		if isObjectWrite(c) {
			t.Fatalf("a write of an object: %v", c)
		}
	}
}
