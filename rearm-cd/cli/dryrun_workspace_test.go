/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
*/
package cli

// A dry run looks at the unpacked chart through the workspace helper: only a
// regular Chart.yaml counts, a link there does not, and nothing is changed.

import (
	"os"
	"testing"
)

func TestThePreviewTakesALinkWhereChartYamlBelongsForAbsentAndWritesNothing(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	writeFile(t, goldenDir+LastVersionFile, goldenDeployment().ArtVersion.String())
	writeFile(t, goldenDir+"elsewhere", "name: shop\n")
	if err := os.MkdirAll(goldenDir+goldenChart, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../elsewhere", goldenDir+goldenChart+"/Chart.yaml"); err != nil {
		t.Fatal(err)
	}
	DryRun = true
	record(t, func(c command, _ int) (runResult, error) { return runResult{Stdout: "NAME\tNAMESPACE\n"}, nil })
	before := dirFiles(t, "workspace")
	if got := PreviewDeployment(goldenDeployment()); got != PreviewDownloadAndInstall {
		t.Errorf("preview %v, want %v", got, PreviewDownloadAndInstall)
	}
	if target, err := os.Readlink(goldenDir + goldenChart + "/Chart.yaml"); err != nil || target != "../elsewhere" {
		t.Errorf("the link was changed: %q %v", target, err)
	}
	if after := dirFiles(t, "workspace"); len(after) != len(before) {
		t.Errorf("the tree changed: %v -> %v", before, after)
	}
}
