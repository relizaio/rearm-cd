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
package cli_test

// TPF-359 mutation round: whole passes with a chart whose name is not the
// product's, and a deployment directory that is not a real directory.

import (
	"os"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

const otherChartAddress = "registry.example.com/charts/my-chart.v2"

func pullsOf(p *cli.PassRecorder) int {
	n := 0
	for _, c := range helmCommands(p.Commands()) {
		if c.Args[0] == "pull" {
			n++
		}
	}
	return n
}

// A chart that is there and clean is not pulled again, under the name of its
// chart and not of the product; a link in it, or a file in its place, makes
// the pass unpack the stored archive the entry names again, without a pull
// (TPF-343).
func TestTheChartDirectoryOfADeploymentIsFoundByTheChartNameAndNotTheProduct(t *testing.T) {
	t.Run("a clean chart", func(t *testing.T) {
		inWorkspace(t)
		installed(t, "ns-a---shop", "my-chart.v2", "1.2.3")
		p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", otherChartAddress))}, func(t *testing.T, n int, destination string) bool {
			return false
		})
		if pullsOf(p) != 0 {
			t.Errorf("%d pulls, want none", pullsOf(p))
		}
	})
	t.Run("a chart with a link", func(t *testing.T) {
		inWorkspace(t)
		installed(t, "ns-a---shop", "my-chart.v2", "1.2.3")
		os.Symlink(t.TempDir(), dlDir+"my-chart.v2/link")
		p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", otherChartAddress))}, func(t *testing.T, n int, destination string) bool {
			putFile(t, destination+"/c.tgz", cli.GoodChartArchive(t, "my-chart.v2"))
			return false
		})
		if pullsOf(p) != 0 {
			t.Errorf("%d pulls, want none", pullsOf(p))
		}
		if !exists(t, dlDir+"my-chart.v2.tgz") || !exists(t, dlDir+"my-chart.v2/Chart.yaml") || exists(t, dlDir+"my-chart.v2/link") {
			t.Error("the chart was not stored and unpacked under its own name")
		}
		if exists(t, dlDir+"shop.tgz") || exists(t, dlDir+"shop") {
			t.Error("something was made under the name of the product")
		}
	})
	t.Run("a chart that is a file", func(t *testing.T) {
		inWorkspace(t)
		installed(t, "ns-a---shop", "my-chart.v2", "1.2.3")
		os.RemoveAll(dlDir + "my-chart.v2")
		putFile(t, dlDir+"my-chart.v2", []byte("a file"))
		p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", otherChartAddress))}, func(t *testing.T, n int, destination string) bool {
			putFile(t, destination+"/c.tgz", cli.GoodChartArchive(t, "my-chart.v2"))
			return false
		})
		if pullsOf(p) != 0 {
			t.Errorf("%d pulls, want none", pullsOf(p))
		}
		if !exists(t, dlDir+"my-chart.v2/Chart.yaml") {
			t.Error("the chart was not unpacked")
		}
	})
}

// A deployment directory that is a link fails that deployment alone, in the
// phase SECRETS, with one event and one error line, and the next one goes on.
func TestADeploymentDirectoryThatIsALinkFailsOnlyThatDeploymentInThePhaseSecrets(t *testing.T) {
	inWorkspace(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, "workspace/ns-a---shop"); err != nil {
		t.Fatal(err)
	}
	p := scriptedPass(t, world{export: cli.ExportJSON(entry("ns-a---shop", chartAddress), entry("ns-a---ok", "registry.example.com/charts/ok"))}, func(t *testing.T, n int, destination string) bool {
		putFile(t, destination+"/c.tgz", cli.GoodChartArchive(t, "ok"))
		return false
	})
	ev := only(t, p.Events())
	if ev.DeploymentName != "ns-a---shop" || ev.Namespace != "ns-a" || ev.Phase != "SECRETS" {
		t.Errorf("the event is %+v", ev)
	}
	if !strings.Contains(ev.Message, "is not a real directory") && !strings.Contains(ev.Detail, "is not a real directory") {
		t.Errorf("the event does not say why: %+v", ev)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("files were written through the link: %v", entries)
	}
	if !exists(t, "workspace/ns-a---ok/ok/Chart.yaml") {
		t.Error("the other deployment was not downloaded")
	}
	if pullsOf(p) != 1 {
		t.Errorf("%d pulls, want one (the other deployment's)", pullsOf(p))
	}
}
