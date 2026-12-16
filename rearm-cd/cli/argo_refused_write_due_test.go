package cli_test

// T-4263 (TPF-345 design, written by TPF-366, the second of #38 and #41 to
// merge): a refused write of the Application stays due. A refusal is shown on
// every pass, and the install runs once its cause is gone.

import (
	"testing"
)

const (
	t4263Recorded = "11111111-1111-4111-8111-111111111111"
	t4263Foreign  = "22222222-2222-4222-8222-222222222222"
	// The literal sentence of OBJECT_NOT_OWN for an Application (TPF-344
	// 3.6.2).
	t4263Sentence = "refused by rearm-cd before anything was written, rule OBJECT_NOT_OWN. An Application with the name this deployment needs exists in the namespace where rearm-cd keeps its secrets, and rearm-cd has no record of having made it. It was not read and not changed. The deployment is left as it runs. Before removing or adopting that object, see objects ReARM CD owns in the rearm-cd README."
)

func TestARefusedWriteOfTheApplicationStaysDue(t *testing.T) {
	// Due by a new version: the workspace holds 1.2.2, the plan names 1.2.3.
	d, _, logs := dueWorld(t, true, "1.2.2", dueOne)
	writeObjects(t, dueGroup, entryOf("APPLICATION", "argocd", dueGroup, t4263Recorded, "CREATED"))
	dp := startPasses(t, d)
	for pass := 1; pass <= 2; pass++ {
		// The cluster's Application is not the recorded one.
		dp.p.Cluster().Put("applications.argoproj.io", "argocd", dueGroup, labelledApplication("argocd", dueGroup, t4263Foreign))
		mark, logMark := len(dp.p.Events()), len(logs.All())
		cmds := dp.run()
		got := eventsSince(dp.p, mark, dueGroup)
		if len(got) != 1 || got[0].Message != t4263Sentence || got[0].Phase != "HELM_INSTALL" {
			t.Errorf("pass %d: events %+v", pass, got)
		}
		if n := writesOf(cmds, dueGroup); n != 0 {
			t.Errorf("pass %d: %d writes of the Application", pass, n)
		}
		for _, w := range dp.p.Cluster().Writes("apply") {
			if w.Name == dueGroup {
				t.Errorf("pass %d: the cluster received an apply of the Application", pass)
			}
		}
		wantValuesDiff(t, dueGroup, "")
		if lines := stillDue(logs, logMark); len(lines) != 1 || lines[0] != "APPLICATION_NOT_WRITTEN" {
			t.Errorf("pass %d: lines install stays due %v", pass, lines)
		}
	}

	// Pass 3: the cause is gone, the Application is the recorded one.
	dp.p.Cluster().Put("applications.argoproj.io", "argocd", dueGroup, labelledApplication("argocd", dueGroup, t4263Recorded))
	mark, logMark := len(dp.p.Events()), len(logs.All())
	cmds := dp.run()
	if n := writesOf(cmds, dueGroup); n != 1 || targetRevision(t, dueGroup) != "1.2.3" {
		t.Errorf("pass 3: %d writes, targetRevision %q", n, targetRevision(t, dueGroup))
	}
	if got := eventsSince(dp.p, mark, dueGroup); len(got) != 0 {
		t.Errorf("pass 3: events %+v", got)
	}
	if lines := stillDue(logs, logMark); len(lines) != 0 {
		t.Errorf("pass 3: lines install stays due %v", lines)
	}

	// Pass 4: nothing is due.
	if cmds = dp.run(); writesOf(cmds, dueGroup) != 0 {
		t.Errorf("pass 4: a write of the Application: %v", cmds)
	}
}
