/*
The MIT License (MIT)

Copyright (c) 2022-2023 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

import (
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	watcherPath                 = "workspace/watcher/"
	watcherHelmLastKnownVersion = watcherPath + "lastKnownWatcherHelmVersion"
	watcherValuesFile           = watcherPath + "values.json"
	watcherDeploymentName       = "rearm-watcher-deployment"
	watcherReleaseName          = "rearm-watcher"
	// allNamespacesWord is the whole list that the watcher's chart and script
	// read as every namespace of the cluster.
	allNamespacesWord = "allnamespaces"
)

// InstallWatcher installs or upgrades the watcher with the namespaces of the
// pass, or, with the switch enableWatcher off, removes the watcher this agent
// has a record of installing (removeWatcherOnce).
func InstallWatcher(namespacesForWatcher *map[string]bool) {
	if !enableWatcher {
		removeWatcherOnce()
		return
	}
	var wanted []string
	if namespacesForWatcher != nil {
		for ns := range *namespacesForWatcher {
			wanted = append(wanted, ns)
		}
	}
	list, counts := watcherNamespaces(wanted)
	logWatchCounts(counts)
	namespacesForWatcherStr := joinNamespaces(list)

	isWatcherConfigUpdated := isWatcherConfigUpdated(namespacesForWatcherStr)

	if isWatcherConfigUpdated {
		sugar.Info("Watcher config was updated, proceeding with install")
		// The record says that this agent tried to install a watcher: it is
		// written after every try, and not when the step ended before Helm.
		if installWatcherRoutine(namespacesForWatcherStr) && !DryRun {
			recordWatcherConfig()
		}
	}

}

func recordWatcherConfig() {
	os.MkdirAll(watcherPath, 0700)
	recVersionFile, err := os.Create(watcherHelmLastKnownVersion)
	if err != nil {
		sugar.Error(err)
	}
	recVersionFile.Write([]byte(watcherHelmVersion))
	recVersionFile.Close()
}

// watchCounts are the counts of the log line of the watcher's list.
type watchCounts struct{ Given, Watched, Refused, NotExisting int }

// watcherNamespaces returns the namespaces to hand to the watcher's chart,
// sorted, and the counts for the log. An empty text is passed over and not
// counted. A text that is no namespace name, and the reserved word, are left
// out and counted as refused. Where the cluster's namespaces can be listed, a
// namespace that does not exist is left out and counted; where they cannot,
// every namespace that passed is kept. The cluster's answer is only used to
// look names up.
func watcherNamespaces(wanted []string) (list []Namespace, counts watchCounts) {
	checked := make(map[string]Namespace)
	for _, text := range wanted {
		if text == "" {
			continue
		}
		counts.Given++
		ns, err := ParseNamespace(text)
		if err != nil || ns.String() == allNamespacesWord {
			counts.Refused++
			continue
		}
		checked[ns.String()] = ns
	}
	names := make(map[string]bool, len(checked))
	for text := range checked {
		names[text] = true
	}
	existing := *onlyExistingNamespaces(&names)
	counts.NotExisting = len(names) - len(existing)
	for text := range existing {
		list = append(list, checked[text])
	}
	sort.Slice(list, func(i, j int) bool { return list[i].String() < list[j].String() })
	counts.Watched = len(list)
	return list, counts
}

// joinNamespaces joins the namespaces with a plain comma. A namespace name
// holds no comma, so the text is exact.
func joinNamespaces(list []Namespace) string {
	texts := make([]string, len(list))
	for i, ns := range list {
		texts[i] = ns.String()
	}
	return strings.Join(texts, ",")
}

var (
	watchCountsMu   sync.Mutex
	lastWatchCounts *watchCounts
)

// logWatchCounts writes the line of the watcher's list on the first pass
// after a start and whenever a count changes: a warning when an element was
// refused, else an info line. It holds counts only, never an element.
func logWatchCounts(counts watchCounts) {
	watchCountsMu.Lock()
	unchanged := lastWatchCounts != nil && *lastWatchCounts == counts
	lastWatchCounts = &counts
	watchCountsMu.Unlock()
	if unchanged {
		return
	}
	fields := []interface{}{
		"given", counts.Given,
		"watched", counts.Watched,
		"refused", counts.Refused,
		"notExisting", counts.NotExisting,
	}
	if counts.Refused > 0 {
		sugar.Warnw("watcher namespaces checked", fields...)
	} else {
		sugar.Infow("watcher namespaces checked", fields...)
	}
}

type watcherDeploymentEnvSpec struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type watcherDeploymentContainerSpec struct {
	Env []watcherDeploymentEnvSpec `json:"env"`
}

type watcherDeploymentSpec struct {
	Template struct {
		Spec struct {
			Containers []watcherDeploymentContainerSpec `json:"containers"`
		} `json:"spec"`
	} `json:"template"`
}

type watcherDeploymentJson struct {
	Spec watcherDeploymentSpec `json:"spec"`
}

func parseWatcherNamespacesFromJson(jsonStr string) string {
	var dep watcherDeploymentJson
	if err := json.Unmarshal([]byte(jsonStr), &dep); err != nil {
		sugar.Error("Failed to parse watcher deployment JSON: ", err)
		return ""
	}
	for _, container := range dep.Spec.Template.Spec.Containers {
		for _, env := range container.Env {
			if env.Name == "NAMESPACE" {
				return env.Value
			}
		}
	}
	return ""
}

func GetWatcherCurrentNamespaces() string {
	res, err := run(newCommand(KubectlApp, "get", "deployment", watcherDeploymentName).
		opt("--namespace", RearmCdNamespace).
		words("--output=json").
		build())
	if err != nil {
		sugar.Debug("Watcher deployment not found or not readable, treating as not installed")
		return ""
	}
	return parseWatcherNamespacesFromJson(res.Stdout)
}

func isWatcherConfigUpdated(namespacesForWatcherStr string) bool {
	// Check live namespace config from the running watcher deployment.
	// Sort both sides before comparing to avoid false positives from ordering differences
	currentNamespaces := GetWatcherCurrentNamespaces()
	if strings.Compare(sortNamespaceString(namespacesForWatcherStr), sortNamespaceString(currentNamespaces)) != 0 {
		sugar.Infow("Watcher namespace config changed",
			"current", currentNamespaces,
			"desired", namespacesForWatcherStr)
		return true
	}

	// Check if helm chart version changed (tracked in file)
	prevVersion, err := os.ReadFile(watcherHelmLastKnownVersion)
	if err != nil && os.IsNotExist(err) {
		return true
	} else if err != nil {
		sugar.Error(err)
		return false
	} else if strings.Compare(watcherHelmVersion, string(prevVersion)) != 0 {
		return true
	}
	return false
}

// watcherValues is the values file the agent hands to the watcher's chart.
// It is written by an encoder, so Helm reads no syntax inside a value.
type watcherValues struct {
	Namespace string              `json:"namespace"`
	RearmUri  string              `json:"rearmUri"`
	Image     *watcherImageValues `json:"image,omitempty"`
}

type watcherImageValues struct {
	Repository string `json:"repository"`
}

// writeWatcherValues writes the values file: to a temporary file in the
// directory, then renamed over the old one. The directory is 0700, the file
// 0600.
func writeWatcherValues(namespaces, rearmUri string) error {
	v := watcherValues{Namespace: namespaces, RearmUri: rearmUri}
	if len(watcherImage) > 0 {
		v.Image = &watcherImageValues{Repository: watcherImage}
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(watcherPath, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(watcherPath, ".values-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		writeErr = os.Rename(tmpName, watcherValuesFile)
	}
	if writeErr != nil {
		os.Remove(tmpName)
	}
	return writeErr
}

// watcherNoUriLine is the error line, and the message of the event, of a
// watcher step without REARM_URI.
const watcherNoUriLine = "REARM_URI is not set, the watcher is not installed"

// installWatcherRoutine applies the watcher's Secret, puts the watcher's chart
// in place (ensureWatcherChart), writes the values file and runs helm upgrade
// --install with the stored chart archive, up to three times. It says whether
// Helm was tried: when the chart is refused or cannot be pulled, or the values
// file cannot be written, Helm is not started in this pass and the next pass
// tries again.
func installWatcherRoutine(namespacesForWatcherStr string) bool {
	// The hub's address is checked first: without it the watcher cannot
	// report, so no Secret is written, no Helm is started and no record is
	// left. The step fails and the next pass tries again; the deployments of
	// the pass are not touched.
	rearmUri := os.Getenv("REARM_URI")
	if len(rearmUri) < 1 {
		sugar.Error(watcherNoUriLine)
		RecordDeployFailure(watcherReleaseName, RearmCdNamespace, PhaseWatcherInstall, errors.New(watcherNoUriLine))
		return false
	}
	if err := applyWatcherSecret(); err != nil {
		// The Secret is the watcher's key to the hub: without it the upgrade
		// would start a watcher that cannot report. No upgrade, and no record,
		// so that the step is due again on the next pass. A Secret of the name
		// that is not the agent's own is refused and never written.
		if ReportObjectRefusal(watcherReleaseName, RearmCdNamespace, PhaseWatcherInstall, err) {
			return false
		}
		sugar.Errorw("the watcher's Secret could not be applied; the watcher is not installed in this pass",
			"error", err)
		RecordDeployFailure(watcherReleaseName, RearmCdNamespace, PhaseWatcherInstall, err)
		return false
	}
	// The chart is pulled and compared with watcherHelmDigest before the
	// values file is written. A chart that is refused, or that could not be
	// pulled, writes no values file, starts no Helm and leaves no record.
	chartFile, ok := ensureWatcherChart()
	if !ok {
		return false
	}
	// Under dry run the values file is not written: the install is named in
	// the log once and nothing is started.
	if !DryRun {
		if err := writeWatcherValues(namespacesForWatcherStr, rearmUri); err != nil {
			sugar.Errorw("could not write the watcher's values file; the watcher is not installed in this pass", "error", err)
			return false
		}
	}
	retryLeft := 3
	watcherInstalled := false
	for !watcherInstalled && retryLeft > 0 {
		_, err := runMutating(newCommand(HelmApp, "upgrade", "--install").
			words(helmForceConflictsArgs()...).
			opt("--namespace", RearmCdNamespace).
			opt("--values", watcherValuesFile).
			values(watcherReleaseName, chartFile).
			build())
		if err == nil {
			watcherInstalled = true
		} else {
			retryLeft--
			sugar.Warn("Could not install watcher, retries left = ", retryLeft)
			waitBeforeRetry(2 * time.Second)
		}
	}
	return true
}

// The agent's key on the hub, read once at start. The ReARM CLI reads the
// same variables from its own environment; the watcher gets them through its
// Secret.
var hubKeyID, hubKey Secret

// readHubKey reads the hub key's id and the key, each from the first of its
// two names that is set, as the CLI does.
func readHubKey() {
	hubKeyID = secretFromEnv("REARM_APIKEYID", "REARM_API_ID")
	hubKey = secretFromEnv("REARM_APIKEY", "REARM_API_KEY")
}

// watcherSecretName is the name of the watcher's Secret.
const watcherSecretName = "rearm-watcher"

// applyWatcherSecret makes the watcher's Secret from the agent's key the
// agent's own and writes it: the manifest is made in memory and given to
// kubectl on its standard input, so the key is on no argument list and on no
// log line. Its record is workspace/watcher/objects.json, and the evidence of
// the adoption rule is the watcher's version file; the Secret carries no
// labels. A key id that is not set gives an empty value, and the Secret is
// still written. Under DRY_RUN the command is logged with its input named,
// and nothing starts.
func applyWatcherSecret() error {
	_, err := ensureObject(objectSpec{
		kind:      kindSecret,
		namespace: RearmCdNamespace,
		name:      watcherSecretName,
		dir:       watcherPath,
		evidence:  "lastKnownWatcherHelmVersion",
		label:     "Secret rearm-watcher",
		manifest: func(uid string) (Secret, error) {
			manifest, err := plainSecretManifest(
				secretMeta{Name: watcherSecretName, Namespace: RearmCdNamespace, UID: uid, Annotations: agentAnnotation()},
				nil,
				map[string]Secret{"rearm-api-id": hubKeyID, "rearm-api-key": hubKey})
			if err != nil {
				sugar.Error(err.Error())
			}
			return manifest, err
		},
	})
	return err
}

// The lines the agent writes with the switch off. The look's two warnings
// point to the README's steps for removing a watcher by hand.
const (
	watcherOffRemoving   = "watcher is switched off: removing the watcher release this agent installed"
	watcherOffRemoved    = "watcher is switched off: the watcher release this agent installed was removed"
	watcherOffNotRemoved = "watcher is switched off: the watcher release could not be removed; it is tried again on the next pass"
	watcherOffPresent    = "watcher is switched off: a watcher is present that this agent has no record of installing; it is left as it is (README, The watcher: removing it by hand)"
	watcherOffAbsent     = "watcher is switched off: no watcher is recorded and none is present"
	watcherOffUnknown    = "watcher is switched off: no watcher is recorded; the cluster could not be asked whether one is present (README, The watcher: removing it by hand)"
)

var (
	watcherOffMu sync.Mutex
	// watcherOffSettled is set once per start, when the agent with the switch
	// off has looked for a watcher it has no record of, or has removed its own.
	watcherOffSettled bool
)

// removeWatcherOnce is the watcher's step with the switch off. With the
// record, the agent uninstalls the release rearm-watcher in its own
// namespace; after a success it removes the values file and the record, and
// nothing else. A failure keeps the record, so the next pass tries again;
// under DRY_RUN nothing starts and the record is kept. Without the record
// nothing is removed: once per start the agent looks whether the watcher's
// Deployment is there and says what it found in one line. The Secret
// rearm-watcher is left in place.
func removeWatcherOnce() {
	_, err := os.Stat(watcherHelmLastKnownVersion)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		sugar.Errorw("watcher is switched off: the watcher's record cannot be read; nothing is removed in this pass", "error", err)
		return
	}
	watcherOffMu.Lock()
	defer watcherOffMu.Unlock()
	if err == nil {
		uninstallRecordedWatcher()
		return
	}
	if watcherOffSettled {
		return
	}
	watcherOffSettled = true
	present, lookErr := watcherDeploymentPresent()
	switch {
	case lookErr != nil:
		sugar.Warnw(watcherOffUnknown, "namespace", RearmCdNamespace)
	case present:
		sugar.Warnw(watcherOffPresent, "namespace", RearmCdNamespace, "deployment", watcherDeploymentName)
	default:
		sugar.Infow(watcherOffAbsent, "namespace", RearmCdNamespace)
	}
}

// uninstallRecordedWatcher removes the release of the watcher this agent has
// a record of installing.
func uninstallRecordedWatcher() {
	sugar.Infow(watcherOffRemoving, "namespace", RearmCdNamespace, "release", watcherReleaseName)
	_, err := runMutating(newCommand(HelmApp, "uninstall").
		opt("--namespace", RearmCdNamespace).
		words("--ignore-not-found").
		values(watcherReleaseName).
		build())
	if err != nil {
		sugar.Errorw(watcherOffNotRemoved, "namespace", RearmCdNamespace, "release", watcherReleaseName, "error", err)
		return
	}
	if DryRun {
		return
	}
	for _, f := range []string{watcherValuesFile, watcherHelmLastKnownVersion} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			sugar.Errorw("watcher is switched off: a file of the removed watcher could not be removed", "file", f, "error", err)
		}
	}
	watcherOffSettled = true
	sugar.Infow(watcherOffRemoved, "namespace", RearmCdNamespace, "release", watcherReleaseName)
}

// watcherDeploymentPresent is the look: one read of the watcher's Deployment
// by its fixed name in the agent's own namespace. A Deployment that is not
// there is an empty answer. It is a read and runs under DRY_RUN too. The
// answer is not kept and not logged.
func watcherDeploymentPresent() (bool, error) {
	res, err := run(newCommand(KubectlApp, "get", "deployment", watcherDeploymentName).
		opt("--namespace", RearmCdNamespace).
		words("--ignore-not-found", "--output=jsonpath={.metadata.uid}").
		quiet().
		build())
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(res.Stdout) != "", nil
}

func sortNamespaceString(namespacesStr string) string {
	if namespacesStr == "" {
		return ""
	}
	parts := strings.Split(namespacesStr, ",")
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// listClusterNamespaces returns the names of the namespaces that exist. A variable so tests can stand in
// for the cluster.
var listClusterNamespaces = func() (map[string]bool, error) {
	res, err := run(newCommand(KubectlApp, "get", "namespaces").
		words("--output=jsonpath={.items[*].metadata.name}").
		build())
	if err != nil {
		return nil, err
	}
	existing := make(map[string]bool)
	for _, ns := range strings.Fields(res.Stdout) {
		existing[ns] = true
	}
	return existing, nil
}

// onlyExistingNamespaces drops the namespaces that do not exist yet. The watcher chart creates a Role in
// every namespace it is given, so one that does not exist fails the watcher upgrade -- on every loop, while
// the deployment that would create the namespace keeps failing (seen with a chart that could not be pulled:
// the watcher's helm history grew by a failed revision every few seconds). A namespace is watched once
// it exists. When the namespaces cannot be read the set is used as it is, so a kubectl hiccup does not strip
// the watcher down to nothing.
func onlyExistingNamespaces(namespacesForWatcher *map[string]bool) *map[string]bool {
	if namespacesForWatcher == nil || len(*namespacesForWatcher) == 0 {
		return namespacesForWatcher
	}
	existing, err := listClusterNamespaces()
	if err != nil {
		sugar.Warnw("Could not list namespaces; configuring the watcher with every namespace", "error", err)
		return namespacesForWatcher
	}
	filtered := make(map[string]bool)
	for ns, v := range *namespacesForWatcher {
		if existing[ns] {
			filtered[ns] = v
		} else {
			sugar.Debugw("Not watching a namespace that does not exist yet", "namespace", ns)
		}
	}
	return &filtered
}

// watcherChartKey is the key of the watcher's chart on the line chart refused.
const watcherChartKey = "watcher"

// reasonNotADigest is the reason of a watcherHelmDigest that is no
// <algorithm>:<hexadecimal value> text at all.
const reasonNotADigest = "not a digest"

// watcherDigests reads watcherHelmDigest, <algorithm>:<hexadecimal value>. It
// gives the digest, or the reason it cannot be compared: a text that is no
// digest, only md5 or sha1, or a value of the wrong length. No text is read as
// "no digest": the variable absent or empty is the default of cli.go.
func watcherDigests(text string) (Digests, string) {
	ds, err := parseWatcherDigest(text)
	if err != nil {
		return ds, reasonNotADigest
	}
	if reason, none := noUsableDigestReason(ds); none {
		return ds, reason
	}
	return ds, ""
}

// watcherRefusal is a pulled watcher chart that matched no digest: what was
// asked for and when, for the ten-minute limit.
type watcherRefusal struct {
	address, version, digest string
	at                       time.Time
	err                      *digestMismatchError
}

var (
	watcherRefusalMu sync.Mutex
	watcherRefused   *watcherRefusal
)

// heldWatcherRefusal gives the refusal of a pull of the same chart, version
// and digest less than ten minutes ago, during which nothing is pulled.
func heldWatcherRefusal(address string) (*digestMismatchError, bool) {
	watcherRefusalMu.Lock()
	defer watcherRefusalMu.Unlock()
	r := watcherRefused
	if r == nil || r.address != address || r.version != watcherHelmVersion || r.digest != watcherHelmDigest ||
		chartClock().Sub(r.at) >= refusedPullWait {
		return nil, false
	}
	return r.err, true
}

func rememberWatcherRefusal(address string, err *digestMismatchError) {
	watcherRefusalMu.Lock()
	defer watcherRefusalMu.Unlock()
	if err == nil {
		watcherRefused = nil
		return
	}
	watcherRefused = &watcherRefusal{address: address, version: watcherHelmVersion, digest: watcherHelmDigest,
		at: chartClock(), err: err}
}

// ensureWatcherChart puts the watcher's chart in place before an install: it
// pulls the chart at watcherHelmVersion into workspace/watcher/.pull/pad/out,
// looks at what came out (one regular .tgz of at most maxArchiveBytes),
// compares it with watcherHelmDigest and only then stores it as
// workspace/watcher/<chart>.tgz. It gives that path and true when the watcher
// may be installed from it. A digest that cannot be compared refuses the
// chart before the pull; an archive that matches no digest is refused and not
// pulled again for ten minutes while chart, version and digest stay the same.
// A refusal is one line chart refused with the key watcher and the rule
// CHART_DIGEST, on every pass; it is not reported to ReARM. Under DRY_RUN nothing is pulled or compared and
// the path is given for the logged install.
func ensureWatcherChart() (string, bool) {
	address, err := parseChartAddress(watcherHelmChart, false)
	if err != nil {
		sugar.Errorw("the watcher's chart address is refused; the watcher is not installed in this pass",
			"error", err)
		return "", false
	}
	chart := address.Part().String()
	stored := watcherPath + chart + ".tgz"
	if DryRun {
		return stored, true
	}
	ds, reason := watcherDigests(watcherHelmDigest)
	if reason != "" {
		// The watcher's chart always has a digest (D17): a text that cannot be
		// compared refuses it under CHART_DIGEST, with the reason, and is never
		// read as "no digest".
		sugar.Warnw("chart refused",
			"key", watcherChartKey,
			"namespace", RearmCdNamespace,
			"rule", string(RuleChartDigest),
			"reason", reason)
		return "", false
	}
	if held, ok := heldWatcherRefusal(address.String()); ok {
		logWatcherMismatch(held)
		return "", false
	}
	d, err := ensureDeployment(watcherPath)
	if err == nil {
		defer d.Close()
		err = d.downloadWatcherChart(address, chart, ds)
	}
	var mismatch *digestMismatchError
	if errors.As(err, &mismatch) {
		rememberWatcherRefusal(address.String(), mismatch)
		logWatcherMismatch(mismatch)
		return "", false
	}
	if err != nil {
		sugar.Errorw("the watcher's chart could not be pulled; the watcher is not installed in this pass",
			"error", err)
		return "", false
	}
	rememberWatcherRefusal(address.String(), nil)
	return stored, true
}

// downloadWatcherChart pulls the watcher's chart into the download directory,
// looks at what came out, compares it with the digests and stores it as
// <chart>.tgz. The download directory goes on every way out; nothing of the
// watcher's directory changes before the archive matched.
func (d *deploymentDir) downloadWatcherChart(address ChartAddress, chart string, ds Digests) error {
	defer d.removeAll(downloadDirName)
	if err := d.freshDownloadDir(); err != nil {
		return err
	}
	if _, err := run(newCommand(HelmApp, "pull").
		opt("--version", watcherHelmVersion).
		opt("--destination", d.path+downloadDestination).
		values(address.String()).
		build()); err != nil {
		return err
	}
	pulled, err := d.checkDownload()
	if err != nil {
		return err
	}
	data, err := d.readArchive(downloadDestination + "/" + pulled)
	if err != nil {
		return err
	}
	if _, err := compareArchive(data, ds); err != nil {
		return err
	}
	return d.storeDownload(pulled, chart)
}

// logWatcherMismatch is the line of a watcher chart that matched no digest,
// with the computed digest and the named one in full.
func logWatcherMismatch(e *digestMismatchError) {
	var named []string
	for _, n := range e.named {
		named = append(named, n.Algorithm()+":"+strings.ToLower(n.Hex()))
	}
	sugar.Warnw("chart refused",
		"key", watcherChartKey,
		"namespace", RearmCdNamespace,
		"rule", string(RuleChartDigest),
		"computed", e.algorithm+":"+e.computed,
		"named", named)
}
