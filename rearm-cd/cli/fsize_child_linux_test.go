//go:build linux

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

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// sizeLimitChildEnv marks the child process in which a test may lower the
// file size limit. The limit belongs to the whole process, and the process
// that go test starts writes a log of the file calls of the tests while they
// run. A write of that log under the limit fails the run although every test
// passed. So a test never lowers the limit there: it runs itself again as a
// child of the test binary and lowers it in the child.
const sizeLimitChildEnv = "PIN_FSIZE_CHILD"

// inSizeLimitChild is the first statement of a test that lowers the file
// size limit:
//
//	if !inSizeLimitChild(t) {
//		return
//	}
//
// In the child it returns true and the test goes on. In any other process it
// runs the test alone in a child of the test binary, fails or skips with what
// the child printed, and returns false.
func inSizeLimitChild(t *testing.T) bool {
	t.Helper()
	if os.Getenv(sizeLimitChildEnv) == "1" {
		return true
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+regexp.QuoteMeta(t.Name())+"$", "-test.count=1", "-test.v", "-test.timeout=2m")
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, helperModeEnv+"=") {
			env = append(env, e)
		}
	}
	cmd.Env = append(env, sizeLimitChildEnv+"=1")
	out, err := cmd.CombinedOutput()
	text := withoutAgentLog(string(out))
	if err != nil {
		t.Fatalf("the test failed in its child process: %v\n%s", err, text)
	}
	if strings.Contains(text, "--- SKIP: "+t.Name()+" (") {
		t.Skipf("the test was skipped in its child process:\n%s", text)
	}
	if !strings.Contains(text, "--- PASS: "+t.Name()+" (") {
		t.Fatalf("the child process did not run the test:\n%s", text)
	}
	return false
}
