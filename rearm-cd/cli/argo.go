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
	"errors"
	"os"
	"strings"
	"time"
)

// ArgoInfo is what the start found out about Argo CD. In an Argo mode
// ArgoNamespace is Argo CD's namespace, which passed the rule NAMESPACE.
type ArgoInfo struct {
	IsArgoEnabled bool
	ArgoNamespace string
}

const (
	// argoSettingsName is the ConfigMap every Argo CD keeps its settings in.
	argoSettingsName = "argocd-cm"
	// argoOwnNamespace is the namespace NEW_ARGO installs Argo CD into when
	// argoNamespace is not set.
	argoOwnNamespace = "argocd"
	// argoTries is how often a read or the listing is tried, two seconds apart.
	argoTries = 3
)

// The sentences of a stop at start (logged under "rearm-cd cannot start").
const (
	argoStopA1 = "MODE is EXISTING_ARGO and Argo CD was not found in the namespace set by ARGO_NAMESPACE (chart value argoNamespace). That namespace holds no ConfigMap argocd-cm. Set argoNamespace to the namespace Argo CD runs in."
	argoStopA2 = "The ConfigMap argocd-cm could not be read in the namespace set by ARGO_NAMESPACE (chart value argoNamespace). rearm-cd needs get on configmaps there. With rbac.namespaces that namespace must be in the list."
	argoStopA3 = "MODE is NEW_ARGO and Argo CD was not found after its install. The helm output is in the lines above."
	argoStopA4 = "ARGO_NAMESPACE is not set and more than one namespace holds a ConfigMap argocd-cm. Set the chart value argoNamespace to the namespace of the Argo CD that rearm-cd is to use."
	argoStopA5 = "MODE is EXISTING_ARGO, ARGO_NAMESPACE is not set and no namespace holds a ConfigMap argocd-cm. Install Argo CD, or set the chart value mode to STANDALONE."
	argoStopA6 = "ARGO_NAMESPACE is not set and rearm-cd may not list ConfigMaps in all namespaces. Set the chart value argoNamespace."
	argoStopA7 = "ARGO_NAMESPACE is not a namespace name (rule NAMESPACE)."
	argoStopA8 = "MODE is NEW_ARGO, ARGO_NAMESPACE is not set, the namespace argocd holds no ConfigMap argocd-cm and another namespace does. rearm-cd installed nothing and uses no namespace it was not given. Set the chart value argoNamespace: to argocd to have rearm-cd install Argo CD there, or to the namespace of the Argo CD that rearm-cd is to use."
	argoStopA9 = "MODE is NEW_ARGO, ARGO_NAMESPACE is not set and the ConfigMap argocd-cm could not be read in the namespace argocd. rearm-cd needs get on configmaps there."
)

const (
	argoDiscoveredLine = "Argo CD namespace found by discovery"
	argoDiscoveredHint = "set the chart value argoNamespace to this namespace"
	argoFoundLine      = "argocd Installation found, skipping new install"
)

// argoPresence is the answer of the read of Argo CD's settings by name.
type argoPresence int

const (
	argoThere argoPresence = iota
	argoAbsent
	argoUnknown // the agent could not ask
)

// isObjectUid is the rule for a uid kubectl prints: 1 to 64 characters of
// letters, digits and dashes.
func isObjectUid(text string) bool {
	if len(text) < 1 || len(text) > 64 {
		return false
	}
	for _, c := range text {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// uidAnswer reads the answer of a get by name with --ignore-not-found and a
// uid as output: status 0 with a uid is there, status 0 with nothing is not,
// anything else is an error.
func uidAnswer(res runResult, err error) (there bool, answered bool) {
	if err != nil {
		return false, false
	}
	if res.Stdout == "" {
		return false, true
	}
	if !isObjectUid(res.Stdout) {
		return false, false
	}
	return true, true
}

// errNotAUid is the error of a read whose answer is not a uid.
var errNotAUid = errors.New("the answer of kubectl is not a uid")

// argoSettingsIn reads Argo CD's ConfigMap by name in one namespace, once.
func argoSettingsIn(namespace Namespace) argoPresence {
	res, err := run(newCommand(KubectlApp, "get", "configmap", argoSettingsName).
		opt("--namespace", namespace.String()).
		words("--ignore-not-found", "--output=jsonpath={.metadata.uid}").
		quiet().
		build())
	there, answered := uidAnswer(res, err)
	switch {
	case !answered:
		return argoUnknown
	case there:
		return argoThere
	}
	return argoAbsent
}

// argoSettingsTried is argoSettingsIn tried up to three times, two seconds
// apart, while the answer is "not there" or "could not ask".
func argoSettingsTried(namespace Namespace) argoPresence {
	answer := argoUnknown
	for try := 1; try <= argoTries; try++ {
		if try > 1 {
			sugar.Warnw("Argo CD not found yet, trying again", "argoNamespace", namespace.String())
			waitBeforeRetry(2 * time.Second)
		}
		answer = argoSettingsIn(namespace)
		if answer == argoThere {
			return answer
		}
	}
	return answer
}

// argoSettingsAnywhere lists the namespaces that hold a ConfigMap argocd-cm,
// once. The API server selects by the exact name. Each name must pass the
// rule NAMESPACE; an answer that does not is an error, like a refused listing.
func argoSettingsAnywhere() ([]Namespace, error) {
	res, err := run(newCommand(KubectlApp, "get", "configmaps").
		words("--all-namespaces", "--field-selector=metadata.name="+argoSettingsName,
			"--output=jsonpath={.items[*].metadata.namespace}").
		quiet().
		build())
	if err != nil {
		return nil, err
	}
	var found []Namespace
	for _, text := range strings.Fields(res.Stdout) {
		ns, parseErr := ParseNamespace(text)
		if parseErr != nil {
			return nil, parseErr
		}
		found = append(found, ns)
	}
	return found, nil
}

// namespaceTexts joins namespaces with blanks, for the field found.
func namespaceTexts(namespaces []Namespace) string {
	texts := make([]string, 0, len(namespaces))
	for _, ns := range namespaces {
		texts = append(texts, ns.String())
	}
	return strings.Join(texts, " ")
}

// configuredArgoNamespace reads ARGO_NAMESPACE (chart value argoNamespace). Empty is not configured. A
// value that is not a namespace name stops the agent with a sentence that
// does not repeat it.
func configuredArgoNamespace() (ns Namespace, isSet bool) {
	text := os.Getenv("ARGO_NAMESPACE")
	if text == "" {
		return ns, false
	}
	parsed, err := ParseNamespace(text)
	if err != nil {
		StopAtStart(argoStopA7)
		return ns, false
	}
	return parsed, true
}

// startArgo is the start's part for Argo CD: nothing in STANDALONE (the
// variable is not read); in an Argo mode Argo CD's namespace, or a stop.
func startArgo(mode agentMode) ArgoInfo {
	if !mode.isArgoMode() {
		return ArgoInfo{}
	}
	configured, isSet := configuredArgoNamespace()
	return resolveArgo(mode, configured, isSet)
}

// resolveArgo finds Argo CD's namespace in an Argo mode, one branch per row of
// the table of the design: with a value, the value; in EXISTING_ARGO without
// one, the one namespace that holds argocd-cm; in NEW_ARGO without one, the
// namespace argocd, and a namespace from the listing never. Anything else is
// a stop at start.
func resolveArgo(mode agentMode, configured Namespace, isSet bool) ArgoInfo {
	if isSet {
		switch argoSettingsTried(configured) {
		case argoThere:
			if mode == NewArgoMode {
				sugar.Info(argoFoundLine)
			}
			return argoIn(configured)
		case argoUnknown:
			StopAtStart(argoStopA2, "argoNamespace", configured.String())
			return ArgoInfo{}
		}
		if mode == ExistingArgoMode {
			StopAtStart(argoStopA1, "argoNamespace", configured.String())
			return ArgoInfo{}
		}
		return installAndFindArgo(configured)
	}
	if mode == ExistingArgoMode {
		return discoverArgo()
	}
	own, _ := ParseNamespace(argoOwnNamespace)
	switch argoSettingsTried(own) {
	case argoThere:
		sugar.Info(argoFoundLine)
		return argoIn(own)
	case argoUnknown:
		StopAtStart(argoStopA9)
		return ArgoInfo{}
	}
	// No Argo CD in argocd: the listing decides only between the install and
	// a stop. A status 0 is final at once; a refused listing is tried again.
	var found []Namespace
	var err error
	for try := 1; try <= argoTries; try++ {
		if try > 1 {
			waitBeforeRetry(2 * time.Second)
		}
		if found, err = argoSettingsAnywhere(); err == nil {
			break
		}
	}
	if err != nil {
		StopAtStart(argoStopA6)
		return ArgoInfo{}
	}
	var others []Namespace
	for _, ns := range found {
		if ns != own {
			others = append(others, ns)
		}
	}
	if len(others) > 0 {
		StopAtStart(argoStopA8, "found", namespaceTexts(others))
		return ArgoInfo{}
	}
	return installAndFindArgo(own)
}

// discoverArgo is EXISTING_ARGO without a value: the one namespace that holds
// argocd-cm, with a warning. More than one is final at once; none and a
// refused listing are tried three times.
func discoverArgo() ArgoInfo {
	var found []Namespace
	var err error
	for try := 1; try <= argoTries; try++ {
		if try > 1 {
			waitBeforeRetry(2 * time.Second)
		}
		found, err = argoSettingsAnywhere()
		if err == nil && len(found) > 1 {
			StopAtStart(argoStopA4, "found", namespaceTexts(found))
			return ArgoInfo{}
		}
		if err == nil && len(found) == 1 {
			sugar.Warnw(argoDiscoveredLine, "argoNamespace", found[0].String(), "advice", argoDiscoveredHint)
			return argoIn(found[0])
		}
	}
	if err != nil {
		StopAtStart(argoStopA6)
		return ArgoInfo{}
	}
	StopAtStart(argoStopA5)
	return ArgoInfo{}
}

// installAndFindArgo installs Argo CD into the namespace and reads its
// settings there again.
func installAndFindArgo(namespace Namespace) ArgoInfo {
	if err := installArgoCD(namespace); err != nil {
		sugar.Errorw("Could not install argocd", "argoNamespace", namespace.String(), "error", err)
	}
	if argoSettingsTried(namespace) != argoThere {
		StopAtStart(argoStopA3, "argoNamespace", namespace.String())
		return ArgoInfo{}
	}
	return argoIn(namespace)
}

func argoIn(namespace Namespace) ArgoInfo {
	return ArgoInfo{IsArgoEnabled: true, ArgoNamespace: namespace.String()}
}

// installState is the answer of the first-install read.
type installState int

const (
	installStateAbsent installState = iota
	installStateInstalled
)

func (s installState) String() string {
	if s == installStateInstalled {
		return "INSTALLED"
	}
	return "ABSENT"
}

// argoApplicationState asks whether an Application of the deployment's name is
// in Argo CD's namespace: one kubectl, the full resource word, the name after
// "--", no listing. Whose it is, is decided where the agent writes.
func argoApplicationState(name DeploymentName) (installState, error) {
	res, err := run(newCommand(KubectlApp, "get", "applications.argoproj.io").
		opt("--namespace", SecretsNamespace).
		words("--ignore-not-found", "--output=jsonpath={.metadata.uid}").
		values(name.String()).
		build())
	if err != nil {
		return installStateAbsent, NewPhaseError(PhaseHelmInstall, err, res.Stdout, res.Stderr)
	}
	there, answered := uidAnswer(res, err)
	if !answered {
		return installStateAbsent, NewPhaseError(PhaseHelmInstall, errNotAUid, "", "")
	}
	if there {
		return installStateInstalled, nil
	}
	return installStateAbsent, nil
}

func installArgoApplication(groupPath string, rd *RearmDeployment) error {

	applicationPath := groupPath + ArgoApplicationManifest
	// The manifest without a uid is written first: a values file that cannot
	// be read fails the step before any command.
	if err := writeArgoApplication(applicationPath, rd, SecretsNamespace, groupPath, ""); err != nil {
		sugar.Errorw("Failed to write the Argo CD application",
			"deploymentName", rd.Name.String(),
			"namespace", rd.Namespace.String(),
			"error", err)
		return err
	}
	CreateNamespaceIfMissing(rd.Namespace.String())
	_, err := ensureObject(objectSpec{
		kind:      kindApplication,
		namespace: SecretsNamespace,
		name:      rd.Name.String(),
		dir:       groupPath,
		evidence:  LastVersionFile,
		labelled:  true,
		file:      applicationPath,
		manifest: func(uid string) (Secret, error) {
			if uid == "" {
				// Written above.
				return noSecret, nil
			}
			return noSecret, writeArgoApplication(applicationPath, rd, SecretsNamespace, groupPath, uid)
		},
	})
	if err == nil {
		return nil
	}
	var stepErr *PhaseError
	if !IsObjectRefusal(err) && !errors.As(err, &stepErr) {
		sugar.Errorw("Failed to write the Argo CD application",
			"deploymentName", rd.Name.String(),
			"namespace", rd.Namespace.String(),
			"error", err)
		return err
	}
	// The Application was not written, or was refused: the deployment is not
	// recorded as installed. The controller keeps the install due and
	// removes the values file of the pass.
	if IsObjectRefusal(err) {
		return err
	}
	return withPhase(err, PhaseHelmInstall)
}

// installArgoCD installs Argo CD's chart into the namespace, three tries. It
// does not wait: the chart makes the ConfigMap argocd-cm itself, which the
// read after it finds.
func installArgoCD(namespace Namespace) error {
	sugar.Info("Installing argocd")
	CreateNamespaceIfMissing(namespace.String())
	runMutating(newCommand(HelmApp, "repo", "add", "argo", "https://argoproj.github.io/argo-helm").build())
	runMutating(newCommand(HelmApp, "repo", "update").build())
	argoVersion := os.Getenv("ARGO_HELM_VERSION")
	var err error
	for try := 1; try <= argoTries; try++ {
		if try > 1 {
			sugar.Warn("Could not install argocd, retries left = ", argoTries-try+1)
			waitBeforeRetry(2 * time.Second)
		}
		_, err = runMutating(newCommand(HelmApp, "upgrade", "--install").
			words("--set=dex.enabled=false", "--set=notifications.enabled=false",
				"--set=applicationSet.enabled=false", "--set=configs.params.server.insecure=true").
			opt("--namespace", namespace.String()).
			words("argocd", "argo/argo-cd").
			opt("--version", argoVersion).
			build())
		if err == nil {
			sugar.Info("argocd installation complete.")
			return nil
		}
	}
	return err
}
