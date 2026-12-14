package cli

// For the tests of the start of the agent (TPF-365, mutation round 6): the
// start runs in init, before a test can set anything, so a child of the test
// binary takes the working directory of its programs from the environment. A
// package variable is set before any init function runs. Compiled into the
// tests only.

import "os"

const startWorkDirVariable = "CD_START_WORKDIR"

var _ = func() bool {
	if dir := os.Getenv(startWorkDirVariable); dir != "" {
		workDir = dir
	}
	return true
}()

// StartWorkDirVariable is the name of that variable, for the external tests.
const StartWorkDirVariable = startWorkDirVariable

// StartOnlyChild makes a child of the test binary end once the agent has
// started: TestMain then runs no test, and none a second time as an ordinary
// user when the tests run as root.
const StartOnlyChild = helperModeEnv + "=outerr"
