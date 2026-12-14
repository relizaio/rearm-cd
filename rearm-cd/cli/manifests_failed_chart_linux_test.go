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

// Mutation pin of TPF-358: a chart file that cannot be written is an error
// that keeps its cause, the file that was there stays whole and no temporary
// file is left in its directory. The write is made to fail by a directory
// that takes no new file (Linux only).

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestAChartFileThatCannotBeWrittenKeepsItsContentAndLeavesNoTemporaryFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a directory without write permission stops no write of root")
	}
	dir := t.TempDir() + "/"
	path := dir + "Chart.yaml"
	const in = "name: shop\nappVersion: 0.0.1\n"
	writeFile(t, path, in)
	// The write fails because the directory cannot take a new file. (An
	// earlier version of this test used a size limit of zero for the process;
	// the test harness writes its own log of file calls under the same limit,
	// which failed the run whenever its buffer filled inside the limit.)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Skip(err)
	}
	defer os.Chmod(dir, 0700)
	err := setAppVersionAt(path, "1.2.3")
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err == nil {
		t.Fatal("a chart file that could not be written is no error")
	}
	if !strings.HasPrefix(err.Error(), "set the chart's appVersion: ") {
		t.Errorf("the error is %q", err)
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("the error does not keep its cause: %v", err)
	}
	if got := readFile(t, path); got != in {
		t.Errorf("the chart is %q", got)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("a file was left in the directory: %v", entries)
	}
	if err := setAppVersionAt(path, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "name: shop\nappVersion: \"1.2.3\"\n" {
		t.Errorf("the chart is %q", got)
	}
}
