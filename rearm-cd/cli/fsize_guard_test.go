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

// Every test that lowers the file size limit of its process does it in a child
// process of the test binary. The limit belongs to the whole process, and the
// process that go test starts writes a log of the file calls of the tests
// while they run: under a lowered limit that write fails the whole run
// although every test passed. The guard is the first statement of the test:
//
//	if !inSizeLimitChild(t) {
//		return
//	}
//
// The test looks at the source of the package: a function that calls
// Setrlimit for RLIMIT_FSIZE must start with the guard.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
)

// lowersFileSizeLimit says whether the function calls Setrlimit for RLIMIT_FSIZE.
func lowersFileSizeLimit(fn *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Setrlimit" {
			return true
		}
		if res, ok := call.Args[0].(*ast.SelectorExpr); ok && res.Sel.Name == "RLIMIT_FSIZE" {
			found = true
		}
		return true
	})
	return found
}

// startsWithTheChildGuard says whether the first statement of the function is
// `if !inSizeLimitChild(t) { return }`.
func startsWithTheChildGuard(fn *ast.FuncDecl) bool {
	if len(fn.Body.List) == 0 {
		return false
	}
	guard, ok := fn.Body.List[0].(*ast.IfStmt)
	if !ok || guard.Init != nil || guard.Else != nil {
		return false
	}
	not, ok := guard.Cond.(*ast.UnaryExpr)
	if !ok || not.Op != token.NOT {
		return false
	}
	call, ok := not.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	if name, ok := call.Fun.(*ast.Ident); !ok || name.Name != "inSizeLimitChild" {
		return false
	}
	if arg, ok := call.Args[0].(*ast.Ident); !ok || arg.Name != "t" {
		return false
	}
	if len(guard.Body.List) != 1 {
		return false
	}
	ret, ok := guard.Body.List[0].(*ast.ReturnStmt)
	return ok && len(ret.Results) == 0
}

func TestEveryTestThatLowersTheFileSizeLimitRunsInAChildProcess(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("test files %v: %v", files, err)
	}
	lowering := 0
	fset := token.NewFileSet()
	for _, name := range files {
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !lowersFileSizeLimit(fn) {
				continue
			}
			lowering++
			if !startsWithTheChildGuard(fn) {
				t.Errorf("%s: %s lowers the file size limit and does not start with `if !inSizeLimitChild(t) { return }`",
					fset.Position(fn.Pos()), fn.Name.Name)
			}
		}
	}
	// The two tests of the chart file and the watcher values file at least: a
	// reading that finds fewer is a reading that stopped working.
	if lowering < 2 {
		t.Fatalf("%d functions lower the file size limit, want at least 2", lowering)
	}
}
