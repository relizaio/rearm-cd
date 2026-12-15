/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli_test

// Whole passes over the host the registry credentials go to (rule
// CREDENTIAL_HOST): the hub names a host for the credentials of a chart, and
// the agent uses them only when it is the host of the entry's address.

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const (
	namedHostSentence = "refused by rearm-cd before any download, rule CREDENTIAL_HOST." +
		" ReARM names another registry host for the credentials of this chart than the chart address of this entry." +
		" No credentials were sent anywhere. The deployment is left as it runs." +
		" Correct the chart address of the release."
	noHostSentence = "refused by rearm-cd before any download, rule CREDENTIAL_NO_HOST." +
		" ReARM answers registry credentials for the digest of this chart and names no registry host for them." +
		" No credentials were sent anywhere. The deployment is left as it runs." +
		" The deliverable that ReARM finds for this digest needs an identifier that starts with its registry host, as in registry.example.com/charts/name."
	otherAddress = "other.example.net/charts/shop"
)

const nullHost = `,"registryHost":null`

// credsAnswer is the hub's answer for a deliverable with credentials of the
// type, naming the host (a JSON value: a quoted text or null) or none.
func credsAnswer(typ, hostField string) string {
	return `{"deliverableDownloadSecrets":{"login":"sealed-login","password":"sealed-password","type":"` + typ + `"` + hostField + `}}`
}

func hostField(text string) string { return `,"registryHost":"` + text + `"` }

// credsWorld answers the hub with delsecrets.
func credsWorld(export, delsecrets string) func(program string, args []string) (string, bool) {
	return world{export: export, delsecrets: delsecrets}.answer
}

// recordCreds records a pass with credentials: the controller opens the
// repository SealedSecret into the login alice and the password s3cret.
func recordCreds(t *testing.T, export, delsecrets string) *cli.PassRecorder {
	t.Helper()
	p := cli.RecordPass(t, credsWorld(export, delsecrets))
	p.Cluster().SetUnsealed(map[string]string{"username": "alice", "password": "s3cret"})
	return p
}

// isManifestWrite says whether a command writes an object from a manifest.
func isManifestWrite(c cli.Rec) bool {
	joined := strings.Join(c.Args, " ")
	return c.Program == cli.KubectlApp && (strings.HasPrefix(joined, "apply --filename=") || strings.HasPrefix(joined, "create --filename=") || strings.HasPrefix(joined, "replace --filename="))
}

// credentialsUsed lists the commands that apply a manifest, log in to a
// registry, add a repository or pull a chart.
func credentialsUsed(cmds []cli.Rec) []cli.Rec {
	var used []cli.Rec
	for _, c := range cmds {
		joined := strings.Join(c.Args, " ")
		switch {
		case isManifestWrite(c) && c.InputLabel != "Secret rearm-watcher":
			used = append(used, c)
		case cli.IsWatcherPull(c):
			// The watcher's chart is pulled without credentials.
		case c.Program == cli.HelmApp && (strings.HasPrefix(joined, "registry") || strings.HasPrefix(joined, "repo") || strings.HasPrefix(joined, "pull")):
			used = append(used, c)
		}
	}
	return used
}

func refusalEvents(p *cli.PassRecorder) []cli.DeployFailure {
	var found []cli.DeployFailure
	for _, e := range p.Events() {
		if strings.Contains(e.Message, "rule CREDENTIAL_HOST.") || strings.Contains(e.Message, "rule CREDENTIAL_NO_HOST.") {
			found = append(found, e)
		}
	}
	return found
}

func checkRefusedBeforeAnything(t *testing.T, p *cli.PassRecorder) {
	t.Helper()
	checkRefusedWith(t, p, namedHostSentence)
}

// checkRefusedWith asserts that nothing of the credentials was used and that
// the one event of the refusal holds this literal sentence.
func checkRefusedWith(t *testing.T, p *cli.PassRecorder, sentence string) {
	t.Helper()
	if used := credentialsUsed(p.Full()); len(used) != 0 {
		t.Errorf("the credentials were used: %v", used)
	}
	if _, err := os.Stat("workspace/ns-a---shop"); err == nil {
		entries, _ := os.ReadDir("workspace/ns-a---shop")
		t.Errorf("the deployment's directory was made, with %d entries", len(entries))
	}
	events := refusalEvents(p)
	if len(events) != 1 || events[0].Message != sentence || events[0].Phase != cli.PhaseSecrets ||
		events[0].DeploymentName != "ns-a---shop" || events[0].FailureClass != cli.ClassUnknown {
		t.Errorf("events %+v", events)
	}
}

func TestACredentialForAnotherHostThanTheEntrysIsRefusedBeforeAnythingIsDone(t *testing.T) {
	inWorkspace(t)
	e := entry("ns-a---shop", otherAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	p := recordCreds(t, cli.ExportJSON(e), credsAnswer("CREDS", hostField("registry.example.com")))
	controller.RunPass()
	checkRefusedBeforeAnything(t, p)
}

func TestARefusedHostIsNoErrorOfThePassAndLogsOneWarning(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	e := entry("ns-a---shop", otherAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	recordCreds(t, cli.ExportJSON(e), credsAnswer("CREDS", hostField("registry.example.com")))
	controller.RunPass()
	refused, skipped := 0, 0
	for _, l := range logs.All() {
		switch l.Message {
		case "chart refused":
			refused++
			m := l.ContextMap()
			if m["key"] != "ns-a---shop" || m["rule"] != "CREDENTIAL_HOST" {
				t.Errorf("the line: %v", m)
			}
		case "Skipping deployment due to error":
			skipped++
		}
	}
	if refused != 1 || skipped != 0 {
		t.Errorf("%d refused lines, %d lines of an error of the pass", refused, skipped)
	}
}

func TestTheHostThatMatchesLetsTheCredentialsBeUsed(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	e := entry("ns-a---shop", chartAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	p := recordCreds(t, cli.ExportJSON(e), credsAnswer("CREDS", hostField("registry.example.com")))
	controller.RunPass()
	if len(refusalEvents(p)) != 0 {
		t.Errorf("refused: %+v", p.Events())
	}
	apply := cli.CmdOf(cli.KubectlApp, "create", "--filename=workspace/ns-a---shop/reposecret.yaml", "--output=jsonpath={.metadata.uid}/{.metadata.generation}")
	applied := 0
	for _, c := range credentialsUsed(p.Commands()) {
		if strings.Join(c.Args, " ") == strings.Join(apply.Args, " ") {
			applied++
		}
	}
	if applied != 1 {
		t.Errorf("the repository Secret was applied %d times: %v", applied, p.Commands())
	}
	if got := summaryCount(t, logs); got != 0 {
		t.Errorf("credentialsWithoutNamedHost %d", got)
	}
}

// summaryCount is the field credentialsWithoutNamedHost of the one line
// export checked of the pass.
func summaryCount(t *testing.T, logs *observer.ObservedLogs) int64 {
	t.Helper()
	var found []int64
	for _, l := range logs.All() {
		if l.Message == "export checked" {
			n, ok := l.ContextMap()["credentialsWithoutNamedHost"].(int64)
			if !ok {
				t.Fatalf("the summary has no count: %v", l.ContextMap())
			}
			found = append(found, n)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d summary lines", len(found))
	}
	return found[0]
}

func TestAnAnswerWithoutTheHostKeyWorksAsBeforeAndIsCounted(t *testing.T) {
	for name, answer := range map[string]string{
		"no field": credsAnswer("CREDS", ""),
	} {
		t.Run(name, func(t *testing.T) {
			inWorkspace(t)
			logs := cli.ObserveLog(t)
			e := entry("ns-a---shop", chartAddress)
			e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
			p := recordCreds(t, cli.ExportJSON(e), answer)
			controller.RunPass()
			if len(refusalEvents(p)) != 0 || !exists(t, "workspace/ns-a---shop/reposecret.yaml") {
				t.Errorf("not as before: %+v", p.Events())
			}
			login := cli.CmdOf(cli.HelmApp, "registry", "login", "--username=alice", "--password-stdin", "--", "registry.example.com")
			loggedIn := false
			for _, c := range p.Full() {
				if c.Program == login.Program && strings.Join(c.Args, " ") == strings.Join(login.Args, " ") {
					loggedIn = true
				}
			}
			if !loggedIn {
				t.Error("no login")
			}
			if got := summaryCount(t, logs); got != 1 {
				t.Errorf("credentialsWithoutNamedHost %d", got)
			}
		})
	}
}

func TestANamedHostThatIsMalformedIsRefusedAndNeverReadAsNotNamed(t *testing.T) {
	for _, named := range []string{"registry.example.com/x", "oci://registry.example.com", "registry.example.com ", "registry example.com", "Registry.Example.com", "registry.example.com:", "registry.example.com:123456", " "} {
		t.Run(named, func(t *testing.T) {
			inWorkspace(t)
			e := entry("ns-a---shop", chartAddress)
			e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
			p := recordCreds(t, cli.ExportJSON(e), credsAnswer("CREDS", hostField(named)))
			controller.RunPass()
			checkRefusedBeforeAnything(t, p)
		})
	}
}

func TestAnEcrDeploymentForAnotherHostDoesNotUseTheAwsKeys(t *testing.T) {
	inWorkspace(t)
	seen := ecrService(t, "TOKEN-NEVER-ASKED-1")
	e := cli.GoldenEntry()
	// Another ECR registry: were the keys used, the request would be made.
	e.Address = "999999999999.dkr.ecr.us-east-2.amazonaws.com/charts/shop"
	// The cluster would give the keys back, as for a chart that is not refused.
	w := ecrWorld(cli.ExportJSON(e))
	answer := credsAnswer("ECR", hostField(passEcrHost))
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.RearmCliApp) && strings.HasPrefix(strings.Join(args, " "), "devops delsecrets") {
			return answer, false
		}
		return w(program, args)
	})
	controller.RunPass()
	if len(*seen) != 0 {
		t.Errorf("%d requests to the registry service", len(*seen))
	}
	checkRefusedBeforeAnything(t, p)
}

func TestAnEcrDeploymentForTheNamedHostStillAsksForTheToken(t *testing.T) {
	inWorkspace(t)
	seen := ecrService(t, "TOKEN-FROM-SERVER-3")
	e := cli.GoldenEntry()
	e.Address = passEcrHost + "/charts/shop"
	w := ecrWorld(cli.ExportJSON(e))
	answer := credsAnswer("ECR", hostField(passEcrHost))
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.RearmCliApp) && strings.HasPrefix(strings.Join(args, " "), "devops delsecrets") {
			return answer, false
		}
		return w(program, args)
	})
	controller.RunPass()
	if len(*seen) != 1 || len(refusalEvents(p)) != 0 {
		t.Errorf("%d requests to the registry service, events %+v", len(*seen), p.Events())
	}
}

func TestInAnArgoModeAHostThatDiffersWritesNoRepositorySecretAndNoApplication(t *testing.T) {
	inWorkspace(t)
	cli.WithArgo(t)
	e := entry("ns-a---shop", otherAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	p := recordCreds(t, cli.ExportJSON(e), credsAnswer("CREDS", hostField("registry.example.com")))
	controller.RunPass()
	checkRefusedBeforeAnything(t, p)
	for _, c := range p.Full() {
		if isManifestWrite(c) && c.InputLabel != "Secret rearm-watcher" {
			t.Errorf("a manifest was applied: %v", c)
		}
	}
}

func TestAnAnswerWithNoCredentialsIsNotRefusedWhateverHostItNames(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	e := entry("ns-a---shop", chartAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	p := recordCreds(t, cli.ExportJSON(e), `{"deliverableDownloadSecrets":{"type":"NOCREDS","registryHost":"elsewhere.example.net"}}`)
	controller.RunPass()
	if len(refusalEvents(p)) != 0 || !exists(t, "workspace/ns-a---shop/reposecret.yaml") {
		t.Errorf("refused: %+v", p.Events())
	}
	// Nothing to protect: not counted as credentials without a named host either.
	if got := summaryCount(t, logs); got != 0 {
		t.Errorf("credentialsWithoutNamedHost %d", got)
	}
}

// The whole report and the whole line of a refused chart, and nothing of the
// pass goes on for it: no release data is streamed as after a deployment.
func TestARefusedHostIsReportedAndLoggedInFullAndDeploysNothing(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	e := entry("ns-a---shop", otherAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	p := recordCreds(t, cli.ExportJSON(e), credsAnswer("CREDS", hostField("registry.example.com")))
	controller.RunPass()

	want := cli.DeployFailure{DeploymentName: "ns-a---shop", Namespace: "ns-a", Phase: cli.PhaseSecrets,
		FailureClass: cli.ClassUnknown, Message: namedHostSentence}
	if got := p.Events(); len(got) != 1 || got[0] != want {
		t.Errorf("events %+v", got)
	}
	lines := logs.FilterMessage("chart refused").All()
	if len(lines) != 1 {
		t.Fatalf("%d lines", len(lines))
	}
	wantLine := map[string]any{"key": "ns-a---shop", "namespace": "ns-a", "rule": "CREDENTIAL_HOST"}
	if lines[0].Level != zapcore.WarnLevel || !reflect.DeepEqual(lines[0].ContextMap(), wantLine) {
		t.Errorf("%s %v", lines[0].Level, lines[0].ContextMap())
	}
	for _, c := range p.Full() {
		if c.Program == cli.RearmCliApp && strings.HasPrefix(strings.Join(c.Args, " "), "devops instdata") {
			t.Errorf("release data was streamed: %v", c)
		}
	}
}

// The count of answers without a named host is of one pass, and the summary
// line is written again when that count alone changes.
func TestTheCountOfAnswersWithoutAHostIsOfOnePass(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	cli.ResetExportSummary()
	e := entry("ns-a---shop", chartAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	answer := credsAnswer("CREDS", "")
	cli.RecordPass(t, func(program string, args []string) (string, bool) {
		return credsWorld(cli.ExportJSON(e), answer)(program, args)
	})
	counts := func() []int64 {
		var found []int64
		for _, l := range logs.FilterMessage("export checked").All() {
			n, _ := l.ContextMap()["credentialsWithoutNamedHost"].(int64)
			found = append(found, n)
		}
		return found
	}
	controller.RunPass()
	controller.RunPass()
	if got := counts(); !reflect.DeepEqual(got, []int64{1}) {
		t.Fatalf("after two passes with the same answer the summaries count %v", got)
	}
	answer = credsAnswer("CREDS", hostField("registry.example.com"))
	controller.RunPass()
	if got := counts(); !reflect.DeepEqual(got, []int64{1, 0}) {
		t.Errorf("after the hub names the host the summaries count %v", got)
	}
}

// A refusal of the host is no error of the pass: the obsolete deployment is
// still uninstalled, and the refused one keeps its directory and its record and
// gets no command.
func TestARefusedHostLeavesTheDeploymentAndTheCleanupRuns(t *testing.T) {
	cleanupWorld(t)
	record, err := os.ReadFile("workspace/ns-a---shop/recorded-deployed-data.json")
	if err != nil {
		t.Fatal(err)
	}
	e := entry("ns-a---shop", otherAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	p := recordCreds(t, cli.ExportJSON(e), credsAnswer("CREDS", hostField("registry.example.com")))
	controller.RunPass()
	if !holds(p.Commands(), uninstallGone) {
		t.Errorf("ns-a---gone was not uninstalled: %v", p.Commands())
	}
	if got, err := os.ReadFile("workspace/ns-a---shop/recorded-deployed-data.json"); err != nil || string(got) != string(record) {
		t.Errorf("the refused deployment's record changed: %q %v", got, err)
	}
	for _, c := range p.Full() {
		if c.Program == cli.HelmApp && strings.Contains(strings.Join(c.Args, " "), "shop") {
			t.Errorf("a helm command for the refused deployment: %v", c)
		}
	}
}

// credsWorldByDigest answers the hub with the delsecrets of the digest the
// command names (--deldigest), each digest its own answer.
func credsWorldByDigest(export string, answers map[string]string) func(program string, args []string) (string, bool) {
	rest := credsWorld(export, "")
	return func(program string, args []string) (string, bool) {
		joined := strings.Join(args, " ")
		if program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops delsecrets") {
			for digest, answer := range answers {
				if strings.Contains(joined, "--deldigest="+digest) {
					return answer, false
				}
			}
		}
		return rest(program, args)
	}
}

// noHostEvents are the events of the rule CREDENTIAL_NO_HOST.
func noHostEvents(p *cli.PassRecorder) []cli.DeployFailure {
	var found []cli.DeployFailure
	for _, e := range p.Events() {
		if strings.Contains(e.Message, "rule CREDENTIAL_NO_HOST.") {
			found = append(found, e)
		}
	}
	return found
}

// T-5800: the hub answers credentials and knows the field but names no host.
func TestAnAnswerWithCredentialsAndANullHostIsRefusedBeforeAnythingIsDone(t *testing.T) {
	inWorkspace(t)
	logs := cli.ObserveLog(t)
	e := entry("ns-a---shop", chartAddress)
	e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
	p := recordCreds(t, cli.ExportJSON(e), credsAnswer("CREDS", nullHost))
	controller.RunPass()
	checkRefusedWith(t, p, noHostSentence)
	lines := logs.FilterMessage("chart refused").All()
	wantLine := map[string]any{"key": "ns-a---shop", "namespace": "ns-a", "rule": "CREDENTIAL_NO_HOST"}
	if len(lines) != 1 || lines[0].Level != zapcore.WarnLevel || !reflect.DeepEqual(lines[0].ContextMap(), wantLine) {
		t.Errorf("lines %v", lines)
	}
	for _, l := range logs.FilterMessage("Skipping deployment due to error").All() {
		t.Errorf("an error of the pass: %v", l)
	}
	if got := summaryCount(t, logs); got != 0 {
		t.Errorf("credentialsWithoutNamedHost %d, a null is refused and not counted", got)
	}
	// The control: the same fixture without the key runs the credential steps.
	inWorkspace(t)
	control := recordCreds(t, cli.ExportJSON(e), credsAnswer("CREDS", ""))
	controller.RunPass()
	if len(credentialsUsed(control.Full())) == 0 || len(refusalEvents(control)) != 0 {
		t.Errorf("the control did not run the credential steps: %+v", control.Events())
	}
}

// T-5801: the AWS keys are not used for a null name either.
func TestAnEcrAnswerWithANullHostDoesNotUseTheAwsKeys(t *testing.T) {
	inWorkspace(t)
	seen := ecrService(t, "TOKEN-NEVER-ASKED-2")
	e := cli.GoldenEntry()
	e.Address = "999999999999.dkr.ecr.us-east-2.amazonaws.com/charts/shop"
	w := ecrWorld(cli.ExportJSON(e))
	answer := credsAnswer("ECR", nullHost)
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.RearmCliApp) && strings.HasPrefix(strings.Join(args, " "), "devops delsecrets") {
			return answer, false
		}
		return w(program, args)
	})
	controller.RunPass()
	if len(*seen) != 0 {
		t.Errorf("%d requests to the registry service", len(*seen))
	}
	checkRefusedWith(t, p, noHostSentence)
}

// T-5802: a key that is there is never "not named": the empty text and a JSON
// value that is no text are refused as a malformed name.
func TestAnEmptyOrNonTextHostIsRefusedAndNeverReadAsNotNamed(t *testing.T) {
	for name, c := range map[string]struct{ typ, field string }{
		"creds empty text": {"CREDS", hostField("")},
		"ecr empty text":   {"ECR", hostField("")},
		"creds number":     {"CREDS", `,"registryHost":5000`},
	} {
		t.Run(name, func(t *testing.T) {
			inWorkspace(t)
			logs := cli.ObserveLog(t)
			var p *cli.PassRecorder
			if c.typ == "ECR" {
				seen := ecrService(t, "TOKEN-NEVER-ASKED-3")
				e := cli.GoldenEntry()
				e.Address = "999999999999.dkr.ecr.us-east-2.amazonaws.com/charts/shop"
				w := ecrWorld(cli.ExportJSON(e))
				answer := credsAnswer("ECR", c.field)
				p = cli.RecordPass(t, func(program string, args []string) (string, bool) {
					if program == string(cli.RearmCliApp) && strings.HasPrefix(strings.Join(args, " "), "devops delsecrets") {
						return answer, false
					}
					return w(program, args)
				})
				controller.RunPass()
				if len(*seen) != 0 {
					t.Errorf("%d requests to the registry service", len(*seen))
				}
			} else {
				e := entry("ns-a---shop", chartAddress)
				e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
				p = recordCreds(t, cli.ExportJSON(e), credsAnswer(c.typ, c.field))
				controller.RunPass()
			}
			checkRefusedBeforeAnything(t, p)
			if got := summaryCount(t, logs); got != 0 {
				t.Errorf("credentialsWithoutNamedHost %d", got)
			}
			for _, l := range logs.FilterMessage("Skipping deployment due to error").All() {
				t.Errorf("an error of the pass: %v", l)
			}
		})
	}
}

// T-5803: the type is looked at before the key. The hub answers NOCREDS with a
// null name for every chart without credentials.
func TestAnAnswerWithoutCredentialsIsNotRefusedForANullHost(t *testing.T) {
	for name, answer := range map[string]string{
		"null":       `{"deliverableDownloadSecrets":{"type":"NOCREDS","registryHost":null}}`,
		"empty text": `{"deliverableDownloadSecrets":{"type":"NOCREDS","registryHost":""}}`,
	} {
		t.Run(name, func(t *testing.T) {
			inWorkspace(t)
			logs := cli.ObserveLog(t)
			e := entry("ns-a---shop", chartAddress)
			e.HashAlg, e.Hash = "SHA-256", cli.GoodShopSha256
			p := recordCreds(t, cli.ExportJSON(e), answer)
			controller.RunPass()
			if len(refusalEvents(p)) != 0 || len(logs.FilterMessage("chart refused").All()) != 0 {
				t.Errorf("refused: %+v", p.Events())
			}
			pulled, upgraded := false, false
			for _, c := range p.Full() {
				joined := strings.Join(c.Args, " ")
				if c.Program == cli.HelmApp && strings.HasPrefix(joined, "pull") {
					pulled = true
				}
				if c.Program == cli.HelmApp && strings.HasPrefix(joined, "upgrade") {
					upgraded = true
				}
			}
			if !pulled || !upgraded {
				t.Errorf("pulled %v, upgraded %v: %v", pulled, upgraded, p.Commands())
			}
			if got := summaryCount(t, logs); got != 0 {
				t.Errorf("credentialsWithoutNamedHost %d", got)
			}
		})
	}
}

// T-5805: one entry refused for a null name does not stop the other entry or
// the cleanup, and its directory is left byte for byte.
func TestARefusedNullHostLeavesTheOtherDeploymentsAndTheCleanupRunning(t *testing.T) {
	cleanupWorld(t)
	installed(t, "ns-a---ok", "ok", "1.2.3")
	logs := cli.ObserveLog(t)
	before := snapshotDirectory(t, "workspace/ns-a---shop")
	a := entry("ns-a---shop", chartAddress)
	a.HashAlg, a.Hash = "SHA-256", cli.GoodShopSha256
	a.Version = "1.2.4"
	b := entry("ns-a---ok", "registry.example.com/charts/ok")
	b.HashAlg, b.Hash = "SHA-256", cli.DigestOfGoodChart("ok")
	p := cli.RecordPass(t, credsWorldByDigest(cli.ExportJSON(a, b), map[string]string{
		"sha256:" + cli.GoodShopSha256:          credsAnswer("CREDS", nullHost),
		"sha256:" + cli.DigestOfGoodChart("ok"): credsAnswer("CREDS", hostField("registry.example.com")),
	}))
	controller.RunPass()
	if got := noHostEvents(p); len(got) != 1 || got[0].DeploymentName != "ns-a---shop" || got[0].Message != noHostSentence {
		t.Errorf("events %+v", p.Events())
	}
	for _, c := range p.Full() {
		if c.Program == cli.HelmApp && strings.Contains(strings.Join(c.Args, " "), "workspace/ns-a---shop") {
			t.Errorf("a helm command for the refused entry: %v", c)
		}
	}
	if !reflect.DeepEqual(snapshotDirectory(t, "workspace/ns-a---shop"), before) {
		t.Error("the directory of the refused entry changed")
	}
	upgradedB := false
	for _, c := range p.Full() {
		if c.Program == cli.HelmApp && strings.HasPrefix(strings.Join(c.Args, " "), "upgrade") && strings.Contains(strings.Join(c.Args, " "), "workspace/ns-a---ok/") {
			upgradedB = true
		}
	}
	if !upgradedB {
		t.Errorf("the other entry was not upgraded: %v", p.Commands())
	}
	if !holds(p.Commands(), uninstallGone) || exists(t, "workspace/ns-a---gone") {
		t.Errorf("ns-a---gone was not uninstalled: %v", p.Commands())
	}
	for _, l := range logs.All() {
		if strings.Contains(l.Message, "cleanup") && strings.Contains(strings.ToLower(l.Message), "held") {
			t.Errorf("a held cleanup: %v", l.Message)
		}
		if l.Message == "Skipping deployment due to error" {
			t.Errorf("an error of the pass: %v", l)
		}
	}
}

// snapshotDirectory is every file under dir with its bytes.
func snapshotDirectory(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, readErr := os.ReadFile(path)
		files[path] = string(data)
		return readErr
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
