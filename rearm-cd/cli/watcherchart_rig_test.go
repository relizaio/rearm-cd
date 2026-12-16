package cli

// The rig of the watcher's chart: since TPF-371 every install of the watcher
// pulls its chart and compares it with watcherHelmDigest first. withAgentState
// names the fixture's sha256 as the watcher's digest, and the recorder (F)
// leaves the fixture in the destination of a pull of the watcher's chart,
// without asking the test's answer. A test of the pull itself sets
// watcherPullLeaves to other bytes, or to nil to answer the pull itself.

import (
	"os"
	"testing"
)

// watcherFixtureSha256 is what sha256sum prints for testdata/shop-1.2.3.tgz.
const watcherFixtureSha256 = "de7066b94a3dfa104329ecfc8b35508bdb92424e0e964cee61fab7b67bdc12e9"

// watcherDestination is the destination of a pull of the watcher's chart.
const watcherDestination = "workspace/watcher/.pull/pad/out"

var watcherFixtureBytes = func() []byte {
	// A child process of the test binary starts in another directory and
	// never uses the bytes.
	data, _ := os.ReadFile("testdata/shop-1.2.3.tgz")
	return data
}()

var watcherOtherBytes = func() []byte {
	data, _ := os.ReadFile("testdata/shop-1.2.3-other.tgz")
	return data
}()

// watcherPullLeaves are the bytes F leaves for a pull of the watcher's chart;
// nil hands the pull to the test's answer.
var watcherPullLeaves []byte

// withWatcherChartRig names the fixture's digest as the watcher's and lets F
// leave the fixture on a pull of the watcher's chart; it forgets a refusal of
// the watcher's chart, as after a start.
func withWatcherChartRig(t *testing.T) {
	t.Helper()
	origDigest, origLeaves := watcherHelmDigest, watcherPullLeaves
	watcherHelmDigest = "sha256:" + watcherFixtureSha256
	watcherPullLeaves = watcherFixtureBytes
	rememberWatcherRefusal("", nil)
	t.Cleanup(func() {
		watcherHelmDigest, watcherPullLeaves = origDigest, origLeaves
		rememberWatcherRefusal("", nil)
	})
}

// isWatcherPull tells whether a command is a pull of the watcher's chart.
func isWatcherPull(c command) bool {
	if c.program != HelmApp || len(c.args) == 0 || c.args[0] != "pull" {
		return false
	}
	for _, a := range c.args {
		if a == "--destination="+watcherDestination {
			return true
		}
	}
	return false
}

// leaveWatcherChart is F's answer to a pull of the watcher's chart: it writes
// watcherPullLeaves into the destination. The name of the pulled file is used
// for nothing.
func leaveWatcherChart(c command) (runResult, error) {
	if err := os.WriteFile(watcherDestination+"/pulled.tgz", watcherPullLeaves, 0600); err != nil {
		return failWith("", err.Error())
	}
	return runResult{}, nil
}
