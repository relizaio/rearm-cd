package cli

// TPF-372 (TPF-345 child 1): the value of argoNamespace is taken as written.
// A value of blanks is set, not empty, and a value with blanks around a name
// or with capital letters is no namespace name: each stops the start with the
// sentence A7 in both Argo CD modes, before any command runs.

import (
	"fmt"
	"testing"
)

func TestAnArgoNamespaceValueOfBlanksOrCapitalsStopsTheStart(t *testing.T) {
	for _, mode := range []agentMode{ExistingArgoMode, NewArgoMode} {
		for _, value := range []string{" ", "\t", "\n", " gitops", "gitops ", "gitops\n", "Gitops", "GITOPS", "gitOps"} {
			t.Run(fmt.Sprintf("%s %q", mode, value), func(t *testing.T) {
				s := startWith(t, mode, value, script{"read gitops": {out(tUid)}, "listing": {out("gitops")}}.answer)
				s.wantStop(tA7)
				assertCommands(t, s.r)
			})
		}
	}
}
