package cli

// Round 5 pin of the TPF-363 mutation hop, for the builder (run.go): the label
// of a secret input decides whether a command has one. build() refuses an
// input together with a secret input by the label, and the runner and display()
// read the same label, so a secret handed in with no label is not an input
// of the command: the plain input is the one the program reads.

import "testing"

func TestTheLabelDecidesWhetherACommandHasASecretInput(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	p, _ := helperProgram(t, "stdin")
	for _, secretFirst := range []bool{false, true} {
		b := newCommand(p)
		if secretFirst {
			b.secretInput(NewSecret("MARKER-LABEL-01"), "")
		}
		b.input([]byte("plain-data"))
		if !secretFirst {
			b.secretInput(NewSecret("MARKER-LABEL-01"), "")
		}
		c := b.build()
		if c.buildErr != nil {
			t.Fatalf("secret first %v: an input and a secret with no label was refused: %v", secretFirst, c.buildErr)
		}
		if got := c.display(); got != string(p) {
			t.Fatalf("secret first %v: display names an input that is not there: %q", secretFirst, got)
		}
		res, err := run(c)
		if err != nil || res.Stdout != "plain-data" {
			t.Fatalf("secret first %v: err %v, the program read %q, want the plain input", secretFirst, err, res.Stdout)
		}
	}
}
