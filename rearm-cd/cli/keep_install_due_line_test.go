package cli

// TPF-372 (TPF-345 child 1): the line "install stays due" and the removal
// behind it, compared whole: the level, the message and every field; and a
// removal that fails is one error line with the deployment and the error.

import (
	"os"
	"reflect"
	"testing"

	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// dueLogLine is a log line as level, message and its fields as texts.
type dueLogLine struct {
	Level   zapcore.Level
	Message string
	Fields  map[string]string
}

func dueLogLines(logs *observer.ObservedLogs) []dueLogLine {
	var out []dueLogLine
	for _, e := range logs.All() {
		l := dueLogLine{Level: e.Level, Message: e.Message, Fields: map[string]string{}}
		for k, v := range e.ContextMap() {
			if err, ok := v.(error); ok {
				l.Fields[k] = "error: " + err.Error()
				continue
			}
			l.Fields[k], _ = v.(string)
		}
		out = append(out, l)
	}
	return out
}

func TestTheLineInstallStaysDueNamesTheDeploymentAndTheOutcome(t *testing.T) {
	for _, after := range []string{"NOT_REACHED", "APPLICATION_NOT_WRITTEN"} {
		t.Run(after, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			rd := goldenDeployment()
			writeFile(t, rd.Name.Dir()+ValuesDiff, "replicas: 1\n")
			writeFile(t, rd.Name.Dir()+ValuesDiffPrev, "replicas: 1\n")
			logs := observeLog(t)
			KeepDeploymentInstallDue(rd, after)
			want := []dueLogLine{{Level: zapcore.InfoLevel, Message: "install stays due", Fields: map[string]string{
				"deploymentName": rd.Name.String(), "namespace": rd.Namespace.String(), "after": after}}}
			if got := dueLogLines(logs); !reflect.DeepEqual(got, want) {
				t.Errorf("lines\n got %+v\nwant %+v", got, want)
			}
			if _, err := os.Lstat(rd.Name.Dir() + ValuesDiff); !os.IsNotExist(err) {
				t.Errorf("values-diff.yaml is still there: %v", err)
			}
			if got, err := os.ReadFile(rd.Name.Dir() + ValuesDiffPrev); err != nil || string(got) != "replicas: 1\n" {
				t.Errorf("values-diff-prev.yaml: %q %v", got, err)
			}
		})
	}
}

func TestARemovalThatFailsIsOneErrorLine(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	rd := goldenDeployment()
	// A directory with a file in it at the name: not removed, an error.
	writeFile(t, rd.Name.Dir()+ValuesDiff+"/inside", "x")
	logs := observeLog(t)
	KeepDeploymentInstallDue(rd, "NOT_REACHED")
	got := dueLogLines(logs)
	if len(got) != 2 || got[0].Message != "install stays due" {
		t.Fatalf("lines %+v", got)
	}
	errLine := got[1]
	errText := errLine.Fields["error"]
	if errLine.Level != zapcore.ErrorLevel || errLine.Message != "Failed to remove the values diff file" ||
		len(errLine.Fields) != 3 || errLine.Fields["deploymentName"] != rd.Name.String() ||
		errLine.Fields["namespace"] != rd.Namespace.String() || len(errText) <= len("error: ") {
		t.Errorf("the error line %+v", errLine)
	}
	if _, err := os.Stat(rd.Name.Dir() + ValuesDiff + "/inside"); err != nil {
		t.Errorf("the directory at the name was touched: %v", err)
	}
}
