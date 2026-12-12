package cli

// The guard: the agent never starts a shell, and starts programs in one place
// only. It reads every Go source file of the module that is not a test file,
// and runs in the image build with the other tests (go test ./...).

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// runnerFile is the one file that may start a program.
const runnerFile = "cli/run.go"

var shellNames = map[string]bool{
	"sh": true, "bash": true, "ash": true, "dash": true, "zsh": true, "ksh": true, "csh": true, "busybox": true,
}

var forbiddenHelpers = map[string]bool{"shellout": true, "dryRunShellout": true, "ShellToUse": true}

// processStarters are the calls that start a process outside os/exec.
var processStarters = map[string]map[string]bool{
	"os":                    {"StartProcess": true},
	"syscall":               {"Exec": true, "ForkExec": true, "StartProcess": true},
	"golang.org/x/sys/unix": {"Exec": true},
}

type violation struct {
	rule string
	file string
	line int
	what string
}

func (v violation) String() string {
	return fmt.Sprintf("%s %s:%d %s", v.rule, v.file, v.line, v.what)
}

// checkNoShell reports every violation of the guard in the given sources,
// keyed by their path relative to the module root, with forward slashes.
func checkNoShell(sources map[string][]byte) ([]violation, error) {
	var found []violation
	for name, src := range sources {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		add := func(rule string, pos token.Pos, what string) {
			found = append(found, violation{rule: rule, file: name, line: fset.Position(pos).Line, what: what})
		}
		imports := map[string]string{} // local name -> import path
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			local := path.Base(p)
			if imp.Name != nil {
				local = imp.Name.Name
			}
			imports[local] = p
			if p == "os/exec" && name != runnerFile {
				add("G1", imp.Pos(), "imports os/exec")
			}
		}
		makers := 0
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				fun := ast.Unparen(x.Fun)
				if id, ok := fun.(*ast.Ident); ok && (id.Name == "word" || id.Name == "program") && len(x.Args) == 1 {
					add("G4", x.Pos(), "converts to "+id.Name)
				}
				sel, ok := fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok {
					return true
				}
				p := imports[pkg.Name]
				if processStarters[p][sel.Sel.Name] {
					add("G2", x.Pos(), "calls "+p+"."+sel.Sel.Name)
				}
				if p == "os/exec" && name == runnerFile {
					switch sel.Sel.Name {
					case "Command":
						add("G3", x.Pos(), "calls exec.Command")
					case "CommandContext":
						makers++
						if makers > 1 {
							add("G3", x.Pos(), "a second call that makes a command")
						}
						if len(x.Args) > 1 && isWrittenText(x.Args[1]) {
							add("G3", x.Pos(), "a text written in the code as the program")
						}
					}
				}
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					if v, err := strconv.Unquote(x.Value); err == nil && shellNames[path.Base(strings.TrimSpace(v))] {
						add("G5", x.Pos(), "names a shell: "+x.Value)
					}
				}
			case *ast.FuncDecl:
				if forbiddenHelpers[x.Name.Name] {
					add("G6", x.Pos(), "declares "+x.Name.Name)
				}
			case *ast.ValueSpec:
				for _, id := range x.Names {
					if forbiddenHelpers[id.Name] {
						add("G6", id.Pos(), "declares "+id.Name)
					}
				}
			case *ast.TypeSpec:
				if forbiddenHelpers[x.Name.Name] {
					add("G6", x.Pos(), "declares "+x.Name.Name)
				}
			}
			return true
		})
	}
	return found, nil
}

// isWrittenText is a text literal, or a conversion of one.
func isWrittenText(e ast.Expr) bool {
	e = ast.Unparen(e)
	if lit, ok := e.(*ast.BasicLit); ok {
		return lit.Kind == token.STRING
	}
	if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 1 {
		return isWrittenText(call.Args[0])
	}
	return false
}

// moduleSources reads every non-test Go file of the module, found by walking
// up from this directory to go.mod.
func moduleSources(t *testing.T) map[string][]byte {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test directory")
		}
		dir = parent
	}
	sources := map[string][]byte{}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		sources[filepath.ToSlash(rel)] = src
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sources[runnerFile]; !ok {
		t.Fatalf("the runner %s was not found", runnerFile)
	}
	return sources
}

func TestTheAgentStartsNoShell(t *testing.T) {
	found, err := checkNoShell(moduleSources(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("the agent must start programs through cli/run.go only, never a shell:\n%v", found)
	}
}

func rulesOf(found []violation) []string {
	var rules []string
	for _, v := range found {
		rules = append(rules, v.rule)
	}
	return rules
}

func assertRules(t *testing.T, sources map[string][]byte, want ...string) {
	t.Helper()
	found, err := checkNoShell(sources)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(rulesOf(found), ",")
	if got != strings.Join(want, ",") {
		t.Fatalf("rules %q, want %q: %v", got, want, found)
	}
}

func TestTheGuardFailsOnAPlantedShell(t *testing.T) {
	assertRules(t, map[string][]byte{"cli/planted.go": []byte(`package cli
import "os/exec"
func planted(v string) { exec.Command("sh", "-c", v).Run() }
`)}, "G1", "G5")
}

func TestTheGuardFailsOnASecondWayToMakeACommand(t *testing.T) {
	assertRules(t, map[string][]byte{runnerFile: []byte(`package cli
import (
	"context"
	"os/exec"
)
func a(p string) { exec.CommandContext(context.Background(), p) }
func b(p string) { exec.CommandContext(context.Background(), p) }
`)}, "G3")
	assertRules(t, map[string][]byte{runnerFile: []byte(`package cli
import (
	"context"
	"os/exec"
)
func a() { exec.CommandContext(context.Background(), "tools/helm") }
`)}, "G3")
}

func TestTheGuardFailsOnConversionsAndOtherProcessStarts(t *testing.T) {
	cases := []struct {
		src  string
		rule string
	}{
		{`package cli
func f(v string) { newCommand(HelmApp, word(v)) }`, "G4"},
		{`package cli
func f(v string) { newCommand(program(v)) }`, "G4"},
		{`package cli
import "syscall"
func f(v string) { syscall.Exec(v, nil, nil) }`, "G2"},
		{`package cli
import "os"
func f(v string) { os.StartProcess(v, nil, nil) }`, "G2"},
		{`package cli
func shellout(v string) {}`, "G6"},
	}
	for _, c := range cases {
		assertRules(t, map[string][]byte{"cli/planted.go": []byte(c.src)}, c.rule)
	}
}
