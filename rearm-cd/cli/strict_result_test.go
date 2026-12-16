package cli

// TPF-383 (child 1), mutation round: the reading of a result, the failure
// lines a refusal reports, the bounded program output of a check that could not
// run, and the failure each kind of CheckError builds. Pure functions, no rig.

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// paddedTo is the text padded with blanks to exactly n bytes.
func paddedTo(text string, n int) string { return text + strings.Repeat(" ", n-len(text)) }

func TestAResultOfExactlyTheBoundIsReadAndOneByteMoreIsNot(t *testing.T) {
	if r, ok := parseCheckResult([]byte(paddedTo(checkPassText, 1048576))); !ok || !r.isPass() {
		t.Errorf("a result of %d bytes: %v %v", maxCheckResultBytes, r, ok)
	}
	if r, ok := parseCheckResult([]byte(paddedTo(checkPassText, 1048577))); ok || !reflect.DeepEqual(r, checkResult{}) {
		t.Errorf("a result of %d bytes: %v %v", maxCheckResultBytes+1, r, ok)
	}
}

func TestATextThatIsNoResultGivesNoResultAndTheEmptyValue(t *testing.T) {
	mistyped := strings.Replace(checkPassText, `"documents":2`, `"documents":"two"`, 1)
	for name, text := range map[string]string{
		"a field of the wrong type": mistyped,
		"a second object":           checkPassText + `{}`,
		"a second text":             checkPassText + ` x`,
		"the wrong kind":            resultText(func(m map[string]any) { m["kind"] = "OTHER" }),
		"the wrong format version":  resultText(func(m map[string]any) { m["formatVersion"] = 2 }),
		"an array":                  "[" + checkPassText + "]",
		"null":                      "null",
		"a number":                  "1",
		"a string":                  `"x"`,
		"an unfinished object":      checkPassText[:len(checkPassText)-1],
	} {
		t.Run(name, func(t *testing.T) {
			r, ok := parseCheckResult([]byte(text))
			if ok || !reflect.DeepEqual(r, checkResult{}) || judge(r, ok) != noResult {
				t.Errorf("%v %v", r, ok)
			}
		})
	}
}

// writeValuesOfOwnChart makes the deployment directory of a chart whose
// values.yaml is the text, and gives the directory.
func writeValuesOfOwnChart(t *testing.T, values string) string {
	t.Helper()
	t.Chdir(t.TempDir())
	group := "workspace/own/"
	if err := os.MkdirAll(group+"rearm-cd", 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, group+"rearm-cd/values.yaml", values)
	return group
}

func TestTheValuesFileOfTheOwnChartIsReadUpToTheLimitAndNotBeyond(t *testing.T) {
	line := "strictImages: false\n"
	for _, c := range []struct {
		name string
		size int
		want bool
	}{{"the limit", 1048576, true}, {"one byte more", 1048577, false}} {
		t.Run(c.name, func(t *testing.T) {
			group := writeValuesOfOwnChart(t, line+strings.Repeat("#", c.size-len(line)))
			if got := chartDeclaresStrictImages(group, "rearm-cd"); got != c.want {
				t.Errorf("a file of %d bytes: %v", c.size, got)
			}
		})
	}
}

func TestADeploymentDirectoryThatCannotBeOpenedDeclaresNoValue(t *testing.T) {
	t.Chdir(t.TempDir())
	if chartDeclaresStrictImages("workspace/no-such-deployment/", "rearm-cd") {
		t.Error("a directory that is not there declares the value")
	}
}

// failureLineOrFail is failureLine, with a panic reported as a failed assertion of the
// test instead of the end of the test binary.
func failureLineOrFail(t *testing.T, f checkFailure) (line string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%+v: a panic: %v", f, r)
		}
	}()
	return failureLine(f)
}

func TestEachReasonOfTheCheckIsWrittenAsItIsAndEveryOtherAsOTHER(t *testing.T) {
	for _, reason := range []string{"BAD_REFERENCE", "NOT_IN_OBOM", "NO_DIGEST_IN_REFERENCE", "UNSUPPORTED_DIGEST",
		"OBOM_HAS_NO_DIGEST", "DIGEST_MISMATCH", "UNREADABLE_DOCUMENT"} {
		if got := failureLineOrFail(t, checkFailure{Reason: reason}); got != reason {
			t.Errorf("%s: %q", reason, got)
		}
	}
	for _, reason := range []string{"", "not_in_obom", "NOT_IN_OBOM ", "SOMETHING_NEW", "A\nB"} {
		if got := failureLineOrFail(t, checkFailure{Reason: reason}); got != "OTHER" {
			t.Errorf("%q: %q", reason, got)
		}
	}
}

func TestAFailureLineNamesTheDocumentOnlyWhenNeitherKindNorNameIsThere(t *testing.T) {
	for _, c := range []struct {
		f    checkFailure
		want string
	}{
		{checkFailure{Reason: "BAD_REFERENCE", Document: 3}, "BAD_REFERENCE document 3"},
		{checkFailure{Reason: "BAD_REFERENCE", Document: 0}, "BAD_REFERENCE"},
		{checkFailure{Reason: "BAD_REFERENCE", ObjectKind: "Pod", Document: 3}, "BAD_REFERENCE Pod"},
		{checkFailure{Reason: "BAD_REFERENCE", ObjectName: "web", Document: 3}, "BAD_REFERENCE web"},
		{checkFailure{Reason: "BAD_REFERENCE", ObjectKind: "Pod", ObjectName: "web", Document: 3}, "BAD_REFERENCE Pod web"},
	} {
		if got := failureLineOrFail(t, c.f); got != c.want {
			t.Errorf("%+v: %q, want %q", c.f, got, c.want)
		}
	}
}

func TestEveryTextOfAFailureLineIsEscapedOnItsOwn(t *testing.T) {
	hostile := func(s string) string { return s + "\n\x1b\\" }
	escaped := func(s string) string { return s + `\x0a\x1b\\` }
	for name, c := range map[string]struct {
		f    checkFailure
		want string
	}{
		"the object kind": {checkFailure{ObjectKind: hostile("K")}, "OTHER " + escaped("K")},
		"the object name": {checkFailure{ObjectName: hostile("N")}, "OTHER " + escaped("N")},
		"the container":   {checkFailure{Container: hostile("C")}, "OTHER container " + escaped("C")},
		"the image name":  {checkFailure{Image: hostile("I")}, "OTHER image " + escaped("I")},
		"the tag":         {checkFailure{Image: "i:" + hostile("T")}, "OTHER image i tag " + escaped("T")},
		"the digest":      {checkFailure{Image: "i@a:" + hostile("D")}, "OTHER image i digest a " + escaped("D")},
	} {
		t.Run(name, func(t *testing.T) {
			if got := failureLineOrFail(t, c.f); got != c.want {
				t.Errorf("%q, want %q", got, c.want)
			}
		})
	}
}

func TestAFailureLineIsCutAtExactlyTheBound(t *testing.T) {
	head := "OTHER image "
	for _, c := range []struct {
		name         string
		length, want int
	}{
		{"at the bound", 400, 400},
		{"one byte over", 401, 400},
		{"far over", 1200, 400},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := failureLineOrFail(t, checkFailure{Image: strings.Repeat("a", c.length-len(head))})
			if len(got) != c.want || !strings.HasPrefix(got, head+"aaa") {
				t.Errorf("%d bytes: %q", len(got), got)
			}
		})
	}
}

func TestAnImageWithoutASlashOrAColonIsCutWithoutAPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("a panic: %v", r)
		}
	}()
	for _, image := range []string{"nginx", "nginx@sha256:ab", "reg/team:x/api"} {
		name, tag, digest := imageInParts(image)
		if tag != "" {
			t.Errorf("%q: the tag %q", image, tag)
		}
		if got := name + map[bool]string{true: "@" + digest, false: ""}[digest != ""]; got != image {
			t.Errorf("%q: the parts %q %q %q", image, name, tag, digest)
		}
	}
}

func TestTheOutputOfAProgramThatCouldNotCheckIsTheErrorTextThenTheOutputBoundedAndMasked(t *testing.T) {
	secret := "https://bob:hunter2@hub.example.com/x"
	for _, c := range []struct{ name, stdout, stderr, want string }{
		{"the error text comes first", "OUT", "ERR", "ERR"},
		{"a blank error text gives way to the output", "OUT", " \n\t", "OUT"},
		{"no error text", "OUT\n", "", "OUT"},
		{"nothing", "", "", ""},
		{"the error text is masked", "", "failed " + secret, "failed " + secretMask + "hub.example.com/x"},
		{"the output is masked", "failed " + secret, "", "failed " + secretMask + "hub.example.com/x"},
		{"the bound", "", strings.Repeat("x", 6000), strings.Repeat("x", 4096)},
		{"just inside the bound", "", strings.Repeat("x", 4096), strings.Repeat("x", 4096)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := boundedOutput(c.stdout, c.stderr); got != c.want {
				t.Errorf("%q, want %q", got, c.want)
			}
			if e := notRun(c.stdout, c.stderr); e.Kind != CheckNotRun || e.detail != c.want {
				t.Errorf("%v %q", e.Kind, e.detail)
			}
		})
	}
}

func TestTheFailureOfEachKindCarriesTheDetailOfItsKindAndNoOther(t *testing.T) {
	result := checkResult{Failed: 1, Images: 4, Failures: []checkFailure{{Reason: "NOT_IN_OBOM", ObjectKind: "Pod", ObjectName: "p"}}}
	base := DeployFailure{DeploymentName: "dep", Namespace: "ns", Phase: PhaseHelmInstall, FailureClass: ClassUnknown}
	for _, c := range []struct {
		err    *CheckError
		detail string
	}{
		{&CheckError{Kind: CheckRefused, checked: checkedCrds, result: result, detail: "never"},
			"checked text the crds directory of the chart\nNOT_IN_OBOM Pod p"},
		{&CheckError{Kind: CheckNotRun, detail: "the program said"}, "the program said"},
		{&CheckError{Kind: InstalledUnchecked, detail: "never"}, ""},
		{&CheckError{Kind: ModeNotSupported, detail: "never"}, ""},
		{&CheckError{Kind: OwnChartWithoutMode, detail: "never"}, ""},
	} {
		t.Run(c.err.Kind.String(), func(t *testing.T) {
			want := base
			want.Message = c.err.Error()
			want.Detail = c.detail
			if got := c.err.failure("dep", "ns"); !reflect.DeepEqual(got, want) {
				t.Errorf("\n got %#v\nwant %#v", got, want)
			}
		})
	}
	if got := (&CheckError{Kind: CheckRefused, result: result}).Error(); !strings.Contains(got, "Failures 1, images read 4.") {
		t.Errorf("the counts of a refusal: %q", got)
	}
}

// The largest detail a refusal can build is far under the cap of a failure's
// detail, so the cut of refusalDetail never acts; this pins the arithmetic
// that makes it so.
func TestTheLongestRefusalDetailIsUnderTheCapOfADetail(t *testing.T) {
	var failures []checkFailure
	for i := 0; i < 100; i++ {
		failures = append(failures, checkFailure{Reason: "BAD_REFERENCE", Image: strings.Repeat("a", 800)})
	}
	e := &CheckError{Kind: CheckRefused, result: checkResult{Failed: 1 << 30, Failures: failures}}
	if n := len(e.refusalDetail()); n >= maxDetailBytes {
		t.Errorf("a detail of %d bytes against the cap of %d", n, maxDetailBytes)
	}
}
