package cli

import (
	"testing"
	"time"
)

// FakeWaitClock gives the waits a clock of the test: it moves only with the
// pause between two tries, so a wait that runs out takes no real time. Call it
// after the recorder is in place, which sets the pause too.
func FakeWaitClock(t *testing.T) {
	t.Helper()
	now := time.Unix(1_700_000_000, 0)
	origClock, origWait := clockNow, waitBeforeRetry
	clockNow = func() time.Time { return now }
	waitBeforeRetry = func(d time.Duration) { now = now.Add(d) }
	t.Cleanup(func() { clockNow, waitBeforeRetry = origClock, origWait })
}
