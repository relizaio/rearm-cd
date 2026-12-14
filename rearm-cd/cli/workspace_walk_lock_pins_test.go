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

// TPF-359 mutation round: the record of the walked chart directories is
// shared by every deployment of a pass. The test runs the calls from many
// goroutines in a process of its own: a lock that is missing or never
// released ends that process (a fatal error, which no test can recover from)
// or stops it, and the parent reports it as a failure with the output.

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

const walkChildEnv = "REARM_CD_WALK_CHILD"

func TestTheRecordOfWalkedChartsIsLockedWhateverTheCallsAreChild(t *testing.T) {
	dir := os.Getenv(walkChildEnv)
	if dir == "" {
		t.Skip("run by the test that starts it")
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 150; i++ {
				chart := fmt.Sprintf("chart%d", (g+i)%4)
				d, err := openDeployment(dir)
				if err != nil {
					fmt.Println("open:", err)
					return
				}
				d.chartDirectoryUsable(chart)
				d.markChartUnpacked(chart)
				d.chartDirectoryUsable(chart)
				d.forgetChart(chart)
				d.chartDirectoryUsable(chart)
				d.chartDirectoryUsable("missing")
				d.chartDirectoryUsable("afile")
				d.Close()
			}
		}(g)
	}
	wg.Wait()
	fmt.Println("walk-child-ok")
}

func TestTheRecordOfWalkedChartsIsLockedWhenManyDeploymentsAreCheckedAtOnce(t *testing.T) {
	dir := t.TempDir() + "/ns-a---shop/"
	for i := 0; i < 4; i++ {
		os.MkdirAll(fmt.Sprintf("%schart%d/templates", dir, i), 0700)
		os.WriteFile(fmt.Sprintf("%schart%d/Chart.yaml", dir, i), []byte("name: x"), 0600)
	}
	os.WriteFile(dir+"afile", []byte("a file where a chart directory could be"), 0600)
	cmd := exec.Command(os.Args[0], "-test.run=^TestTheRecordOfWalkedChartsIsLockedWhateverTheCallsAreChild$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), walkChildEnv+"="+dir)
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil || !strings.Contains(out.String(), "walk-child-ok") {
			t.Errorf("the child ended with %v:\n%.600s", err, out.String())
		}
	case <-time.After(20 * time.Second):
		cmd.Process.Kill()
		t.Errorf("the child did not end: a lock is never released\n%.600s", out.String())
	}
}
