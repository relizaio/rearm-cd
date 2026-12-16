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
package controller

import (
	"errors"
	"fmt"
	"runtime/debug"
	"sort"
	"time"

	"github.com/relizaio/rearm-cd/cli"
	"go.uber.org/zap"
)

var sugar *zap.SugaredLogger

func init() {
	sugar = cli.NewLogger()
	defer sugar.Sync()
}

func loopInit() {
	sugar.Info("Starting loopInit - checking the sealing certificate")
	outcome := cli.CheckSealingCertificate(time.Now())
	if outcome == cli.CertFetchFailed {
		// A stop at start: the process ends here.
		cli.StopWithoutSealingController()
	}
	sugar.Info("Completed loopInit")
}

// RunPass runs one pass of the agent: the export is fetched, checked and
// deployed, and obsolete deployments are cleaned up. A panic inside the pass
// ends the pass, not the process (runPass).
func RunPass() {
	runPass()
}

const (
	// agentEventName is the deployment name of the event of a pass that an
	// internal error ended.
	agentEventName = "rearm-cd"
	// passInternalErrorMessage is the message of that event: a fixed text
	// with no value in it.
	passInternalErrorMessage = "a pass of rearm-cd ended early by an internal error. See the pod log."
	// deploymentInternalErrorMessage is the message of the failure of a
	// deployment that an internal error ended: a fixed text with no value.
	deploymentInternalErrorMessage = "rearm-cd met an internal error for this deployment in this pass. See the pod log."
)

// runPass runs one pass and catches a panic anywhere in it: one error line
// with the panic's text (through the output rule) and the stack, one event
// for the agent in its own namespace, and the buffered failures are sent. The
// pass that was cut short runs no cleanup, which stands later in the pass.
// Nothing is put in front of the pass: its first statements stay its own.
func runPass() {
	defer func() {
		if v := recover(); v != nil {
			sugar.Errorw("pass ended by an internal error",
				"panic", cli.Shown(fmt.Sprint(v)),
				"stack", string(debug.Stack()))
			cli.RecordDeployFailure(agentEventName, cli.RearmCdNamespace, cli.PhaseUnknown, errors.New(passInternalErrorMessage))
			cli.ReportDeployFailures()
		}
	}()
	singleLoopRun()
}

// processGuarded runs the step of one deployment and catches a panic inside
// it: one error line with the deployment's name, the panic's text (through
// the output rule) and the stack, and one failure of that deployment. The
// pass goes on to the next deployment and counts it as an error.
func processGuarded(rd *cli.RearmDeployment) (deployed bool, err error) {
	defer func() {
		if v := recover(); v != nil {
			sugar.Errorw("deployment ended by an internal error",
				"deploymentName", rd.Name.String(),
				"namespace", rd.Namespace.String(),
				"panic", cli.Shown(fmt.Sprint(v)),
				"stack", string(debug.Stack()))
			err = errors.New(deploymentInternalErrorMessage)
			cli.RecordDeployFailure(rd.Name.String(), rd.Namespace.String(), cli.PhaseUnknown, err)
			deployed = false
		}
	}()
	return processSingleDeployment(rd)
}

func singleLoopRun() {
	// The sealing certificate is checked at the head of a pass when ten minutes
	// have passed since the last check; a failed fetch here never stops the agent.
	cli.CheckSealingCertificateIfDue(time.Now())
	// The credentials read back in the last pass are no longer masked by value.
	cli.ResetPassSecrets()
	cli.ResetNamedHostCount()
	cli.ResetChartRefusalCounts()
	instManifest, err := cli.GetInstanceCycloneDX()

	if err != nil {
		sugar.Error(err)
	}

	if err == nil {
		decoded, decodeErr := cli.DecodeExport(instManifest)
		if decodeErr != nil {
			// Nothing is done in a pass whose export cannot be read.
			sugar.Error(decodeErr)
			return
		}
		rlzDeployments := decoded.Deployments

		existingDeployments, unknownDirectories := collectExistingDeployments()

		// Skipped and refused entries keep their directories: a refusal
		// never removes a deployment.
		for _, name := range decoded.Seen {
			existingDeployments[name] = true
		}
		cli.ReportRefusedEntries(decoded.Refused)
		// A type set for the agent's own entry is reported; the entry itself is
		// processed below as a managed one.
		cli.ReportTypeNotApplied(decoded.TypeNotApplied)

		namespacesForWatcher := make(map[string]bool)
		// A refused deployment that is left running stays watched.
		for _, ns := range decoded.Watch {
			namespacesForWatcher[ns.String()] = true
		}

		// The names of the deployments whose step returned an error, in the
		// order of the pass. A later deployment never clears an earlier one.
		var failed []cli.DeploymentName
		didDeploy := false

		for _, rd := range rlzDeployments {
			if rd.IntegrationType == cli.TypeUninstall {
				// Do NOT mark as seen - leave existingDeployments[rd.Name] = false
				// so deleteObsoleteDeployments will uninstall it if present
				namespacesForWatcher[rd.Namespace.String()] = true
				sugar.Debugw("Marking deployment for uninstall due to integrationType=UNINSTALL",
					"product", rd.Product.String(),
					"deploymentName", rd.Name.String())
				continue
			}
			existingDeployments[rd.Name] = true
			if cli.DryRun {
				// A dry run does not enter the deployment step: it reads and
				// logs, so nothing under workspace/ changes.
				cli.PreviewDeployment(&rd)
				namespacesForWatcher[rd.Namespace.String()] = true
				continue
			}
			deployed, err := processGuarded(&rd)
			if err != nil {
				failed = append(failed, rd.Name)
				// Errors already logged in processSingleDeployment with full context
				sugar.Infow("Skipping deployment due to error",
					"product", rd.Product.String(),
					"version", rd.ArtVersion.String(),
					"namespace", rd.Namespace.String(),
					"deploymentName", rd.Name.String())
			}
			if deployed {
				didDeploy = true
			}
			namespacesForWatcher[rd.Namespace.String()] = true
		}

		// The summary counts what the loop above found, so it is logged after it.
		cli.LogExportChecked(decoded, unknownDirectories)

		cli.InstallWatcher(&namespacesForWatcher)

		// The gate counts the entries that were not refused: accepted and
		// skipped ones. The cleanup runs only in a pass in which no
		// deployment failed; a refusal does not count as a failure.
		notRefused := len(rlzDeployments) + decoded.Skipped
		obsolete := obsoleteDirectories(&existingDeployments)
		switch {
		case notRefused == 0:
			// An export with no entry that passed removes nothing: an empty
			// answer of the hub must not remove everything.
			sugar.Warnw("Skipping cleanup of obsolete deployments because the export holds no entry that passed",
				"obsoleteDirectories", len(obsolete))
		case len(failed) > 0:
			// A deployment error suppresses the cleanup of obsolete
			// deployments; the waiting directories are told to the hub.
			held := cli.ReportCleanupHeld(obsolete)
			sugar.Warnw("Skipping cleanup of obsolete deployments because a deployment failed this cycle",
				"failedCount", len(failed),
				"failed", namesOf(failed),
				"heldBackCount", len(obsolete),
				"heldBack", namesOf(obsolete),
				"heldBackReported", held)
		default:
			deleteObsoleteDeployments(obsolete, existingDeployments, rlzDeployments)
		}

		if didDeploy {
			helmDataStreamToHub(&existingDeployments)
		}

		// Ship whatever failed this cycle to ReARM so it is visible on the
		// Instance view. Best-effort by contract -- see cli.ReportDeployFailures.
		cli.ReportDeployFailures()
	}
}

func Loop() {
	loopInit()
	cli.RemoveRetiredFiles()

	go cli.StartBackupScheduler()

	for true {
		runPass()
		time.Sleep(15 * time.Second)
	}
}

func helmDataStreamToHub(existingDeployments *map[cli.DeploymentName]bool) {
	// collect per namespace
	perNamespaceActiveDepl := map[string]cli.PathsPerNamespace{}
	for edKey, edVal := range *existingDeployments {
		ns := edKey.Namespace().String()
		curPaths, exists := perNamespaceActiveDepl[ns]
		if exists && edVal {
			curPaths.Paths = append(curPaths.Paths, edKey.Dir())
			perNamespaceActiveDepl[ns] = curPaths
		} else if edVal {
			curPaths = cli.PathsPerNamespace{}
			curPaths.Paths = append(curPaths.Paths, edKey.Dir())
			curPaths.Namespace = ns
			perNamespaceActiveDepl[ns] = curPaths
		} else if !exists {
			curPaths = cli.PathsPerNamespace{}
			curPaths.Paths = []string{}
			curPaths.Namespace = ns
			perNamespaceActiveDepl[ns] = curPaths
		}
	}

	for _, ppn := range perNamespaceActiveDepl {
		cli.StreamHelmChartMetadataToHub(&ppn)
	}

}

// maxNamesLogged is how many names the warn line of a held-back cleanup lists.
const maxNamesLogged = 10

// obsoleteDirectories are the directories no entry of the pass marked, in the
// order of their names. The agent's own directory is never one of them: the
// agent does not remove its own release, whatever the export lists.
func obsoleteDirectories(existingDeployments *map[cli.DeploymentName]bool) []cli.DeploymentName {
	var obsolete []cli.DeploymentName
	for name, marked := range *existingDeployments {
		if marked {
			continue
		}
		if cli.IsOwnDirectory(name) {
			sugar.Info("own directory kept")
			continue
		}
		obsolete = append(obsolete, name)
	}
	sort.Slice(obsolete, func(i, j int) bool { return obsolete[i].String() < obsolete[j].String() })
	return obsolete
}

// deleteObsoleteDeployments cleans up the obsolete directories in the order of
// their names. Without Argo CD the owners of the pass's releases are made once,
// and only when an obsolete directory has a record. A directory whose cleanup
// failed is reported by the cleanup itself; the others go on.
func deleteObsoleteDeployments(obsolete []cli.DeploymentName, existing map[cli.DeploymentName]bool, managed []cli.RearmDeployment) {
	var owners cli.ReleaseOwners
	for _, name := range obsolete {
		if cli.HasRecord(name) {
			owners = cli.OwnersOfPass(managed, markedNames(existing))
			break
		}
	}
	for _, name := range obsolete {
		cli.DeleteObsoleteDeployment(name, owners)
	}
}

// markedNames are the directories an entry of the pass marked, in the order of
// their names.
func markedNames(existing map[cli.DeploymentName]bool) []cli.DeploymentName {
	var marked []cli.DeploymentName
	for name, isMarked := range existing {
		if isMarked {
			marked = append(marked, name)
		}
	}
	sort.Slice(marked, func(i, j int) bool { return marked[i].String() < marked[j].String() })
	return marked
}

// namesOf lists at most maxNamesLogged names, escaped as the export summary
// escapes names.
func namesOf(names []cli.DeploymentName) []string {
	var out []string
	for i, n := range names {
		if i == maxNamesLogged {
			break
		}
		out = append(out, cli.EscapedName(n))
	}
	return out
}

// collectExistingDeployments lists the deployment directories of the
// workspace. Only a directory whose name passes DIRECTORY_NAME is one; any
// other directory is unknown: it is never cleaned up, never streamed and its
// name is never handed to a program. The unknown names are returned for the
// summary line.
func collectExistingDeployments() (map[cli.DeploymentName]bool, []string) {
	existingDeployments := make(map[cli.DeploymentName]bool)
	var unknownDirectories []string
	workspaceDirs, err := cli.ListWorkspaceDirectories()
	if err != nil {
		sugar.Error(err)
	}
	for _, dirName := range workspaceDirs {
		if dirName == "watcher" || dirName == "lost+found" {
			continue
		}
		name, err := cli.ParseDirectoryName(dirName)
		if err != nil {
			unknownDirectories = append(unknownDirectories, dirName)
			continue
		}
		existingDeployments[name] = false
	}
	return existingDeployments, unknownDirectories
}

// secretsNamespaceNotSet is the error of a deployment step that finds no
// secrets namespace.
const secretsNamespaceNotSet = "the secrets namespace is not set"

// processSingleDeployment returns a nil error only when the deployment was
// installed, when nothing was due, or when it was refused by a rule before any
// command of its own. Anything else returns an error, and an error holds the
// cleanup of the pass back: an outcome that does not decide holds, which is the
// safe side.
func processSingleDeployment(rd *cli.RearmDeployment) (bool, error) {
	name := rd.Name.String()
	namespace := rd.Namespace.String()
	if cli.SecretsNamespace == "" {
		// Cannot happen in a started process (the start sets it or stops);
		// kept as an error of this deployment.
		err := errors.New(secretsNamespaceNotSet)
		sugar.Errorw(secretsNamespaceNotSet, "deploymentName", name, "namespace", namespace)
		cli.RecordDeployFailure(name, namespace, cli.PhaseSecrets, err)
		return false, err
	}
	// A chart without a usable digest is refused before any program: no hub
	// call, no directory, no pull. It keeps running and can be uninstalled.
	if cli.CheckChartDigest(rd) {
		return false, nil
	}
	compAuth, caErr := cli.GetComponentAuthByDeliverableDigest(rd.ArtHash.String(), namespace)
	if caErr != nil {
		sugar.Errorw("Aborting deployment due to hub error fetching component auth",
			"product", rd.Product.String(),
			"namespace", namespace,
			"error", caErr)
		cli.RecordDeployFailure(name, namespace, cli.PhaseSecrets, caErr)
		return false, caErr
	}
	// The hub names the host these credentials belong to. They are used only
	// when it is the host of this entry's address: nothing is written, applied,
	// logged in with or pulled before this.
	if hostErr := cli.CheckCredentialHost(rd.ArtUri, compAuth); hostErr != nil {
		cli.ReportCredentialHostRefusal(rd.Name, rd.Namespace, cli.RuleOfRefusal(hostErr))
		// A refusal is no error of the pass: the deployment keeps running and
		// the cleanup of other deployments goes on.
		return false, nil
	}
	groupPath := rd.Name.Dir()
	if err := cli.EnsureDeploymentDir(groupPath); err != nil {
		// Not a real directory (a link, say): nothing is written through it.
		sugar.Errorw("The deployment directory is not usable",
			"deploymentName", name,
			"namespace", namespace,
			"error", err)
		cli.RecordDeployFailure(name, namespace, cli.PhaseSecrets, err)
		return false, err
	}

	var helmDownloadPa cli.RegistryCredentials

	doInstall := false
	isError := false
	// An install that became due in this pass and did not succeed stays due:
	// on every way out of the function the values file of the pass is
	// removed, so the next pass sees a change.
	outcome := installNotDue
	defer keepDueInstall(rd, &outcome)
	// The type is the hub's answer, parsed once. An answer this agent does
	// not know is a failure before anything is written.
	credType, typeErr := cli.ParseCredentialType(compAuth.Type)
	if typeErr != nil {
		return secretsFailed(name, namespace, typeErr)
	}
	helmDownloadPa.Type = credType.String()
	helmInfo := cli.GetHelmRepoInfoFromDeployment(rd)
	if credType == cli.CredentialsEcr {
		// The ECR name is checked where it is made: ecr-<name> is a label
		// value too, at most 63.
		if _, ecrErr := rd.Name.EcrSecretName(); ecrErr != nil {
			cli.RecordRefusal(name, namespace, cli.PhaseSecrets, []cli.Rule{cli.RuleName})
			sugar.Warnw("deployment refused", "key", name, "namespace", namespace, "rules", string(cli.RuleName))
			// A refusal is no failure of the pass: it holds nothing back.
			return false, nil
		}
		var ecrErr error
		helmDownloadPa, ecrErr = cli.ResolveEcrCredentials(rd, compAuth, helmInfo, getEcrToken)
		if ecrErr != nil {
			var ruleErr *cli.RuleError
			if errors.As(ecrErr, &ruleErr) && ruleErr.Rule == cli.RuleEcrAddress {
				// A refusal: the entry is left as it runs and the pass goes on.
				cli.RecordRefusal(name, namespace, cli.PhaseSecrets, []cli.Rule{cli.RuleEcrAddress})
				sugar.Warnw("deployment refused", "key", name, "namespace", namespace, "rules", string(cli.RuleEcrAddress))
				return false, nil
			}
			var stepErr *cli.PhaseError
			if errors.As(ecrErr, &stepErr) {
				return secretsFailed(name, namespace, ecrErr)
			}
			// Not a step of the cluster or of AWS: a manifest that could not be written.
			return manifestFailed(name, namespace, ecrErr)
		}
	}

	if credType == cli.CredentialsCreds {
		sugar.Debug("CREDS auth type detected for deployment: ", name, ", namespace: ", namespace)
		secretPath := groupPath + cli.RepositorySecretManifest
		sugar.Debug("Creating sealed secret at: ", secretPath)
		if err := cli.WriteRepositorySecret(secretPath, rd, compAuth, cli.SecretsNamespace, helmInfo); err != nil {
			return manifestFailed(name, namespace, err)
		}
		sugar.Debug("Applying sealed secret for: ", name)
		if err := cli.KubectlApply(secretPath); err != nil {
			return secretsFailed(name, namespace, err)
		}
		sugar.Debug("Waiting for secret to be created: ", name, " in namespace: ", cli.SecretsNamespace)
		if err := cli.WaitUntilSecretCreated(name, cli.SecretsNamespace); err != nil {
			return secretsFailed(name, namespace, err)
		}
		sugar.Debug("Resolving helm auth secret for: ", name)
		var resolveErr error
		helmDownloadPa, resolveErr = cli.ResolveHelmAuthSecret(name, credType, rd.ArtUri)
		if resolveErr != nil {
			return secretsFailed(name, namespace, resolveErr)
		}
		sugar.Debug("Helm download auth resolved, type: ", helmDownloadPa.Type)
	}

	if credType == cli.CredentialsNone {
		secretPath := groupPath + cli.RepositorySecretManifest
		if err := cli.WriteRepositorySecret(secretPath, rd, compAuth, cli.SecretsNamespace, helmInfo); err != nil {
			return manifestFailed(name, namespace, err)
		}
		if err := cli.KubectlApply(secretPath); err != nil {
			return secretsFailed(name, namespace, err)
		}
		if err := cli.WaitUntilSecretCreated(name, cli.SecretsNamespace); err != nil {
			return secretsFailed(name, namespace, err)
		}
		helmDownloadPa.Url = rd.ArtUri.String()
	}
	// The chart: the stored archive is compared with the digests ReARM names,
	// a download is compared before it is stored, and the chart directory is
	// what this process unpacked from compared bytes. Verification alone makes
	// no install due: only another version or other bytes do.
	chartOutcome, err := cli.EnsureChart(groupPath, rd, &helmDownloadPa, helmInfo)
	switch {
	case err != nil:
		sugar.Errorw("The chart of the deployment could not be put in place",
			"deploymentName", name,
			"namespace", namespace,
			"error", err)
		cli.RecordDeployFailure(name, namespace, cli.PhaseHelmInstall, err)
		isError = true
	case chartOutcome == cli.ChartRefused:
		// Reported by the step. A refusal is no error of the pass: the
		// deployment keeps running, takes no values change, and the cleanup
		// of other deployments goes on.
		return false, nil
	case chartOutcome == cli.ChartChanged:
		doInstall = true
		outcome = installNotReached
	}

	if !isError {
		err = cli.ResolvePreviousDiffFile(groupPath)
		cli.RecordDeployFailure(name, namespace, cli.PhaseValuesMerge, err)
		isError = (err != nil)
	}

	if !isError {
		err = cli.MergeHelmValues(groupPath, rd)
		cli.RecordDeployFailure(name, namespace, cli.PhaseValuesMerge, err)
		isError = (err != nil)
	}

	if !isError {
		err = cli.ReplaceTagsForDiff(groupPath, namespace)
		cli.RecordDeployFailure(name, namespace, cli.PhaseTagReplace, err)
		isError = (err != nil)
	}

	if !isError && !doInstall {
		doInstall = cli.IsValuesDiff(groupPath)
		if doInstall {
			outcome = installNotReached
		}
	}
	if !isError && !doInstall {
		done, readErr := cli.IsFirstInstallDone(rd)
		if readErr != nil {
			// The agent could not ask: nothing is installed, the next pass asks
			// again. Nothing was due, so nothing is removed.
			err = readErr
			cli.RecordDeployFailure(name, namespace, cli.PhaseHelmInstall, err)
			isError = true
		} else if !done {
			doInstall = true
			outcome = installNotReached
		}
	}

	if !isError && doInstall {
		err = cli.SetHelmChartAppVersion(groupPath, rd)
		cli.RecordDeployFailure(name, namespace, cli.PhaseHelmInstall, err)
		isError = (err != nil)
	}

	if !isError && doInstall {
		err = cli.ReplaceTagsForInstall(groupPath, namespace)
		cli.RecordDeployFailure(name, namespace, cli.PhaseTagReplace, err)
		isError = (err != nil)
	}

	if !isError && doInstall {
		err = cli.InstallApplication(groupPath, rd)
		cli.RecordDeployFailure(name, namespace, cli.PhaseHelmInstall, err)
		isError = (err != nil)
		outcome = installOutcomeOf(err, cli.IsArgoEnabled())
	}

	if !isError && doInstall {
		cli.RecordDeployedData(groupPath, rd)
	}

	return !isError && doInstall, err
}

// installOutcome is what became of the install of a deployment in one pass.
type installOutcome int

const (
	// installNotDue: no install was due in this pass.
	installNotDue installOutcome = iota
	// installNotReached: an install became due, and the pass left the
	// deployment before the install step returned.
	installNotReached
	// installInstalled: the install step returned success.
	installInstalled
	// installApplicationNotWritten: an Argo mode, the Application's write
	// failed or was refused.
	installApplicationNotWritten
	// installHelmFailed: standalone mode, the helm command of the install
	// step failed.
	installHelmFailed
	// installCheckRefused: strict mode, the image check refused the install's
	// text, or the agent's own chart has no value strictImages; nothing was
	// installed.
	installCheckRefused
	// installCheckNotRun: strict mode, no verdict; nothing was installed.
	installCheckNotRun
	// installInstalledUnchecked: strict mode, Helm ended with success without
	// a passed check.
	installInstalledUnchecked
)

func (o installOutcome) String() string {
	switch o {
	case installNotReached:
		return "NOT_REACHED"
	case installInstalled:
		return "INSTALLED"
	case installApplicationNotWritten:
		return "APPLICATION_NOT_WRITTEN"
	case installHelmFailed:
		return "HELM_FAILED"
	case installCheckRefused:
		return "CHECK_REFUSED"
	case installCheckNotRun:
		return "CHECK_NOT_RUN"
	case installInstalledUnchecked:
		return "INSTALLED_UNCHECKED"
	}
	return "NOT_DUE"
}

// staysDue is true for the outcomes after which the install is due again on
// the next pass. A failed helm upgrade in standalone mode is not repeated
// until the version or the values change (it would need a back-off), nor is
// an install that Helm made without a passed image check. A refused or
// unchecked strict install stored nothing and is tried again.
func (o installOutcome) staysDue() bool {
	return o == installNotReached || o == installApplicationNotWritten ||
		o == installCheckRefused || o == installCheckNotRun
}

// installOutcomeOf is the outcome of the install step from its own result.
func installOutcomeOf(err error, argo bool) installOutcome {
	var checkErr *cli.CheckError
	if errors.As(err, &checkErr) {
		return outcomeOfCheck(checkErr.Kind)
	}
	switch {
	case err == nil:
		return installInstalled
	case argo:
		return installApplicationNotWritten
	}
	return installHelmFailed
}

// outcomeOfCheck is the outcome of a strict install step that did not end
// with a passed check and an install.
func outcomeOfCheck(kind cli.CheckErrorKind) installOutcome {
	switch kind {
	case cli.CheckRefused, cli.OwnChartWithoutMode:
		return installCheckRefused
	case cli.InstalledUnchecked:
		return installInstalledUnchecked
	case cli.ModeNotSupported:
		return installApplicationNotWritten
	}
	return installCheckNotRun
}

// keepDueInstall runs deferred on every way out of processSingleDeployment:
// when the outcome stays due it removes the values file of the pass and logs
// one line.
func keepDueInstall(rd *cli.RearmDeployment, outcome *installOutcome) {
	if !outcome.staysDue() {
		return
	}
	cli.KeepDeploymentInstallDue(rd, outcome.String())
}

// manifestFailed ends a deployment whose repository secret could not be
// written: it is logged and reported in the phase SECRETS, and nothing is
// applied.
// secretsFailed ends a deployment whose write, wait or read of a repository
// secret failed or ran out: it is logged and reported in the phase SECRETS,
// and no further command is started for the entry in this pass. The error is
// returned, so the pass counts it.
func secretsFailed(name, namespace string, err error) (bool, error) {
	sugar.Errorw("A step of the repository secret failed",
		"deploymentName", name,
		"namespace", namespace,
		"error", err)
	cli.RecordDeployFailure(name, namespace, cli.PhaseSecrets, err)
	return false, err
}

func manifestFailed(name, namespace string, err error) (bool, error) {
	sugar.Errorw("Failed to write a manifest of the deployment",
		"deploymentName", name,
		"namespace", namespace,
		"error", err)
	cli.RecordDeployFailure(name, namespace, cli.PhaseSecrets, err)
	return false, err
}
