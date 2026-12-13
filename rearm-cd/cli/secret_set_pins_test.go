package cli

// Round 5 pins of the TPF-363 mutation hop, for the two sets of masked texts
// (secret.go): what a reset of the pass set lets go of, and that the forms are
// built once and kept until a text is added.

import "testing"

// A reset of the pass set lets go of the texts of the pass: none of them stays
// held in the memory behind the slice, where a secret of a finished pass would
// outlive its pass.
func TestAResetOfThePassSetLetsGoOfEveryTextOfThePass(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	for _, text := range []string{"pass-one-secret-01", "pass-two-secret-02", "pass-three-secret-03"} {
		registerPassText(text)
	}
	if len(passTexts) != 3 {
		t.Fatalf("the pass set holds %d texts, want 3", len(passTexts))
	}
	ResetPassSecrets()
	if len(passTexts) != 0 {
		t.Fatalf("the pass set holds %d texts after the reset", len(passTexts))
	}
	for i, held := range passTexts[:cap(passTexts)] {
		if held != "" {
			t.Fatalf("the memory behind the pass set still holds a text of the finished pass at %d (%d bytes)", i, len(held))
		}
	}
}

// The forms are built when a text is added and kept: two reads with no text
// added in between give the same list, not a rebuilt one, and a text added
// gives a new list that is kept in its turn.
func TestTheFormsAreBuiltOnceAndKeptUntilATextIsAdded(t *testing.T) {
	t.Cleanup(clearSecretSetsForTest)
	clearSecretSetsForTest()
	registerStandingText("standing-secret-01")
	first, second := currentForms(), currentForms()
	if len(first) == 0 || &first[0] != &second[0] {
		t.Fatalf("two reads of %d forms gave two lists", len(first))
	}
	registerPassText("pass-secret-0002")
	third, fourth := currentForms(), currentForms()
	if len(third) <= len(first) {
		t.Fatalf("a text added gave %d forms after %d", len(third), len(first))
	}
	if &third[0] != &fourth[0] {
		t.Fatalf("two reads of %d forms after a text was added gave two lists", len(third))
	}
}
