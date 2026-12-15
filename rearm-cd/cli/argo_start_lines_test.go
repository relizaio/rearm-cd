package cli

// TPF-372 (TPF-345 child 1): what the start logs when it runs, compared whole
// (level, message, every field) for each way Argo CD is found; and a listing
// whose answer holds a name that is no namespace counts as refused (A6 after
// three tries), in both modes that ask it.

import (
	"reflect"
	"testing"

	"go.uber.org/zap/zapcore"
)

func TestTheStartLogsWhatEachWayOfFindingArgoCDSays(t *testing.T) {
	found := dueLogLine{Level: zapcore.InfoLevel, Message: "argocd Installation found, skipping new install", Fields: map[string]string{}}
	for _, c := range []struct {
		name   string
		mode   agentMode
		value  string
		answer script
		ns     string
		want   []dueLogLine
	}{
		{"EXISTING_ARGO with a value", ExistingArgoMode, "gitops", script{"read gitops": {out(tUid)}}, "gitops", nil},
		{"NEW_ARGO with a value", NewArgoMode, "gitops", script{"read gitops": {out(tUid)}}, "gitops", []dueLogLine{found}},
		{"NEW_ARGO without a value", NewArgoMode, "", script{"read argocd": {out(tUid)}}, "argocd", []dueLogLine{found}},
		{"EXISTING_ARGO without a value", ExistingArgoMode, "", script{"listing": {out("gitops")}}, "gitops", []dueLogLine{{
			Level: zapcore.WarnLevel, Message: tDiscovered, Fields: map[string]string{
				"argoNamespace": "gitops", "advice": "set the chart value argoNamespace to this namespace"}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := startWith(t, c.mode, c.value, c.answer.answer)
			s.wantRunning(c.ns)
			if got := dueLogLines(s.logs); !reflect.DeepEqual(got, c.want) {
				t.Errorf("lines\n got %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestAListingThatNamesNoNamespaceCountsAsRefused(t *testing.T) {
	for _, answer := range []string{"Bad!", "gitops Bad!", "Bad! gitops"} {
		t.Run("EXISTING_ARGO "+answer, func(t *testing.T) {
			s := startWith(t, ExistingArgoMode, "", script{"listing": times(3, out(answer))}.answer)
			s.wantStop(tA6)
			if got := s.r.lists(); !reflect.DeepEqual(got, []rec{listingOfSettings, listingOfSettings, listingOfSettings}) {
				t.Errorf("commands %v", got)
			}
		})
		t.Run("NEW_ARGO "+answer, func(t *testing.T) {
			s := startWith(t, NewArgoMode, "", script{"read argocd": times(3, out("")), "listing": times(3, out(answer))}.answer)
			s.wantStop(tA6)
			s.none("a helm command", isHelm)
			s.none("a create or apply", isCreateOrApply)
		})
	}
}
