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

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestOnlyCheckedNamesAreDeploymentDirectories(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"ns-a---shop", "x", "Ns---x", "ns-a---a_b", "watcher", "lost+found"} {
		if err := os.MkdirAll("workspace/"+dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// A link to a directory is not a deployment directory, whatever its name.
	if err := os.Symlink(t.TempDir(), "workspace/ns-a---link"); err != nil {
		t.Fatal(err)
	}
	existing, unknown := collectExistingDeployments()
	var names []string
	for name, seen := range existing {
		if seen {
			t.Fatalf("%s is marked as seen", name)
		}
		names = append(names, name.String())
	}
	if !reflect.DeepEqual(names, []string{"ns-a---shop"}) {
		t.Fatalf("deployment directories %q", names)
	}
	if !reflect.DeepEqual(unknown, []string{"Ns---x", "ns-a---a_b", "x"}) {
		t.Fatalf("unknown directories %q", unknown)
	}
}

// The sealing certificate is checked once at start and at the head of every
// pass (TPF-356): the first statement of singleLoopRun is the check that runs
// when one is due, and loopInit makes the first check. The old registration is
// gone.
func TestTheSealingCertificateIsCheckedAtStartAndAtTheHeadOfEveryPass(t *testing.T) {
	src, err := os.ReadFile("controller.go")
	if err != nil {
		t.Skip("controller.go is not in the build context")
	}
	file, err := parser.ParseFile(token.NewFileSet(), "controller.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	callOf := func(fn *ast.FuncDecl, index int) string {
		if len(fn.Body.List) <= index {
			return ""
		}
		stmt, ok := fn.Body.List[index].(*ast.ExprStmt)
		if !ok {
			return ""
		}
		call, ok := stmt.X.(*ast.CallExpr)
		if !ok {
			return ""
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return ""
		}
		return sel.Sel.Name
	}
	found := map[string]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		switch fn.Name.Name {
		case "singleLoopRun":
			found["pass"] = callOf(fn, 0) == "CheckSealingCertificateIfDue"
		case "loopInit":
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "CheckSealingCertificate" {
					found["start"] = true
				}
				return true
			})
		}
	}
	if !found["pass"] || !found["start"] {
		t.Fatalf("the checks are not in place: %v", found)
	}
	if strings.Contains(string(src), "SetSealedCertificateOnTheHub") || strings.Contains(string(src), "GetSealedCert") {
		t.Fatal("the old registration is still called")
	}
}
