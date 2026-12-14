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
package controller

// The start and the head of a pass run programs through package cli, whose
// runner this package cannot replace, so these pins read controller.go: the
// calls into cli, the conditions and the loops around them, in order. Log
// lines and the pause are left out. What the start does is run, through Loop
// and the recording runner, in cli/sealcert_start_test.go.

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"testing"
)

// cliTrace lists, in order, each call into package cli and each if and for
// around them, of the function named fn in controller.go.
func cliTrace(t *testing.T, fn string) []string {
	t.Helper()
	src, err := os.ReadFile("controller.go")
	if err != nil {
		t.Skip("controller.go is not in the build context")
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "controller.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	text := func(n ast.Node) string {
		var b bytes.Buffer
		if err := format.Node(&b, fset, n); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	var trace []string
	var walk func(stmts []ast.Stmt)
	walk = func(stmts []ast.Stmt) {
		for _, s := range stmts {
			switch s := s.(type) {
			case *ast.IfStmt:
				trace = append(trace, "if "+text(s.Cond))
				walk(s.Body.List)
				if s.Else != nil {
					trace = append(trace, "else")
					if b, ok := s.Else.(*ast.BlockStmt); ok {
						walk(b.List)
					}
				}
				trace = append(trace, "end if")
			case *ast.ForStmt:
				cond := ""
				if s.Cond != nil {
					cond = text(s.Cond)
				}
				trace = append(trace, "for "+cond)
				walk(s.Body.List)
				trace = append(trace, "end for")
			default:
				ast.Inspect(s, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok && id.Name == "cli" {
							trace = append(trace, text(s))
							return false
						}
					}
					return true
				})
			}
		}
	}
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == fn {
			walk(f.Body.List)
			return trace
		}
	}
	t.Fatalf("no function %s", fn)
	return nil
}

// At start: exactly one first check; when it fetched nothing, exactly one
// stop (InstallSealedCertificates ends the process) before anything else; the
// check of the head of a pass is not made here.
func TestTheStartMakesOneFirstCheckAndOneStopWhenNothingWasFetched(t *testing.T) {
	want := []string{
		"outcome := cli.CheckSealingCertificate(time.Now())",
		"if outcome == cli.CertFetchFailed",
		"cli.InstallSealedCertificates()",
		"for outcome == cli.CertFetchFailed",
		"outcome = cli.CheckSealingCertificate(time.Now())",
		"end for",
		"end if",
	}
	if got := cliTrace(t, "loopInit"); !reflect.DeepEqual(got, want) {
		t.Fatalf("loopInit calls\n%q\nwant\n%q", got, want)
	}
}

// A pass begins with the check that runs when one is due, at the time of the
// pass, once, and makes no check of its own besides.
func TestAPassBeginsWithTheDueCheckAtThePassTimeOnce(t *testing.T) {
	got := cliTrace(t, "singleLoopRun")
	if len(got) < 2 || got[0] != "cli.CheckSealingCertificateIfDue(time.Now())" || got[1] != "cli.ResetPassSecrets()" {
		t.Fatalf("the pass begins with %q", got)
	}
	for _, line := range got[1:] {
		if bytes.Contains([]byte(line), []byte("CheckSealingCertificate")) {
			t.Fatalf("a second check in the pass: %q", line)
		}
	}
}
