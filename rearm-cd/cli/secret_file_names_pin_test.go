package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The two workspace files of the repository Secrets have one name each, the
// constants of manifests.go. The ECR path in cli.go must use them, not a
// literal or a second constant (TPF-363 tester F-2).
func TestTheEcrPathNamesItsFilesByTheManifestConstants(t *testing.T) {
	src, err := os.ReadFile("cli.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	for _, literal := range []string{`"reposecret.yaml"`, `"ecrreposecret.yaml"`} {
		if strings.Contains(text, literal) {
			t.Errorf("cli.go names a manifest file by the literal %s; use the constant of manifests.go", literal)
		}
	}
	for _, constant := range []string{"EcrSecretManifest", "RepositorySecretManifest"} {
		if !strings.Contains(text, constant) {
			t.Errorf("cli.go does not use %s", constant)
		}
	}
	if strings.Contains(text, "repositorySecretFile") {
		t.Error("cli.go has the duplicate constant repositorySecretFile again")
	}
}

// The two paths are pinned as expressions of the source: a constant that only
// a comment names, beside a literal of the same value, does not count, and no
// behaviour can tell the two apart.
func TestTheEcrPathBuildsItsTwoPathsFromTheManifestConstants(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "cli.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var written, removed []string
	ast.Inspect(file, func(node ast.Node) bool {
		function, ok := node.(*ast.FuncDecl)
		if ok {
			return function.Name.Name == "ResolveEcrCredentials"
		}
		switch n := node.(type) {
		case *ast.AssignStmt:
			if types.ExprString(n.Lhs[0]) == "ecrSecretPath" {
				written = append(written, types.ExprString(n.Rhs[0]))
			}
		case *ast.CallExpr:
			if types.ExprString(n.Fun) == "removeInDeployment" && len(n.Args) == 2 && types.ExprString(n.Args[0]) == "groupPath" {
				removed = append(removed, types.ExprString(n.Args[1]))
			}
		}
		return true
	})
	got := map[string][]string{"written": written, "removed": removed}
	want := map[string][]string{
		"written": {"groupPath + EcrSecretManifest"},
		"removed": {"RepositorySecretManifest"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the paths of the ECR Secrets are built as %q, want %q", got, want)
	}
}
