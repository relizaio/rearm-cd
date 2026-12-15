package cli

// TPF-371 F-1: the workflow watcher-helm-approved.yml moves the default
// watcher version and digest of cli.go (and of the agent's chart values) when
// a watcher chart is approved. A test that writes either default out as a
// literal fails after that bump, and the image build runs go test. Tests read
// the defaults from cli.go at test time instead, with the workflow's own
// expressions.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// cliGoPath is cli.go, found while the test binary still runs in the
// package's directory: tests of the pass change into a scratch directory.
var cliGoPath, _ = filepath.Abs("cli.go")

// defaultOfCliGo returns the default the workflow moves for name
// (watcherHelmVersion or watcherHelmDigest): the value of the one line of
// cli.go that the workflow's expression matches.
func defaultOfCliGo(t testing.TB, name string) string {
	t.Helper()
	src, err := os.ReadFile(cliGoPath)
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`(?m)^\t\t`+regexp.QuoteMeta(name)+` = "(.*)"$`).FindAllSubmatch(src, -1)
	if len(found) != 1 {
		t.Fatalf("%d lines of cli.go match the workflow's expression for %s, want 1", len(found), name)
	}
	return string(found[0][1])
}

// TPF-371 F-1: no test file writes out the default digest of cli.go, and no
// test file pins the default version beside the default chart address: the
// workflow's bump moves both, and such a test fails the next image build.
func TestNoTestPinsTheWatcherDefaultsTheWorkflowMoves(t *testing.T) {
	digest := defaultOfCliGo(t, "watcherHelmDigest")
	hex := strings.TrimPrefix(digest, "sha256:")
	version := defaultOfCliGo(t, "watcherHelmVersion")
	pinnedPull := "--version=" + version + " --destination=workspace/watcher/.pull/pad/out -- oci://registry.relizahub.com/library/rearm-watcher"
	pinnedUpgrade := "--version=" + version + " -- rearm-watcher oci://registry.relizahub.com/library/rearm-watcher"
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, pin := range []string{hex, pinnedPull, pinnedUpgrade} {
			if strings.Contains(string(body), pin) {
				t.Errorf("%s writes out a default the workflow moves: %q", f, pin)
			}
		}
	}
}
