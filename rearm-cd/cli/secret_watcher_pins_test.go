package cli

// Pins for the watcher's Secret and the hub key of watcher.go.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestTheHubKeyAndItsIdAreReadFromTheirOwnNamesFirstNameFirst(t *testing.T) {
	origKey, origID := hubKey, hubKeyID
	t.Cleanup(func() { hubKey, hubKeyID = origKey, origID; clearSecretSetsForTest() })
	names := []string{"REARM_APIKEYID", "REARM_API_ID", "REARM_APIKEY", "REARM_API_KEY"}
	cases := []struct {
		set         map[string]string
		wantID      string
		wantKeyText string
	}{
		{map[string]string{}, "", ""},
		{map[string]string{"REARM_APIKEYID": "ID-FIRST-0001"}, "ID-FIRST-0001", ""},
		{map[string]string{"REARM_API_ID": "ID-SECOND-0002"}, "ID-SECOND-0002", ""},
		{map[string]string{"REARM_APIKEYID": "ID-FIRST-0001", "REARM_API_ID": "ID-SECOND-0002"}, "ID-FIRST-0001", ""},
		{map[string]string{"REARM_APIKEY": "KEY-FIRST-0001"}, "", "KEY-FIRST-0001"},
		{map[string]string{"REARM_API_KEY": "KEY-SECOND-0002"}, "", "KEY-SECOND-0002"},
		{map[string]string{"REARM_APIKEY": "KEY-FIRST-0001", "REARM_API_KEY": "KEY-SECOND-0002"}, "", "KEY-FIRST-0001"},
		{map[string]string{"REARM_APIKEYID": "ID-FIRST-0001", "REARM_APIKEY": "KEY-FIRST-0001"}, "ID-FIRST-0001", "KEY-FIRST-0001"},
		{map[string]string{"REARM_API_ID": "ID-SECOND-0002", "REARM_API_KEY": "KEY-SECOND-0002"}, "ID-SECOND-0002", "KEY-SECOND-0002"},
		{map[string]string{"REARM_APIKEYID": "", "REARM_API_ID": "ID-SECOND-0002", "REARM_APIKEY": "", "REARM_API_KEY": "KEY-SECOND-0002"}, "ID-SECOND-0002", "KEY-SECOND-0002"},
		{map[string]string{"REARM_APIKEYID": " ", "REARM_API_ID": "ID-SECOND-0002", "REARM_APIKEY": "\n", "REARM_API_KEY": "KEY-SECOND-0002"}, " ", "\n"},
	}
	for i, c := range cases {
		clearSecretSetsForTest()
		for _, n := range names {
			t.Setenv(n, c.set[n])
		}
		readHubKey()
		if hubKeyID.reveal() != c.wantID || hubKey.reveal() != c.wantKeyText {
			t.Fatalf("case %d: the id is %t and the key is %t of what they should be", i, hubKeyID.reveal() == c.wantID, hubKey.reveal() == c.wantKeyText)
		}
		for _, v := range c.set {
			masked := maskValues(v)
			should := (v == c.wantID || v == c.wantKeyText) && len(v) >= 8
			if should != (masked == "[REDACTED]") {
				t.Fatalf("case %d: the value of the length %d is masked: %v", i, len(v), masked == "[REDACTED]")
			}
		}
	}
}

func TestTheWatcherSecretIsTheExpectedObjectInTheAgentNamespace(t *testing.T) {
	withAgentState(t)
	t.Cleanup(func() { clearSecretSetsForTest() })
	origKey, origID := hubKey, hubKeyID
	t.Cleanup(func() { hubKey, hubKeyID = origKey, origID })
	clearSecretSetsForTest()
	RearmCdNamespace = "pin-agent-ns"
	SecretsNamespace = "pin-secrets-ns"
	hubKeyID = NewSecret(" ID-WATCHER-01\n")
	hubKey = NewSecret("\tKEY-WATCHER-02 ")
	t.Chdir(t.TempDir())
	logs := observeLog(t)
	r := record(t, nil)
	if err := applyWatcherSecret(); err != nil {
		t.Fatal(err)
	}
	if len(r.cmds) != 2 {
		t.Fatalf("%d commands", len(r.cmds))
	}
	c := r.cmds[1]
	if c.Program != KubectlApp || strings.Join(c.Args, " ") != "create --filename=- --output=jsonpath={.metadata.uid}/{.metadata.generation}" || c.InputLabel != "Secret rearm-watcher" || c.SecretOut || c.Stdin != nil {
		t.Fatalf("the command %+v", c)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(c.SecretInput), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   map[string]any{"name": "rearm-watcher", "namespace": "pin-agent-ns", "annotations": map[string]any{"reliza.io/agent-namespace": "pin-agent-ns"}},
		"data":       map[string]any{"rearm-api-id": b64(" ID-WATCHER-01\n"), "rearm-api-key": b64("\tKEY-WATCHER-02 ")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the manifest\n got: %v\nwant: %v", got, want)
	}
	if logs.Len() != 0 {
		t.Fatalf("logged %v", logs.All())
	}
	// A failed write is the error of the call.
	record(t, func(c command, n int) (runResult, error) { return failWith("", "") })
	if err := applyWatcherSecret(); err == nil {
		t.Fatal("a failed apply was no error")
	}
	// No key set: the Secret is still applied, with empty values.
	hubKeyID, hubKey = Secret{}, Secret{}
	t.Chdir(t.TempDir())
	r = record(t, nil)
	if err := applyWatcherSecret(); err != nil || len(r.cmds) != 2 || !strings.Contains(r.cmds[1].SecretInput, `"data":{"rearm-api-id":"","rearm-api-key":""}`) {
		t.Fatalf("no key: %v %v", err, r.cmds)
	}
}
