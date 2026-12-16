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

// The start of the agent, run through controller.Loop with the recording
// runner: a fetch that fails stops the agent after the first check, a refusal
// or a confirmation goes on to the first pass, which does not check again.
// The first pass is stopped at its first export read by a panic of the fake
// runner.

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const firstPassReached = "the first pass read the export"

// runStart runs controller.Loop until it stops: at a stop at start (rig X),
// by a panic out of Loop, or at the first export read. It returns how it
// stopped and the commands made.
func runStart(t *testing.T, answer func(program string, args []string) (string, bool)) (string, []cli.Rec) {
	t.Helper()
	return runStartMode(t, answer, false)
}

// runStartMode is runStart with DRY_RUN set or not. Loop runs on a goroutine
// of its own: a pass catches a panic (TPF-373), so the first export read ends
// that goroutine with runtime.Goexit instead, which no recover stops. A stop
// at start is returned as "exit <codes>: <reasons>".
func runStartMode(t *testing.T, answer func(program string, args []string) (string, bool), dry bool) (string, []cli.Rec) {
	t.Helper()
	inWorkspace(t)
	cli.DryRun = dry
	t.Setenv("BACKUP_ENABLED", "false")
	logs := cli.ObserveLog(t)
	x := cli.RecordStops(t)
	reached := false
	p := cli.RecordPass(t, func(program string, args []string) (string, bool) {
		if program == string(cli.RearmCliApp) && len(args) > 1 && args[1] == "exportinst" {
			reached = true
			runtime.Goexit()
		}
		return answer(program, args)
	})
	cli.ForgetSealingCertificateChecks(t)
	done := make(chan string)
	go func() {
		stopped := ""
		defer func() {
			if v := recover(); v != nil {
				if cli.IsStop(v) {
					stopped = fmt.Sprintf("exit %v: %s", x.Codes(), strings.Join(cli.StopReasons(logs), " | "))
				} else {
					stopped = fmt.Sprint(v)
				}
			} else if reached {
				stopped = firstPassReached
			}
			done <- stopped
		}()
		controller.Loop()
	}()
	stopped := <-done
	if stopped == firstPassReached {
		// Loop started the backup scheduler before the first pass; wait for
		// it to finish so that it touches nothing of the next test.
		deadline := time.Now().Add(10 * time.Second)
		for len(logs.FilterMessage("Backup is disabled").All()) == 0 {
			if time.Now().After(deadline) {
				t.Fatal("the backup scheduler did not report that backup is disabled")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	return stopped, p.Commands()
}

func refusingHub(w world) func(string, []string) (string, bool) {
	return func(program string, args []string) (string, bool) {
		switch {
		case program == string(cli.KubesealApp):
			return "PEM-A", false
		case program == string(cli.RearmCliApp) && strings.HasPrefix(strings.Join(args, " "), "devops setsecretcert"):
			return "Error: A different sealed secrets certificate is stored for this instance.", true
		}
		return w.answer(program, args)
	}
}

// T-4237 (TPF-373): the start with a certificate fetch that answers nothing
// is a stop at start through the one door: exit 1 once, the reason begins
// "the sealed-secrets controller was not found", and one fetch (the loop
// that fetched again is gone).
func TestTheStartWithNoControllerStopsTheAgentAfterTheFirstCheck(t *testing.T) {
	w := world{export: cli.ExportJSON(), namespaces: agentNs}
	stopped, cmds := runStart(t, withSealingCertificate(w, "", true))
	if stopped != "exit [1]: the sealed-secrets controller was not found; install it and rearm-cd starts again" {
		t.Fatalf("the start did not stop for a missing controller: stopped by %q after %v", stopped, cmds)
	}
	if want := []cli.Rec{cli.CmdOf(cli.KubesealApp, "--fetch-cert")}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("the start made %v, want %v", cmds, want)
	}
}

func TestTheStartGoesOnToTheFirstPassAfterOneCheck(t *testing.T) {
	cases := map[string]func(world) func(string, []string) (string, bool){
		"the hub refuses": refusingHub,
		"the hub confirms": func(w world) func(string, []string) (string, bool) {
			return withSealingCertificate(w, "PEM-A", false)
		},
	}
	for name, hub := range cases {
		t.Run(name, func(t *testing.T) {
			w := world{export: cli.ExportJSON(), namespaces: agentNs}
			stopped, cmds := runStart(t, hub(w))
			if stopped != firstPassReached {
				t.Fatalf("the start did not reach the first pass: stopped by %q after %v", stopped, cmds)
			}
			want := []cli.Rec{
				cli.CmdOf(cli.KubesealApp, "--fetch-cert"),
				cli.CmdOf(cli.RearmCliApp, "devops", "setsecretcert", "--cert=UEVNLUE="),
				cli.CmdOf(cli.RearmCliApp, "devops", "exportinst"),
			}
			if !reflect.DeepEqual(cmds, want) {
				t.Fatalf("the start made %v, want %v", cmds, want)
			}
		})
	}
}
