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
// file is left in its directory. The write is made to fail by a size limit of
// zero for the process (Linux only), set for the one call only.

import (
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
)

// The limit is lowered in a child process of the test binary, because the
// process that go test starts writes its own log of file calls under the same
// limit.
func TestAChartFileThatCannotBeWrittenKeepsItsContentAndLeavesNoTemporaryFile(t *testing.T) {
	if !inSizeLimitChild(t) {
		return
	}
	dir := t.TempDir() + "/"
	path := dir + "Chart.yaml"
	const in = "name: shop\nappVersion: 0.0.1\n"
	writeFile(t, path, in)
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Skip(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	defer signal.Reset(syscall.SIGXFSZ)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 0, Max: old.Max}); err != nil {
		t.Skip(err)
	}
	err := setChartAppVersion(path, "1.2.3")
	if back := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); back != nil {
		t.Fatal(back)
	}
	if err == nil {
		t.Fatal("a chart file that could not be written is no error")
	}
	if !strings.HasPrefix(err.Error(), "set the chart's appVersion: ") {
		t.Errorf("the error is %q", err)
	}
	if !errors.Is(err, syscall.EFBIG) {
		t.Errorf("the error does not keep its cause: %v", err)
	}
	if got := readFile(t, path); got != in {
		t.Errorf("the chart is %q", got)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("a file was left in the directory: %v", entries)
	}
	if err := setChartAppVersion(path, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "name: shop\nappVersion: \"1.2.3\"\n" {
		t.Errorf("the chart is %q", got)
	}
}
