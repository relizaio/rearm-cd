//go:build linux

package cli

// A write to the temporary file that fails (the process may not make a file
// longer than 0 bytes) is an error, the old values file stays whole and no
// temporary file is left. Linux only.

import (
	"os"
	"os/signal"
	"reflect"
	"runtime"
	"runtime/debug"
	"syscall"
	"testing"
)

// The limit is lowered in a child process of the test binary, because the
// process that go test starts writes its own log of file calls under the same
// limit.
func TestAValuesFileWhoseWriteFailsKeepsTheOldFileAndLeavesNoTemporaryFile(t *testing.T) {
	if !inSizeLimitChild(t) {
		return
	}
	inWatcherWorkspace(t)
	writeFile(t, watcherValuesPath, goldenWatcherValuesFile)
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Skip("no file size limit on this system")
	}
	signal.Ignore(syscall.SIGXFSZ)
	defer signal.Reset(syscall.SIGXFSZ)
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 0, Max: old.Max}); err != nil {
		t.Skip("the file size limit cannot be lowered")
	}
	err := writeWatcherValues("ns-x", "https://other.example.com")
	if rerr := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); rerr != nil {
		t.Fatal(rerr)
	}
	if err == nil {
		t.Fatal("no error for a write that failed")
	}
	if got := readFile(t, watcherValuesPath); got != goldenWatcherValuesFile {
		t.Fatalf("values file %q", got)
	}
	if got := dirNames(t, "workspace/watcher"); !reflect.DeepEqual(got, []string{"values.json"}) {
		t.Fatalf("files %q", got)
	}
}

// Every write closes the temporary file: no descriptor stays open after many
// writes, failed or not (the collector is off, so no finalizer closes one of these).
func TestTheValuesFileWriterLeavesNoDescriptorOpen(t *testing.T) {
	inWatcherWorkspace(t)
	open := func() int {
		entries, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Skip("no /proc/self/fd")
		}
		return len(entries)
	}
	runtime.GC()
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	before := open()
	for i := 0; i < 40; i++ {
		if err := writeWatcherValues("ns-a", "u"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(watcherValuesPath); err != nil {
		t.Fatal(err)
	}
	writeFile(t, watcherValuesPath+"/keep", "x")
	for i := 0; i < 40; i++ {
		if err := writeWatcherValues("ns-a", "u"); err == nil {
			t.Fatal("no error")
		}
	}
	if after := open(); after > before {
		t.Fatalf("%d descriptors open before, %d after", before, after)
	}
}
