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
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	cdx "github.com/CycloneDX/cyclonedx-go"
)

const (
	WorkValues          = "work-values.yaml"
	ValuesDiff          = "values-diff.yaml"
	ValuesDiffPrev      = "values-diff-prev.yaml"
	LastVersionFile     = "last_version"
	InstallValues       = "install-values.yaml"
	RecordedDeloyedData = "recorded-deployed-data.json"
	CustomValuesFile    = "rearm-custom-values.yaml"
)

// sealingControllerNotFound is the reason of the stop at start when the
// sealing certificate could not be fetched.
const sealingControllerNotFound = "the sealed-secrets controller was not found; install it and rearm-cd starts again"

// StopWithoutSealingController ends the process before its first pass when
// the sealing certificate could not be fetched at start: every deployment is
// written as a SealedSecret, so nothing can be installed without the
// controller. Four lines of advice, then the stop through the one door; like
// the stop's line, the advice carries no stack (stopLog).
func StopWithoutSealingController() {
	advice := stopLog()
	advice.Error("Sealed Secrets controller is not installed in the cluster.")
	advice.Error("Please install it manually using Helm:")
	advice.Error("  helm install sealed-secrets -n kube-system --set-string fullnameOverride=sealed-secrets-controller oci://registry.relizahub.com/library/sealed-secrets")
	advice.Error("For more information, see: https://github.com/bitnami-labs/sealed-secrets#helm-chart")
	StopAtStart(sealingControllerNotFound)
}

// ResolveHelmAuthSecret reads the credentials of a repository Secret back.
// The password never exists as a plain string in the agent: kubectl's stdout
// is declared a secret, decoded and trimmed as a Secret. The login and the
// password are used without the blanks, tabs and line breaks at their ends,
// which the shell dropped before; the login is an identifier and is not
// masked by value. The type is the hub's answer, given by the caller, and the
// address the entry's chart address: nothing the Secret holds decides where
// the credentials go, so its url is not read. A read that fails, a text that
// is not base64 and an empty login or password are errors, before helm starts.
func ResolveHelmAuthSecret(secretName string, credType CredentialType, chartAddress ChartAddress) (RegistryCredentials, error) {
	var pa RegistryCredentials
	username, err := readSecretField(secretName, "--output=jsonpath={.data.username}")
	if err != nil {
		return pa, err
	}
	password, err := readSecretPassword(secretName)
	if err != nil {
		return pa, err
	}
	pa.Type = credType.String()
	pa.Url = chartAddress.String()
	pa.Login = strings.Trim(username, trimmedBytes)
	pa.Password = password
	if pa.Login == "" || pa.Password.IsEmpty() {
		return RegistryCredentials{}, NewPhaseError(PhaseSecrets, errors.New("the Secret holds no login or no password"), "", "")
	}
	return pa, nil
}

// readSecretPassword reads the password of a Secret in the secrets namespace
// as a secret: the stdout of kubectl is never a plain string or a log line.
// A failed read, and a text that is not base64, are errors and say nothing of
// what kubectl printed.
func readSecretPassword(secretName string) (Secret, error) {
	var none Secret
	res, err := run(newCommand(KubectlApp, "get", "secret").
		words("--output=jsonpath={.data.password}").
		opt("--namespace", SecretsNamespace).
		values(secretName).
		quiet().
		secretOutput().
		build())
	if err != nil {
		return none, NewPhaseError(PhaseSecrets, errors.New("the repository secret could not be read"), "", res.Stderr)
	}
	password, err := secretFromBase64(res.Secret)
	if err != nil {
		// Not base64: nothing of the text is logged.
		return none, NewPhaseError(PhaseSecrets, errors.New("the repository secret could not be decoded"), "", "")
	}
	return password.Trimmed(), nil
}

// readSecretField reads one field of a Secret in the secrets namespace and
// decodes it. A failed read and a value that does not decode are errors.
func readSecretField(secretName string, output word) (string, error) {
	res, err := run(newCommand(KubectlApp, "get", "secret").
		words(output).
		opt("--namespace", SecretsNamespace).
		values(secretName).
		quiet().
		build())
	if err != nil {
		return "", NewPhaseError(PhaseSecrets, errors.New("the repository secret could not be read"), "", res.Stderr)
	}
	return decodeBase64Text(res.Stdout), nil
}

// KubectlApply applies a manifest file. The error carries kubectl's output
// as the detail of the failure, after the output rule: kubectl prints the
// patch it tried to send, which can hold a values file. Under dry run
// nothing is applied and there is no error.
func KubectlApply(path string) error {
	res, err := runMutating(newCommand(KubectlApp, "apply").opt("--filename", path).build())
	if err != nil {
		return NewPhaseError("", err, res.Stdout, res.Stderr)
	}
	return nil
}

// cleanupHelmChart removes the unpacked chart and its archives from the
// deployment's directory. It takes a checked chart part, so an empty part,
// which would name the deployment directory itself, cannot reach it.
func cleanupHelmChart(dir string, chart ChartPart) {
	removeChartFiles(dir, chart.String())
}

func GetHelmRepoInfoFromDeployment(rd *RearmDeployment) HelmRepoInfo {
	var helmRepoInfo HelmRepoInfo

	artUri := rd.ArtUri.String()
	helmRepoInfo.ChartName = GetChartNameFromDeployment(rd)
	lastSlash := strings.LastIndex(artUri, "/")
	if lastSlash > 0 {
		helmRepoInfo.RepoUri = artUri[:lastSlash]
	} else {
		helmRepoInfo.RepoUri = artUri
	}

	// OCI unless the chart address says otherwise. Every deployment reaching here comes from a BOM
	// component with HelmMimeType, application/vnd.cncf.helm.config.v1+json, which is the config
	// media type of a chart stored in an OCI registry: the chart is an OCI artifact by definition.
	// Guessing from the registry's hostname instead missed every registry not on the list, and
	// a miss fell through to the classic branch, which runs `helm repo add` and fetches index.yaml,
	// a 403 from an OCI-only registry (seen with registry.rearmhq.com before it was listed).
	// A classic repository is still used when the address asks for one: an explicit http:// or
	// https:// scheme, or a Harbor /chartrepo/ path.
	helmRepoInfo.UseOci = true
	if strings.HasPrefix(artUri, "oci://") {
		helmRepoInfo.OciUri = artUri
	} else if strings.HasPrefix(artUri, "http://") || strings.HasPrefix(artUri, "https://") ||
		strings.Contains(artUri, "/chartrepo/") {
		helmRepoInfo.UseOci = false
	}

	// Add protocol if missing
	if !strings.HasPrefix(helmRepoInfo.RepoUri, "http://") && !strings.HasPrefix(helmRepoInfo.RepoUri, "https://") && !strings.HasPrefix(helmRepoInfo.RepoUri, "oci://") {
		if helmRepoInfo.UseOci {
			// For OCI registries without protocol, add oci://
			helmRepoInfo.RepoUri = "oci://" + helmRepoInfo.RepoUri
			helmRepoInfo.OciUri = helmRepoInfo.RepoUri + "/" + helmRepoInfo.ChartName
		} else {
			// For traditional Helm repos without protocol, add https://
			helmRepoInfo.RepoUri = "https://" + helmRepoInfo.RepoUri
		}
	}

	helmRepoInfo.RepoHost = strings.Replace(helmRepoInfo.RepoUri, "https://", "", -1)
	helmRepoInfo.RepoHost = strings.Replace(helmRepoInfo.RepoHost, "http://", "", -1)
	helmRepoInfo.RepoHost = strings.Replace(helmRepoInfo.RepoHost, "oci://", "", -1)

	// Construct OciUri if needed and not already set (uses full path)
	if helmRepoInfo.UseOci && helmRepoInfo.OciUri == "" {
		helmRepoInfo.OciUri = "oci://" + helmRepoInfo.RepoHost + "/" + helmRepoInfo.ChartName
	}

	// Extract only the registry hostname for helm registry login (e.g., ghcr.io from ghcr.io/traefik/helm)
	helmRepoInfo.RegistryHost = helmRepoInfo.RepoHost
	if slashIdx := strings.Index(helmRepoInfo.RegistryHost, "/"); slashIdx > 0 {
		helmRepoInfo.RegistryHost = helmRepoInfo.RegistryHost[:slashIdx]
	}

	return helmRepoInfo
}

type HelmRepoInfo struct {
	ChartName    string
	RepoUri      string
	RepoHost     string
	RegistryHost string
	UseOci       bool
	OciUri       string
}

// ociRef is the reference passed to `helm pull`. An explicit oci:// URI on the
// registered artifact wins; otherwise it is derived from the repo host, so the
// OCI transport is usable even when detection did not select it.
func (hri HelmRepoInfo) ociRef() string {
	if hri.OciUri != "" {
		return hri.OciUri
	}
	return "oci://" + hri.RepoHost + "/" + hri.ChartName
}

// classicRepoUri is the chart-repository URI for the `helm repo add` transport.
// A repository recorded with an explicit http:// or https:// scheme (which is what
// selects the classic transport) is used exactly as recorded, so an http-only
// repository stays on http. Otherwise RepoUri carries the oci:// scheme of OCI
// detection, and https:// is rebuilt from RepoHost: the fallback for a classic
// repository recorded as a bare host, which detection treats as OCI.
func (hri HelmRepoInfo) classicRepoUri() string {
	if strings.HasPrefix(hri.RepoUri, "http://") || strings.HasPrefix(hri.RepoUri, "https://") {
		return hri.RepoUri
	}
	return "https://" + hri.RepoHost
}

// pullHelmChartOci logs in to the registry, unless the chart needs no
// credentials, and pulls. The password reaches helm on its standard input;
// the login is an argument, shown as [REDACTED] on any line that prints the
// command. An empty login or password starts nothing and is an error.
func pullHelmChartOci(path string, rd *RearmDeployment, pa *RegistryCredentials, hri HelmRepoInfo) error {
	var err error
	if pa.Type != "NOCREDS" {
		_, err = run(newCommand(HelmApp, "registry", "login").
			hidden("--username", pa.Login).
			words("--password-stdin").
			values(hri.RegistryHost).
			secretInput(pa.Password, "registry password").
			build())
	}
	if err == nil {
		_, err = run(newCommand(HelmApp, "pull").
			opt("--version", rd.ArtVersion.String()).
			opt("--destination", path).
			values(hri.ociRef()).
			build())
	}
	return err
}

// pullHelmChartClassic adds the repository, updates it and pulls. With
// credentials the password reaches helm on its standard input; helm reads it
// there only when the user name is not empty, so an empty login or password
// starts nothing and is an error.
func pullHelmChartClassic(path string, rd *RearmDeployment, pa *RegistryCredentials, hri HelmRepoInfo) error {
	var err error
	repoUri := hri.classicRepoUri()
	repoAdd := newCommand(HelmApp, "repo", "add").words("--force-update")
	if pa.Type != "NOCREDS" {
		repoAdd.hidden("--username", pa.Login).words("--password-stdin").secretInput(pa.Password, "repository password")
	}
	_, err = run(repoAdd.values(hri.ChartName, repoUri).build())
	if err == nil {
		run(newCommand(HelmApp, "repo", "update").values(hri.ChartName).build())
		// This pull error used to be discarded, which made a failed pull after a
		// successful `repo add` look like success. The retry below needs it.
		_, err = run(newCommand(HelmApp, "pull").
			opt("--version", rd.ArtVersion.String()).
			opt("--destination", path).
			values(hri.ChartName + "/" + hri.ChartName).
			build())
	}
	return err
}

// DownloadHelmChart downloads the deployment's chart into the deployment
// directory at path. helm writes into a download directory of its own,
// <dir>.pull/, that is empty before every pull and is removed on every way
// out. What comes out of it is looked at before anything of the deployment
// directory changes (cli/workspace.go): exactly one regular file ending in
// .tgz of at most 32 MiB. It is compared with the digests ReARM names and
// unpacked beside the chart directory (cli/chartverify.go); only then it is
// stored as <chart>.tgz, the chart directory is swapped and last_version is
// written. A failed or refused download leaves what is in place.
func DownloadHelmChart(path string, rd *RearmDeployment, pa *RegistryCredentials, helmRepoInfo HelmRepoInfo) error {
	d, err := openDeployment(path)
	if err == nil {
		defer d.Close()
		_, err = d.downloadChart(rd, pa, helmRepoInfo, rd.ArtUri.Part().String())
	}
	if err != nil {
		sugar.Errorw("Failed to download helm chart",
			"product", rd.Product.String(),
			"version", rd.ArtVersion.String(),
			"chartName", helmRepoInfo.ChartName,
			"namespace", rd.Namespace.String(),
			"repoUri", helmRepoInfo.RepoUri,
			"error", err)
	}
	return err
}

// pullChart pulls the chart into <dir>.pull/pad/out, trying the other
// transport when the first fails, and looks at what came out. It gives the
// name of the one archive file there.
func (d *deploymentDir) pullChart(rd *RearmDeployment, pa *RegistryCredentials, helmRepoInfo HelmRepoInfo) (string, error) {
	destination := d.path + downloadDestination

	primary, secondary := pullHelmChartClassic, pullHelmChartOci
	primaryKind, secondaryKind := "classic", "oci"
	if helmRepoInfo.UseOci {
		primary, secondary = pullHelmChartOci, pullHelmChartClassic
		primaryKind, secondaryKind = "oci", "classic"
	}

	if err := d.freshDownloadDir(); err != nil {
		return "", err
	}
	err := primary(destination, rd, pa, helmRepoInfo)
	if err != nil {
		// Transport selection is a hostname heuristic, so it cannot know every
		// registry: a failure on the guessed transport is not conclusive. Retry
		// with the other one before failing the deployment. This is what keeps a
		// chart on an unrecognised OCI registry deployable without an allowlist
		// entry, and vice versa.
		sugar.Infow("Helm chart download failed, retrying with the other transport",
			"product", rd.Product.String(),
			"chartName", helmRepoInfo.ChartName,
			"tried", primaryKind,
			"retryingWith", secondaryKind,
			"error", err)
		if err := d.freshDownloadDir(); err != nil {
			return "", err
		}
		fallbackErr := secondary(destination, rd, pa, helmRepoInfo)
		if fallbackErr != nil {
			sugar.Errorw("Helm chart download failed on both transports",
				"product", rd.Product.String(),
				"chartName", helmRepoInfo.ChartName,
				primaryKind+"Error", err,
				secondaryKind+"Error", fallbackErr)
			return "", err
		}
	}
	// A transport reported success: look at what it left.
	return d.checkDownload()
}

// resolveCustomValuesFromHub fetches CUSTOM_VALUES from the hub and writes them
// to disk. Returns (present, error). A nil error with present=false means the
// hub responded successfully but no CUSTOM_VALUES are configured. A non-nil
// error means the hub call or its response could not be processed — callers
// must abort the deployment cycle rather than proceed with stripped values,
// otherwise a transient hub outage produces a values diff and triggers a
// spurious redeploy.
func resolveCustomValuesFromHub(groupPath string, rd *RearmDeployment) (bool, error) {
	custValCmd := newCommand(RearmCliApp, "devops", "instprops").
		words("--property=CUSTOM_VALUES", "--usenamespaceproduct=true").
		opt("--namespace", rd.Namespace.String()).
		optEmptyOk("--product", rd.Product.String()).
		build()
	sugar.Debug("Fetching CUSTOM_VALUES for product: ", rd.Product.String(), " namespace: ", rd.Namespace.String())
	sugar.Debug("Command: ", custValCmd.display())
	res, err := run(custValCmd)
	propsFromCli, stderr := res.Stdout, res.Stderr
	if err != nil {
		sugar.Errorw("Failed to fetch CUSTOM_VALUES from hub",
			"product", rd.Product.String(),
			"namespace", rd.Namespace.String(),
			"stderr", stderr,
			"error", err)
		return false, fmt.Errorf("fetch CUSTOM_VALUES for %s/%s: %w", rd.Namespace.String(), rd.Product.String(), err)
	}
	// The answer holds values, which can hold secrets: its length and the
	// names of its properties are logged, never a value.
	var secretPropsResp SecretPropsCliResponse
	if unmarshalErr := json.Unmarshal([]byte(propsFromCli), &secretPropsResp); unmarshalErr != nil {
		sugar.Errorw("Failed to unmarshal CUSTOM_VALUES response",
			"product", rd.Product.String(),
			"namespace", rd.Namespace.String(),
			"responseBytes", len(propsFromCli),
			"error", unmarshalErr)
		return false, fmt.Errorf("unmarshal CUSTOM_VALUES for %s/%s: %w", rd.Namespace.String(), rd.Product.String(), unmarshalErr)
	}
	sugar.Debugw("custValues response", "responseBytes", len(propsFromCli), "properties", propertyKeys(secretPropsResp.Properties))

	if len(secretPropsResp.Properties) == 0 {
		sugar.Debug("No CUSTOM_VALUES found for product: ", rd.Product.String(), " namespace: ", rd.Namespace.String())
		return false, nil
	}

	custValues := secretPropsResp.Properties[0].Value
	sugar.Debug("CUSTOM_VALUES found, length: ", len(custValues), " bytes")
	if len(custValues) == 0 {
		return false, nil
	}

	helmChartName := GetChartNameFromDeployment(rd)
	customValuesFilePath := helmChartName + "/" + CustomValuesFile
	sugar.Debug("Writing CUSTOM_VALUES to: ", groupPath+customValuesFilePath)
	d, err := openDeployment(groupPath)
	if err != nil {
		return false, fmt.Errorf("open the deployment directory %s: %w", groupPath, err)
	}
	defer d.Close()
	if err := d.writeFile(customValuesFilePath, []byte(custValues), 0644); err != nil {
		return false, fmt.Errorf("write custom values to %s: %w", groupPath+customValuesFilePath, err)
	}
	sugar.Debug("Wrote ", len(custValues), " bytes to custom-values.yaml")
	return true, nil
}

// propertyKeys are the names of the properties of an answer, never a value.
func propertyKeys(props []ResolvedProperty) []string {
	keys := make([]string, 0, len(props))
	for _, p := range props {
		keys = append(keys, p.Key)
	}
	return keys
}

func MergeHelmValues(groupPath string, rd *RearmDeployment) error {
	sugar.Debug("=== Starting Helm Values Merge ===")
	hasCustomValues, custValErr := resolveCustomValuesFromHub(groupPath, rd)
	if custValErr != nil {
		// Fail closed: a hub outage must not look like a configuration change.
		// Returning early aborts this deployment for the cycle; the loop retries
		// on the next pass when the hub is reachable.
		return custValErr
	}
	helmChartName := GetChartNameFromDeployment(rd)
	merge := newCommand(RearmCliApp, "devops", "helmvalues").opt("--values", rd.ConfigFile.String())
	if hasCustomValues {
		merge.opt("--values", CustomValuesFile)
		sugar.Debug("Merging with CUSTOM_VALUES")
	} else {
		sugar.Debug("No CUSTOM_VALUES to merge, using default values only")
	}
	if err := clearOutputs(groupPath, WorkValues); err != nil {
		return NewPhaseError(PhaseValuesMerge, err, "", "")
	}
	helmValuesCmd := merge.opt("--outfile", groupPath+WorkValues).values(groupPath + helmChartName).build()
	sugar.Debug("Merge command: ", helmValuesCmd.display())
	res, err := run(helmValuesCmd)
	stdout, stderr := res.Stdout, res.Stderr
	if err != nil {
		sugar.Error("Failed to merge helm values: ", err)
		sugar.Error("stdout: ", shown(stdout))
		sugar.Error("stderr: ", stderr)
		// Carry the subprocess output so the controller can classify and report
		// this to ReARM. Only stdout/stderr -- never the argument list, which
		// can contain credentials.
		return NewPhaseError(PhaseValuesMerge, err, stdout, stderr)
	}
	sugar.Debug("Helm values merged successfully")
	return nil
}

// clearOutputs prepares the paths of files a program is going to write: what
// is there and is not a regular file (a link) is removed first.
func clearOutputs(groupPath string, names ...string) error {
	d, err := openDeployment(groupPath)
	if err != nil {
		return err
	}
	defer d.Close()
	for _, name := range names {
		if err := d.clearOutput(name); err != nil {
			return err
		}
	}
	return nil
}

func ResolvePreviousDiffFile(groupPath string) error {
	d, err := openDeployment(groupPath)
	if err == nil {
		defer d.Close()
		err = d.removeAll(ValuesDiffPrev)
		if err == nil {
			err = copyPrevValues(d)
		}
	}
	if err != nil {
		sugar.Error("Failed to keep the previous values diff: ", err)
	}
	return err
}

// KeepInstallDue removes <dir>values-diff.yaml and nothing else, through the
// workspace helper: the next pass then has no earlier values to compare with,
// which counts as a change, so an install that was due and did not succeed is
// due again. A file that is not there is no error; a directory at that name is
// not removed. It is the only statement of the agent that removes the file.
func KeepInstallDue(groupPath string) error {
	return removeInDeployment(groupPath, ValuesDiff)
}

// KeepDeploymentInstallDue logs one info line "install stays due" with the
// deployment's name, its namespace and the outcome's word in the field after,
// then removes the values file of the pass (KeepInstallDue). A removal that
// fails is one error line; the deployment's failure is reported already.
func KeepDeploymentInstallDue(rd *RearmDeployment, after string) {
	sugar.Infow("install stays due",
		"deploymentName", rd.Name.String(),
		"namespace", rd.Namespace.String(),
		"after", after)
	if err := KeepInstallDue(rd.Name.Dir()); err != nil {
		sugar.Errorw("Failed to remove the values diff file",
			"deploymentName", rd.Name.String(),
			"namespace", rd.Namespace.String(),
			"error", err)
	}
}

func ReplaceTagsForDiff(groupPath string, namespace string) error {
	if err := clearOutputs(groupPath, ValuesDiff); err != nil {
		return err
	}
	_, err := run(newCommand(RearmCliApp, "devops", "replacetags").
		opt("--infile", groupPath+WorkValues).
		opt("--outfile", groupPath+ValuesDiff).
		words("--fordiff=true", "--resolveprops=true").
		opt("--namespace", namespace).
		build())
	return err
}

func ReplaceTagsForInstall(groupPath string, namespace string) error {
	if err := clearOutputs(groupPath, InstallValues); err != nil {
		return NewPhaseError(PhaseTagReplace, err, "", "")
	}
	replaceTagsCmd := newCommand(RearmCliApp, "devops", "replacetags").
		opt("--infile", groupPath+WorkValues).
		opt("--outfile", groupPath+InstallValues).
		words("--resolveprops=true").
		opt("--namespace", namespace).
		build()
	sugar.Info("Replacing tags for install, command: ", replaceTagsCmd.display())
	res, err := run(replaceTagsCmd)
	stdout, stderr := res.Stdout, res.Stderr
	if err != nil {
		sugar.Error("Failed to replace tags: ", err)
		sugar.Error("stdout: ", shown(stdout))
		sugar.Error("stderr: ", stderr)
		return NewPhaseError(PhaseTagReplace, err, stdout, stderr)
	}
	sugar.Info("Tags replaced successfully, install-values.yaml created")
	return nil
}

func IsValuesDiff(groupPath string) bool {
	isDiff := false
	d, err := openDeployment(groupPath)
	if err != nil {
		sugar.Error(err)
		return true
	}
	defer d.Close()
	prevVal, err := d.readFile(ValuesDiffPrev, maxValuesFileBytes)
	if err != nil && errors.Is(err, os.ErrNotExist) {
		isDiff = true
	} else if err != nil {
		sugar.Error(err)
	}

	if !isDiff {
		newVal, err := d.readFile(ValuesDiff, maxValuesFileBytes)
		if err != nil {
			sugar.Error(err)
		}

		if 0 != strings.Compare(string(newVal), string(prevVal)) {
			isDiff = true
		}
	}
	return isDiff
}

func IsFirstHelmInstallDone(rd *RearmDeployment) bool {
	helmChartName := GetChartNameFromDeployment(rd)
	res, _ := run(newCommand(HelmApp, "list").
		opt("--filter", "^"+regexp.QuoteMeta(helmChartName)+"$").
		opt("--namespace", rd.Namespace.String()).
		quiet().
		build())
	// The listing has a header line; a second line is the release.
	return countLines(res.Stdout) > 1
}

func SetHelmChartAppVersion(groupPath string, rd *RearmDeployment) error {
	var err error
	if len(rd.AppVersion.String()) > 0 {
		helmChartName := GetChartNameFromDeployment(rd)
		var d *deploymentDir
		d, err = openDeployment(groupPath)
		if err == nil {
			defer d.Close()
			err = setChartAppVersion(d, helmChartName+"/Chart.yaml", rd.AppVersion.String())
		}
		if err != nil {
			sugar.Error("Failed to set the chart's appVersion: ", err)
		}
	}
	return err
}

func InstallHelmChart(groupPath string, rd *RearmDeployment) error {
	if strictImages == strictOn {
		return installHelmChartStrict(groupPath, rd)
	}
	helmChartName := GetChartNameFromDeployment(rd)
	sugar.Info("Installing chart ", helmChartName, " for namespace ", rd.Namespace.String())
	CreateNamespaceIfMissing(rd.Namespace.String())
	helmCmd := newCommand(HelmApp, "upgrade", "--install").
		words(helmForceConflictsArgs()...).
		opt("--namespace", rd.Namespace.String()).
		opt("--values", groupPath+InstallValues).
		values(helmChartName, groupPath+helmChartName).
		build()
	sugar.Info("Helm install command: ", helmCmd.display())
	sugar.Info("Using values file: ", groupPath+InstallValues)
	res, err := runMutating(helmCmd)
	stdout, stderr := res.Stdout, res.Stderr
	if err == nil {
		sugar.Info("Successfully deployed chart ", helmChartName, " version ", rd.ArtVersion.String(), " to namespace ", rd.Namespace.String())
		return nil
	}
	sugar.Error("Failed to install chart: ", err)
	sugar.Error("stdout: ", shown(stdout))
	sugar.Error("stderr: ", stderr)
	return NewPhaseError(PhaseHelmInstall, err, stdout, stderr)
}

// installHelmChartStrict is the install step in strict image mode. For the
// agent's own release it first refuses a chart without the value
// strictImages and otherwise keeps the value true with one --set. Then: a
// fresh directory for the result, the files of crds/ checked, the namespace,
// and the install command with the check as Helm's post-renderer, whose
// result file and exit decide the verdict (README, Strict image mode). Under
// DRY_RUN the install command is logged and nothing is checked.
func installHelmChartStrict(groupPath string, rd *RearmDeployment) error {
	helmChartName := GetChartNameFromDeployment(rd)
	ns := rd.Namespace.String()
	own := isOwnRelease(ns, helmChartName)
	if own && !chartDeclaresStrictImages(groupPath, helmChartName) {
		sugar.Warnw("own chart has no strictImages value, install refused",
			"deployment", rd.Name.String(),
			"namespace", ns)
		return &CheckError{Kind: OwnChartWithoutMode}
	}
	dir, err := makeCheckDir()
	if err != nil {
		sugar.Errorw("the directory of the image check could not be made", "error", err)
		return notRun("", "")
	}
	defer removeCheckDir(dir)
	if hubURI == "" {
		sugar.Error("strict image mode needs REARM_URI; the image check cannot run")
		return notRun("", "")
	}
	resultPath := dir + "/" + checkResultFile
	b := newCommand(HelmApp, "upgrade", "--install").
		words(helmForceConflictsArgs()...).
		opt("--namespace", ns).
		opt("--values", groupPath+InstallValues)
	if own {
		b = b.opt("--set", "strictImages=true")
		sugar.Info("strict image mode is kept on for the own release")
	}
	helmCmd := b.opt("--post-renderer", checkPlugin).
		opt("--post-renderer-args", "--namespace="+ns).
		opt("--post-renderer-args", "--resultfile="+resultPath).
		opt("--post-renderer-args", "--uri="+hubURI).
		secretEnv("REARM_APIKEYID", hubKeyID).
		secretEnv("REARM_APIKEY", hubKey).
		values(helmChartName, groupPath+helmChartName).
		build()
	if DryRun {
		if _, err := runMutating(helmCmd); err != nil {
			return notRun("", "")
		}
		return nil
	}
	if err := checkChartCrds(groupPath, helmChartName, ns); err != nil {
		if err.Kind == CheckRefused {
			logRefusal(rd, err)
		}
		return err
	}
	CreateNamespaceIfMissing(ns)
	sugar.Info("Installing chart ", helmChartName, " for namespace ", ns, " in strict image mode")
	sugar.Info("Helm install command: ", helmCmd.display())
	res, helmErr := runMutating(helmCmd)
	result, ok := readCheckResult(resultPath)
	verdict := judge(result, ok)
	switch {
	case helmErr == nil && verdict == resultPass:
		logPass(rd, result)
		sugar.Info("Successfully deployed chart ", helmChartName, " version ", rd.ArtVersion.String(), " to namespace ", ns)
		return nil
	case helmErr == nil:
		sugar.Errorw("Helm ended with success without a passed image check; the release is installed and NOT checked",
			"deployment", rd.Name.String(),
			"namespace", ns)
		return &CheckError{Kind: InstalledUnchecked}
	case verdict == resultPass:
		sugar.Error("Failed to install chart: ", helmErr)
		return NewPhaseError(PhaseHelmInstall, helmErr, res.Stdout, res.Stderr)
	case verdict == resultRefusal:
		refused := &CheckError{Kind: CheckRefused, checked: checkedManifests, result: result}
		logRefusal(rd, refused)
		return refused
	}
	sugar.Errorw("the image check gave no verdict; nothing was installed",
		"deployment", rd.Name.String(),
		"namespace", ns)
	return notRun(res.Stdout, res.Stderr)
}

// checkChartCrds checks the files of the chart's crds/ directory, which Helm
// creates before it renders and without the post-renderer: helm show crds
// prints them, and the plain form of the check reads that text. No file, or
// only blanks: nothing to check. A pass is exit status 0 with a passing
// result; exit status 3 with a refusing result is a refusal; anything else is
// CHECK_NOT_RUN.
func checkChartCrds(groupPath string, chartName string, ns string) *CheckError {
	crds, err := run(newCommand(HelmApp, "show", "crds").plain(groupPath + chartName).build())
	if err != nil {
		return notRun(crds.Stdout, crds.Stderr)
	}
	if strings.TrimSpace(crds.Stdout) == "" {
		return nil
	}
	res, err := run(newCommand(RearmCliApp, "devops", "checkimages").
		words("--rendered=-", "--format=json").
		opt("--namespace", ns).
		input([]byte(crds.Stdout)).
		build())
	result, ok := parseCheckResult([]byte(res.Stdout))
	verdict := judge(result, ok)
	switch {
	case err == nil && verdict == resultPass:
		return nil
	case err != nil && res.ExitCode == 3 && verdict == resultRefusal:
		return &CheckError{Kind: CheckRefused, checked: checkedCrds, result: result}
	}
	return notRun("", res.Stderr)
}

// deployedRecord is recorded-deployed-data.json, with today's field names, so
// a record written by an earlier version of the agent is read by this one and
// the other way round.
type deployedRecord struct {
	Name            string
	Namespace       string
	Product         string
	ArtUri          string
	ArtVersion      string
	ArtHash         cdx.Hash
	ConfigFile      string
	AppVersion      string
	IntegrationType string
}

// maxRecordBytes is the largest record the cleanup reads.
const maxRecordBytes = 64 * 1024

func recordOf(rd *RearmDeployment) deployedRecord {
	return deployedRecord{
		Name:            rd.Name.String(),
		Namespace:       rd.Namespace.String(),
		Product:         rd.Product.String(),
		ArtUri:          rd.ArtUri.String(),
		ArtVersion:      rd.ArtVersion.String(),
		ArtHash:         cdx.Hash{Algorithm: cdx.HashAlgorithm(rd.ArtHash.exportSpelling()), Value: rd.ArtHash.Hex()},
		ConfigFile:      rd.ConfigFile.String(),
		AppVersion:      rd.AppVersion.String(),
		IntegrationType: string(rd.IntegrationType),
	}
}

func RecordDeployedData(groupPath string, rd *RearmDeployment) {
	rdJson, err := json.Marshal(recordOf(rd))
	if err != nil {
		sugar.Error(err)
	}
	d, err := openDeployment(groupPath)
	if err != nil {
		sugar.Error(err)
		return
	}
	defer d.Close()
	if err := d.writeFile(RecordedDeloyedData, rdJson, 0644); err != nil {
		sugar.Error(err)
	}
}

// GetLastHelmVersion is the version in last_version. A content that does not
// pass VERSION reads as none, which makes the agent download the chart again.
func GetLastHelmVersion(groupPath string) string {
	d, err := openDeployment(groupPath)
	if err != nil {
		return noLastVersion
	}
	defer d.Close()
	lastVerOut := readLastVersion(d)
	lastVerOut = strings.Replace(lastVerOut, "\n", "", -1)
	if _, err := parseVersion(lastVerOut); err != nil {
		return noLastVersion
	}
	return lastVerOut
}

func sortPathsPerNamespace(ppn *PathsPerNamespace) []string {
	sortedPaths := ppn.Paths
	if len(sortedPaths) > 1 {
		sort.Slice(sortedPaths, func(i, j int) bool {
			return sortedPaths[i] < sortedPaths[j]
		})
	}
	return sortedPaths
}

func StreamHelmChartMetadataToHub(ppn *PathsPerNamespace) {
	images := ""
	sortedPaths := sortPathsPerNamespace(ppn)
	for _, groupPath := range sortedPaths {
		images += " " + getHelmChartDigest(groupPath)
	}

	if len(images) < 1 {
		images = " " // required otherwise cli looks for images in file
	}

	sendMetaCmd := newCommand(RearmCliApp, "devops", "instdata").
		opt("--images", images).
		opt("--namespace", ppn.Namespace).
		opt("--sender", "helmsender"+ppn.Namespace).
		build()
	sugar.Info(sendMetaCmd.display())
	runMutating(sendMetaCmd)
	if !DryRun {
		waitBeforeRetry(1 * time.Second)
	}
}

func getHelmChartDigest(groupPath string) string {
	return "sha256:" + chartDigests(groupPath)
}

func GetChartNameFromDeployment(rd *RearmDeployment) string {
	return rd.ArtUri.Part().String()
}

func CreateNamespaceIfMissing(namespace string) {
	res, _ := run(newCommand(KubectlApp, "get", "ns").values(namespace).quiet().build())
	// The listing has a header line; a second line is the namespace.
	if countLines(res.Stdout) < 2 {
		// No "--" here: kubectl create reads the position of the dash itself
		// and refuses a name behind it. plain() refuses a leading dash instead.
		runMutating(newCommand(KubectlApp, "create", "ns").plain(namespace).build())
	}
}

// DeleteObsoleteDeployment removes a deployment that left the plan, in this
// order: its Helm release (or Argo Application), its repository objects and
// its directory. The name passed DIRECTORY_NAME. The release or Application is
// removed only on a record that passes the rule RECORD (its name is the
// directory's, its namespace is the one in that name and the last part of its
// chart address passes CHART_PART); a refused record uninstalls and deletes
// nothing, keeps the directory and is reported on every pass. Without a record
// no workload is removed, but the repository objects and the directory are.
// Without Argo CD the release is kept when another owner in owners runs it.
// The directory goes last and only when every step before it worked; the
// first failed step is reported and the next pass tries again.
func DeleteObsoleteDeployment(name DeploymentName, owners ReleaseOwners) error {
	groupPath := name.Dir()
	recordedDataPath := groupPath + RecordedDeloyedData

	// The record: absent skips the workload, refused ends the cleanup.
	d, err := openDeployment(groupPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// Not a real directory (a link, say): nothing is uninstalled and
		// nothing is followed; the entry is left for a person.
		sugar.Warnw("obsolete deployment directory is not usable", "key", escapeText(name.String()))
		return nil
	}
	hasRecord := false
	var chart ChartPart
	recordOK := false
	if err == nil {
		hasRecord = d.exists(RecordedDeloyedData)
		if hasRecord {
			chart, recordOK = checkedRecord(d, name)
		}
		d.Close()
	}
	if !hasRecord {
		sugar.Warnw("Recorded deployment data not found for obsolete deployment, no release or Application is removed",
			"path", recordedDataPath)
	} else {
		if !recordOK {
			sugar.Warnw("record refused", "key", escapeText(name.String()))
			RecordRefusal(name.String(), name.Namespace().String(), PhaseHelmUninstall, []Rule{RuleRecord})
			return nil
		}
		if !argoInfo.IsArgoEnabled {
			if owner, kept := owners.otherThan(name, name.Namespace().String(), chart); kept {
				sugar.Infow(releaseKept,
					"directory", escapeText(name.String()),
					"owner", escapeText(owner),
					"namespace", name.Namespace().String(),
					"chart", chart.String())
			} else {
				sugar.Info("Uninstalling chart ", chart.String(), " from namespace ", name.Namespace().String())
				res, err := runMutating(newCommand(HelmApp, "uninstall").
					opt("--namespace", name.Namespace().String()).
					words("--ignore-not-found").
					values(chart.String()).
					build())
				if err != nil {
					return cleanupFailed(name, err, res)
				}
			}
		} else {
			sugar.Info("Uninstalling argo application for release", name.String(), " from namespace ", name.Namespace().String())
			if res, err := deleteCdResources("application", name.String()); err != nil {
				return cleanupFailed(name, err, res)
			}
		}
	}

	// The repository objects, with or without a record. The ECR name is
	// skipped when it cannot be a label value: the agent made no such object.
	if res, err := deleteCdResources("sealedsecret", name.String()); err != nil {
		return cleanupFailed(name, err, res)
	}
	if ecrName, err := name.EcrSecretName(); err == nil {
		if res, err := deleteCdResources("sealedsecret", ecrName); err != nil {
			return cleanupFailed(name, err, res)
		}
	}
	if res, err := deleteCdResources("secret", name.String()); err != nil {
		return cleanupFailed(name, err, res)
	}
	if DryRun {
		sugar.Infow("DRY_RUN: would remove the directory", "directory", escapeText(name.String()))
		return nil
	}
	RemoveDeploymentDirectory(groupPath)
	return nil
}

// cleanupFailed reports the failed step of the cleanup of one directory, in
// the phase HELM_UNINSTALL, and gives the error. The directory stays.
func cleanupFailed(name DeploymentName, err error, res runResult) error {
	failure := NewPhaseError(PhaseHelmUninstall, err, res.Stdout, res.Stderr)
	sugar.Errorw("Cleanup of an obsolete deployment failed, its directory is kept and the next pass tries again",
		"directory", escapeText(name.String()))
	RecordDeployFailure(EscapedName(name), asWrittenText(name.Namespace().String(), maxReportNameBytes), PhaseHelmUninstall, failure)
	return failure
}

// checkedRecord reads the record of a deployment directory and checks the
// three fields the cleanup uses (rule RECORD). It gives the chart part to
// uninstall, or false for a refused record: larger than 64 KiB, not JSON, or
// failing one of the checks.
func checkedRecord(d *deploymentDir, name DeploymentName) (ChartPart, bool) {
	var none ChartPart
	data, err := d.readFile(RecordedDeloyedData, maxRecordBytes)
	if err != nil {
		var notRegular *notRegularError
		directory := errors.As(err, &notRegular) && notRegular.isDirectory()
		if !errors.Is(err, errTooLarge) && !directory {
			sugar.Error("Failed to read the record of an obsolete deployment: ", err)
		}
		return none, false
	}
	var rec deployedRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return none, false
	}
	if rec.Name != name.String() {
		return none, false
	}
	if ns, err := ParseNamespace(rec.Namespace); err != nil || ns != name.Namespace() {
		return none, false
	}
	chart, err := parseChartPart(lastPart(rec.ArtUri), isStandalone())
	if err != nil {
		return none, false
	}
	return chart, true
}

// deleteCdResources deletes the agent's objects of one kind that carry both of
// the agent's labels, the second with this value. One selector holds both
// requirements, so kubectl uses both. Objects that are gone are no failure.
func deleteCdResources(kind word, labelValue string) (runResult, error) {
	return runMutating(newCommand(KubectlApp, "delete", kind).
		opt("--selector", "reliza.io/type=cdresource,reliza.io/name="+labelValue).
		opt("--namespace", SecretsNamespace).
		build())
}

type PathsPerNamespace struct {
	Namespace string
	Paths     []string
	isEmpty   bool
}

type SecretPropsCliResponse struct {
	Secrets    []ResolvedSecret   `json:"secrets"`
	Properties []ResolvedProperty `json:"properties"`
}

type ResolvedSecret struct {
	Secret    string `json:"value"`
	Timestamp int64  `json:"lastUpdated"`
	Key       string `json:"key"`
}

type ResolvedProperty struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}
