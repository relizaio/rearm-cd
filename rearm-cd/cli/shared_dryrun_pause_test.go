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

// The pause after the metadata of a pass is reported to the hub: one second
// in a pass, none in a dry run, which sends nothing and so has nothing to
// wait for. A dry run that paused would only slow every pass of a look.

import (
	"testing"
	"time"
)

func TestTheMetadataReportPausesOneSecondInAPassAndNotInADryRun(t *testing.T) {
	for _, c := range []struct {
		name   string
		dry    bool
		pauses []time.Duration
	}{
		{"a pass", false, []time.Duration{time.Second}},
		{"a dry run", true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			writeFile(t, "workspace/ns-a---shop/shop.tgz", "aaa")
			r := record(t, nil)
			var pauses []time.Duration
			waitBeforeRetry = func(d time.Duration) { pauses = append(pauses, d) }
			DryRun = c.dry
			t.Cleanup(func() { DryRun = false })
			StreamHelmChartMetadataToHub(&PathsPerNamespace{Namespace: "ns-a", Paths: []string{"workspace/ns-a---shop/"}})
			if len(pauses) != len(c.pauses) || (len(pauses) == 1 && pauses[0] != c.pauses[0]) {
				t.Errorf("pauses %v, want %v", pauses, c.pauses)
			}
			// The report itself is the one command of a pass and none of a dry run.
			if got, want := len(r.cmds), map[bool]int{false: 1, true: 0}[c.dry]; got != want {
				t.Errorf("%d commands, want %d", got, want)
			}
		})
	}
}
