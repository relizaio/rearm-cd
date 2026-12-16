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

// DryRunPreview is what a dry run finds for one deployment of the export. It
// is a word of its own, not a boolean: a fourth finding may join.
type DryRunPreview int

const (
	// PreviewDownloadAndInstall: the recorded version is not the entry's, or
	// the unpacked chart is absent.
	PreviewDownloadAndInstall DryRunPreview = iota
	// PreviewInstall: the chart is as recorded, but no release exists yet.
	PreviewInstall
	// PreviewUnchanged: the chart is as recorded and a release exists.
	PreviewUnchanged
)

// Lines of the preview, one per deployment and pass.
const (
	previewDownloadAndInstallLine = "DRY_RUN: would download and install"
	previewInstallLine            = "DRY_RUN: would install, no release yet"
	previewUnchangedLine          = "DRY_RUN: chart version unchanged; a change of values is not looked at under dry run"
)

// PreviewDeployment is the deployment step of a dry run. It only reads: the
// recorded version, the unpacked chart's Chart.yaml and the cluster's release
// list, in the order the real step reads them. It writes nothing, starts no
// command that changes anything and logs one line.
func PreviewDeployment(rd *RearmDeployment) DryRunPreview {
	groupPath := rd.Name.Dir()
	recorded := GetLastHelmVersion(groupPath)
	planned := rd.ArtVersion.String()
	result := PreviewUnchanged
	if recorded != planned {
		result = PreviewDownloadAndInstall
	} else if !regularFileInDeployment(groupPath, GetChartNameFromDeployment(rd)+"/Chart.yaml") {
		result = PreviewDownloadAndInstall
	} else if done, err := IsFirstInstallDone(rd); err != nil || !done {
		// A read that could not answer previews the install the real step
		// would not make; the real step fails the deployment instead.
		result = PreviewInstall
	}
	switch result {
	case PreviewDownloadAndInstall:
		sugar.Infow(previewDownloadAndInstallLine,
			"deploymentName", rd.Name.String(),
			"namespace", rd.Namespace.String(),
			"recordedVersion", recorded,
			"plannedVersion", planned)
	case PreviewInstall:
		sugar.Infow(previewInstallLine,
			"deploymentName", rd.Name.String(),
			"namespace", rd.Namespace.String())
	default:
		sugar.Infow(previewUnchangedLine,
			"deploymentName", rd.Name.String(),
			"namespace", rd.Namespace.String())
	}
	return result
}
