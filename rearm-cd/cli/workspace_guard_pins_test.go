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

// TPF-359 mutation round: bypasses of guard N4. The guard of the coder looks
// at calls of the file functions of package os in the packages cli and
// controller. These tests pin what it catches, one name at a time, and add a
// stricter check that the tree passes: a file function of os that is used as a
// value, a dot import of os, io/ioutil, the walks and globs of path/filepath and
// the file calls of syscall.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// strictOs are the names of package os that reach a file, beside the ones of fileCalls.
var strictOs = map[string]bool{
	"DirFS": true, "CopyFS": true, "Chown": true, "Lchown": true, "Chtimes": true, "Readlink": true,
	"NewFile": true, "Pipe": true, "Chdir": true,
}

// secondUnpacker are the other ways to open an archive: they belong, like
// archive/tar and compress/gzip, in cli/unpack.go only.
var secondUnpacker = map[string]bool{
	"archive/zip": true, "compress/gzip": true, "compress/zlib": true, "compress/bzip2": true,
	"compress/flate": true, "compress/lzw": true,
}

var strictFilepath = map[string]bool{"Walk": true, "WalkDir": true, "Glob": true, "EvalSymlinks": true}

var strictSyscall = map[string]bool{
	"Open": true, "Openat": true, "Creat": true, "Unlink": true, "Unlinkat": true, "Rmdir": true, "Mkdir": true, "Rename": true,
	"Link": true, "Symlink": true, "Chmod": true, "Truncate": true, "Mknod": true, "Mkfifo": true, "Read": true, "Write": true,
}

// strictFileCalls reports, in the packages cli and controller outside the
// places of the plain guard, every reference (a call or a value) to a file
// function of os, every dot import of os, every import of io/ioutil, and every
// use of the file functions of path/filepath and syscall.
func strictFileCalls(sources map[string][]byte) ([]violation, error) {
	var found []violation
	for name, src := range sources {
		if (!strings.HasPrefix(name, "cli/") && !strings.HasPrefix(name, "controller/")) || helperFiles[name] {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		names := map[string]string{} // local name -> import path
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			local := p[strings.LastIndex(p, "/")+1:]
			if imp.Name != nil {
				local = imp.Name.Name
			}
			names[local] = p
			if p == "io/ioutil" {
				found = append(found, violation{rule: "N4", file: name, line: fset.Position(imp.Pos()).Line, what: "imports io/ioutil"})
			}
			if secondUnpacker[p] {
				found = append(found, violation{rule: "N4", file: name, line: fset.Position(imp.Pos()).Line, what: "imports " + p})
			}
			if (p == "os" || p == "path/filepath" || p == "syscall") && local == "." {
				found = append(found, violation{rule: "N4", file: name, line: fset.Position(imp.Pos()).Line, what: "dot import of " + p})
			}
		}
		for _, decl := range f.Decls {
			fnName := ""
			if fn, ok := decl.(*ast.FuncDecl); ok {
				fnName = fn.Name.Name
				if elsewhere[name+":"+fnName] {
					continue
				}
			}
			if v := variableName(decl); v != "" && elsewhereVariables[name+":"+v] {
				continue
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				bad := false
				switch names[id.Name] {
				case "os":
					bad = fileCalls[sel.Sel.Name] || strictOs[sel.Sel.Name]
				case "path/filepath":
					bad = strictFilepath[sel.Sel.Name]
				case "syscall":
					bad = strictSyscall[sel.Sel.Name]
				}
				if bad {
					found = append(found, violation{rule: "N4", file: name, line: fset.Position(sel.Pos()).Line, what: id.Name + "." + sel.Sel.Name + " in " + fnName})
				}
				return true
			})
		}
	}
	sort.Slice(found, func(i, j int) bool {
		return found[i].file+strconv.Itoa(found[i].line) < found[j].file+strconv.Itoa(found[j].line)
	})
	return found, nil
}

func TestNoFileOfTheAgentUsesAFileFunctionOutsideTheHelperInAnyForm(t *testing.T) {
	found, err := strictFileCalls(moduleSources(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("file functions belong in cli/workspace.go and cli/unpack.go:\n%v", found)
	}
}

func TestTheStrictFileCallGuardFailsOnTheBypassesThePlainGuardDoesNotSee(t *testing.T) {
	for what, src := range map[string]string{
		"a function value":         "package cli\nimport \"os\"\nvar read = os.ReadFile",
		"a function value in code": "package cli\nimport \"os\"\nfunc planted() { f := os.WriteFile; f(\"x\", nil, 0600) }",
		"a dot import":             "package cli\nimport . \"os\"\nfunc planted() { WriteFile(\"x\", nil, 0600) }",
		"ioutil":                   "package cli\nimport \"io/ioutil\"\nfunc planted() { ioutil.ReadFile(\"x\") }",
		"a walk":                   "package cli\nimport \"path/filepath\"\nfunc planted() { filepath.Walk(\".\", nil) }",
		"a walk of directories":    "package cli\nimport \"path/filepath\"\nfunc planted() { filepath.WalkDir(\".\", nil) }",
		"a glob":                   "package cli\nimport \"path/filepath\"\nfunc planted() { filepath.Glob(\"*\") }",
		"a file system":            "package cli\nimport \"os\"\nfunc planted() { os.DirFS(\".\") }",
		"a copy":                   "package cli\nimport \"os\"\nfunc planted() { os.CopyFS(\".\", nil) }",
		"a syscall":                "package cli\nimport \"syscall\"\nfunc planted() { syscall.Unlink(\"x\") }",
		"a renamed syscall":        "package cli\nimport sc \"syscall\"\nfunc planted() { sc.Open(\"x\", 0, 0) }",
		"the controller":           "package controller\nimport \"os\"\nfunc planted() { os.Chdir(\"x\") }",
		"a zip archive":            "package cli\nimport \"archive/zip\"\nvar z = zip.Store",
		"a second gzip reader":     "package cli\nimport \"compress/gzip\"\nvar z = gzip.BestSpeed",
		"a zlib reader":            "package controller\nimport \"compress/zlib\"\nvar z = zlib.BestSpeed",
		"a blank zip import":       "package cli\nimport _ \"archive/zip\"",
	} {
		name := "cli/planted.go"
		if strings.HasPrefix(src, "package controller") {
			name = "controller/planted.go"
		}
		found, err := strictFileCalls(map[string][]byte{name: []byte(src)})
		if err != nil || len(found) != 1 {
			t.Errorf("%s: %v %v", what, found, err)
		}
	}
	for what, src := range map[string]string{
		"an environment call": "package cli\nimport \"os\"\nfunc planted() { os.Getenv(\"x\") }",
		"a path join":         "package cli\nimport \"path/filepath\"\nfunc planted() { filepath.Join(\"a\", \"b\") }",
		"a syscall constant":  "package cli\nimport \"syscall\"\nvar x = syscall.EISDIR",
	} {
		found, err := strictFileCalls(map[string][]byte{"cli/planted.go": []byte(src)})
		if err != nil || len(found) != 0 {
			t.Errorf("%s: %v %v", what, found, err)
		}
	}
	// the places of the plain guard are left alone, the helper too
	if found, _ := strictFileCalls(map[string][]byte{"cli/backup.go": []byte("package cli\nimport \"os\"\nfunc runBackup() { os.Remove(\"x\") }")}); len(found) != 0 {
		t.Errorf("an exempt function: %v", found)
	}
	if found, _ := strictFileCalls(map[string][]byte{"cli/workspace.go": []byte("package cli\nimport \"os\"\nfunc f() { os.Remove(\"x\") }")}); len(found) != 0 {
		t.Errorf("the helper: %v", found)
	}
}

// Every file function of the plain guard is caught by its own name, in both
// packages; an exempt function is exempt by its name in its file only, and the
// import of archive/tar is caught in both packages.
func TestTheFileCallGuardCatchesEveryNameOfItsListAndOnlyExemptsTheNamedFunctions(t *testing.T) {
	var names []string
	for n := range fileCalls {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		for _, c := range []struct{ file, pkg string }{{"cli/planted.go", "cli"}, {"controller/planted.go", "controller"}} {
			src := "package " + c.pkg + "\nimport \"os\"\nfunc planted() { os." + n + "() }"
			found, err := checkFileCalls(map[string][]byte{c.file: []byte(src)})
			if err != nil || len(found) != 1 || found[0].what != "os."+n+" in planted" || found[0].line != 3 || found[0].rule != "N4" {
				t.Errorf("%s in %s: %v %v", n, c.pkg, found, err)
			}
		}
	}
	for key := range elsewhere {
		file, fn, _ := strings.Cut(key, ":")
		exempt, _ := checkFileCalls(map[string][]byte{file: []byte("package cli\nimport \"os\"\nfunc " + fn + "() { os.Remove(\"x\") }")})
		if len(exempt) != 0 {
			t.Errorf("%s is not exempt: %v", key, exempt)
		}
		other, _ := checkFileCalls(map[string][]byte{file: []byte("package cli\nimport \"os\"\nfunc " + fn + "Again() { os.Remove(\"x\") }")})
		if len(other) != 1 {
			t.Errorf("a function beside %s is exempt: %v", key, other)
		}
		elsewhereFile, _ := checkFileCalls(map[string][]byte{"cli/planted.go": []byte("package cli\nimport \"os\"\nfunc " + fn + "() { os.Remove(\"x\") }")})
		if len(elsewhereFile) != 1 && !strings.HasPrefix(key, "cli/planted.go") {
			t.Errorf("the function name %s is exempt in another file: %v", fn, elsewhereFile)
		}
	}
	for _, file := range []string{"cli/planted.go", "controller/planted.go"} {
		found, _ := checkFileCalls(map[string][]byte{file: []byte("package x\nimport \"archive/tar\"\nvar _ = tar.TypeReg")})
		if len(found) != 1 || found[0].what != "imports archive/tar" || found[0].line != 2 {
			t.Errorf("the tar import in %s: %v", file, found)
		}
	}
	// a file of the module outside the two packages is not looked at
	for _, file := range []string{"main.go", "trust-gate/x.go", "internal/x/x.go"} {
		if found, _ := checkFileCalls(map[string][]byte{file: []byte("package main\nimport \"os\"\nfunc f() { os.Create(\"x\") }")}); len(found) != 0 {
			t.Errorf("%s: %v", file, found)
		}
	}
}

// The guard looks at the directories cli and controller. A file of the module
// anywhere else (main.go, a new package) is held to the same rules by this
// check: no file function of os in any form, no archive/tar, no io/ioutil.
func outsideTheTwoPackages(sources map[string][]byte) map[string][]byte {
	moved := map[string][]byte{}
	for name, src := range sources {
		if !strings.HasPrefix(name, "cli/") && !strings.HasPrefix(name, "controller/") {
			moved["cli/elsewhere/"+name] = src
		}
	}
	return moved
}

func TestNoFileOfTheModuleBesideTheTwoPackagesReachesAFileOrReadsAnArchive(t *testing.T) {
	moved := outsideTheTwoPackages(moduleSources(t))
	if len(moved) == 0 {
		t.Fatal("no file outside the two packages was found (main.go is one)")
	}
	plain, err := checkFileCalls(moved)
	if err != nil {
		t.Fatal(err)
	}
	strict, err := strictFileCalls(moved)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain)+len(strict) > 0 {
		t.Fatalf("file functions belong in cli/workspace.go and cli/unpack.go:\n%v\n%v", plain, strict)
	}
}

func TestTheCheckOfTheOtherPackagesFailsOnAPlantedCallInMainAndInANewPackage(t *testing.T) {
	for file, src := range map[string]string{
		"main.go":      "package main\nimport \"os\"\nfunc f() { os.Remove(\"x\") }",
		"zz/zz.go":     "package zz\nimport \"archive/tar\"\nvar x = tar.TypeReg",
		"zz/deep/a.go": "package zz\nimport . \"os\"\nfunc f() { Remove(\"x\") }",
		"zz/b.go":      "package zz\nimport \"io/ioutil\"\nfunc f() { ioutil.ReadFile(\"x\") }",
		"zz/c.go":      "package zz\nimport \"archive/zip\"\nvar x = zip.Store",
		"main2.go":     "package main\nimport \"compress/gzip\"\nvar x = gzip.BestSpeed",
	} {
		moved := outsideTheTwoPackages(map[string][]byte{file: []byte(src)})
		plain, _ := checkFileCalls(moved)
		strict, _ := strictFileCalls(moved)
		if len(plain)+len(strict) == 0 {
			t.Errorf("%s: not caught", file)
		}
	}
	if len(outsideTheTwoPackages(map[string][]byte{"cli/a.go": nil, "controller/a.go": nil})) != 0 {
		t.Error("the two packages were moved")
	}
}

// The list of the places that may touch a file beside the helper is one list:
// it is these thirteen and one variable, each function is one that exists in its file (a name of a
// function that was removed would exempt a new one of the same name), and a new
// entry is a deliberate change of this test.
func TestTheListOfPlacesBesideTheHelperNamesFunctionsThatExist(t *testing.T) {
	want := []string{
		"cli/backup.go:runBackup",
		"cli/deployfailure.go:ReportDeployFailures",
		"cli/retired.go:RemoveRetiredFiles",
		"cli/sealcert.go:CheckSealingCertificate",
		"cli/sealcert.go:writeSealedCertCopy",
		"cli/strict.go:newCheckDir",
		"cli/strict.go:readCheckResult",
		"cli/strict.go:removeCheckDir",
		"cli/watcher.go:isWatcherConfigUpdated",
		"cli/watcher.go:recordWatcherConfig",
		"cli/watcher.go:removeWatcherOnce",
		"cli/watcher.go:uninstallRecordedWatcher",
		"cli/watcher.go:writeWatcherValues",
	}
	var got []string
	for key := range elsewhere {
		got = append(got, key)
	}
	sort.Strings(got)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("the list is %v, want %v", got, want)
	}
	sources := moduleSources(t)
	for _, key := range want {
		file, fn, _ := strings.Cut(key, ":")
		src, ok := sources[file]
		if !ok {
			t.Errorf("%s: no such file", key)
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, decl := range f.Decls {
			if d, ok := decl.(*ast.FuncDecl); ok && d.Recv == nil && d.Name.Name == fn {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no function of that name in the file", key)
		}
	}
}
