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

// Strict image mode (STRICT_IMAGES, chart value strictImages). With the mode
// on, a deployment is installed in mode STANDALONE only when the image check
// of the ReARM CLI (rearm devops checkimages) passes the manifests of that very
// install: the check runs inside the install command, as Helm's post-renderer,
// and writes its result into a file of a directory made for that one install.
// The files of the chart's crds/ directory, which Helm applies without the
// post-renderer, are checked before the install command starts. In an Argo CD
// mode the check is not available: no Application is written while the mode
// is on. This file holds the parse of the setting, the reading of the result,
// the verdict and the failure a verdict reports.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// strictMode is the setting STRICT_IMAGES, parsed once at start.
type strictMode int

const (
	strictOff strictMode = iota
	strictOn
)

// strictImagesError is the one text of a STRICT_IMAGES that is neither true
// nor false. It never holds the value.
const strictImagesError = "STRICT_IMAGES must be true or false"

// The two lines the start logs while the mode is on.
const (
	strictOnLine   = "strict image mode is on"
	strictArgoLine = "strict image mode is on and the image check is not available in an Argo CD mode;" +
		" no Application is written and no deployment is installed or updated while STRICT_IMAGES is true"
)

var errStrictImages = errors.New(strictImagesError)

// parseStrictImages reads STRICT_IMAGES: the empty text and false, in any
// case of letters, are off; true, in any case of letters, is on; every other
// text, a word with a blank around it included, is an error whose text names
// the variable and never the value.
func parseStrictImages(text string) (strictMode, error) {
	switch {
	case text == "", strings.EqualFold(text, "false"):
		return strictOff, nil
	case strings.EqualFold(text, "true"):
		return strictOn, nil
	}
	return strictOff, errStrictImages
}

var (
	// strictImages is the mode, set once in init beside DRY_RUN.
	strictImages strictMode
	// hubURI is REARM_URI as read at start: the address the check of a strict
	// install asks for the list of registered images.
	hubURI string
)

// checkPlugin is the name of the Helm post-renderer plug-in that runs the
// image check; the agent image ships it.
const checkPlugin = "rearm-checkimages"

// ownReleaseName is the Helm release name the README installs the agent
// under.
const ownReleaseName = "rearm-cd"

// isOwnRelease says whether an install command with this namespace and this
// release name writes the release the running agent belongs to: the namespace
// the agent runs in and the release name rearm-cd, each compared as a whole
// text.
func isOwnRelease(ns string, chartName string) bool {
	return ns == RearmCdNamespace && chartName == ownReleaseName
}

// maxOwnValuesBytes is the most the agent reads of the values file of its own
// chart.
const maxOwnValuesBytes = 1048576

// strictImagesKeyLine is the text a line of the agent's own chart's values
// file begins with, at its first column, when the chart has the value.
const strictImagesKeyLine = "strictImages:"

// chartDeclaresStrictImages says whether the chart unpacked in the
// deployment's directory has the value strictImages: one line of its own
// values.yaml begins, at its first column, with "strictImages:". The file is
// read through the workspace helper: a link, a pipe or a directory under that
// name, a missing or unreadable file and one larger than maxOwnValuesBytes
// all answer false, and a link is never followed. It reads no value.
func chartDeclaresStrictImages(groupPath string, chartName string) bool {
	d, err := openDeployment(groupPath)
	if err != nil {
		return false
	}
	defer d.Close()
	data, err := d.readFile(chartName+"/values.yaml", maxOwnValuesBytes)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, strictImagesKeyLine) {
			return true
		}
	}
	return false
}

// makeCheckDir makes the directory of one strict install. A variable so tests
// can point it elsewhere and count its calls.
var makeCheckDir = newCheckDir

// newCheckDir makes a fresh directory, mode 0700, in the container's temporary
// directory: never in the workspace, so it is in no backup and cannot collide
// with a chart's files.
func newCheckDir() (string, error) {
	return os.MkdirTemp("", "rearm-cd-check-")
}

// removeCheckDir removes the directory of one strict install with what is in
// it.
func removeCheckDir(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		sugar.Errorw("the directory of the image check could not be removed", "error", err)
	}
}

// checkResultFile is the name of the result file in the directory of one
// strict install.
const checkResultFile = "result.json"

// maxCheckResultBytes is the most the agent reads of a result.
const maxCheckResultBytes = 1048576

// The words of a result the agent relies on.
const (
	checkResultKind          = "IMAGE_CHECK"
	checkResultFormatVersion = 1
	checkResultPassed        = "PASSED"
	checkResultFailed        = "FAILED"
	checkListSourceKey       = "KEY_INSTANCE"
)

// checkFailure is one failure of a result, the fields the agent reports.
type checkFailure struct {
	Reason     string `json:"reason"`
	Image      string `json:"image"`
	Document   int    `json:"document"`
	ObjectKind string `json:"objectKind"`
	ObjectName string `json:"objectName"`
	Container  string `json:"container"`
}

// checkResult is the JSON document of the check. Unknown keys are ignored.
type checkResult struct {
	FormatVersion          int            `json:"formatVersion"`
	Kind                   string         `json:"kind"`
	Result                 string         `json:"result"`
	ListSource             string         `json:"listSource"`
	Documents              int            `json:"documents"`
	Images                 int            `json:"images"`
	ContainersWithoutImage int            `json:"containersWithoutImage"`
	PatternsNotChecked     int            `json:"patternsNotChecked"`
	Failed                 int            `json:"failed"`
	FailuresListed         int            `json:"failuresListed"`
	Failures               []checkFailure `json:"failures"`
}

// isPass is the rule of a pass: PASSED, the list of the agent's own key, at
// least one document, no failure counted and none listed.
func (r checkResult) isPass() bool {
	return r.Result == checkResultPassed && r.ListSource == checkListSourceKey &&
		r.Documents >= 1 && r.Failed == 0 && len(r.Failures) == 0
}

// isRefusal is the rule of a refusal: FAILED, the list of the agent's own
// key, at least one failure counted.
func (r checkResult) isRefusal() bool {
	return r.Result == checkResultFailed && r.ListSource == checkListSourceKey && r.Failed >= 1
}

// verdictOf is what a result says: a pass, a refusal, or no result.
type verdictOf int

const (
	noResult verdictOf = iota
	resultPass
	resultRefusal
)

// judge is the verdict of a decoded result.
func judge(r checkResult, ok bool) verdictOf {
	switch {
	case !ok:
		return noResult
	case r.isPass():
		return resultPass
	case r.isRefusal():
		return resultRefusal
	}
	return noResult
}

// parseCheckResult decodes exactly one JSON object with nothing after it but
// blanks, of kind IMAGE_CHECK and format version 1. Anything else, a text of
// more than maxCheckResultBytes included, is no result.
func parseCheckResult(data []byte) (checkResult, bool) {
	var r checkResult
	if len(data) > maxCheckResultBytes {
		return r, false
	}
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return r, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&r); err != nil {
		return checkResult{}, false
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return checkResult{}, false
	}
	if r.Kind != checkResultKind || r.FormatVersion != checkResultFormatVersion {
		return checkResult{}, false
	}
	return r, true
}

// readCheckResult reads the result file of one strict install, at most
// maxCheckResultBytes and one byte more to tell a larger file. A missing file
// is no result. Every text in it is untrusted.
func readCheckResult(path string) (checkResult, bool) {
	f, err := os.Open(path)
	if err != nil {
		return checkResult{}, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCheckResultBytes+1))
	if err != nil {
		return checkResult{}, false
	}
	return parseCheckResult(data)
}

// CheckErrorKind is what a strict install step found when it did not end with
// a passed check and an install.
type CheckErrorKind int

const (
	// CheckRefused: the image check refused the text; nothing was installed.
	CheckRefused CheckErrorKind = iota + 1
	// CheckNotRun: no verdict; nothing was installed.
	CheckNotRun
	// InstalledUnchecked: Helm ended with success without a passed check.
	InstalledUnchecked
	// ModeNotSupported: an Argo CD mode; no Application was written.
	ModeNotSupported
	// OwnChartWithoutMode: the agent's own release, its chart has no value
	// strictImages; nothing was started.
	OwnChartWithoutMode
)

func (k CheckErrorKind) String() string {
	switch k {
	case CheckRefused:
		return "CHECK_REFUSED"
	case CheckNotRun:
		return "CHECK_NOT_RUN"
	case InstalledUnchecked:
		return "INSTALLED_UNCHECKED"
	case ModeNotSupported:
		return "MODE_NOT_SUPPORTED"
	case OwnChartWithoutMode:
		return "OWN_CHART_WITHOUT_MODE"
	}
	return "UNKNOWN"
}

// checkedText is the text a refusal was about.
type checkedText int

const (
	checkedManifests checkedText = iota
	checkedCrds
)

func (c checkedText) String() string {
	if c == checkedCrds {
		return "the crds directory of the chart"
	}
	return "the manifests of this install"
}

// The fixed messages of the failures of strict image mode. They hold no colon
// and no equals sign, which the CLI would mask.
const (
	checkRefusedMessage = "Strict image mode refused this deployment and nothing was installed. Failures %d, images read %d." +
		" Register each image on ReARM with its digest, or make the chart write the image with its digest."
	checkNotRunMessage = "Strict image mode could not check this deployment and nothing was installed." +
		" The install is tried again on the next pass."
	installedUncheckedMessage = "Strict image mode is on and Helm ended with success without a passed image check." +
		" The release was installed and is NOT checked."
	modeNotSupportedMessage = "Strict image mode is on and its image check is not available in an Argo CD mode." +
		" No Application was written, so this deployment is not installed or updated while strictImages is true." +
		" Set strictImages to false, or run the agent in mode STANDALONE."
	ownChartWithoutModeMessage = "Strict image mode is on and the ReARM CD chart that ReARM lists for this cluster has no strictImages value," +
		" so installing it would switch the mode off. Nothing was installed and the agent keeps running as it is." +
		" The install is tried again on every pass. It goes through once ReARM lists a ReARM CD chart that has the value," +
		" or once the mode is switched off with helm upgrade on the cluster."
)

// CheckError is the error of a strict install step that did not end with a
// passed check and an install. It builds the failure it reports itself.
type CheckError struct {
	Kind    CheckErrorKind
	checked checkedText
	result  checkResult
	// detail is the bounded program output of a check that could not run.
	detail string
}

func (e *CheckError) Error() string { return e.message() }

// message is the fixed message of the kind.
func (e *CheckError) message() string {
	switch e.Kind {
	case CheckRefused:
		return fmt.Sprintf(checkRefusedMessage, e.result.Failed, e.result.Images)
	case CheckNotRun:
		return checkNotRunMessage
	case InstalledUnchecked:
		return installedUncheckedMessage
	case ModeNotSupported:
		return modeNotSupportedMessage
	case OwnChartWithoutMode:
		return ownChartWithoutModeMessage
	}
	return checkNotRunMessage
}

// maxListedCheckFailures is how many failures a report and a log line list.
const maxListedCheckFailures = 8

// maxCheckFailureLineBytes bounds one failure line.
const maxCheckFailureLineBytes = 400

// knownCheckReasons are the reasons of the check; any other is written OTHER.
var knownCheckReasons = map[string]bool{
	"BAD_REFERENCE":          true,
	"NOT_IN_OBOM":            true,
	"NO_DIGEST_IN_REFERENCE": true,
	"UNSUPPORTED_DIGEST":     true,
	"OBOM_HAS_NO_DIGEST":     true,
	"DIGEST_MISMATCH":        true,
	"UNREADABLE_DOCUMENT":    true,
}

// imageInParts cuts an image reference by text alone: the part after the
// first @ is the digest; in what stands before it, the last : that follows
// the last / begins the tag. It is no parse; it moves the two separators out
// of the way.
func imageInParts(image string) (name, tag, digest string) {
	name = image
	if at := strings.Index(name, "@"); at >= 0 {
		name, digest = name[:at], name[at+1:]
	}
	slash := strings.LastIndex(name, "/")
	if colon := strings.LastIndex(name, ":"); colon > slash {
		name, tag = name[:colon], name[colon+1:]
	}
	return name, tag, digest
}

// failureLine is one failure as the report and the log write it: the reason,
// the object kind and name, the container, the image name, tag and digest,
// each named by a word, every text escaped, the line cut to
// maxCheckFailureLineBytes.
func failureLine(f checkFailure) string {
	reason := f.Reason
	if !knownCheckReasons[reason] {
		reason = "OTHER"
	}
	parts := []string{reason}
	if f.ObjectKind != "" {
		parts = append(parts, escapeText(f.ObjectKind))
	}
	if f.ObjectName != "" {
		parts = append(parts, escapeText(f.ObjectName))
	}
	if f.ObjectKind == "" && f.ObjectName == "" && f.Document > 0 {
		parts = append(parts, "document", strconv.Itoa(f.Document))
	}
	if f.Container != "" {
		parts = append(parts, "container", escapeText(f.Container))
	}
	if f.Image != "" {
		name, tag, digest := imageInParts(f.Image)
		parts = append(parts, "image", escapeText(name))
		if tag != "" {
			parts = append(parts, "tag", escapeText(tag))
		}
		if digest != "" {
			parts = append(parts, "digest", escapeText(strings.Replace(digest, ":", " ", 1)))
		}
	}
	return cutEscaped(strings.Join(parts, " "), maxCheckFailureLineBytes)
}

// failureLines are the lines of the first maxListedCheckFailures failures,
// then "and <n> more" when the result counts more failures than it lists here.
func (r checkResult) failureLines() []string {
	var lines []string
	for i, f := range r.Failures {
		if i == maxListedCheckFailures {
			break
		}
		lines = append(lines, failureLine(f))
	}
	if r.Failed > len(lines) {
		lines = append(lines, "and "+strconv.Itoa(r.Failed-len(lines))+" more")
	}
	return lines
}

// refusalDetail is the detail of a refusal: what was checked, then the lines
// of the failures, cut to maxDetailBytes.
func (e *CheckError) refusalDetail() string {
	lines := append([]string{"checked text " + e.checked.String()}, e.result.failureLines()...)
	return cutEscaped(strings.Join(lines, "\n"), maxDetailBytes)
}

// failure is the report of the error: phase HELM_INSTALL, class UNKNOWN set
// directly (the classifier would read image names as causes), the fixed
// message and the detail of the kind.
func (e *CheckError) failure(deploymentName string, namespace string) DeployFailure {
	f := DeployFailure{
		DeploymentName: deploymentName,
		Namespace:      namespace,
		Phase:          PhaseHelmInstall,
		FailureClass:   ClassUnknown,
		Message:        e.message(),
	}
	switch e.Kind {
	case CheckRefused:
		f.Detail = e.refusalDetail()
	case CheckNotRun:
		f.Detail = e.detail
	}
	return f
}

// boundedOutput is a program's output as a failure detail: the output rule,
// then the cut, as NewPhaseError does.
func boundedOutput(stdout, stderr string) string {
	detail := strings.TrimSpace(shown(stderr))
	if detail == "" {
		detail = strings.TrimSpace(shown(stdout))
	}
	if len(detail) > maxDetailBytes {
		detail = detail[:maxDetailBytes]
	}
	return detail
}

// notRun is a CheckError of the kind CHECK_NOT_RUN with the bounded output.
func notRun(stdout, stderr string) *CheckError {
	return &CheckError{Kind: CheckNotRun, detail: boundedOutput(stdout, stderr)}
}

// logRefusal writes the one warning line of a refusal.
func logRefusal(rd *RearmDeployment, e *CheckError) {
	sugar.Warnw("image check refused",
		"deployment", rd.Name.String(),
		"namespace", rd.Namespace.String(),
		"failed", e.result.Failed,
		"images", e.result.Images,
		"checked", e.checked.String(),
		"failures", strings.Join(e.result.failureLines(), "\n"))
}

// logPass writes the one info line of a pass, with the counts that do not
// refuse (containers without an image, policy patterns not checked).
func logPass(rd *RearmDeployment, r checkResult) {
	sugar.Infow("image check passed",
		"deployment", rd.Name.String(),
		"namespace", rd.Namespace.String(),
		"images", r.Images,
		"documents", r.Documents,
		"containersWithoutImage", r.ContainersWithoutImage,
		"patternsNotChecked", r.PatternsNotChecked)
}
