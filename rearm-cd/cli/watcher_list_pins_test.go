package cli

// Pins of the watcher's list (mutation round): each class of input and each
// count of watcherNamespaces on its own, joinNamespaces, and each branch of
// the list's log line.

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

var errClusterDown = errors.New("cluster down")

type listCase struct {
	name                             string
	wanted                           []string
	list                             []string
	given, watched, refused, missing int
}

func assertListCase(t *testing.T, c listCase) {
	t.Helper()
	list, counts := watcherNamespaces(c.wanted)
	if got := listTexts(list); !reflect.DeepEqual(got, c.list) {
		t.Errorf("%s: list %q, want %q", c.name, got, c.list)
	}
	want := watchCounts{Given: c.given, Watched: c.watched, Refused: c.refused, NotExisting: c.missing}
	if counts != want {
		t.Errorf("%s: counts %+v, want %+v", c.name, counts, want)
	}
}

// Every class of input, with the list and the four counts of each: the empty
// text is not counted, a refused text is counted once, a name given twice is
// counted twice and watched once, and the words that only contain the
// reserved word are names.
func TestWatcherNamespacesEachClassOfInput(t *testing.T) {
	long63, long64 := strings.Repeat("a", 63), strings.Repeat("a", 64)
	withClusterNamespaces(t, []string{"a", "ab", "ns-a", "ns-b", "ns-bb", "x", "allnamespaces", "allnamespace", "all",
		"my-allnamespaces", "allnamespaces-x", long63}, nil)
	cases := []listCase{
		{"nil", nil, []string{}, 0, 0, 0, 0},
		{"only empty texts", []string{"", "", ""}, []string{}, 0, 0, 0, 0},
		{"blanks", []string{" ", "  ", "\t"}, []string{}, 3, 0, 3, 0},
		{"a blank before", []string{" ns-a"}, []string{}, 1, 0, 1, 0},
		{"a blank after", []string{"ns-a "}, []string{}, 1, 0, 1, 0},
		{"a line break after", []string{"ns-a\n"}, []string{}, 1, 0, 1, 0},
		{"a comma", []string{"ns-a,ns-b"}, []string{}, 1, 0, 1, 0},
		{"upper case", []string{"NS-A", "Ns-a"}, []string{}, 2, 0, 2, 0},
		{"the reserved word", []string{"allnamespaces"}, []string{}, 1, 0, 1, 0},
		{"the reserved word in capitals", []string{"ALLNAMESPACES", "AllNamespaces"}, []string{}, 2, 0, 2, 0},
		{"names that hold the word", []string{"allnamespaces-x", "my-allnamespaces", "allnamespace", "all"},
			[]string{"all", "allnamespace", "allnamespaces-x", "my-allnamespaces"}, 4, 4, 0, 0},
		{"63 and 64 characters", []string{long63, long64}, []string{long63}, 2, 1, 1, 0},
		{"characters a name cannot hold", []string{"a_b", "a.b", "a/b", "a;b", "$x", "-x", "x-", "*", "a\x00b"},
			[]string{}, 9, 0, 9, 0},
		{"a name twice", []string{"ns-a", "ns-a", "ns-a"}, []string{"ns-a"}, 3, 1, 0, 0},
		{"a name that is not there twice", []string{"gone", "gone"}, []string{}, 2, 0, 0, 1},
		{"a refused text twice", []string{"A", "A"}, []string{}, 2, 0, 2, 0},
		{"names that are not there", []string{"ns-a", "gone", "gone-too"}, []string{"ns-a"}, 3, 1, 0, 2},
		{"in order of the names, not of their length", []string{"ns-bb", "a", "ab", "ns-a", "x"},
			[]string{"a", "ab", "ns-a", "ns-bb", "x"}, 5, 5, 0, 0},
		{"every class together", []string{"ns-bb", "a", "", "ns-a", "ns-a", "gone", "A", "allnamespaces", "ab", ""},
			[]string{"a", "ab", "ns-a", "ns-bb"}, 8, 4, 2, 1},
	}
	for _, c := range cases {
		assertListCase(t, c)
	}
}

// Where the cluster cannot be asked, every name that passed is kept and
// nothing counts as missing.
func TestWatcherNamespacesWhenTheClusterCannotBeAsked(t *testing.T) {
	withClusterNamespaces(t, nil, errClusterDown)
	assertListCase(t, listCase{"listing fails", []string{"ns-a", "gone", "gone", "A", "allnamespaces", ""},
		[]string{"gone", "ns-a"}, 5, 2, 2, 0})
	assertListCase(t, listCase{"listing fails, nothing given", nil, []string{}, 0, 0, 0, 0})
}

func TestJoinNamespacesIsAPlainCommaInOrder(t *testing.T) {
	ns := func(texts ...string) []Namespace {
		var out []Namespace
		for _, s := range texts {
			n, err := ParseNamespace(s)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, n)
		}
		return out
	}
	for _, c := range []struct {
		list []Namespace
		want string
	}{
		{nil, ""},
		{ns("a"), "a"},
		{ns("a", "b"), "a,b"},
		{ns("ns-b", "ns-a", "c"), "ns-b,ns-a,c"},
	} {
		if got := joinNamespaces(c.list); got != c.want {
			t.Errorf("joinNamespaces(%v) = %q, want %q", c.list, got, c.want)
		}
	}
}

func checkedLines(logs *observer.ObservedLogs) []observer.LoggedEntry {
	return logs.FilterMessage("watcher namespaces checked").All()
}

func countFields(c watchCounts) map[string]interface{} {
	return map[string]interface{}{"given": int64(c.Given), "watched": int64(c.Watched), "refused": int64(c.Refused),
		"notExisting": int64(c.NotExisting)}
}

// Each of the four counts, changed alone, writes the line again; the same
// counts do not; going back to the first counts writes it again.
func TestTheWatcherListLineIsWrittenWhenEachCountChangesAlone(t *testing.T) {
	first := watchCounts{Given: 5, Watched: 3, Refused: 1, NotExisting: 1}
	for name, changed := range map[string]watchCounts{
		"given":       {Given: 6, Watched: 3, Refused: 1, NotExisting: 1},
		"watched":     {Given: 5, Watched: 4, Refused: 1, NotExisting: 1},
		"refused":     {Given: 5, Watched: 3, Refused: 2, NotExisting: 1},
		"notExisting": {Given: 5, Watched: 3, Refused: 1, NotExisting: 2},
	} {
		t.Run(name, func(t *testing.T) {
			resetWatcherStart(t)
			logs := observeLog(t)
			logWatchCounts(first)
			logWatchCounts(first)
			if got := checkedLines(logs); len(got) != 1 || !reflect.DeepEqual(got[0].ContextMap(), countFields(first)) {
				t.Fatalf("after the same counts twice: %v", got)
			}
			logWatchCounts(changed)
			logWatchCounts(changed)
			got := checkedLines(logs)
			if len(got) != 2 || !reflect.DeepEqual(got[1].ContextMap(), countFields(changed)) {
				t.Fatalf("after the changed counts twice: %v", got)
			}
			logWatchCounts(first)
			if got := checkedLines(logs); len(got) != 3 || !reflect.DeepEqual(got[2].ContextMap(), countFields(first)) {
				t.Fatalf("after going back: %v", got)
			}
		})
	}
}

// The level is warning exactly when an element was refused: not for a count
// of the namespaces that are not there, not for a given that exceeds the
// watched.
func TestTheWatcherListLineIsAWarningOnlyWhenSomethingWasRefused(t *testing.T) {
	for _, c := range []struct {
		counts watchCounts
		level  zapcore.Level
	}{
		{watchCounts{}, zapcore.InfoLevel},
		{watchCounts{Given: 4, Watched: 4}, zapcore.InfoLevel},
		{watchCounts{Given: 4, Watched: 1, NotExisting: 3}, zapcore.InfoLevel},
		{watchCounts{Given: 4, Watched: 0, NotExisting: 4}, zapcore.InfoLevel},
		{watchCounts{Given: 4, Watched: 3, Refused: 1}, zapcore.WarnLevel},
		{watchCounts{Given: 4, Watched: 0, Refused: 4}, zapcore.WarnLevel},
		{watchCounts{Given: 4, Watched: 1, Refused: 1, NotExisting: 2}, zapcore.WarnLevel},
		{watchCounts{Refused: -1}, zapcore.InfoLevel},
	} {
		resetWatcherStart(t)
		logs := observeLog(t)
		logWatchCounts(c.counts)
		assertOneLine(t, logs, "watcher namespaces checked", c.level, countFields(c.counts))
	}
}

// Many passes at once write the line of one set of counts once.
func TestTheWatcherListLineIsWrittenOnceWhenPassesRunAtOnce(t *testing.T) {
	for round := 0; round < 20; round++ {
		resetWatcherStart(t)
		logs := observeLog(t)
		var ready, done sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < 32; i++ {
			ready.Add(1)
			done.Add(1)
			go func() {
				defer done.Done()
				ready.Done()
				<-start
				logWatchCounts(watchCounts{Given: 2, Watched: 2})
			}()
		}
		ready.Wait()
		close(start)
		done.Wait()
		if got := checkedLines(logs); len(got) != 1 {
			t.Fatalf("round %d: %d lines, want 1", round, len(got))
		}
	}
}

// The line of the list waits for the lock of the counts: a pass that comes
// while another holds it writes nothing until it is released.
func TestTheWatcherListLineWaitsForTheLockOfTheCounts(t *testing.T) {
	resetWatcherStart(t)
	logs := observeLog(t)
	watchCountsMu.Lock()
	done := make(chan struct{})
	go func() {
		logWatchCounts(watchCounts{Given: 1, Watched: 1})
		close(done)
	}()
	select {
	case <-done:
		watchCountsMu.Unlock()
		t.Fatal("the line was written while the counts were locked")
	case <-time.After(300 * time.Millisecond):
	}
	watchCountsMu.Unlock()
	<-done
	if got := checkedLines(logs); len(got) != 1 {
		t.Fatalf("%d lines, want 1", len(got))
	}
}
