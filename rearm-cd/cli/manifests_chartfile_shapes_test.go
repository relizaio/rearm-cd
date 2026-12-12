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

// Mutation pins of TPF-358, round 2 (item T-2 of the mutant tester): the
// chart file's appVersion line. Only a line that begins with the key
// appVersion: in exactly that case changes, a file without such a line is the
// same file afterwards whatever its length (one line without a line feed at
// its end, a hundred and one lines), and a file of any length that has the line
// is changed.

import (
	"os"
	"strings"
	"testing"
	"time"
)

// chartLines is a chart file of n lines of the shape key: value, each ending
// in a line feed.
func chartLines(n int, first string) string {
	var b strings.Builder
	if first != "" {
		b.WriteString(first)
		n--
	}
	for i := 0; i < n; i++ {
		b.WriteString("key" + strings.Repeat("x", i%5) + ": value\n")
	}
	return b.String()
}

func TestAKeyOfAnotherCaseIsNotTheAppVersionKey(t *testing.T) {
	for _, in := range []string{
		"AppVersion: x\n",
		"APPVERSION: x\n",
		"appversion: x\n",
		"appVERSION: x\n",
		"name: shop\nAppVersion: x\nAPPVERSION: y\nappversion: z\nappVERSION: w",
	} {
		path := t.TempDir() + "/Chart.yaml"
		writeFile(t, path, in)
		if err := setChartAppVersion(path, "2.0.1"); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, path); got != in {
			t.Errorf("the chart %q became %q", in, got)
		}
	}
	path := t.TempDir() + "/Chart.yaml"
	writeFile(t, path, "AppVersion: x\nappVersion: 1\nAPPVERSION: y\nappversion: z\n")
	if err := setChartAppVersion(path, "2.0.1"); err != nil {
		t.Fatal(err)
	}
	if got, want := readFile(t, path), "AppVersion: x\nappVersion: \"2.0.1\"\nAPPVERSION: y\nappversion: z\n"; got != want {
		t.Errorf("the chart is %q, want %q", got, want)
	}
}

func TestAChartFileWithoutTheKeyIsTheSameFileWhateverItsLength(t *testing.T) {
	for name, in := range map[string]string{
		"empty":                                    "",
		"one line without a feed":                  "name: shop",
		"one line with a feed":                     "name: shop\n",
		"two lines":                                "name: shop\nversion: 1\n",
		"a hundred lines":                          chartLines(100, ""),
		"a hundred and one lines":                  chartLines(101, ""),
		"a hundred and two lines":                  chartLines(102, ""),
		"three hundred lines":                      chartLines(300, ""),
		"a hundred and one, no feed":               strings.TrimSuffix(chartLines(101, ""), "\n"),
		"a hundred and one, a key of another case": chartLines(101, "AppVersion: x\n"),
	} {
		dir := t.TempDir() + "/"
		path := dir + "Chart.yaml"
		writeFile(t, path, in)
		old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := setChartAppVersion(path, "2.0.1"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(before, after) || !after.ModTime().Equal(old) {
			t.Errorf("%s: the chart file was replaced or written: %v %v", name, after, err)
		}
		if got := readFile(t, path); got != in {
			t.Errorf("%s: the chart changed to %.60q", name, got)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 1 {
			t.Errorf("%s: a file was left: %v", name, entries)
		}
	}
}

func TestAChartFileThatHasTheKeyIsChangedWhateverItsLength(t *testing.T) {
	for _, n := range []int{1, 2, 3, 99, 100, 101, 102, 150, 400} {
		filler := chartLines(n-1, "")
		for name, row := range map[string][2]string{
			"key first":         {"appVersion: 1\n" + filler, "appVersion: \"V2.0.1+Build.5\"\n" + filler},
			"key last, a feed":  {filler + "appVersion: 1\n", filler + "appVersion: \"V2.0.1+Build.5\"\n"},
			"key last, no feed": {filler + "appVersion: 1", filler + "appVersion: \"V2.0.1+Build.5\""},
		} {
			path := t.TempDir() + "/Chart.yaml"
			writeFile(t, path, row[0])
			if err := setChartAppVersion(path, "V2.0.1+Build.5"); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, path); got != row[1] {
				t.Errorf("%d lines, %s: the chart is %.80q, want %.80q", n, name, got, row[1])
			}
		}
	}
}
