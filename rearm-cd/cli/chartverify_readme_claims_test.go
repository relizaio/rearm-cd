package cli

import (
	"fmt"
	"strings"
	"testing"
)

// TestTheReadmeStatesWhatTheAgentVerifiesAndWhatItDoesNot holds the sentences of the README on the
// digest check that an operator acts on (item T-1 of the mutant tester's run 1 of TPF-367). Each is
// looked for whole, and the numbers that the code has are taken from the code.
func TestTheReadmeStatesWhatTheAgentVerifiesAndWhatItDoesNot(t *testing.T) {
	readme := readmeOrSkip(t)
	sha256Len, sha384Len, sha512Len := usableLengths["sha256"], usableLengths["sha384"], usableLengths["sha512"]
	for name, want := range map[string]string{
		"the weak algorithms":                 "`md5` and `sha1` are never used.",
		"the digests that are kept":           fmt.Sprintf("Further hashes of the component that pass this rule are kept too, in their order, at most %d; the first is the one", maxDigests),
		"the lengths of a usable digest":      fmt.Sprintf("is the SHA-256 (%d hexadecimal characters), SHA-384 (%d) or SHA-512 (%d) of the file", sha256Len, sha384Len, sha512Len),
		"the letter case":                     "letters are compared without regard to case.",
		"the digest of helm push":             "It is **not** the digest `helm push` prints, which belongs to the registry's manifest.",
		"the pull of Argo CD":                 "Argo CD then pulls the chart itself, by version; the agent does not compare that pull with the digest.",
		"a refusal and the pass":              "The refusal is not an error of the pass.",
		"the lengths in the rule table":       fmt.Sprintf("at least one is usable: `sha256` with %d, `sha384` with %d or `sha512` with %d hexadecimal characters.", sha256Len, sha384Len, sha512Len),
		"the two counts":                      "`withoutDigest` (charts refused with `CHART_NO_DIGEST`) and `digestMismatch` (charts refused with `CHART_DIGEST`).",
		"when the stored archive is compared": "The stored archive of a deployment is compared on every pass in which the recorded version is the planned one, before anything else of the chart is used;",
		"the Application of a refused chart":  "and it does not create or change the Application of a refused chart.",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("%s: the README does not say %q", name, want)
		}
	}
}
