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
package cli

// TPF-359 mutation round: the order of two checks that both fail, seen in
// the text of the error and in the lines that come before the failure.

import (
	"os"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

// A name that stays inside the root but goes up and down again is refused as
// a name, also when it reaches a directory: the refusal of the name comes
// before the look at what is there.
func TestAWriteToANameWithADotDotPartThatReachesADirectoryIsRefusedAsAName(t *testing.T) {
	dir, d := storedIn(t, nil)
	for _, n := range []string{"a", "b", "a/c"} {
		if err := os.MkdirAll(dir+n, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a/../b", "a/c/../../b", "a/c/..", "b/../a/c", "a/../a"} {
		want := "not a name inside the deployment directory: " + `"` + name + `"`
		if err := d.writeFile(name, []byte("x"), 0600); err == nil || err.Error() != want {
			t.Errorf("writeFile(%q) is %v, want %q", name, err, want)
		}
		if _, err := d.readFile(name, 10); err == nil || err.Error() != want {
			t.Errorf("readFile(%q) is %v, want %q", name, err, want)
		}
		if err := d.removeAll(name); err == nil || err.Error() != want {
			t.Errorf("removeAll(%q) is %v, want %q", name, err, want)
		}
	}
	for _, n := range []string{"a", "b", "a/c"} {
		if info, err := os.Lstat(dir + n); err != nil || !info.IsDir() {
			t.Errorf("%s is %v (%v)", n, info, err)
		}
	}
	// A real directory under a plain name is still an error of the other kind.
	if err := d.writeFile("b", []byte("x"), 0600); err == nil || err.Error() != "open "+dir+"b: is a directory" {
		t.Errorf("writeFile of a directory is %v", err)
	}
}

// The two debug lines of the merge come before the clearing of the output
// path, so they are there when the clearing fails.
func TestTheMergeSaysWhichValuesItMergesBeforeItClearsItsOutput(t *testing.T) {
	notRoot(t)
	withAgentState(t)
	logs := observeLog(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	dir, _ := storedIn(t, nil)
	locked(t, dir+WorkValues)
	record(t, func(cmd command, n int) (runResult, error) { return runResult{Stdout: `{"properties":[]}`}, nil })
	err := MergeHelmValues(dir, rd)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("the error is %v", err)
	}
	lines := logs.FilterMessage("No CUSTOM_VALUES to merge, using default values only").All()
	if len(lines) != 1 || lines[0].Level != zapcore.DebugLevel {
		t.Errorf("the lines are %v", lines)
	}
}
