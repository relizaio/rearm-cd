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
package cli

// Rules of the sealing certificate check that need more than one step to
// see: the output rule runs on the hub's answer before the bound, the due
// check records the time the pass gives, a repeated failed fetch is a Debug
// line, and a changed answer warns again whatever its length. They use the
// rig of sealcert_test.go.

import (
	"strings"
	"testing"
	"time"

	"go.uber.org/zap/zapcore"
)

func TestASecretThatCrossesTheBoundOfTheAnswerIsMaskedWhole(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	maskInLogsAlways("registered-value-0123456789")
	cases := map[string]struct {
		in, want string
	}{
		"a URL with a password": {
			in:   strings.Repeat("a", 280) + " https://deploy:hunter2hunter2@git.example.com/x end",
			want: strings.Repeat("a", 280) + " [REDACTED]git.examp",
		},
		"a private key block": {
			in:   strings.Repeat("a", 260) + " -----BEGIN PRIVATE KEY-----MIIEvQIBADANBgkqhkiG9w0BAQEFAASC-----END PRIVATE KEY----- end",
			want: strings.Repeat("a", 260) + " [REDACTED] end",
		},
		"a registered value": {
			in:   strings.Repeat("a", 285) + " registered-value-0123456789 end",
			want: strings.Repeat("a", 285) + " [REDACTED] end",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := certAnswer(runResult{Stderr: c.in}); got != c.want {
				t.Fatalf("answer ends %q, want %q", got[250:], c.want[250:])
			}
		})
	}
}

func TestTheDueCheckRecordsTheTimeThePassGives(t *testing.T) {
	g := newCertRig(t)
	g.sealOut, g.cli = "PEM-A", ok("true")
	at := time.Unix(1000, 0)
	for pass, step := range []time.Duration{0, 9*time.Minute + 59*time.Second, 10 * time.Minute, 19*time.Minute + 59*time.Second, 20 * time.Minute} {
		CheckSealingCertificateIfDue(at.Add(step))
		if got, want := len(g.r.cmds), 2*(1+pass/2); got != want {
			t.Fatalf("pass %d at +%v: %d commands, want %d", pass, step, got, want)
		}
	}
	if SealingCertificateDue(at.Add(29*time.Minute + 59*time.Second)) {
		t.Fatal("due before ten minutes after the check at +20m")
	}
	if !SealingCertificateDue(at.Add(30 * time.Minute)) {
		t.Fatal("not due ten minutes after the check at +20m")
	}
}

func TestARepeatedFailedFetchIsADebugLine(t *testing.T) {
	g := newCertRig(t)
	g.sealErr = true
	for i := 0; i < 3; i++ {
		CheckSealingCertificate(t0.Add(time.Duration(i) * certCheckEvery))
	}
	counts := map[zapcore.Level]int{}
	for _, e := range g.logs.All() {
		counts[e.Level]++
		if e.Message != msgNotFetched {
			t.Fatalf("line %q", e.Message)
		}
	}
	if want := map[zapcore.Level]int{zapcore.WarnLevel: 1, zapcore.DebugLevel: 2}; len(counts) != 2 || counts[zapcore.WarnLevel] != want[zapcore.WarnLevel] || counts[zapcore.DebugLevel] != want[zapcore.DebugLevel] {
		t.Fatalf("lines by level %v, want %v", counts, want)
	}
}

func TestAShortAnswerThatChangesIsWarnedAgain(t *testing.T) {
	g := newCertRig(t)
	g.sealOut = "PEM-B"
	for i, answer := range []string{"Error: first", "Error: second", "Error: second", "no"} {
		g.cli = fails("", answer)
		CheckSealingCertificate(t0.Add(time.Duration(i) * certCheckEvery))
	}
	warned := linesOf(g.logs, zapcore.WarnLevel, msgRefused)
	var answers []string
	for _, e := range warned {
		answers = append(answers, logField(e, "answer"))
	}
	if strings.Join(answers, "|") != "Error: first|Error: second|no" {
		t.Fatalf("warned answers %q", answers)
	}
	if n := len(linesOf(g.logs, zapcore.DebugLevel, msgRefused)); n != 1 {
		t.Fatalf("%d debug lines, want 1", n)
	}
}
