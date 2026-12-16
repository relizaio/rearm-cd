package cli

// TPF-373 (TPF-345 child 2), the guard: no statement of the module ends the
// process except the one door of cli/startup.go, and a panic is caught only in
// the three places that turn it into a failed deployment, a failed pass or a
// failed backup. It reads every Go source file of the module that is not a
// test file, and runs in the image build with the other tests (go test ./...).
//
//	Q1 a call of the builtin panic;
//	Q2 a call of a function or method whose name begins with Fatal, Panic or
//	   DPanic;
//	Q3 os.Exit, or a use of exitProcess, outside cli/startup.go; in that file
//	   exactly one os.Exit and exactly one call of exitProcess. os.Exit is
//	   found under the name the file gives the import "os": its own name, a
//	   renamed import (xos.Exit), or a dot import (a bare Exit);
//	Q4 a call of a function whose name begins with Must, other than
//	   regexp.MustCompile with one fixed text as its argument;
//	Q5 a call of the builtin recover outside processGuarded, runPass and
//	   guardedBackup.
//
// "One fixed text" (Q4) is a string literal, or a + of string literals and of
// names of string constants of the same package: a pattern that the code
// spells out and the compiler fixes, as cli/names.go builds its patterns from
// named parts. A variable, a call or anything else is reported.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strings"
	"testing"
)

// startupFile is the one file that may end the process.
const startupFile = "cli/startup.go"

// recoverFunctions are the functions that may call recover.
var recoverFunctions = map[string]bool{"processGuarded": true, "runPass": true, "guardedBackup": true}

// processEndFindings checks the given sources (path relative to the module,
// with slashes, to the file's text) and returns one finding per statement,
// "<file>:<line>: Qn <what>", in the order of file and line. A file whose name
// ends in _test.go is not read.
func processEndFindings(sources map[string][]byte) ([]string, error) {
	type parsed struct {
		name string
		file *ast.File
		fset *token.FileSet
	}
	var files []parsed
	consts := map[string]map[string]ast.Expr{} // package directory -> constant name -> its value
	for name, src := range sources {
		if strings.HasSuffix(name, "_test.go") || !strings.HasSuffix(name, ".go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", name, err)
		}
		files = append(files, parsed{name, f, fset})
		dir := path.Dir(name)
		if consts[dir] == nil {
			consts[dir] = map[string]ast.Expr{}
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, spec := range g.Specs {
				vs := spec.(*ast.ValueSpec)
				if len(vs.Values) != len(vs.Names) {
					continue
				}
				for i, n := range vs.Names {
					consts[dir][n.Name] = vs.Values[i]
				}
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })

	type finding struct {
		file string
		line int
		text string
	}
	var found []finding
	for _, pf := range files {
		pf := pf
		at := func(n ast.Node, rule string) {
			found = append(found, finding{pf.name, pf.fset.Position(n.Pos()).Line, rule})
		}
		fixed := func(e ast.Expr) bool { return fixedText(e, consts[path.Dir(pf.name)], 0) }
		inStartup := pf.name == startupFile
		var osExits, exitCalls []ast.Node

		// The names under which this file reaches the package os: "os" for a
		// plain import, the new name of a renamed import; a dot import makes
		// a bare Exit the package's own. A blank import reaches nothing.
		osNames := map[string]bool{}
		osDot := false
		for _, imp := range pf.file.Imports {
			if strings.Trim(imp.Path.Value, "`\"") != "os" {
				continue
			}
			switch {
			case imp.Name == nil:
				osNames["os"] = true
			case imp.Name.Name == ".":
				osDot = true
			case imp.Name.Name != "_":
				osNames[imp.Name.Name] = true
			}
		}
		// The name after the dot of a selector is no bare identifier.
		selected := map[*ast.Ident]bool{}
		ast.Inspect(pf.file, func(n ast.Node) bool {
			if x, ok := n.(*ast.SelectorExpr); ok {
				selected[x.Sel] = true
			}
			return true
		})

		// The declaration of exitProcess is no use of it.
		declared := map[*ast.Ident]bool{}
		for _, d := range pf.file.Decls {
			if g, ok := d.(*ast.GenDecl); ok {
				for _, spec := range g.Specs {
					if vs, ok := spec.(*ast.ValueSpec); ok {
						for _, n := range vs.Names {
							declared[n] = true
						}
					}
				}
			}
		}

		var walk func(n ast.Node, fn string)
		walk = func(root ast.Node, fn string) {
			ast.Inspect(root, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.SelectorExpr:
					if id, ok := x.X.(*ast.Ident); ok && osNames[id.Name] && x.Sel.Name == "Exit" {
						osExits = append(osExits, x)
					}
				case *ast.Ident:
					if x.Name == "exitProcess" && !declared[x] {
						exitCalls = append(exitCalls, x)
					}
					if osDot && x.Name == "Exit" && !selected[x] && !declared[x] {
						osExits = append(osExits, x)
					}
				case *ast.CallExpr:
					name := ""
					qualifier := ""
					switch f := x.Fun.(type) {
					case *ast.Ident:
						name = f.Name
					case *ast.SelectorExpr:
						name = f.Sel.Name
						if id, ok := f.X.(*ast.Ident); ok {
							qualifier = id.Name
						}
					}
					if _, isIdent := x.Fun.(*ast.Ident); isIdent && name == "panic" {
						at(x, "Q1 panic")
					}
					if strings.HasPrefix(name, "Fatal") || strings.HasPrefix(name, "Panic") || strings.HasPrefix(name, "DPanic") {
						at(x, "Q2 "+name)
					}
					if strings.HasPrefix(name, "Must") &&
						!(qualifier == "regexp" && name == "MustCompile" && len(x.Args) == 1 && fixed(x.Args[0])) {
						at(x, "Q4 "+name)
					}
					if _, isIdent := x.Fun.(*ast.Ident); isIdent && name == "recover" && !recoverFunctions[fn] {
						at(x, "Q5 recover")
					}
				}
				return true
			})
		}
		for _, d := range pf.file.Decls {
			fn := ""
			if f, ok := d.(*ast.FuncDecl); ok && f.Recv == nil {
				fn = f.Name.Name
			}
			walk(d, fn)
		}

		if inStartup {
			for i, n := range osExits {
				if i > 0 {
					at(n, "Q3 a second os.Exit in "+startupFile)
				}
			}
			if len(osExits) == 0 {
				found = append(found, finding{pf.name, 0, "Q3 no os.Exit in " + startupFile})
			}
			for i, n := range exitCalls {
				if i > 0 {
					at(n, "Q3 a second use of exitProcess in "+startupFile)
				}
			}
			if len(exitCalls) == 0 {
				found = append(found, finding{pf.name, 0, "Q3 no use of exitProcess in " + startupFile})
			}
		} else {
			for _, n := range osExits {
				at(n, "Q3 os.Exit outside "+startupFile)
			}
			for _, n := range exitCalls {
				at(n, "Q3 exitProcess outside "+startupFile)
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].file != found[j].file {
			return found[i].file < found[j].file
		}
		return found[i].line < found[j].line
	})
	var out []string
	for _, f := range found {
		out = append(out, fmt.Sprintf("%s:%d: %s", f.file, f.line, f.text))
	}
	return out, nil
}

// fixedText says whether e is a fixed text: a string literal, a + of fixed
// texts, or the name of a constant of the package whose value is one.
func fixedText(e ast.Expr, consts map[string]ast.Expr, depth int) bool {
	if depth > 32 {
		return false
	}
	switch x := e.(type) {
	case *ast.BasicLit:
		return x.Kind == token.STRING
	case *ast.ParenExpr:
		return fixedText(x.X, consts, depth+1)
	case *ast.BinaryExpr:
		return x.Op == token.ADD && fixedText(x.X, consts, depth+1) && fixedText(x.Y, consts, depth+1)
	case *ast.Ident:
		v, ok := consts[x.Name]
		return ok && fixedText(v, consts, depth+1)
	}
	return false
}

// T-4230: the module's own sources hold no statement the guard reports.
func TestNoStatementOfTheModuleEndsTheProcessOutsideTheOneDoor(t *testing.T) {
	sources := moduleSources(t)
	if _, ok := sources[startupFile]; !ok {
		t.Fatalf("%s was not found", startupFile)
	}
	found, err := processEndFindings(sources)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("statements that can end the process:\n%s", strings.Join(found, "\n"))
	}
}

// T-4231: each rule fires on a planted source, with its file and line, and
// only where it should.
func TestEachRuleOfTheGuardFiresOnlyWhereItShould(t *testing.T) {
	planted := map[string][]byte{
		"cli/startup.go": []byte(`package cli

import "os"

var exitProcess = os.Exit

func StopAtStart() {
	exitProcess(1)
	os.Exit(3)
}
`),
		"cli/a.go": []byte(`package cli

import (
	"log"
	"os"
	"regexp"
	"text/template"
)

const part = "b+"

var ok1 = regexp.MustCompile("a+")
var ok2 = regexp.MustCompile("^" + part + ` + "`$`" + `)

func a(v string, t *template.Template, e error) {
	panic("x")
	sugar.Fatal("x")
	sugar.Fatalw("x")
	log.Fatalf("x")
	os.Exit(2)
	regexp.MustCompile(v)
	template.Must(t, e)
}

func other() {
	recover()
}

func runPass() {
	defer func() { recover() }()
}
`),
		// os.Exit under a renamed import, through a variable of it, and
		// under a dot import (F-1 of tester run 3); a blank import, an Exit
		// of another package and a method Exit are not os.Exit.
		"cli/c.go": []byte(`package cli

import (
	xos "os"
	_ "os"
)

var zzExit = xos.Exit

func c(o other) {
	xos.Exit(4)
	zzExit(4)
	o.Exit(4)
	pkg.Exit(4)
}
`),
		"controller/d.go": []byte(`package controller

import . "os"

func d() {
	Exit(5)
	f := Exit
	_ = f
}
`),
		"cli/x_test.go": []byte(`package cli

import "testing"

func TestX(t *testing.T) {
	t.Fatal("x")
	panic("x")
}
`),
	}
	found, err := processEndFindings(planted)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"cli/a.go:16: Q1 panic",
		"cli/a.go:17: Q2 Fatal",
		"cli/a.go:18: Q2 Fatalw",
		"cli/a.go:19: Q2 Fatalf",
		"cli/a.go:20: Q3 os.Exit outside cli/startup.go",
		"cli/a.go:21: Q4 MustCompile",
		"cli/a.go:22: Q4 Must",
		"cli/a.go:26: Q5 recover",
		"cli/c.go:8: Q3 os.Exit outside cli/startup.go",
		"cli/c.go:11: Q3 os.Exit outside cli/startup.go",
		"cli/startup.go:9: Q3 a second os.Exit in cli/startup.go",
		"controller/d.go:6: Q3 os.Exit outside cli/startup.go",
		"controller/d.go:7: Q3 os.Exit outside cli/startup.go",
	}
	if strings.Join(found, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s\nwant:\n%s", strings.Join(found, "\n"), strings.Join(want, "\n"))
	}
}

// Q3 holds the door from both sides: exitProcess used outside cli/startup.go,
// a second call of it inside, and a startup.go without either.
func TestTheDoorIsExactlyOneOsExitAndOneCallOfExitProcess(t *testing.T) {
	found, err := processEndFindings(map[string][]byte{
		"cli/startup.go":  []byte("package cli\n\nimport \"os\"\n\nvar exitProcess = os.Exit\n\nfunc s() {\n\texitProcess(1)\n\texitProcess(2)\n}\n"),
		"controller/c.go": []byte("package controller\n\nfunc c() {\n\texitProcess(1)\n\tf := exitProcess\n\t_ = f\n}\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"cli/startup.go:9: Q3 a second use of exitProcess in cli/startup.go",
		"controller/c.go:4: Q3 exitProcess outside cli/startup.go",
		"controller/c.go:5: Q3 exitProcess outside cli/startup.go",
	}
	if strings.Join(found, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s\nwant:\n%s", strings.Join(found, "\n"), strings.Join(want, "\n"))
	}
	found, err = processEndFindings(map[string][]byte{"cli/startup.go": []byte("package cli\n")})
	if err != nil {
		t.Fatal(err)
	}
	want = []string{
		"cli/startup.go:0: Q3 no os.Exit in cli/startup.go",
		"cli/startup.go:0: Q3 no use of exitProcess in cli/startup.go",
	}
	if strings.Join(found, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s\nwant:\n%s", strings.Join(found, "\n"), strings.Join(want, "\n"))
	}
}

// Q4's fixed text: a constant of another package, a variable and a call are
// not fixed; DPanic and Panicf are Q2; a method called recover is not the
// builtin.
func TestOnlyAFixedTextIsAPatternTheGuardLetsThrough(t *testing.T) {
	found, err := processEndFindings(map[string][]byte{
		"cli/startup.go": []byte("package cli\n\nimport \"os\"\n\nvar exitProcess = os.Exit\n\nfunc s() { exitProcess(1) }\n"),
		"cli/b.go": []byte(`package cli

import "regexp"

const inCli = "a"

var v = "a"

func b() {
	regexp.MustCompile(inCli + "b")
	regexp.MustCompile(inController)
	regexp.MustCompile(v)
	regexp.MustCompile(f())
	regexp.MustCompile("a", "b")
	sugar.DPanic("x")
	log.Panicf("x")
	x.recover()
	other.MustCompile("a")
}
`),
		"controller/c.go": []byte("package controller\n\nconst inController = \"a\"\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"cli/b.go:11: Q4 MustCompile",
		"cli/b.go:12: Q4 MustCompile",
		"cli/b.go:13: Q4 MustCompile",
		"cli/b.go:14: Q4 MustCompile",
		"cli/b.go:15: Q2 DPanic",
		"cli/b.go:16: Q2 Panicf",
		"cli/b.go:18: Q4 MustCompile",
	}
	if strings.Join(found, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s\nwant:\n%s", strings.Join(found, "\n"), strings.Join(want, "\n"))
	}
}
