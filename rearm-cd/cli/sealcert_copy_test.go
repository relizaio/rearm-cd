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

// How the copy of the sealing certificate is written after a confirmation:
// unless it holds exactly the sent text, through a temporary file made in the
// workspace and a rename, so a link planted at the path of the copy is
// replaced and never written through. They use the rig of sealcert_test.go.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

func confirmingRig(t *testing.T) *certRig {
	t.Helper()
	g := newCertRig(t)
	g.sealOut, g.cli = "PEM-A", ok("true")
	return g
}

func TestACopyThatDiffersFromTheSentTextInAnyByteIsWrittenAnew(t *testing.T) {
	cases := map[string]string{
		"a final line break":       b64PemA + "\n",
		"blanks around it":         " " + b64PemA + " ",
		"all in lower case":        strings.ToLower(b64PemA),
		"one letter in lower case": strings.ToLower(b64PemA[:1]) + b64PemA[1:],
	}
	for name, held := range cases {
		t.Run(name, func(t *testing.T) {
			g := confirmingRig(t)
			writeCopy(t, held)
			if o := CheckSealingCertificate(t0); o != CertConfirmed {
				t.Fatalf("outcome %d", o)
			}
			if c, _ := readCopy(t); c != b64PemA {
				t.Fatalf("copy %q, want %q", c, b64PemA)
			}
			if n := len(linesOf(g.logs, zapcore.InfoLevel, msgConfirmed)); n != 1 {
				t.Fatalf("%d info lines, want 1: %v", n, g.logs.All())
			}
			if n := len(linesOf(g.logs, zapcore.DebugLevel, msgConfirmed)); n != 0 {
				t.Fatalf("%d debug lines, want 0: %v", n, g.logs.All())
			}
		})
	}
}

func TestTheTemporaryFileOfTheCopyIsMadeInTheWorkspace(t *testing.T) {
	g := confirmingRig(t)
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "absent"))
	if o := CheckSealingCertificate(t0); o != CertConfirmed {
		t.Fatalf("outcome %d", o)
	}
	if c, found := readCopy(t); !found || c != b64PemA {
		t.Fatalf("copy %q (found %v); lines %v", c, found, g.logs.All())
	}
	if n := len(g.logs.FilterLevelExact(zapcore.ErrorLevel).All()); n != 0 {
		t.Fatalf("%d error lines: %v", n, g.logs.All())
	}
	entries, err := os.ReadDir("workspace")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "sealedCert.pem" {
		t.Fatalf("the workspace holds %v, want only the copy", entries)
	}
}

func TestASymbolicLinkAtTheCopyIsReplacedAndItsTargetKept(t *testing.T) {
	confirmingRig(t)
	outside, err := filepath.Abs("outside.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, copyFileOfTest); err != nil {
		t.Fatal(err)
	}
	CheckSealingCertificate(t0)
	if b, _ := os.ReadFile(outside); string(b) != "kept" {
		t.Fatalf("the target of the link was written: %q", b)
	}
	st, err := os.Lstat(copyFileOfTest)
	if err != nil || !st.Mode().IsRegular() {
		t.Fatalf("the copy is not a plain file: %v %v", st, err)
	}
	if c, _ := readCopy(t); c != b64PemA {
		t.Fatalf("copy %q", c)
	}
}

func TestAHardLinkAtTheCopyIsNotWrittenThrough(t *testing.T) {
	confirmingRig(t)
	if err := os.WriteFile("outside.txt", []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link("outside.txt", copyFileOfTest); err != nil {
		t.Fatal(err)
	}
	CheckSealingCertificate(t0)
	if b, _ := os.ReadFile("outside.txt"); string(b) != "kept" {
		t.Fatalf("the other name of the file was written: %q", b)
	}
	if c, _ := readCopy(t); c != b64PemA {
		t.Fatalf("copy %q", c)
	}
}
