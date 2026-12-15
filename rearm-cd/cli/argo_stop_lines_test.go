package cli

// TPF-372 (TPF-345 child 1): every stop at start, compared whole: the one
// error line (message, reason and the namespace fields, nothing else), exit
// status 1, and the waits of 2 seconds between the tries that led to it.

import (
	"reflect"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
)

func TestEveryStopAtStartLogsItsWholeLineAfterItsWaits(t *testing.T) {
	refused := func() (runResult, error) {
		return failWith("", "Error from server (Forbidden): configmaps is forbidden")
	}
	two := 2 * time.Second
	for _, c := range []struct {
		name   string
		mode   agentMode
		value  string
		answer script
		fields map[string]string
		waits  []time.Duration
	}{
		{"A1", ExistingArgoMode, "gitops", script{"read gitops": times(3, out(""))},
			map[string]string{"reason": tA1, "argoNamespace": "gitops"}, []time.Duration{two, two}},
		{"A2", ExistingArgoMode, "gitops", script{"read gitops": times(3, refused)},
			map[string]string{"reason": tA2, "argoNamespace": "gitops"}, []time.Duration{two, two}},
		{"A2 in NEW_ARGO", NewArgoMode, "gitops", script{"read gitops": times(3, refused)},
			map[string]string{"reason": tA2, "argoNamespace": "gitops"}, []time.Duration{two, two}},
		{"A3", NewArgoMode, "gitops", script{"read gitops": times(6, out(""))},
			map[string]string{"reason": tA3, "argoNamespace": "gitops"}, []time.Duration{two, two, two, two}},
		{"A3 after three failed upgrades", NewArgoMode, "gitops", script{"read gitops": times(6, out("")),
			string(HelmApp) + " upgrade": times(3, func() (runResult, error) { return failWith("", "Error: UPGRADE FAILED") })},
			map[string]string{"reason": tA3, "argoNamespace": "gitops"}, []time.Duration{two, two, two, two, two, two}},
		{"A3 after a read that is refused", NewArgoMode, "gitops", script{"read gitops": append(times(3, out("")), refused)},
			map[string]string{"reason": tA3, "argoNamespace": "gitops"}, []time.Duration{two, two, two, two}},
		{"A3 after a read whose answer is no uid", NewArgoMode, "gitops", script{"read gitops": append(times(3, out("")), out("not a uid"))},
			map[string]string{"reason": tA3, "argoNamespace": "gitops"}, []time.Duration{two, two, two, two}},
		{"A4", ExistingArgoMode, "", script{"listing": {out("argocd gitops")}},
			map[string]string{"reason": tA4, "found": "argocd gitops"}, nil},
		{"A4 of three", ExistingArgoMode, "", script{"listing": {out("a-1 b-2 c-3")}},
			map[string]string{"reason": tA4, "found": "a-1 b-2 c-3"}, nil},
		{"A5", ExistingArgoMode, "", script{"listing": times(3, out(""))},
			map[string]string{"reason": tA5}, []time.Duration{two, two}},
		{"A6", ExistingArgoMode, "", script{"listing": times(3, refused)},
			map[string]string{"reason": tA6}, []time.Duration{two, two}},
		{"A6 in NEW_ARGO", NewArgoMode, "", script{"read argocd": times(3, out("")), "listing": times(3, refused)},
			map[string]string{"reason": tA6}, []time.Duration{two, two, two, two}},
		{"A7", ExistingArgoMode, "a b", script{},
			map[string]string{"reason": tA7}, nil},
		{"A8", NewArgoMode, "", script{"read argocd": times(3, out("")), "listing": {out("argocd ns-x gitops")}},
			map[string]string{"reason": tA8, "found": "ns-x gitops"}, []time.Duration{two, two}},
		{"A8 of one", NewArgoMode, "", script{"read argocd": times(3, out("")), "listing": {out("ns-x argocd")}},
			map[string]string{"reason": tA8, "found": "ns-x"}, []time.Duration{two, two}},
		{"A9", NewArgoMode, "", script{"read argocd": times(3, refused)},
			map[string]string{"reason": tA9}, []time.Duration{two, two}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := startWith(t, c.mode, c.value, c.answer.answer)
			s.wantStop(c.fields["reason"])
			var errorLines []dueLogLine
			for _, l := range dueLogLines(s.logs) {
				if l.Level >= zapcore.ErrorLevel && l.Message == cannotStartMessage {
					errorLines = append(errorLines, l)
				}
			}
			want := []dueLogLine{{Level: zapcore.ErrorLevel, Message: "rearm-cd cannot start", Fields: c.fields}}
			if !reflect.DeepEqual(errorLines, want) {
				t.Errorf("stop lines\n got %+v\nwant %+v", errorLines, want)
			}
			if !reflect.DeepEqual(s.waits, c.waits) {
				t.Errorf("waits %v, want %v", s.waits, c.waits)
			}
		})
	}
}
