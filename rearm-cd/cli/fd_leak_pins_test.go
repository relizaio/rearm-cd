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

// TPF-359 mutation round: every function that opens a directory or a file of
// a deployment closes it again, on the way out of its success path and of its
// failure paths (Linux, by the descriptors of the process; the collector is
// off for the test so that a finalizer cannot hide a leak).

import (
	"encoding/json"
	"os"
	"runtime/debug"
	"testing"
)

func noLeak(t *testing.T, name string, f func(i int)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		old := debug.SetGCPercent(-1)
		defer debug.SetGCPercent(old)
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s panicked: %v", name, r)
			}
		}()
		f(-1)
		before := countOpenDescriptors(t)
		for i := 0; i < 30; i++ {
			f(i)
		}
		if after := countOpenDescriptors(t); after > before+2 {
			t.Errorf("%d descriptors before 30 calls, %d after", before, after)
		}
	})
}

func TestEveryFunctionOfTheHelperClosesTheDirectoriesAndFilesItOpens(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	os.MkdirAll("workspace", 0700)
	const group = "workspace/ns-a---web-shop/"
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	os.MkdirAll(group+dlChart+"/templates", 0700)
	os.WriteFile(group+dlChart+"/Chart.yaml", []byte("name: x\nappVersion: 1.0.0\n"), 0600)
	os.WriteFile(group+dlChart+"/templates/a.yaml", []byte("a"), 0600)
	os.WriteFile(group+"f", []byte("hello"), 0600)
	os.WriteFile(group+"a.tgz", chartArchiveOf(t, dlChart), 0600)
	os.WriteFile(group+ValuesDiff, []byte("v: 1\n"), 0600)
	os.WriteFile(group+InstallValues, []byte("v: 1\n"), 0600)
	os.Symlink("/etc", "workspace/link")
	open := func() *deploymentDir {
		d, err := openDeployment(group)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	noLeak(t, "open", func(int) { open().Close() })
	noLeak(t, "open a link", func(int) { openDeployment("workspace/link") })
	noLeak(t, "open a missing directory", func(int) { openDeployment("workspace/none") })
	noLeak(t, "ensure", func(int) { EnsureDeploymentDir(group) })
	noLeak(t, "ensure a link", func(int) { EnsureDeploymentDir("workspace/link") })
	noLeak(t, "read", func(int) { d := open(); d.readFile("f", 100); d.Close() })
	noLeak(t, "read too large", func(int) { d := open(); d.readFile("f", 2); d.Close() })
	noLeak(t, "digest", func(int) { d := open(); d.sha256Of("f"); d.Close() })
	noLeak(t, "names", func(int) { d := open(); d.names("."); d.Close() })
	noLeak(t, "names of a file", func(int) { d := open(); d.names("f"); d.Close() })
	noLeak(t, "the walk of a chart", func(int) {
		resetWalkedCharts()
		d := open()
		d.chartDirectoryUsable(dlChart)
		d.Close()
	})
	noLeak(t, "the walk of a chart that is refused", func(int) {
		resetWalkedCharts()
		os.Symlink("/etc", group+dlChart+"/ln")
		d := open()
		d.chartDirectoryUsable(dlChart)
		d.Close()
		os.WriteFile(group+dlChart+"/Chart.yaml", []byte("name: x\nappVersion: 1.0.0\n"), 0600)
		os.MkdirAll(group+dlChart+"/templates", 0700)
	})
	noLeak(t, "the chart check of the controller", func(int) { resetWalkedCharts(); ChartDirectoryUsable(group, rd) })
	noLeak(t, "the listing of the workspace", func(int) { ListWorkspaceDirectories() })
	noLeak(t, "the removal of a directory", func(i int) {
		os.MkdirAll("workspace/ns-a---gone/x", 0700)
		RemoveDeploymentDirectory("workspace/ns-a---gone/")
	})
	noLeak(t, "the removal of a directory that is not there", func(int) { RemoveDeploymentDirectory("workspace/ns-a---none/") })
	noLeak(t, "the unpacking", func(int) {
		d := open()
		d.unpackChartArchive(dlChart)
		d.Close()
	})
	os.WriteFile(group+dlChart+".tgz", []byte("not an archive"), 0600)
	noLeak(t, "the unpacking of a damaged archive", func(int) {
		d := open()
		d.unpackChartArchive(dlChart)
		d.Close()
	})
	os.WriteFile(group+dlChart+".tgz", chartArchiveOf(t, dlChart), 0600)
	noLeak(t, "the download", func(int) {
		record(t, pullTo(t, func(n int, destination string) bool {
			os.WriteFile(destination+"/c.tgz", chartArchiveOf(t, dlChart), 0600)
			return true
		}))
		DownloadHelmChart(group, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	})
	noLeak(t, "the download that fails", func(int) {
		record(t, pullTo(t, func(n int, destination string) bool { return false }))
		DownloadHelmChart(group, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
	})
	noLeak(t, "the removal of the chart files", func(int) { removeChartFiles(group, "nochart") })
	noLeak(t, "the removal of the chart files of a part that is no name", func(int) { removeChartFiles(group, "..") })
	noLeak(t, "the removal of the chart files of a missing directory", func(int) { removeChartFiles("workspace/none/", "x") })
	noLeak(t, "the removal of the chart files of a link", func(int) { removeChartFiles("workspace/link/", "x") })
	noLeak(t, "the archives", func(int) { chartArchives(group) })
	noLeak(t, "the digests", func(int) { chartDigests(group) })
	noLeak(t, "the digests of a directory that is a link", func(int) { chartDigests("workspace/link/") })
	noLeak(t, "outputs cleared", func(int) { clearOutputs(group, "x", "y") })
	noLeak(t, "the previous diff", func(int) { ResolvePreviousDiffFile(group) })
	noLeak(t, "the values diff", func(int) { IsValuesDiff(group) })
	noLeak(t, "the values diff of a link", func(int) { IsValuesDiff("workspace/link/") })
	noLeak(t, "the record", func(int) { RecordDeployedData(group, rd) })
	noLeak(t, "the chart version record", func(int) { RecordHelmChartVersion(group, rd) })
	noLeak(t, "the last version", func(int) { GetLastHelmVersion(group) })
	noLeak(t, "the app version", func(int) { SetHelmChartAppVersion(group, rd) })
	noLeak(t, "a manifest", func(int) { writeManifest(group+"m.json", map[string]string{"a": "b"}) })
	noLeak(t, "an argo application", func(int) { writeArgoApplication(group+"app.json", rd, "ns", group, "") })
	noLeak(t, "an argo application without values", func(int) { writeArgoApplication(group+"app.json", rd, "ns", "workspace/none/", "") })
	noLeak(t, "the custom values", func(int) {
		answer, _ := json.Marshal(SecretPropsCliResponse{Properties: []ResolvedProperty{{Key: "CUSTOM_VALUES", Value: "a: b\n"}}})
		record(t, func(c command, n int) (runResult, error) { return runResult{Stdout: string(answer)}, nil })
		resolveCustomValuesFromHub(group, rd)
	})
	noLeak(t, "the cleanup without a record", func(int) {
		os.MkdirAll("workspace/ns-a---old", 0700)
		record(t, nil)
		DeleteObsoleteDeployment(uncheckedName("ns-a---old"), ReleaseOwners{})
	})
	noLeak(t, "the cleanup with a record", func(int) {
		os.MkdirAll("workspace/ns-a---web-shop2", 0700)
		RecordDeployedData("workspace/ns-a---web-shop2/", uncheckedDeployment("ns-a---web-shop2", "ns-a", "web-shop2", "registry.example.com/charts/"+dlChart, dlVersion, "values.yaml", "2.0.1"))
		record(t, nil)
		DeleteObsoleteDeployment(uncheckedName("ns-a---web-shop2"), ReleaseOwners{})
	})
	noLeak(t, "the cleanup with a refused record", func(int) {
		os.MkdirAll("workspace/ns-a---bad", 0700)
		os.WriteFile("workspace/ns-a---bad/"+RecordedDeloyedData, []byte("not json"), 0600)
		record(t, nil)
		DeleteObsoleteDeployment(uncheckedName("ns-a---bad"), ReleaseOwners{})
		os.RemoveAll("workspace/ns-a---bad")
	})
}
