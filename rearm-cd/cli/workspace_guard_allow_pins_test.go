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

// Guard N4 the other way round: instead of a list of the file functions that
// are refused, a list of the names of package os that reach no file. Every
// other reference to os, to io/ioutil, to the walks of path/filepath or to
// syscall, in any non-test file of the module outside the two helper files, is
// counted by file and function, and the counts are compared as a whole: a new
// file call fails it, in an exempt function and in a new package too.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// noFileOs are the names of package os that reach no file.
var noFileOs = map[string]bool{
	"Getenv": true, "LookupEnv": true, "Environ": true, "Exit": true, "Args": true,
	"Stdin": true, "Stdout": true, "Stderr": true, "IsNotExist": true, "ErrNotExist": true, "ErrExist": true,
	// Types and constants: a file is reached only through a function.
	"File": true, "FileMode": true, "FileInfo": true, "DirEntry": true, "PathError": true, "LinkError": true,
	"O_RDONLY": true, "O_WRONLY": true, "O_RDWR": true, "O_CREATE": true, "O_EXCL": true, "O_TRUNC": true, "O_APPEND": true,
}

// noFileSyscall are the names of package syscall that the module may use.
var noFileSyscall = map[string]bool{
	"SysProcAttr": true, "Kill": true, "SIGKILL": true, "EISDIR": true, "ELOOP": true,
}

var fileWalks = map[string]bool{"Walk": true, "WalkDir": true, "Glob": true, "EvalSymlinks": true}

// refusedImports reach files, or open an archive, by another way than the
// helper does.
var refusedImports = map[string]bool{
	"io/ioutil": true, "archive/tar": true, "archive/zip": true, "compress/gzip": true,
}

// fileReferences counts, by "file:function name" (a method with its receiver),
// the references of each file to the names that can reach a file.
func fileReferences(sources map[string][]byte) (map[string][]string, error) {
	found := map[string][]string{}
	for name, src := range sources {
		if helperFiles[name] {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		local := map[string]string{} // local name -> import path
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			as := p[strings.LastIndex(p, "/")+1:]
			if imp.Name != nil {
				as = imp.Name.Name
			}
			local[as] = p
			dotted := as == "." && (p == "os" || p == "path/filepath" || p == "syscall")
			if refusedImports[p] || strings.HasPrefix(p, "golang.org/x/sys/") || dotted {
				found[name+":"] = append(found[name+":"], "import "+as+" "+p)
			}
		}
		for _, decl := range f.Decls {
			key := name + ":"
			if fn, ok := decl.(*ast.FuncDecl); ok {
				if fn.Recv != nil {
					key += "(method)."
				}
				key += fn.Name.Name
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
				reaches := false
				switch local[id.Name] {
				case "os":
					reaches = !noFileOs[sel.Sel.Name]
				case "path/filepath":
					reaches = fileWalks[sel.Sel.Name]
				case "syscall":
					reaches = !noFileSyscall[sel.Sel.Name]
				}
				if reaches {
					found[key] = append(found[key], local[id.Name]+"."+sel.Sel.Name)
				}
				return true
			})
		}
	}
	for _, refs := range found {
		sort.Strings(refs)
	}
	return found, nil
}

func TestTheModuleReachesFilesOnlyThroughTheHelperAndTheCountedPlaces(t *testing.T) {
	want := map[string][]string{
		// The upload of the backup is a function held by a variable.
		"cli/backup.go:":                            {"os.Open"},
		"cli/backup.go:runBackup":                   {"os.MkdirTemp", "os.RemoveAll"},
		"cli/deployfailure.go:ReportDeployFailures": {"os.CreateTemp", "os.Remove"},
		"cli/retired.go:RemoveRetiredFiles":         {"os.ReadDir", "os.Remove"},
		"cli/sealcert.go:CheckSealingCertificate":   {"os.ReadFile"},
		"cli/sealcert.go:writeSealedCertCopy":       {"os.Chmod", "os.CreateTemp", "os.Remove", "os.Rename"},
		// The directory of one strict install and its result file (TPF-383).
		"cli/strict.go:newCheckDir":               {"os.MkdirTemp"},
		"cli/strict.go:readCheckResult":           {"os.Open"},
		"cli/strict.go:removeCheckDir":            {"os.RemoveAll"},
		"cli/watcher.go:isWatcherConfigUpdated":   {"os.ReadFile"},
		"cli/watcher.go:recordWatcherConfig":      {"os.Create", "os.MkdirAll"},
		"cli/watcher.go:removeWatcherOnce":        {"os.Stat"},
		"cli/watcher.go:uninstallRecordedWatcher": {"os.Remove"},
		"cli/watcher.go:writeWatcherValues":       {"os.CreateTemp", "os.MkdirAll", "os.Remove", "os.Rename"},
	}
	got, err := fileReferences(moduleSources(t))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("references to files outside the helper differ\n got: %#v\nwant: %#v", got, want)
	}
}

func TestTheCountOfFileReferencesSeesEveryWayToAddOne(t *testing.T) {
	for what, c := range map[string]struct {
		src  string
		want map[string][]string
	}{
		"a call of a name of no list": {"package p\nimport \"os\"\nfunc f() { os.OpenInRoot(\"a\", \"b\") }",
			map[string][]string{"cli/p.go:f": {"os.OpenInRoot"}}},
		"a call in parentheses": {"package p\nimport \"os\"\nfunc f() { (os.Remove)(\"x\") }",
			map[string][]string{"cli/p.go:f": {"os.Remove"}}},
		"a function value": {"package p\nimport \"os\"\nvar rm = os.RemoveAll",
			map[string][]string{"cli/p.go:": {"os.RemoveAll"}}},
		"a renamed import": {"package p\nimport o \"os\"\nfunc f() { o.ReadLink(\"x\") }",
			map[string][]string{"cli/p.go:f": {"os.ReadLink"}}},
		"a second call in one function": {"package p\nimport \"os\"\nfunc cleanup() { os.Remove(\"a\"); os.Remove(\"b\") }",
			map[string][]string{"cli/p.go:cleanup": {"os.Remove", "os.Remove"}}},
		"a method of the name of an exempt function": {"package p\nimport \"os\"\ntype t struct{}\nfunc (t) cleanup() { os.Remove(\"a\") }",
			map[string][]string{"cli/p.go:(method).cleanup": {"os.Remove"}}},
		"a walk":    {"package p\nimport \"path/filepath\"\nfunc f() { filepath.Walk(\".\", nil) }", map[string][]string{"cli/p.go:f": {"path/filepath.Walk"}}},
		"a syscall": {"package p\nimport \"syscall\"\nfunc f() { syscall.Unlink(\"x\") }", map[string][]string{"cli/p.go:f": {"syscall.Unlink"}}},
		"a dot import": {"package p\nimport . \"os\"\nfunc f() { Remove(\"x\") }",
			map[string][]string{"cli/p.go:": {"import . os"}}},
		"ioutil": {"package p\nimport \"io/ioutil\"", map[string][]string{"cli/p.go:": {"import ioutil io/ioutil"}}},
		"unix": {"package p\nimport \"golang.org/x/sys/unix\"",
			map[string][]string{"cli/p.go:": {"import unix golang.org/x/sys/unix"}}},
		"an archive reader": {"package p\nimport _ \"archive/zip\"", map[string][]string{"cli/p.go:": {"import _ archive/zip"}}},
		"names that reach no file": {"package p\nimport (\n\"os\"\n\"syscall\"\n\"path/filepath\"\n)\nfunc f() { os.Getenv(\"a\"); filepath.Join(\"a\"); _ = syscall.EISDIR }",
			map[string][]string{}},
	} {
		got, err := fileReferences(map[string][]byte{"cli/p.go": []byte(c.src)})
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v %v, want %v", what, got, err, c.want)
		}
	}
	// The helper files are not counted; every other package is.
	src := []byte("package p\nimport \"os\"\nfunc f() { os.Remove(\"x\") }")
	got, err := fileReferences(map[string][]byte{"cli/workspace.go": src, "cli/unpack.go": src, "main.go": src, "zz/zz.go": src})
	want := map[string][]string{"main.go:f": {"os.Remove"}, "zz/zz.go:f": {"os.Remove"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v %v, want %v", got, err, want)
	}
}

// A call in parentheses is reported by the plain guard, which must not panic.
func TestThePlainGuardReportsACallInParentheses(t *testing.T) {
	found, err := checkFileCalls(map[string][]byte{"cli/p.go": []byte("package p\nimport \"os\"\nfunc f() { (os.Remove)(\"x\") }")})
	want := []violation{{rule: "N4", file: "cli/p.go", line: 3, what: "os.Remove in f"}}
	if err != nil || !reflect.DeepEqual(found, want) {
		t.Errorf("%v %v, want %v", found, err, want)
	}
}
