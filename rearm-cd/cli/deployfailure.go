package cli

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"sync"
)

// Deployment failure reporting.
//
// Until this existed, a failed reconcile was logged to this pod's stdout and
// nowhere else: an operator only discovered a broken deploy by running
// kubectl logs. Failures are now also reported to ReARM (via
// `rearm devops instevent`) so they surface on the Instance view.
//
// Two rules govern everything here:
//
//  1. Reporting must never affect deployment. Every function below is
//     best-effort: buffer overflow drops oldest, a failed report is logged and
//     forgotten, and nothing propagates an error back into the reconcile.
//     A reporting outage must not become a deployment outage.
//  2. Argument lists are never used as failure detail: only the
//     subprocess's own stderr/stdout is ever captured, and it passes the
//     output rule (shown: every secret the agent knows, the credential shapes
//     and a bound) before it is cut and buffered. The CLI redacts again before
//     transmit; this is the first of the two barriers, not the only one.

// Phase names must match the DeploymentPhase enum accepted by ReARM.
const (
	PhaseValuesMerge    = "VALUES_MERGE"
	PhaseTagReplace     = "TAG_REPLACE"
	PhaseSecrets        = "SECRETS"
	PhaseHelmInstall    = "HELM_INSTALL"
	PhaseHelmUninstall  = "HELM_UNINSTALL"
	PhaseWatcherInstall = "WATCHER_INSTALL"
	PhaseBackup         = "BACKUP"
	PhaseUnknown        = "UNKNOWN"
)

// Failure classes must match the DeploymentFailureClass enum accepted by ReARM.
const (
	ClassRbacForbidden       = "RBAC_FORBIDDEN"
	ClassChartNotFound       = "CHART_NOT_FOUND"
	ClassTimeout             = "TIMEOUT"
	ClassImagePull           = "IMAGE_PULL"
	ClassValuesInvalid       = "VALUES_INVALID"
	ClassPreconditionMissing = "PRECONDITION_MISSING"
	ClassUnknown             = "UNKNOWN"
)

// maxBufferedFailures bounds the per-loop buffer. A cluster with many broken
// deployments must not grow this without limit; oldest entries are dropped,
// since the newest reconcile's view is the accurate one.
const maxBufferedFailures = 200

// maxDetailBytes caps captured stderr at the agent boundary. The CLI truncates
// again; this keeps the buffer itself small.
const maxDetailBytes = 4096

// DeployFailure is one reported failure, shaped for `rearm devops instevent`.
type DeployFailure struct {
	DeploymentName string `json:"deploymentName"`
	Namespace      string `json:"namespace,omitempty"`
	Phase          string `json:"phase"`
	FailureClass   string `json:"failureClass"`
	Message        string `json:"message,omitempty"`
	Detail         string `json:"detail,omitempty"`
}

// PhaseError carries the subprocess output that produced a failure, so the
// controller can classify and report it. The underlying error is preserved for
// callers that only care that something failed.
type PhaseError struct {
	Phase  string
	Detail string
	Err    error
}

func (e *PhaseError) Error() string {
	if e == nil || e.Err == nil {
		return "deployment phase failed"
	}
	return e.Err.Error()
}

func (e *PhaseError) Unwrap() error { return e.Err }

// NewPhaseError wraps err with the phase and the subprocess output. Pass only
// captured stdout/stderr -- never the argument list. The output rule is
// applied before the cut, so a secret is never cut in half and kept as a half.
func NewPhaseError(phase string, err error, stdout string, stderr string) error {
	if err == nil {
		return nil
	}
	detail := strings.TrimSpace(shown(stderr))
	if detail == "" {
		detail = strings.TrimSpace(shown(stdout))
	}
	if len(detail) > maxDetailBytes {
		detail = detail[:maxDetailBytes]
	}
	return &PhaseError{Phase: phase, Detail: detail, Err: err}
}

// withPhase gives a failure its phase: a PhaseError keeps its detail, any
// other error gets none.
func withPhase(err error, phase string) error {
	if pe, ok := err.(*PhaseError); ok {
		return &PhaseError{Phase: phase, Detail: pe.Detail, Err: pe.Err}
	}
	return &PhaseError{Phase: phase, Err: err}
}

var classPatterns = []struct {
	class string
	re    *regexp.Regexp
}{
	// Ordered by specificity: the first match wins, so narrow signatures come
	// before broad ones ("not found" appears in plenty of unrelated output).
	// Deliberately NOT matching a bare "unauthorized": registry auth failures
	// ("unauthorized: authentication required") say that too, and classifying
	// them as RBAC sends an operator to fix cluster permissions when the real
	// problem is image-pull credentials. Kubernetes RBAC denials are
	// identifiable by "is forbidden" / "cannot <verb> resource".
	{ClassRbacForbidden, regexp.MustCompile(`(?i)\bis forbidden\b|\bcannot (get|list|create|update|patch|delete|watch) resource\b|\bRBAC\b`)},
	{ClassImagePull, regexp.MustCompile(`(?i)ImagePullBackOff|ErrImagePull|\bpull access denied\b|\bmanifest unknown\b|\bunauthorized: authentication required\b`)},
	{ClassTimeout, regexp.MustCompile(`(?i)\btimed out\b|\bcontext deadline exceeded\b|\btimeout\b|\bDeadlineExceeded\b`)},
	{ClassPreconditionMissing, regexp.MustCompile(`(?i)sealed[- ]secrets.*not installed|no matches for kind|\bCRD\b.*not (found|installed)|could not find the requested resource|the server doesn't have a resource type`)},
	{ClassChartNotFound, regexp.MustCompile(`(?i)chart not found|failed to (download|pull|fetch).*chart|\bno chart (name|version) found\b|repo .* not found|\b404\b.*(chart|manifest)`)},
	{ClassValuesInvalid, regexp.MustCompile(`(?i)error converting YAML|failed to parse|cannot unmarshal|values don't meet the specifications|\byaml: line\b|invalid value|template: .*(executing|undefined)`)},
}

// ClassifyFailure maps subprocess output to a coarse cause. Unmatched output
// is UNKNOWN rather than force-fit -- a wrong cause on the Instance view is
// worse than an honest "unknown", because it sends an operator the wrong way.
func ClassifyFailure(text string) string {
	if strings.TrimSpace(text) == "" {
		return ClassUnknown
	}
	for _, p := range classPatterns {
		if p.re.MatchString(text) {
			return p.class
		}
	}
	return ClassUnknown
}

var (
	failureMu     sync.Mutex
	bufferedFails []DeployFailure
)

// RecordDeployFailure buffers a failure for the current reconcile. Safe to
// call with a nil or non-PhaseError error: phase falls back to the supplied
// value and detail is simply absent.
func RecordDeployFailure(deploymentName string, namespace string, phase string, err error) {
	if err == nil {
		return
	}
	var checkErr *CheckError
	if errors.As(err, &checkErr) {
		// Strict image mode builds its own failure: a fixed message and a
		// detail made from the bounded result, never classified by patterns.
		appendFailure(checkErr.failure(deploymentName, namespace))
		return
	}
	detail := ""
	if pe, ok := err.(*PhaseError); ok {
		detail = pe.Detail
		if pe.Phase != "" {
			phase = pe.Phase
		}
	}
	if phase == "" {
		phase = PhaseUnknown
	}
	// Classify on stderr when we have it, else on the error text itself.
	classifyOn := detail
	if classifyOn == "" {
		classifyOn = err.Error()
	}
	f := DeployFailure{
		DeploymentName: deploymentName,
		Namespace:      namespace,
		Phase:          phase,
		FailureClass:   ClassifyFailure(classifyOn),
		Message:        firstLine(err.Error()),
		Detail:         detail,
	}

	failureMu.Lock()
	defer failureMu.Unlock()
	bufferedFails = append(bufferedFails, f)
	if len(bufferedFails) > maxBufferedFailures {
		// Drop oldest: the most recent reconcile's picture is the accurate one.
		bufferedFails = bufferedFails[len(bufferedFails)-maxBufferedFailures:]
	}
}

// appendFailure buffers one failure built by its error, dropping the oldest
// past the bound.
func appendFailure(f DeployFailure) {
	failureMu.Lock()
	defer failureMu.Unlock()
	bufferedFails = append(bufferedFails, f)
	if len(bufferedFails) > maxBufferedFailures {
		bufferedFails = bufferedFails[len(bufferedFails)-maxBufferedFailures:]
	}
}

// DrainDeployFailures returns and clears the buffer.
func DrainDeployFailures() []DeployFailure {
	failureMu.Lock()
	defer failureMu.Unlock()
	if len(bufferedFails) == 0 {
		return nil
	}
	out := bufferedFails
	bufferedFails = nil
	return out
}

// ReportDeployFailures ships the buffered failures to ReARM in one batched
// call. Best-effort by contract: any problem is logged and dropped, never
// returned, so a ReARM outage cannot stall or fail the reconcile loop.
func ReportDeployFailures() {
	failures := DrainDeployFailures()
	if len(failures) == 0 {
		return
	}
	if DryRun {
		// Nothing reaches ReARM and no temporary file is made; the buffer is
		// drained so that it does not grow.
		sugar.Infow("DRY_RUN: would report", "count", len(failures))
		return
	}
	payload, err := json.Marshal(failures)
	if err != nil {
		sugar.Errorw("Unable to serialize deployment failures for reporting", "error", err)
		return
	}
	f, err := os.CreateTemp("", "rearm-deploy-failures-*.json")
	if err != nil {
		sugar.Errorw("Unable to stage deployment failure report", "error", err)
		return
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(payload); err != nil {
		f.Close()
		sugar.Errorw("Unable to write deployment failure report", "error", err)
		return
	}
	f.Close()

	res, err := run(newCommand(RearmCliApp, "devops", "instevent").opt("--eventsfile", f.Name()).build())
	stderr := res.Stderr
	if err != nil {
		// Deliberately a warning, not an error: failing to REPORT a failure is
		// not itself a deployment problem, and the real failure is already in
		// this pod's log above.
		sugar.Warnw("Unable to report deployment failures to ReARM",
			"count", len(failures), "error", err, "stderr", strings.TrimSpace(stderr))
		return
	}
	sugar.Infow("Reported deployment failures to ReARM", "count", len(failures))
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}

// maxReportNameBytes bounds the key and the namespace of a refusal.
const maxReportNameBytes = 253

// RecordRefusal buffers the report of a value that broke a rule: an entry of
// the export, a record read back from the volume, or the ECR name. Nothing of
// the entry is in it but its key and its namespace, which identify it: the key
// is escaped and cut, the namespace sent as ReARM wrote it when it is valid
// UTF-8 without control characters, else empty. The message is one fixed
// sentence with the rule names, so the same refusal sends the same bytes on
// every pass. The phase and the class are words ReARM already knows.
func RecordRefusal(key string, namespace string, phase string, rules []Rule) {
	recordRefusalSentence(key, namespace, phase, refusalMessage(rules))
}

// recordRefusalSentence buffers a refusal with its sentence, as RecordRefusal
// does; the sentence of a refusal by the digest of an archive is built from
// cut digests (cli/chartverify.go).
func recordRefusalSentence(key string, namespace string, phase string, sentence string) {
	f := DeployFailure{
		DeploymentName: cutEscaped(escapeText(key), maxReportNameBytes),
		Namespace:      asWrittenText(namespace, maxReportNameBytes),
		Phase:          phase,
		FailureClass:   ClassUnknown,
		Message:        firstLine(sentence),
	}
	failureMu.Lock()
	defer failureMu.Unlock()
	bufferedFails = append(bufferedFails, f)
	if len(bufferedFails) > maxBufferedFailures {
		bufferedFails = bufferedFails[len(bufferedFails)-maxBufferedFailures:]
	}
}

// typeConflictMessage is the fixed sentence of rule TYPE_CONFLICT.
const typeConflictMessage = "refused by rearm-cd before any command, rule TYPE_CONFLICT." +
	" The deployment data names this namespace and product with the type NONE and also with the type UNINSTALL." +
	" The deployment is left as it runs and rearm-cd does nothing for this entry, neither an upgrade nor an uninstall," +
	" until the plan entries of all instances for this namespace and product on ReARM carry only one of the two types."

// ownChartTypeMessage is the fixed sentence of rule OWN_CHART_TYPE.
const ownChartTypeMessage = "not applied by rearm-cd, rule OWN_CHART_TYPE." +
	" The deployment data sets the type NONE or UNINSTALL for the release rearm-cd in the namespace rearm-cd." +
	" rearm-cd neither holds nor uninstalls that release for a plan entry and keeps it at the version the deployment data gives." +
	" Remove that plan entry on ReARM or give it another type. To uninstall rearm-cd, run helm uninstall on the cluster."

// ecrAddressMessage is the fixed sentence of rule ECR_ADDRESS.
const ecrAddressMessage = "refused by rearm-cd before any credentials are used, rule ECR_ADDRESS." +
	" ReARM answers credentials of the type ECR for this chart, and the chart address of this entry is not the address of an ECR registry." +
	" The deployment is left as it runs." +
	" Correct the chart address of the release, or the credential type of the component."

// sharedNameMessage is the fixed sentence of rule SHARED_NAME.
const sharedNameMessage = "refused by rearm-cd before any command, rule SHARED_NAME." +
	" The deployment data holds more than one Helm chart or chart version for this namespace and product name." +
	" Letter case and a blank against a dash do not make another name." +
	" The deployment is left as it runs and rearm-cd does nothing for any entry of this name, neither an upgrade nor an uninstall," +
	" until the plan on ReARM gives this name one chart."

// sharedReleaseMessage is the fixed sentence of rule SHARED_RELEASE.
const sharedReleaseMessage = "refused by rearm-cd before any command, rule SHARED_RELEASE." +
	" Another entry of the deployment data, or rearm-cd itself, has a Helm chart of the same name in this namespace," +
	" and without Argo CD the chart name is the Helm release name." +
	" The deployment is left as it runs and rearm-cd does nothing for any entry that shares the release, neither an upgrade nor an uninstall," +
	" until the plan on ReARM keeps one of them in this namespace."

// credentialHostMessage is the fixed sentence of rule CREDENTIAL_HOST.
const credentialHostMessage = "refused by rearm-cd before any download, rule CREDENTIAL_HOST." +
	" ReARM names another registry host for the credentials of this chart than the chart address of this entry." +
	" No credentials were sent anywhere. The deployment is left as it runs." +
	" Correct the chart address of the release."

// credentialNoHostMessage is the fixed sentence of rule CREDENTIAL_NO_HOST.
const credentialNoHostMessage = "refused by rearm-cd before any download, rule CREDENTIAL_NO_HOST." +
	" ReARM answers registry credentials for the digest of this chart and names no registry host for them." +
	" No credentials were sent anywhere. The deployment is left as it runs." +
	" The deliverable that ReARM finds for this digest needs an identifier that starts with its registry host, as in registry.example.com/charts/name."

// chartNoDigestMessage is the fixed sentence of rule CHART_NO_DIGEST.
const chartNoDigestMessage = "refused by rearm-cd before any download, rule CHART_NO_DIGEST." +
	" ReARM names no sha256, sha384 or sha512 digest of the right length for this chart, and rearm-cd installs only charts that have one." +
	" The deployment is left as it runs, with no upgrade and no values change. It can still be uninstalled." +
	" Put a release of this chart on the plan that was registered with the sha256 of the chart tgz file."

// refusalMessage is the fixed sentence of a refusal. It holds no colon and no
// equals sign, which the CLI would mask. The rules of the integration type
// have sentences of their own.
func refusalMessage(rules []Rule) string {
	if len(rules) == 1 && rules[0] == RuleTypeConflict {
		return typeConflictMessage
	}
	if len(rules) == 1 && rules[0] == RuleOwnChartType {
		return ownChartTypeMessage
	}
	if len(rules) == 1 && rules[0] == RuleSharedName {
		return sharedNameMessage
	}
	if len(rules) == 1 && rules[0] == RuleSharedRelease {
		return sharedReleaseMessage
	}
	if len(rules) == 1 && rules[0] == RuleCredentialHost {
		return credentialHostMessage
	}
	if len(rules) == 1 && rules[0] == RuleCredentialNoHost {
		return credentialNoHostMessage
	}
	if len(rules) == 1 && rules[0] == RuleChartNoDigest {
		return chartNoDigestMessage
	}
	if len(rules) == 1 && rules[0] == RuleEcrAddress {
		return ecrAddressMessage
	}
	word := "rule"
	if len(rules) > 1 {
		word = "rules"
	}
	return "refused by rearm-cd before any command, " + word + " " + ruleNames(rules) +
		". The value does not pass the rule of that name in the rearm-cd README." +
		" The deployment is left as it runs and rearm-cd does nothing for this entry," +
		" neither an upgrade nor an uninstall, until the value is corrected on ReARM."
}

func ruleNames(rules []Rule) string {
	names := make([]string, len(rules))
	for i, r := range rules {
		names[i] = string(r)
	}
	return strings.Join(names, ", ")
}

// ReportRefusedEntries writes one log line and buffers one report per refused
// entry of the export.
func ReportRefusedEntries(refusedEntries []RefusedEntry) {
	for _, r := range refusedEntries {
		sugar.Warnw("deployment refused",
			"key", r.Key,
			"namespace", escapeText(r.Namespace),
			"rules", ruleNames(r.Rules))
		RecordRefusal(r.derived, r.Namespace, PhaseUnknown, r.Rules)
	}
}

// ReportTypeNotApplied writes one log line and buffers one report for each
// element: a type set for the agent's own entry, which is not applied.
func ReportTypeNotApplied(entries []RefusedEntry) {
	for _, e := range entries {
		sugar.Warnw("integration type not applied",
			"key", e.Key,
			"namespace", escapeText(e.Namespace),
			"rule", ruleNames(e.Rules))
		RecordRefusal(e.derived, e.Namespace, PhaseUnknown, e.Rules)
	}
}

// maxCleanupHeldEvents bounds the events of one held-back pass, so the failures
// of the pass are not pushed out of the buffer.
const maxCleanupHeldEvents = 50

// cleanupHeldMessage is the fixed sentence of a removal that waits. It holds
// no colon and no equals sign, which the CLI would mask, and no value.
const cleanupHeldMessage = "held back by rearm-cd, the removal of this deployment waits." +
	" Another deployment of this cluster failed in this pass, and rearm-cd removes nothing in a pass with a failure." +
	" The removal runs in the first pass without a failed deployment, once the failing one is repaired on ReARM," +
	" given the type NONE or taken off the plan."

// EscapedName is a deployment name as the logs and the reports write it.
func EscapedName(name DeploymentName) string {
	return cutEscaped(escapeText(name.String()), maxReportNameBytes)
}

// RecordCleanupHeld buffers the report of a directory whose removal waits for
// a pass without a failure. The name is the agent's own checked directory
// name; the phase and the class are words ReARM already knows.
func RecordCleanupHeld(name DeploymentName) {
	f := DeployFailure{
		DeploymentName: EscapedName(name),
		Namespace:      asWrittenText(name.Namespace().String(), maxReportNameBytes),
		Phase:          PhaseHelmUninstall,
		FailureClass:   ClassUnknown,
		Message:        firstLine(cleanupHeldMessage),
	}
	failureMu.Lock()
	defer failureMu.Unlock()
	bufferedFails = append(bufferedFails, f)
	if len(bufferedFails) > maxBufferedFailures {
		bufferedFails = bufferedFails[len(bufferedFails)-maxBufferedFailures:]
	}
}

// ReportCleanupHeld buffers one event for each waiting directory, in the order
// given (the caller passes them in the order of their names), at most
// maxCleanupHeldEvents. It returns how many it buffered.
func ReportCleanupHeld(names []DeploymentName) int {
	n := min(len(names), maxCleanupHeldEvents)
	for _, name := range names[:n] {
		RecordCleanupHeld(name)
	}
	return n
}

// maxUnknownDirectoryNames is how many unknown directories the summary names.
const maxUnknownDirectoryNames = 10

type exportCounts struct {
	entries, accepted, skipped, refused, unknownDirectories int
	credentialsWithoutNamedHost                             int
	withoutDigest, digestMismatch                           int
}

var (
	exportCountsMu   sync.Mutex
	lastExportCounts *exportCounts
)

// LogExportChecked writes the summary line of a pass, export checked, on the
// first pass after a start and again whenever one of its numbers changes.
func LogExportChecked(d DecodedExport, unknownDirectories []string) {
	counts := exportCounts{
		entries:            d.Entries,
		accepted:           len(d.Deployments),
		skipped:            d.Skipped,
		refused:            len(d.Refused),
		unknownDirectories: len(unknownDirectories),

		credentialsWithoutNamedHost: countWithoutNamedHost(),
	}
	counts.withoutDigest, counts.digestMismatch = chartRefusalCounts()
	exportCountsMu.Lock()
	unchanged := lastExportCounts != nil && *lastExportCounts == counts
	lastExportCounts = &counts
	exportCountsMu.Unlock()
	if unchanged {
		return
	}
	var names []string
	for i, n := range unknownDirectories {
		if i == maxUnknownDirectoryNames {
			break
		}
		names = append(names, escapeText(n))
	}
	sugar.Infow("export checked",
		"entries", counts.entries,
		"accepted", counts.accepted,
		"skipped", counts.skipped,
		"refused", counts.refused,
		"unknownDirectories", counts.unknownDirectories,
		"unknownDirectoryNames", names,
		"credentialsWithoutNamedHost", counts.credentialsWithoutNamedHost,
		"withoutDigest", counts.withoutDigest,
		"digestMismatch", counts.digestMismatch)
}
