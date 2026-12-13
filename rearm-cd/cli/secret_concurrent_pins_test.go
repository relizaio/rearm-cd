package cli

// Pins for the two sets of masked texts and the list of their forms when
// they are used from several goroutines, as the pass and the backup
// scheduler of the agent do. The image build runs go test without the race
// detector (it is off in the build: no cgo), so each test asserts on what a
// lost update or a stale list of forms shows: a registered text that comes out
// of the output rule as it went in, a text missing from its set, a text of
// an earlier pass back in a set that was emptied. A panic of a goroutine is
// kept as a problem like the others. Each test ends in one assertion on all
// the problems of its round, and the workers stop at the first one.

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

const (
	concurrentWorkers = 8
	concurrentTexts   = 40
)

// concurrentRun is what the workers of one round found wrong.
type concurrentRun struct {
	mu       sync.Mutex
	problems []string
	stop     atomic.Bool
}

func (r *concurrentRun) add(format string, args ...any) {
	r.mu.Lock()
	r.problems = append(r.problems, fmt.Sprintf(format, args...))
	r.mu.Unlock()
	r.stop.Store(true)
}

func (r *concurrentRun) first() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.problems) == 0 {
		return ""
	}
	return fmt.Sprintf("%d problems, the first: %s", len(r.problems), r.problems[0])
}

// inWorkers runs work in concurrentWorkers goroutines at once, each with its
// number, after all of them are ready. A panic of a worker is a problem.
func inWorkers(work func(worker int, run *concurrentRun)) *concurrentRun {
	run := &concurrentRun{}
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	ready.Add(concurrentWorkers)
	done.Add(concurrentWorkers)
	for w := 0; w < concurrentWorkers; w++ {
		go func(w int) {
			defer done.Done()
			defer func() {
				if r := recover(); r != nil {
					run.add("worker %d panicked: %v", w, r)
				}
			}()
			ready.Done()
			<-start
			work(w, run)
		}(w)
	}
	ready.Wait()
	close(start)
	done.Wait()
	return run
}

func concurrentText(kind string, worker, i int) string {
	return fmt.Sprintf("%s-w%d-n%03d-text", kind, worker, i)
}

func TestTextsRegisteredFromSeveralGoroutinesAreAllKept(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for round := 0; round < 15; round++ {
		clearSecretSetsForTest()
		run := inWorkers(func(w int, run *concurrentRun) {
			for i := 0; i < 300 && !run.stop.Load(); i++ {
				registerStandingText(concurrentText("standing", w, i))
				if i < 60 {
					registerPassText(concurrentText("pass", w, i))
				}
			}
		})
		if len(standingTexts) != concurrentWorkers*300 || len(passTexts) != concurrentWorkers*60 {
			run.add("%d standing and %d pass texts are kept, want %d and %d", len(standingTexts), len(passTexts), concurrentWorkers*300, concurrentWorkers*60)
		}
		for w := 0; w < concurrentWorkers && len(run.problems) == 0; w++ {
			for i := 0; i < 300; i++ {
				if !containsText(standingTexts, concurrentText("standing", w, i)) || (i < 60 && !containsText(passTexts, concurrentText("pass", w, i))) {
					run.add("the texts of worker %d, number %d, are not both in their sets", w, i)
					break
				}
			}
		}
		if run.first() != "" {
			t.Fatalf("round %d: %s", round, run.first())
		}
	}
}

func TestATextIsMaskedAsSoonAsItIsRegisteredWhateverTheOtherGoroutinesDo(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for round := 0; round < 4; round++ {
		clearSecretSetsForTest()
		run := inWorkers(func(w int, run *concurrentRun) {
			for i := 0; i < concurrentTexts && !run.stop.Load(); i++ {
				registerStandingText(concurrentText("standing", w, i))
				registerPassText(concurrentText("pass", w, i))
				for _, text := range []string{concurrentText("pass", w, i), concurrentText("standing", w, i), concurrentText("pass", w, i/2)} {
					if got := maskValues("a line with " + text + " in it"); got != "a line with "+secretMask+" in it" {
						run.add("%q came out as %q", text, got)
						return
					}
				}
			}
		})
		if run.first() != "" {
			t.Fatalf("round %d: %s", round, run.first())
		}
	}
}

func TestAResetOfThePassSetWhileTheFormsAreBuiltLeavesNothingOfBefore(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	for round := 0; round < 300; round++ {
		clearSecretSetsForTest()
		for i := 0; i < 300; i++ {
			registerPassText(concurrentText("before", 0, i))
		}
		run := inWorkers(func(w int, run *concurrentRun) {
			if w == 0 {
				ResetPassSecrets()
				return
			}
			// The first of these builds the forms of the 300 texts.
			maskValues("a line that holds none of them")
		})
		if len(passTexts) != 0 {
			run.add("%d texts of before the reset are back in the set", len(passTexts))
		}
		if got := maskValues(concurrentText("before", 0, 100)); got != concurrentText("before", 0, 100) {
			run.add("a text of before the reset is still masked (%q): the forms of the old set were kept", got)
		}
		if run.first() != "" {
			t.Fatalf("round %d: %s", round, run.first())
		}
	}
}
