package cli

// Pins for the two sets of masked texts and the list of their forms when
// they are used from several goroutines, as the pass and the backup
// scheduler of the agent do. The image build runs go test without the race
// detector (it is off in the build: no cgo), so each test asserts on what a
// lost update or a stale list of forms shows: a registered text that comes out
// of the output rule as it went in, a text missing from its set, a text of
// an earlier pass back in a set that was emptied. A panic of a goroutine is
// turned into a failure of the test.

import (
	"fmt"
	"sync"
	"testing"
)

const (
	concurrentWorkers = 8
	concurrentTexts   = 40
)

// inWorkers runs work in concurrentWorkers goroutines at once, each with its
// number, after all of them are ready, and fails the test for a panic.
func inWorkers(t *testing.T, work func(worker int)) {
	t.Helper()
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(concurrentWorkers)
	done.Add(concurrentWorkers)
	for w := 0; w < concurrentWorkers; w++ {
		go func(w int) {
			defer done.Done()
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("worker %d panicked: %v", w, r)
				}
			}()
			ready.Done()
			<-start
			work(w)
		}(w)
	}
	ready.Wait()
	close(start)
	done.Wait()
}

func concurrentText(kind string, worker, i int) string {
	return fmt.Sprintf("%s-w%d-n%03d-text", kind, worker, i)
}

func TestTextsRegisteredFromSeveralGoroutinesAreAllKept(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for round := 0; round < 5; round++ {
		clearSecretSetsForTest()
		inWorkers(t, func(w int) {
			for i := 0; i < 300; i++ {
				registerStandingText(concurrentText("standing", w, i))
				if i < 60 {
					registerPassText(concurrentText("pass", w, i))
				}
			}
		})
		if len(standingTexts) != concurrentWorkers*300 || len(passTexts) != concurrentWorkers*60 {
			t.Fatalf("round %d: %d standing and %d pass texts are kept, want %d and %d", round, len(standingTexts), len(passTexts), concurrentWorkers*300, concurrentWorkers*60)
		}
		for w := 0; w < concurrentWorkers; w++ {
			for i := 0; i < 300; i++ {
				if !containsText(standingTexts, concurrentText("standing", w, i)) || (i < 60 && !containsText(passTexts, concurrentText("pass", w, i))) {
					t.Fatalf("round %d: the texts of worker %d, number %d, are not both in their sets", round, w, i)
				}
			}
		}
	}
}

func TestATextIsMaskedAsSoonAsItIsRegisteredWhateverTheOtherGoroutinesDo(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for round := 0; round < 4; round++ {
		clearSecretSetsForTest()
		inWorkers(t, func(w int) {
			for i := 0; i < concurrentTexts; i++ {
				registerStandingText(concurrentText("standing", w, i))
				registerPassText(concurrentText("pass", w, i))
				for _, text := range []string{concurrentText("pass", w, i), concurrentText("standing", w, i), concurrentText("pass", w, i/2)} {
					if got := maskValues("a line with " + text + " in it"); got != "a line with "+secretMask+" in it" {
						t.Errorf("round %d: %q came out as %q", round, text, got)
						return
					}
				}
			}
		})
	}
}

func TestAResetOfThePassSetWhileTheFormsAreBuiltLeavesNothingOfBefore(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for round := 0; round < 300; round++ {
		clearSecretSetsForTest()
		for i := 0; i < 300; i++ {
			registerPassText(concurrentText("before", 0, i))
		}
		inWorkers(t, func(w int) {
			if w == 0 {
				ResetPassSecrets()
				return
			}
			// The first of these builds the forms of the 300 texts.
			maskValues("a line that holds none of them")
		})
		if len(passTexts) != 0 {
			t.Fatalf("round %d: %d texts of before the reset are back in the set", round, len(passTexts))
		}
		if got := maskValues(concurrentText("before", 0, 100)); got != concurrentText("before", 0, 100) {
			t.Fatalf("round %d: a text of before the reset is still masked (%q): the forms of the old set were kept", round, got)
		}
	}
}
