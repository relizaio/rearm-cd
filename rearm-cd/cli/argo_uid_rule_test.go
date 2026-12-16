package cli

// TPF-372 (TPF-345 child 1): the rule for the uid kubectl prints, at both reads
// that use it (Argo CD's settings by name, and the first-install read): 1 to
// 64 letters of either case, digits and dashes. Anything else is "could not
// ask", never "there"; the read's error is HELM_INSTALL with kubectl's words.

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

const (
	lowerUid = "0b1d2c3e-4f5a-4b6c-8d7e-9f0a1b2c3d4e"
	upperUid = "0B1D2C3E-4F5A-4B6C-8D7E-9F0A1B2C3D4E"
)

// uidRuleCases are answers of kubectl with status 0 and whether each is a uid.
var uidRuleCases = []struct {
	text string
	uid  bool
}{
	{lowerUid, true},
	{upperUid, true},
	{"abcdefghijklmnopqrstuvwxyz", true},
	{"ABCDEFGHIJKLMNOPQRSTUVWXYZ", true},
	{"0123456789", true},
	{"a", true},
	{"-", true},
	{strings.Repeat("a", 64), true},
	{strings.Repeat("Z", 63) + "-", true},
	{strings.Repeat("a", 65), false},
	{strings.Repeat("9", 64) + "-", false},
	{"a.b", false},
	{"a b", false},
	{"a_b", false},
	{"a/b", false},
	{"a\nb", false},
	{"ü", false},
}

func TestTheUidRuleTakesOneToSixtyFourLettersDigitsAndDashes(t *testing.T) {
	for _, c := range uidRuleCases {
		if got := isObjectUid(c.text); got != c.uid {
			t.Errorf("isObjectUid(%q) = %v, want %v", c.text, got, c.uid)
		}
	}
	if isObjectUid("") {
		t.Error(`isObjectUid("") = true`)
	}
}

// The first-install read: a uid is INSTALLED with no error; any other answer
// with status 0 is ABSENT with an error of the phase HELM_INSTALL.
func TestTheFirstInstallReadTakesOnlyAUidAsInstalled(t *testing.T) {
	withAgentState(t)
	SecretsNamespace = "argocd"
	answer := ""
	record(t, func(command, int) (runResult, error) { return runResult{Stdout: answer}, nil })
	for _, c := range uidRuleCases {
		answer = c.text
		state, err := argoApplicationState(uncheckedName("ns-a---shop"))
		if c.uid {
			if state != installStateInstalled || err != nil {
				t.Errorf("%q: %v %v, want INSTALLED and no error", c.text, state, err)
			}
			continue
		}
		var pe *PhaseError
		if state != installStateAbsent || !errors.As(err, &pe) ||
			!reflect.DeepEqual(*pe, PhaseError{Phase: PhaseHelmInstall, Err: errNotAUid}) {
			t.Errorf("%q: %v %#v, want ABSENT and a HELM_INSTALL error that the answer is not a uid", c.text, state, err)
		}
	}
}

// A read that kubectl refuses: ABSENT and the error of the phase HELM_INSTALL,
// with kubectl's stderr as the detail, whatever its stdout held.
func TestAFailedFirstInstallReadIsAnErrorWithKubectlsWords(t *testing.T) {
	withAgentState(t)
	SecretsNamespace = "argocd"
	const stderr = "Error from server (Forbidden): applications.argoproj.io is forbidden"
	record(t, func(command, int) (runResult, error) { return failWith(tUid, stderr) })
	state, err := argoApplicationState(uncheckedName("ns-a---shop"))
	var pe *PhaseError
	if state != installStateAbsent || !errors.As(err, &pe) || pe.Phase != PhaseHelmInstall || pe.Detail != stderr || pe.Err == nil {
		t.Errorf("%v %#v, want ABSENT and a HELM_INSTALL error with the stderr", state, err)
	}
}

// The read of Argo CD's settings by name, with a value set: a uid lets the
// agent run in that namespace; any other answer with status 0 is "could not
// ask" after three tries (A2), never "there" and never "not there" (A1).
func TestTheReadOfArgoCDsSettingsTakesOnlyAUidAsThere(t *testing.T) {
	for _, c := range uidRuleCases {
		s := startWith(t, ExistingArgoMode, "gitops", func(command, int) (runResult, error) {
			return runResult{Stdout: c.text}, nil
		})
		if c.uid {
			if s.stopped || !reflect.DeepEqual(s.info, ArgoInfo{IsArgoEnabled: true, ArgoNamespace: "gitops"}) || len(s.r.lists()) != 1 {
				t.Errorf("%q: stopped %v, info %+v, %d reads", c.text, s.stopped, s.info, len(s.r.lists()))
			}
			continue
		}
		if !s.stopped || len(s.r.lists()) != 3 {
			t.Errorf("%q: stopped %v after %d reads, want a stop after 3", c.text, s.stopped, len(s.r.lists()))
			continue
		}
		if got, _ := fieldOf(stopEntries(s.logs)[0], "reason"); got != tA2 {
			t.Errorf("%q: reason %q, want A2", c.text, got)
		}
	}
}
