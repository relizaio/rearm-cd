package cli_test

// TPF-372 (TPF-345 child 1): MODE is parsed once at the start; a text that is
// none of the three words runs as EXISTING_ARGO with one warning line, and a
// known word or the empty text logs no such line. Run in a child start, since
// the start is the package's init.

import (
	"strings"
	"testing"
)

func TestAnUnknownModeLogsOneWarningLineAtTheStart(t *testing.T) {
	// Argo CD's settings are there by name in argocd, and the listing names
	// the one namespace argo-ns: every Argo mode starts.
	const kubectl = `#!/bin/sh
case "$1 $2" in
  "get configmap") printf '11111111-1111-4111-8111-111111111111' ; exit 0 ;;
  "get configmaps") printf 'argo-ns' ; exit 0 ;;
esac
exit 0
`
	const line = "unknown MODE, running as EXISTING_ARGO"
	for _, c := range []struct {
		mode  string
		lines int
	}{
		{"ARGO", 1},
		{"standalone", 1},
		{"EXISTING_ARGO", 0},
		{"NEW_ARGO", 0},
		{"STANDALONE", 0},
		{"", 0},
	} {
		stderr, started := startInMode(t, c.mode, kubectl)
		if !started {
			t.Errorf("MODE %q: the agent did not start: %.3000s", c.mode, stderr)
			continue
		}
		if got := strings.Count(stderr, line); got != c.lines {
			t.Errorf("MODE %q: %d lines %q, want %d: %.3000s", c.mode, got, line, c.lines, stderr)
		}
	}
}
