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

// Pins for the start-up check of the agent's own namespace (MY_NAMESPACE) and
// of the namespace of Argo CD found in the cluster. The first runs when the
// package starts, so it is tried by starting this test binary again with the
// variable set. The second runs after the commands of the cluster, which the
// tests cannot make (their working directory /app is not made here), so the
// shape of the start-up code is pinned beside the text of the refusal.

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const pinStartupEnv = "MY_NAMESPACE"

// pinStart starts this test binary, running no test, with the value for
// MY_NAMESPACE, and gives its exit code and what it wrote to stderr.
func pinStart(t *testing.T, value *string) (int, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	env := []string{}
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, pinStartupEnv+"=") && !strings.HasPrefix(e, helperModeEnv+"=") {
			env = append(env, e)
		}
	}
	if value != nil {
		env = append(env, pinStartupEnv+"="+*value)
	}
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return 0, stderr.String()
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), stderr.String()
	}
	t.Fatal(err)
	return -1, ""
}

func TestTheAgentDoesNotStartWithANamespaceThatFailsTheRule(t *testing.T) {
	const want = "rearm-cd stops: MY_NAMESPACE is not a Kubernetes namespace name (rule NAMESPACE)"
	for _, bad := range []string{"Bad_NS", "UPPER", "a b", "-a", "a-", "a.b", strings.Repeat("a", 64), "x\n", "Secret_Value_1"} {
		code, stderr := pinStart(t, &bad)
		if code == 0 {
			t.Errorf("%q: the agent started", bad)
		}
		if !strings.Contains(stderr, want) {
			t.Errorf("%q: stderr does not hold the refusal: %.300s", bad, stderr)
		}
		if strings.Contains(stderr, "Secret_Value_1") || strings.Contains(stderr, "Bad_NS") || strings.Contains(stderr, "UPPER") {
			t.Errorf("%q: the value is written: %.300s", bad, stderr)
		}
	}
}

func TestTheAgentStartsWithANamespaceThatPassesTheRuleOrNone(t *testing.T) {
	empty := ""
	for _, good := range []*string{nil, &empty, strPtr("rearm-cd"), strPtr("a"), strPtr("a-b-1"), strPtr(strings.Repeat("a", 63))} {
		code, stderr := pinStart(t, good)
		if code != 0 {
			t.Errorf("%v: exit %d: %.300s", good, code, stderr)
		}
	}
}

func strPtr(s string) *string { return &s }

func TestTheStartupCheckGivesItsSourceAndNeverTheValue(t *testing.T) {
	for _, c := range []struct{ source, want string }{
		{agentNamespaceVariable, "rearm-cd stops: MY_NAMESPACE is not a Kubernetes namespace name (rule NAMESPACE)"},
		{secretsNamespaceSource, "rearm-cd stops: the Argo CD namespace found in the cluster is not a Kubernetes namespace name (rule NAMESPACE)"},
	} {
		err := checkAgentNamespace(c.source, "Bad_Value")
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v", c.source, err)
		}
		for _, ok := range []string{"", "a", "rearm-cd", strings.Repeat("a", 63)} {
			if err := checkAgentNamespace(c.source, ok); err != nil {
				t.Errorf("%s %q: %v", c.source, ok, err)
			}
		}
		for _, bad := range []string{"A", "a_b", " ", strings.Repeat("a", 64), "a\n"} {
			if err := checkAgentNamespace(c.source, bad); err == nil || err.Error() != c.want {
				t.Errorf("%s %q: %v", c.source, bad, err)
			}
		}
	}
	if agentNamespaceVariable != "MY_NAMESPACE" || secretsNamespaceSource != "the Argo CD namespace found in the cluster" {
		t.Errorf("sources: %q %q", agentNamespaceVariable, secretsNamespaceSource)
	}
}

// TestTheStartupChecksStandWhereTheNamespacesAreSet reads init in cli/cli.go:
// the agent's own namespace is checked after it is set and before
// SecretsNamespace takes it, and the secrets namespace is checked last, after
// the one of Argo CD may have replaced it. Each check stops the agent.
func TestTheStartupChecksStandWhereTheNamespacesAreSet(t *testing.T) {
	src, ok := moduleSources(t)["cli/cli.go"]
	if !ok {
		t.Fatal("no cli/cli.go among the sources")
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "cli/cli.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var body []ast.Stmt
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "init" && fn.Recv == nil {
			body = fn.Body.List
		}
	}
	if body == nil {
		t.Fatal("no init")
	}
	text := func(n ast.Node) string {
		return string(src[fset.Position(n.Pos()).Offset:fset.Position(n.End()).Offset])
	}
	var seq []string
	for i, s := range body {
		switch x := s.(type) {
		case *ast.AssignStmt:
			if len(x.Lhs) == 1 && text(x.Lhs[0]) == "SecretsNamespace" {
				seq = append(seq, "SecretsNamespace = "+text(x.Rhs[0]))
			}
		case *ast.IfStmt:
			if as, ok := x.Init.(*ast.AssignStmt); ok && len(as.Rhs) == 1 && strings.HasPrefix(text(as.Rhs[0]), "checkAgentNamespace(") {
				seq = append(seq, text(as.Rhs[0])+" "+text(x.Cond))
				// TPF-373: the stop goes through the one door.
				if got := text(x.Body); !strings.Contains(got, "StopAtStart(err.Error())") {
					t.Errorf("statement %d: the check does not stop the agent: %s", i, got)
				}
			} else if strings.HasPrefix(text(x.Cond), "argoInfo.IsArgoEnabled") && strings.Contains(text(x.Body), "SecretsNamespace = argoInfo.ArgoNamespace") {
				seq = append(seq, "the namespace of Argo CD replaces SecretsNamespace")
			}
		}
	}
	want := []string{
		"checkAgentNamespace(agentNamespaceVariable, RearmCdNamespace) err != nil",
		"SecretsNamespace = RearmCdNamespace",
		"the namespace of Argo CD replaces SecretsNamespace",
		"checkAgentNamespace(secretsNamespaceSource, SecretsNamespace) err != nil",
	}
	if strings.Join(seq, "\n") != strings.Join(want, "\n") {
		t.Errorf("init has:\n%s\nwant:\n%s", strings.Join(seq, "\n"), strings.Join(want, "\n"))
	}
}
