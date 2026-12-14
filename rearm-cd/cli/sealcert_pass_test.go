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

// The sealing certificate check at the head of a whole pass: a pass where a
// check is due begins with it, a pass right after does not check, and a
// failed fetch there does not end the pass.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

func withSealingCertificate(w world, sealOut string, sealFails bool) func(string, []string) (string, bool) {
	return func(program string, args []string) (string, bool) {
		joined := strings.Join(args, " ")
		switch {
		case program == string(cli.KubesealApp):
			return sealOut, sealFails
		case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops setsecretcert"):
			return "true", false
		}
		return w.answer(program, args)
	}
}

// certCommands counts the commands of a check: kubeseal and setsecretcert.
func certCommands(cmds []cli.Rec) int {
	n := 0
	for _, c := range cmds {
		if c.Program == cli.KubesealApp || (c.Program == cli.RearmCliApp && len(c.Args) > 1 && c.Args[1] == "setsecretcert") {
			n++
		}
	}
	return n
}

func TestAPassWithACheckDueBeginsWithItAndThePassRightAfterDoesNotCheck(t *testing.T) {
	inWorkspace(t)
	w := world{export: cli.ExportJSON(), namespaces: agentNs}
	p := cli.RecordPass(t, withSealingCertificate(w, "PEM-A", false))
	cli.ForgetSealingCertificateChecks(t)
	controller.RunPass()
	got := p.Commands()
	want := []cli.Rec{
		cli.CmdOf(cli.KubesealApp, "--fetch-cert"),
		cli.CmdOf(cli.RearmCliApp, "devops", "setsecretcert", "--cert=UEVNLUE="),
		cli.CmdOf(cli.RearmCliApp, "devops", "exportinst"),
	}
	if len(got) < len(want) || !reflect.DeepEqual(got[:len(want)], want) {
		t.Fatalf("the pass begins with %v", got)
	}
	if n := certCommands(got[2:]); n != 0 {
		t.Fatalf("%d more check commands in the pass: %v", n, got)
	}
	p.Reset()
	controller.RunPass()
	if n := certCommands(p.Commands()); n != 0 {
		t.Fatalf("the next pass checked again: %v", p.Commands())
	}
}

func TestAFailedFetchAtTheHeadOfAPassDoesNotEndThePass(t *testing.T) {
	inWorkspace(t)
	w := world{export: cli.ExportJSON(), namespaces: agentNs}
	p := cli.RecordPass(t, withSealingCertificate(w, "", true))
	cli.ForgetSealingCertificateChecks(t)
	controller.RunPass()
	got := p.Commands()
	want := []cli.Rec{
		cli.CmdOf(cli.KubesealApp, "--fetch-cert"),
		cli.CmdOf(cli.RearmCliApp, "devops", "exportinst"),
	}
	if len(got) < len(want) || !reflect.DeepEqual(got[:len(want)], want) {
		t.Fatalf("the pass begins with %v", got)
	}
}
