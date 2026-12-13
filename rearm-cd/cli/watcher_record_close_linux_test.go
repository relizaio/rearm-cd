//go:build linux

package cli

// The file of the record is closed after it is written: Go closes a leaked
// file when the collector runs, so the test counts the open descriptors with
// the collector off.

import (
	"os"
	"runtime/debug"
	"testing"
)

func openDescriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip("the descriptors of the process cannot be listed")
	}
	return len(entries)
}

func TestTheRecordFileIsClosedAfterItIsWritten(t *testing.T) {
	inWatcherWorkspace(t)
	prev := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(prev)
	before := openDescriptors(t)
	for i := 0; i < 80; i++ {
		recordWatcherConfig()
	}
	if after := openDescriptors(t); after > before+5 {
		t.Fatalf("%d descriptors open before 80 records, %d after", before, after)
	}
}
