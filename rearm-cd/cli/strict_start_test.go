package cli

// TPF-383 (child 1), mutation round: what the start reads for the strict image
// mode beside STRICT_IMAGES (the hub address, the Argo CD warning), and the
// buffer of failures under concurrent writers.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

const strictChildEnv = "CD_STRICT_START_CHILD"

// TestTheStrictStartChild is the child of the start tests below: started with
// the environment variable set, it prints what init read; run on its own it
// does nothing.
func TestTheStrictStartChild(t *testing.T) {
	if os.Getenv(strictChildEnv) == "" {
		t.Skip("runs only as the child of the strict start tests")
	}
	fmt.Printf("HUB_URI=%s\n", hubURI)
}

// startStrictChild starts this test binary with the settings, running only the
// child test, and gives its stdout and stderr.
func startStrictChild(t *testing.T, settings ...string) (string, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestTheStrictStartChild$")
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "STRICT_IMAGES=") && !strings.HasPrefix(e, "MODE=") && !strings.HasPrefix(e, "REARM_URI=") &&
			!strings.HasPrefix(e, "REARM_URL=") && !strings.HasPrefix(e, helperModeEnv+"=") {
			env = append(env, e)
		}
	}
	cmd.Env = append(append(env, strictChildEnv+"=1"), settings...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// An Argo CD mode goes on to look for Argo CD after the lines of the
	// start and may stop there; only a child that did not start at all is an
	// error here.
	if err := cmd.Run(); err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			t.Fatal(err)
		}
	}
	return stdout.String(), stderr.String()
}

func TestTheStartReadsTheHubAddressFromReARMURIAndFromNothingElse(t *testing.T) {
	out, _ := startStrictChild(t, "STRICT_IMAGES=true", "REARM_URI=https://hub.example.com", "REARM_URL=https://not-this.example.com")
	if !strings.Contains(out, "HUB_URI=https://hub.example.com\n") || strings.Contains(out, "not-this") {
		t.Errorf("%.400s", out)
	}
	out, _ = startStrictChild(t, "STRICT_IMAGES=true", "REARM_URL=https://not-this.example.com")
	if strings.Contains(out, "not-this") || !strings.Contains(out, "HUB_URI=\n") {
		t.Errorf("%.400s", out)
	}
}

func TestTheArgoWarningIsWrittenAtStartOnlyInAnArgoModeWithTheModeOn(t *testing.T) {
	for _, c := range []struct {
		name     string
		settings []string
		warned   bool
	}{
		{"strict, existing Argo CD", []string{"STRICT_IMAGES=true", "MODE=EXISTING_ARGO"}, true},
		{"strict, standalone", []string{"STRICT_IMAGES=true", "MODE=STANDALONE"}, false},
		{"not strict, existing Argo CD", []string{"STRICT_IMAGES=false", "MODE=EXISTING_ARGO"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, stderr := startStrictChild(t, c.settings...)
			starts := linesWith(stderr, `"Running ReARM CD in`)
			warnings := linesWith(stderr, "image check is not available in an Argo CD mode")
			want := 0
			if c.warned {
				want = starts
			}
			if starts < 1 || warnings != want {
				t.Errorf("%d warnings, %d starts: %.600s", warnings, starts, stderr)
			}
			if c.warned && linesWith(stderr, `"level":"warn"`, "image check is not available in an Argo CD mode") != want {
				t.Errorf("the warning is not a warning line: %.600s", stderr)
			}
			if on := linesWith(stderr, `"strict image mode is on"`); strings.Contains(strings.Join(c.settings, " "), "STRICT_IMAGES=true") != (on > 0) {
				t.Errorf("%d lines strict image mode is on", on)
			}
		})
	}
}

func TestFailuresWrittenAtOnceAreAllBufferedAndNoneIsLost(t *testing.T) {
	DrainDeployFailures()
	t.Cleanup(func() { DrainDeployFailures() })
	const writers, each, rounds = 8, 25, 400
	for round := 0; round < rounds; round++ {
		var ready, done sync.WaitGroup
		start := make(chan struct{})
		ready.Add(writers)
		done.Add(writers)
		for w := 0; w < writers; w++ {
			go func() {
				defer done.Done()
				ready.Done()
				<-start
				for i := 0; i < each; i++ {
					appendFailure(DeployFailure{DeploymentName: "d", Message: "m"})
				}
			}()
		}
		ready.Wait()
		close(start)
		done.Wait()
		if got := len(DrainDeployFailures()); got != writers*each {
			t.Fatalf("round %d: %d failures of %d", round, got, writers*each)
		}
	}
}
