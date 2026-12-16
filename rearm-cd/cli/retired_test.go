package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

// T-4250: the digest report no longer writes a file named for the namespace
// into the workspace.
func TestDigestReportWritesNoWatcherDataFile(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	writeFile(t, "workspace/ns-a---shop/shop.tgz", "aaa")
	r := record(t, nil)
	digest, _ := fileSha256("workspace/ns-a---shop/shop.tgz")
	StreamHelmChartMetadataToHub(&PathsPerNamespace{Namespace: "ns-a", Paths: []string{"workspace/ns-a---shop/"}})
	assertCommands(t, r, cmdOf(RearmCliApp, "devops", "instdata", "--images= sha256:"+digest, "--namespace=ns-a", "--sender=helmsenderns-a"))
	entries, err := os.ReadDir("workspace")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "-watcher-helm.json") {
			t.Fatalf("the workspace holds %s", e.Name())
		}
	}
}

// T-4251: old files go; nothing else is touched.
func TestRemoveRetiredFilesRemovesOnlyRegularFilesAtTheTop(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	outside := filepath.Join(t.TempDir(), "outside-watcher-helm.json")
	if err := os.WriteFile(outside, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, "workspace/ns-a-watcher-helm.json", "{}")
	writeFile(t, "workspace/ns-b-watcher-helm.json", "{}")
	writeFile(t, "workspace/other.json", "{}")
	writeFile(t, "workspace/ns-a---shop/x-watcher-helm.json", "{}")
	if err := os.MkdirAll("workspace/d-watcher-helm.json", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, "workspace/l-watcher-helm.json"); err != nil {
		t.Fatal(err)
	}
	logs := observeLog(t)

	RemoveRetiredFiles()

	for _, gone := range []string{"workspace/ns-a-watcher-helm.json", "workspace/ns-b-watcher-helm.json"} {
		if exists(gone) {
			t.Fatalf("%s is still there", gone)
		}
	}
	for _, kept := range []string{"workspace/d-watcher-helm.json", "workspace/other.json", "workspace/ns-a---shop/x-watcher-helm.json", outside} {
		if !exists(kept) {
			t.Fatalf("%s was removed", kept)
		}
	}
	if fi, err := os.Lstat("workspace/l-watcher-helm.json"); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was removed or replaced: %v", err)
	}
	held := logHolding(logs, "retired files removed")
	if len(held) != 1 || held[0].Level != zapcore.InfoLevel || held[0].Message != "retired files removed" || held[0].ContextMap()["count"] != int64(2) {
		t.Fatalf("expected one info line with the count 2, got %v", logs.All())
	}

	logs = observeLog(t)
	RemoveRetiredFiles()
	if len(logs.All()) != 0 {
		t.Fatalf("the second call logged %v", logs.All())
	}
}

// The workspace not being there is not an error.
func TestRemoveRetiredFilesWithoutAWorkspaceLogsNothing(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	logs := observeLog(t)
	RemoveRetiredFiles()
	if len(logs.All()) != 0 {
		t.Fatalf("logged %v", logs.All())
	}
}
