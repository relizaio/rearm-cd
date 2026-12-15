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

// TPF-359 mutation round: every function of the agent that opens a deployment
// directory answers a directory that is missing, a file or a link in the
// same way: no panic, no program run, nothing written, and the one line that
// says why.

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

func TestEveryFunctionAnswersADeploymentDirectoryThatIsNotUsableWithoutAPanicAndWithItsOwnLines(t *testing.T) {
	withAgentState(t)
	rd := downloadRd("registry.example.com/charts/" + dlChart)
	got := map[string]string{}
	for _, state := range []string{"missing", "file", "link"} {
		root := t.TempDir()
		outside := t.TempDir()
		os.WriteFile(outside+"/"+RecordedDeloyedData, []byte("{}"), 0600)
		os.WriteFile(outside+"/last_version", []byte("1.2.3"), 0600)
		group := root + "/ns-a---web-shop/"
		switch state {
		case "file":
			os.WriteFile(root+"/ns-a---web-shop", []byte("x"), 0600)
		case "link":
			os.Symlink(outside, root+"/ns-a---web-shop")
		}
		show := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, root, "$R"), outside, "$O") }
		try := func(name string, f func() string) {
			logs := observeLog(t)
			r := record(t, func(c command, n int) (runResult, error) {
				return runResult{Stdout: `{"properties":[{"key":"CUSTOM_VALUES","value":"a: 1\n"}]}`}, nil
			})
			var res string
			reportPanic(t, name+" in "+state, func() { res = f() })
			var lines []string
			for _, e := range logs.All() {
				if e.Level.String() == "debug" && !strings.HasPrefix(e.Message, "Writing CUSTOM_VALUES") {
					continue
				}
				lines = append(lines, e.Level.String()+":"+e.Message)
			}
			sort.Strings(lines)
			got[name+"|"+state] = show(fmt.Sprintf("%s|cmds=%d|%s", res, len(r.cmds), strings.Join(lines, ";")))
		}
		err := func(e error) string {
			if e == nil {
				return "nil"
			}
			return e.Error()
		}
		try("download", func() string {
			return err(downloadHelmChart(group, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd)))
		})
		try("clearOutputs", func() string { return err(clearOutputs(group, "x")) })
		try("previousDiff", func() string { return err(ResolvePreviousDiffFile(group)) })
		try("valuesDiff", func() string { return fmt.Sprint(IsValuesDiff(group)) })
		try("recordData", func() string { RecordDeployedData(group, rd); return "" })
		try("recordVersion", func() string { RecordHelmChartVersion(group, rd); return "" })
		try("lastVersion", func() string { return GetLastHelmVersion(group) })
		try("digests", func() string { return fmt.Sprintf("%q", chartDigests(group)) })
		try("archives", func() string { return fmt.Sprintf("%q", chartArchives(group)) })
		try("removeChartFiles", func() string { removeChartFiles(group, dlChart); return "" })
		try("appVersion", func() string { return err(SetHelmChartAppVersion(group, rd)) })
		try("manifest", func() string { return err(writeManifest(group+"m.json", map[string]string{"a": "b"})) })
		try("argo", func() string { return err(writeArgoApplication(group+"app.json", rd, "ns", group, "")) })
		try("custom", func() string {
			present, e := resolveCustomValuesFromHub(group, rd)
			return fmt.Sprint(present, " ", err(e))
		})
		try("chartUsable", func() string { return fmt.Sprint(ChartDirectoryUsable(group, rd)) })
		try("ensure", func() string { return err(EnsureDeploymentDir(group)) })
	}
	want := map[string]string{
		"appVersion|file":          "the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|error:Failed to set the chart's appVersion: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"appVersion|link":          "the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|error:Failed to set the chart's appVersion: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"appVersion|missing":       "statat ns-a---web-shop: no such file or directory|cmds=0|error:Failed to set the chart's appVersion: statat ns-a---web-shop: no such file or directory",
		"archives|file":            "[]|cmds=0|",
		"archives|link":            "[]|cmds=0|",
		"archives|missing":         "[]|cmds=0|",
		"argo|file":                "read the values of the Argo CD application: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|",
		"argo|link":                "read the values of the Argo CD application: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|",
		"argo|missing":             "read the values of the Argo CD application: statat ns-a---web-shop: no such file or directory|cmds=0|",
		"chartUsable|file":         "false|cmds=0|",
		"chartUsable|link":         "false|cmds=0|",
		"chartUsable|missing":      "false|cmds=0|",
		"clearOutputs|file":        "the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|",
		"clearOutputs|link":        "the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|",
		"clearOutputs|missing":     "statat ns-a---web-shop: no such file or directory|cmds=0|",
		"custom|file":              "false open the deployment directory $R/ns-a---web-shop/: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=1|debug:Writing CUSTOM_VALUES to: $R/ns-a---web-shop/My.Chart-2/rearm-custom-values.yaml",
		"custom|link":              "false open the deployment directory $R/ns-a---web-shop/: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=1|debug:Writing CUSTOM_VALUES to: $R/ns-a---web-shop/My.Chart-2/rearm-custom-values.yaml",
		"custom|missing":           "false open the deployment directory $R/ns-a---web-shop/: statat ns-a---web-shop: no such file or directory|cmds=1|debug:Writing CUSTOM_VALUES to: $R/ns-a---web-shop/My.Chart-2/rearm-custom-values.yaml",
		"digests|file":             "\"\"|cmds=0|",
		"digests|link":             "\"\"|cmds=0|",
		"digests|missing":          "\"\"|cmds=0|",
		"download|file":            "the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|",
		"download|link":            "the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|",
		"download|missing":         "statat ns-a---web-shop: no such file or directory|cmds=0|",
		"ensure|file":              "the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|",
		"ensure|link":              "the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|",
		"ensure|missing":           "nil|cmds=0|",
		"lastVersion|file":         "none|cmds=0|",
		"lastVersion|link":         "none|cmds=0|",
		"lastVersion|missing":      "none|cmds=0|",
		"manifest|file":            "write the manifest $R/ns-a---web-shop/m.json: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|",
		"manifest|link":            "write the manifest $R/ns-a---web-shop/m.json: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|",
		"manifest|missing":         "write the manifest $R/ns-a---web-shop/m.json: statat ns-a---web-shop: no such file or directory|cmds=0|",
		"previousDiff|file":        "the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|error:Failed to keep the previous values diff: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"previousDiff|link":        "the deployment directory \"$R/ns-a---web-shop/\" is not a real directory|cmds=0|error:Failed to keep the previous values diff: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"previousDiff|missing":     "statat ns-a---web-shop: no such file or directory|cmds=0|error:Failed to keep the previous values diff: statat ns-a---web-shop: no such file or directory",
		"recordData|file":          "|cmds=0|error:the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"recordData|link":          "|cmds=0|error:the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"recordData|missing":       "|cmds=0|error:statat ns-a---web-shop: no such file or directory",
		"recordVersion|file":       "|cmds=0|error:Failed to record the chart version: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"recordVersion|link":       "|cmds=0|error:Failed to record the chart version: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"recordVersion|missing":    "|cmds=0|error:Failed to record the chart version: statat ns-a---web-shop: no such file or directory",
		"removeChartFiles|file":    "|cmds=0|error:Failed to open the deployment directory: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"removeChartFiles|link":    "|cmds=0|error:Failed to open the deployment directory: the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"removeChartFiles|missing": "|cmds=0|",
		"valuesDiff|file":          "true|cmds=0|error:the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"valuesDiff|link":          "true|cmds=0|error:the deployment directory \"$R/ns-a---web-shop/\" is not a real directory",
		"valuesDiff|missing":       "true|cmds=0|error:statat ns-a---web-shop: no such file or directory",
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s:\n got  %q\n want %q", k, got[k], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d answers, %d expected", len(got), len(want))
	}
}
