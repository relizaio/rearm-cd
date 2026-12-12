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

// Mutation pin of TPF-358: a manifest file that is new has the mode 0600, for
// every writer, whatever the umask of the process (the test clears it, so the
// mode of the file is the mode the writer asks for). Linux only: the umask is
// the process's own.

import (
	"os"
	"syscall"
	"testing"
)

func TestANewManifestFileHasTheModeZeroSixHundredForEveryWriter(t *testing.T) {
	withAgentState(t)
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	rd := goldenDeployment()
	helmInfo := GetHelmRepoInfoFromDeployment(rd)
	dir := t.TempDir() + "/"
	writeValues(t, dir, "a: 1\n")
	for what, write := range map[string]func(path string) error{
		"the repository secret": func(p string) error { return WriteRepositorySecret(p, rd, sealedAuth, goldenAgentNs, helmInfo) },
		"the ECR key pair":      func(p string) error { return WriteEcrSecret(p, rd, sealedAuth, goldenAgentNs) },
		"the plain secret":      func(p string) error { return WritePlainSecret(p, rd, sealedAuth, goldenAgentNs, helmInfo) },
		"the Application":       func(p string) error { return writeArgoApplication(p, rd, "argocd", dir) },
	} {
		path := dir + "new-" + what
		if err := write(path); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode() != 0600 {
			t.Errorf("%s: the mode of the new file is %v (%v), want -rw-------", what, info.Mode(), err)
		}
	}
}
