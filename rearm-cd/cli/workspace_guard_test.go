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

// The guard N4 of TPF-340: in the packages cli and controller, the file calls
// of the package os, and the import of archive/tar, appear only in the two files
// of the workspace helper (cli/workspace.go, cli/unpack.go) and in the few
// functions that do not touch a deployment directory. A new file call anywhere
// else fails the build of the image (go test runs in it).

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// fileCalls are the calls of package os that open, read, write, list or
// remove a file or a directory.
var fileCalls = map[string]bool{
	"Create": true, "CreateTemp": true, "OpenFile": true, "Open": true, "WriteFile": true, "ReadFile": true,
	"ReadDir": true, "Stat": true, "Lstat": true, "MkdirAll": true, "Mkdir": true, "MkdirTemp": true,
	"Remove": true, "RemoveAll": true, "Rename": true, "Symlink": true, "Link": true, "Chmod": true,
	"Truncate": true, "OpenRoot": true,
}

// helperFiles may make any file call and import archive/tar.
var helperFiles = map[string]bool{"cli/workspace.go": true, "cli/unpack.go": true}

// elsewhere are the places that do not touch a deployment directory: the
// report's temporary file, the backup, the certificate marker, the watcher's
// version and values files and the retired files at the top of the workspace.
// Keyed by file and function.
var elsewhere = map[string]bool{
	"cli/deployfailure.go:ReportDeployFailures": true,
	"cli/backup.go:runBackup":                   true,
	"cli/watcher.go:isWatcherConfigUpdated":     true,
	"cli/watcher.go:recordWatcherConfig":        true,
	"cli/retired.go:RemoveRetiredFiles":         true,
	// The sealing certificate check reads the copy at the top of the workspace
	// and replaces it by a temporary file and a rename (TPF-356).
	"cli/sealcert.go:CheckSealingCertificate": true,
	"cli/sealcert.go:writeSealedCertCopy":     true,
	// The watcher's own files (its directory, values file and record), not a
	// deployment directory; they came with TPF-362.
	"cli/watcher.go:writeWatcherValues":       true,
	"cli/watcher.go:removeWatcherOnce":        true,
	"cli/watcher.go:uninstallRecordedWatcher": true,
	// The directory of one strict install and its result file, in the
	// container's temporary directory (TPF-383).
	"cli/strict.go:newCheckDir":     true,
	"cli/strict.go:removeCheckDir":  true,
	"cli/strict.go:readCheckResult": true,
}

// elsewhereVariables are the same for a package-level variable that holds a
// function: the upload of the backup, which opens the file its run staged
// (TPF-364).
var elsewhereVariables = map[string]bool{
	"cli/backup.go:putBackupObject": true,
}

// checkFileCalls reports every file call and every import of archive/tar in
// the packages cli and controller that stands outside the places above.
func checkFileCalls(sources map[string][]byte) ([]violation, error) {
	var found []violation
	for name, src := range sources {
		if !strings.HasPrefix(name, "cli/") && !strings.HasPrefix(name, "controller/") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		osName := ""
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p == "archive/tar" && !helperFiles[name] {
				found = append(found, violation{rule: "N4", file: name, line: fset.Position(imp.Pos()).Line, what: "imports archive/tar"})
			}
			if p == "os" {
				osName = "os"
				if imp.Name != nil {
					osName = imp.Name.Name
				}
			}
		}
		if osName == "" || helperFiles[name] {
			continue
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				if v := variableName(decl); v != "" && elsewhereVariables[name+":"+v] {
					continue
				}
				// A call in a package-level variable is a file call at start-up.
				ast.Inspect(decl, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && isOsFileCall(call, osName) {
						found = append(found, violation{rule: "N4", file: name, line: fset.Position(call.Pos()).Line, what: "a file call outside a function"})
					}
					return true
				})
				continue
			}
			if elsewhere[name+":"+fn.Name.Name] {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && isOsFileCall(call, osName) {
					sel := ast.Unparen(call.Fun).(*ast.SelectorExpr)
					found = append(found, violation{rule: "N4", file: name, line: fset.Position(call.Pos()).Line, what: "os." + sel.Sel.Name + " in " + fn.Name.Name})
				}
				return true
			})
		}
	}
	return found, nil
}

func isOsFileCall(call *ast.CallExpr, osName string) bool {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == osName && fileCalls[sel.Sel.Name]
}

// T-3793: the tree passes.
func TestFileCallsStayInTheWorkspaceHelperAndTheFewPlacesThatTouchNoDeployment(t *testing.T) {
	found, err := checkFileCalls(moduleSources(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("file calls belong in cli/workspace.go and cli/unpack.go:\n%v", found)
	}
}

// T-3793: a planted call fails it, in a file, in a variable, under another
// import name, and an import of archive/tar.
func TestTheFileCallGuardFailsOnAPlantedCall(t *testing.T) {
	for what, src := range map[string]string{
		"a call": `package cli
import "os"
func planted() { os.Create("x") }`,
		"a call in a variable": `package cli
import "os"
var x, _ = os.ReadFile("x")`,
		"a renamed import": `package cli
import osx "os"
func planted() { osx.RemoveAll("x") }`,
		"the tar import": `package cli
import _ "archive/tar"`,
	} {
		found, err := checkFileCalls(map[string][]byte{"cli/planted.go": []byte(src)})
		if err != nil || len(found) != 1 {
			t.Errorf("%s: %v %v", what, found, err)
		}
	}
	found, _ := checkFileCalls(map[string][]byte{"controller/planted.go": []byte("package controller\nimport \"os\"\nfunc f() { os.Stat(\"x\") }")})
	if len(found) != 1 {
		t.Errorf("a call in the controller: %v", found)
	}
	for _, ok := range []string{"cli/workspace.go", "cli/unpack.go"} {
		found, _ := checkFileCalls(map[string][]byte{ok: []byte("package cli\nimport \"os\"\nfunc f() { os.Create(\"x\") }")})
		if len(found) != 0 {
			t.Errorf("%s: %v", ok, found)
		}
	}
	// An environment call is no file call.
	if found, _ := checkFileCalls(map[string][]byte{"cli/planted.go": []byte("package cli\nimport \"os\"\nfunc f() { os.Getenv(\"x\") }")}); len(found) != 0 {
		t.Errorf("Getenv: %v", found)
	}
}
