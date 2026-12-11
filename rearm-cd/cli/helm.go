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
	"os"
	"sort"
	"strings"
	"time"
)

const (
	WorkValues            = "work-values.yaml"
	ValuesDiff            = "values-diff.yaml"
	ValuesDiffPrev        = "values-diff-prev.yaml"
	LastVersionFile       = "last_version"
	InstallValues         = "install-values.yaml"
	RecordedDeloyedData   = "recorded-deployed-data.json"
	WatcherHelmDataSuffix = "-watcher-helm.json"
	CustomValuesFile      = "rearm-custom-values.yaml"
)

func InstallSealedCertificates() {
	sugar.Error("Sealed Secrets controller is not installed in the cluster.")
	sugar.Error("Please install it manually using Helm:")
	sugar.Error("  helm install sealed-secrets -n kube-system --set-string fullnameOverride=sealed-secrets-controller oci://registry.relizahub.com/library/sealed-secrets")
	sugar.Error("For more information, see: https://github.com/bitnami-labs/sealed-secrets#helm-chart")
	panic("Sealed Secrets controller not found - installation required")
}

func ResolveHelmAuthSecret(secretName string) ComponentAuth {
	var pa ComponentAuth
	username := readSecretField(secretName, "--output=jsonpath={.data.username}")
	password := readSecretField(secretName, "--output=jsonpath={.data.password}")
	url := readSecretField(secretName, "--output=jsonpath={.data.url}")
	pa.Type = "CREDS"
	if strings.Contains(url, ".dkr.ecr.") && strings.Contains(url, "amazonaws.com") {
		pa.Type = "ECR"
	}
	pa.Url = url
	pa.Login = username
	pa.Password = password
	return pa
}

// readSecretField reads one field of a Secret in the secrets namespace and
// decodes it. A failed read or a value that does not decode gives the empty text.
// The Secret is read by name, whoever made it: kept unchanged by this change.
func readSecretField(secretName string, output word) string {
	res, _ := run(newCommand(KubectlApp, "get", "secret").
		words(output).
		opt("--namespace", SecretsNamespace).
		values(secretName).
		quiet().
		build())
	return decodeBase64Text(res.Stdout)
}

func KubectlApply(path string) {
	runMutating(newCommand(KubectlApp, "apply").opt("--filename", path).build())
}

// cleanupHelmChart removes the unpacked chart and its archives from the
// deployment's directory.
func cleanupHelmChart(dir string, chart string) {
	removeChartFiles(dir, chart)
}

func GetHelmRepoInfoFromDeployment(rd *RearmDeployment) HelmRepoInfo {
	var helmRepoInfo HelmRepoInfo

	helmRepoInfo.ChartName = GetChartNameFromDeployment(rd)
	lastSlash := strings.LastIndex(rd.ArtUri, "/")
	if lastSlash > 0 {
		helmRepoInfo.RepoUri = rd.ArtUri[:lastSlash]
	} else {
		helmRepoInfo.RepoUri = rd.ArtUri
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
	if strings.HasPrefix(rd.ArtUri, "oci://") {
		helmRepoInfo.OciUri = rd.ArtUri
	} else if strings.HasPrefix(rd.ArtUri, "http://") || strings.HasPrefix(rd.ArtUri, "https://") ||
		strings.Contains(rd.ArtUri, "/chartrepo/") {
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

func pullHelmChartOci(path string, rd *RearmDeployment, pa *ComponentAuth, hri HelmRepoInfo) error {
	var err error
	if pa.Type != "NOCREDS" {
		// The password stands on the argument list: kept unchanged by this change.
		_, err = run(newCommand(HelmApp, "registry", "login").
			opt("--username", pa.Login).
			opt("--password", pa.Password).
			values(hri.RegistryHost).
			build())
	}
	if err == nil {
		_, err = run(newCommand(HelmApp, "pull").
			opt("--version", rd.ArtVersion).
			opt("--destination", path).
			values(hri.ociRef()).
			build())
	}
	return err
}

func pullHelmChartClassic(path string, rd *RearmDeployment, pa *ComponentAuth, hri HelmRepoInfo) error {
	var err error
	repoUri := hri.classicRepoUri()
	repoAdd := newCommand(HelmApp, "repo", "add").words("--force-update")
	if pa.Type != "NOCREDS" {
		// The password stands on the argument list: kept unchanged by this change.
		repoAdd.opt("--username", pa.Login).opt("--password", pa.Password)
	}
	_, err = run(repoAdd.values(hri.ChartName, repoUri).build())
	if err == nil {
		run(newCommand(HelmApp, "repo", "update").values(hri.ChartName).build())
		// This pull error used to be discarded, which made a failed pull after a
		// successful `repo add` look like success. The retry below needs it.
		_, err = run(newCommand(HelmApp, "pull").
			opt("--version", rd.ArtVersion).
			opt("--destination", path).
			values(hri.ChartName + "/" + hri.ChartName).
			build())
	}
	return err
}

func DownloadHelmChart(path string, rd *RearmDeployment, pa *ComponentAuth, helmRepoInfo HelmRepoInfo) error {
	cleanupHelmChart(path, helmRepoInfo.ChartName)

	primary, secondary := pullHelmChartClassic, pullHelmChartOci
	primaryKind, secondaryKind := "classic", "oci"
	if helmRepoInfo.UseOci {
		primary, secondary = pullHelmChartOci, pullHelmChartClassic
		primaryKind, secondaryKind = "oci", "classic"
	}

	err := primary(path, rd, pa, helmRepoInfo)
	if err != nil {
		// Transport selection is a hostname heuristic, so it cannot know every
		// registry: a failure on the guessed transport is not conclusive. Retry
		// with the other one before failing the deployment. This is what keeps a
		// chart on an unrecognised OCI registry deployable without an allowlist
		// entry, and vice versa.
		sugar.Infow("Helm chart download failed, retrying with the other transport",
			"product", rd.Product,
			"chartName", helmRepoInfo.ChartName,
			"tried", primaryKind,
			"retryingWith", secondaryKind,
			"error", err)
		cleanupHelmChart(path, helmRepoInfo.ChartName)
		if fallbackErr := secondary(path, rd, pa, helmRepoInfo); fallbackErr == nil {
			err = nil
		} else {
			sugar.Errorw("Helm chart download failed on both transports",
				"product", rd.Product,
				"chartName", helmRepoInfo.ChartName,
				primaryKind+"Error", err,
				secondaryKind+"Error", fallbackErr)
		}
	}
	if err == nil {
		err = unpackChartArchives(path)
	}
	if err != nil {
		sugar.Errorw("Failed to download helm chart",
			"product", rd.Product,
			"version", rd.ArtVersion,
			"chartName", helmRepoInfo.ChartName,
			"namespace", rd.Namespace,
			"repoUri", helmRepoInfo.RepoUri,
			"error", err)
	}
	return err
}

// unpackChartArchives unpacks every chart archive of the deployment's directory
// into it, beside the agent's records there: kept unchanged by this change.
// Without an archive the step fails and tar is not started.
func unpackChartArchives(path string) error {
	archives := chartArchives(path)
	if len(archives) == 0 {
		err := errors.New("no chart archive to unpack in the deployment directory")
		sugar.Error(err.Error())
		return err
	}
	_, err := run(newCommand(TarApp, "-xzvf").plain(archives...).words("-C").plain(path).build())
	return err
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
		opt("--namespace", rd.Namespace).
		optEmptyOk("--product", rd.Product).
		build()
	sugar.Debug("Fetching CUSTOM_VALUES for product: ", rd.Product, " namespace: ", rd.Namespace)
	sugar.Debug("Command: ", custValCmd.display())
	res, err := run(custValCmd)
	propsFromCli, stderr := res.Stdout, res.Stderr
	if err != nil {
		sugar.Errorw("Failed to fetch CUSTOM_VALUES from hub",
			"product", rd.Product,
			"namespace", rd.Namespace,
			"stderr", stderr,
			"error", err)
		return false, fmt.Errorf("fetch CUSTOM_VALUES for %s/%s: %w", rd.Namespace, rd.Product, err)
	}
	sugar.Debug("custValues response = ", propsFromCli)
	var secretPropsResp SecretPropsCliResponse
	if unmarshalErr := json.Unmarshal([]byte(propsFromCli), &secretPropsResp); unmarshalErr != nil {
		sugar.Errorw("Failed to unmarshal CUSTOM_VALUES response",
			"product", rd.Product,
			"namespace", rd.Namespace,
			"response", propsFromCli,
			"error", unmarshalErr)
		return false, fmt.Errorf("unmarshal CUSTOM_VALUES for %s/%s: %w", rd.Namespace, rd.Product, unmarshalErr)
	}

	if len(secretPropsResp.Properties) == 0 {
		sugar.Debug("No CUSTOM_VALUES found for product: ", rd.Product, " namespace: ", rd.Namespace)
		return false, nil
	}

	custValues := secretPropsResp.Properties[0].Value
	sugar.Debug("CUSTOM_VALUES found, length: ", len(custValues), " bytes")
	if len(custValues) == 0 {
		return false, nil
	}

	helmChartName := GetChartNameFromDeployment(rd)
	customValuesFilePath := groupPath + helmChartName + "/" + CustomValuesFile
	sugar.Debug("Writing CUSTOM_VALUES to: ", customValuesFilePath)
	if err := os.RemoveAll(customValuesFilePath); err != nil {
		sugar.Error("Failed to remove the previous custom values file: ", err)
	}
	customValuesFile, err := os.Create(customValuesFilePath)
	if err != nil {
		return false, fmt.Errorf("create custom values file %s: %w", customValuesFilePath, err)
	}
	defer customValuesFile.Close()
	bytesWritten, writeErr := customValuesFile.WriteString(custValues)
	if writeErr != nil {
		return false, fmt.Errorf("write custom values to %s: %w", customValuesFilePath, writeErr)
	}
	sugar.Debug("Wrote ", bytesWritten, " bytes to custom-values.yaml")
	return true, nil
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
	merge := newCommand(RearmCliApp, "devops", "helmvalues").opt("--values", rd.ConfigFile)
	if hasCustomValues {
		merge.opt("--values", CustomValuesFile)
		sugar.Debug("Merging with CUSTOM_VALUES")
	} else {
		sugar.Debug("No CUSTOM_VALUES to merge, using default values only")
	}
	helmValuesCmd := merge.opt("--outfile", groupPath+WorkValues).values(groupPath + helmChartName).build()
	sugar.Debug("Merge command: ", helmValuesCmd.display())
	res, err := run(helmValuesCmd)
	stdout, stderr := res.Stdout, res.Stderr
	if err != nil {
		sugar.Error("Failed to merge helm values: ", err)
		sugar.Error("stdout: ", stdout)
		sugar.Error("stderr: ", stderr)
		// Carry the subprocess output so the controller can classify and report
		// this to ReARM. Only stdout/stderr -- never the argument list, which
		// can contain credentials.
		return NewPhaseError(PhaseValuesMerge, err, stdout, stderr)
	}
	sugar.Debug("Helm values merged successfully")
	return nil
}

func ResolvePreviousDiffFile(groupPath string) error {
	os.RemoveAll(groupPath + ValuesDiffPrev)
	err := copyPrevValues(groupPath+ValuesDiff, groupPath+ValuesDiffPrev)
	if err != nil {
		sugar.Error("Failed to keep the previous values diff: ", err)
	}
	return err
}

func ReplaceTagsForDiff(groupPath string, namespace string) error {
	_, err := run(newCommand(RearmCliApp, "devops", "replacetags").
		opt("--infile", groupPath+WorkValues).
		opt("--outfile", groupPath+ValuesDiff).
		words("--fordiff=true", "--resolveprops=true").
		opt("--namespace", namespace).
		build())
	return err
}

func ReplaceTagsForInstall(groupPath string, namespace string) error {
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
		sugar.Error("stdout: ", stdout)
		sugar.Error("stderr: ", stderr)
		return NewPhaseError(PhaseTagReplace, err, stdout, stderr)
	}
	sugar.Info("Tags replaced successfully, install-values.yaml created")
	return nil
}

func IsValuesDiff(groupPath string) bool {
	isDiff := false
	prevVal, err := os.ReadFile(groupPath + ValuesDiffPrev)
	if err != nil && os.IsNotExist(err) {
		isDiff = true
	} else if err != nil {
		sugar.Error(err)
	}

	if !isDiff {
		newVal, err := os.ReadFile(groupPath + ValuesDiff)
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
		opt("--filter", "^"+helmChartName+"$").
		opt("--namespace", rd.Namespace).
		quiet().
		build())
	// The listing has a header line; a second line is the release.
	return countLines(res.Stdout) > 1
}

func SetHelmChartAppVersion(groupPath string, rd *RearmDeployment) error {
	var err error
	if len(rd.AppVersion) > 0 {
		helmChartName := GetChartNameFromDeployment(rd)
		err = setChartAppVersion(groupPath+helmChartName+"/Chart.yaml", rd.AppVersion)
		if err != nil {
			sugar.Error("Failed to set the chart's appVersion: ", err)
		}
	}
	return err
}

func InstallHelmChart(groupPath string, rd *RearmDeployment) error {
	helmChartName := GetChartNameFromDeployment(rd)
	sugar.Info("Installing chart ", helmChartName, " for namespace ", rd.Namespace)
	CreateNamespaceIfMissing(rd.Namespace)
	helmCmd := newCommand(HelmApp, "upgrade", "--install").
		words(helmForceConflictsArgs()...).
		opt("--namespace", rd.Namespace).
		opt("--values", groupPath+InstallValues).
		values(helmChartName, groupPath+helmChartName).
		build()
	sugar.Info("Helm install command: ", helmCmd.display())
	sugar.Info("Using values file: ", groupPath+InstallValues)
	res, err := runMutating(helmCmd)
	stdout, stderr := res.Stdout, res.Stderr
	if err == nil {
		sugar.Info("Successfully deployed chart ", helmChartName, " version ", rd.ArtVersion, " to namespace ", rd.Namespace)
		return nil
	}
	sugar.Error("Failed to install chart: ", err)
	sugar.Error("stdout: ", stdout)
	sugar.Error("stderr: ", stderr)
	return NewPhaseError(PhaseHelmInstall, err, stdout, stderr)
}

func RecordDeployedData(groupPath string, rd *RearmDeployment) {
	rdJson, err := json.Marshal(rd)
	if err != nil {
		sugar.Error(err)
	}
	rdFile, err := os.Create(groupPath + RecordedDeloyedData)
	if err != nil {
		sugar.Error(err)
	}
	rdFile.Write(rdJson)
	rdFile.Close()
}

func RecordHelmChartVersion(groupPath string, rd *RearmDeployment) {
	if err := writeLastVersion(groupPath+LastVersionFile, rd.ArtVersion); err != nil {
		sugar.Error("Failed to record the chart version: ", err)
	}
}

func GetLastHelmVersion(groupPath string) string {
	lastVerOut := readLastVersion(groupPath + LastVersionFile)
	lastVerOut = strings.Replace(lastVerOut, "\n", "", -1)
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
	_, err := run(sendMetaCmd)
	if err == nil {
		recordStreamedHelmData(ppn, images)
	}
	waitBeforeRetry(1 * time.Second)
}

func getHelmChartDigest(groupPath string) string {
	return "sha256:" + chartDigests(groupPath)
}

func recordStreamedHelmData(ppn *PathsPerNamespace, images string) {
	var nsImages NamespaceImages
	nsImages.Namespace = ppn.Namespace
	nsImages.Images = images

	nsiJson, err := json.Marshal(nsImages)
	if err != nil {
		sugar.Error(err)
	}
	nsiFile, err := os.Create("workspace/" + ppn.Namespace + WatcherHelmDataSuffix)
	if err != nil {
		sugar.Error(err)
	}
	nsiFile.Write(nsiJson)
	nsiFile.Close()
}

func GetChartNameFromDeployment(rd *RearmDeployment) string {
	helmChartSplit := strings.Split(rd.ArtUri, "/")
	return helmChartSplit[len(helmChartSplit)-1]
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

func DeleteObsoleteDeployment(groupPath string) {
	recordedDataPath := groupPath + RecordedDeloyedData

	// Check if recorded deployment data file exists
	if _, err := os.Stat(recordedDataPath); os.IsNotExist(err) {
		sugar.Warnw("Recorded deployment data not found for obsolete deployment, skipping cleanup",
			"path", recordedDataPath)
		// Still remove the directory to clean up
		os.RemoveAll(groupPath)
		return
	}

	recordedData, err := os.ReadFile(recordedDataPath)
	if err != nil {
		sugar.Error(err)
	} else {
		var rd RearmDeployment
		json.Unmarshal(recordedData, &rd)
		helmChartName := GetChartNameFromDeployment(&rd)
		if !argoInfo.IsArgoEnabled {
			sugar.Info("Uninstalling chart ", helmChartName, " from namespace ", rd.Namespace)
			runMutating(newCommand(HelmApp, "uninstall").
				opt("--namespace", rd.Namespace).
				values(helmChartName).
				build())
		} else {
			sugar.Info("Uninstalling argo application for release", rd.Name, " from namespace ", rd.Namespace)
			deleteCdResources("application", rd.Name)
		}

		deleteCdResources("sealedsecret", rd.Name)
		deleteCdResources("sealedsecret", "ecr-"+rd.Name)
		deleteCdResources("secret", rd.Name)
		os.RemoveAll(groupPath)
	}
}

// deleteCdResources deletes the agent's objects of one kind for one name.
// Two selector flags stand on one command, kept unchanged by this change:
// kubectl keeps the last of two, so only the name label selects.
func deleteCdResources(kind word, name string) {
	runMutating(newCommand(KubectlApp, "delete", kind).
		words("--selector=reliza.io/type=cdresource").
		opt("--selector", "reliza.io/name="+name).
		opt("--namespace", SecretsNamespace).
		build())
}

type PathsPerNamespace struct {
	Namespace string
	Paths     []string
	isEmpty   bool
}

type NamespaceImages struct {
	Namespace string
	Images    string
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
