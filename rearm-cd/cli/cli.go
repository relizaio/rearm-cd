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
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"text/template"

	cdx "github.com/CycloneDX/cyclonedx-go"
	"github.com/relizaio/rearm-cd/utils"
	"go.uber.org/zap"
)

const (
	HelmMimeType = "application/vnd.cncf.helm.config.v1+json"
)

var (
	sugar              *zap.SugaredLogger
	SecretsNamespace   string
	RearmCdNamespace   string
	watcherImage       string
	watcherHelmVersion string
	watcherHelmChart   string
	enableWatcher      bool
	argoInfo           ArgoInfo
	EnvMode            string
	DryRun             bool
	// ForceConflicts adds --force-conflicts to helm upgrades. Off by default:
	// it makes helm's field manager seize ownership of fields another manager
	// owns, which is the right call for recovering a deployment wedged by a
	// manual kubectl edit/set-image, but the wrong default -- it would also
	// silently stomp legitimate out-of-band ownership.
	ForceConflicts bool
)

const (
	StandaloneMode   = "STANDALONE"
	ExistingArgoMode = "EXISTING_ARGO"
	NewArgoMode      = "NEW_ARGO"
)

func init() {
	sugar = NewLogger()
	defer sugar.Sync()
	readHubKey()

	if len(os.Getenv("MY_NAMESPACE")) > 0 {
		RearmCdNamespace = os.Getenv("MY_NAMESPACE")
	} else {
		RearmCdNamespace = "argocd"
	}
	if err := checkAgentNamespace(agentNamespaceVariable, RearmCdNamespace); err != nil {
		sugar.Error(err.Error())
		panic(err.Error())
	}
	SecretsNamespace = RearmCdNamespace

	watcherImage = os.Getenv("WATCHER_IMAGE")
	if len(os.Getenv("WATCHER_HELM_VERSION")) > 0 {
		watcherHelmVersion = os.Getenv("WATCHER_HELM_VERSION")
	} else {
		watcherHelmVersion = "0.1.25"
	}
	if len(os.Getenv("WATCHER_HELM_CHART")) > 0 {
		watcherHelmChart = os.Getenv("WATCHER_HELM_CHART")
	} else {
		watcherHelmChart = "oci://registry.relizahub.com/library/rearm-watcher"
	}
	enableWatcher = true
	if len(os.Getenv("ENABLE_WATCHER")) > 0 {
		enableWatcherStr := os.Getenv("ENABLE_WATCHER")
		if strings.ToLower(enableWatcherStr) == "false" {
			enableWatcher = false
		}
	}
	if len(os.Getenv("MODE")) > 0 {
		EnvMode = os.Getenv("MODE")
	} else {
		EnvMode = "STANDALONE"
	}

	DryRun = false
	if strings.ToLower(os.Getenv("DRY_RUN")) == "true" {
		DryRun = true
	}

	// Server-side-apply conflict override. A field edited out-of-band (e.g.
	// `kubectl edit` on a helm-managed workload) leaves that field owned by
	// another manager, and every subsequent reconcile then fails with
	// "conflict occurred while applying object ... conflict with \"kubectl-edit\"".
	// Enabling this lets the reconcile recover itself instead of needing a
	// manual out-of-band helm upgrade.
	ForceConflicts = false
	if strings.ToLower(os.Getenv("HELM_FORCE_CONFLICTS")) == "true" {
		ForceConflicts = true
		sugar.Info("HELM_FORCE_CONFLICTS enabled: helm upgrades will force server-side apply conflicts")
	}

	if DryRun {
		sugar.Info("DRY_RUN mode is enabled - mutating helm/kubectl commands will be logged but not executed")
	}
	sugar.Info("Running ReARM CD in " + EnvMode + " mode.")
	argoInfo = detectArgo()
	if EnvMode == NewArgoMode && !argoInfo.IsArgoDetected {
		installArgoCD()
		argoInfo = detectArgo()
	} else if EnvMode == NewArgoMode && argoInfo.IsArgoDetected {
		sugar.Info("argocd Installation found, skiping new install ..")
	}

	if !argoInfo.IsArgoDetected && EnvMode != StandaloneMode {
		sugar.Error("Mode is set to `" + EnvMode + "` but no argo installation detected on the cluster!")
		panic("Mode is set to `" + EnvMode + "` but no argo installation detected on the cluster!")
	}

	if argoInfo.IsArgoEnabled {
		SecretsNamespace = argoInfo.ArgoNamespace
	}
	if err := checkAgentNamespace(secretsNamespaceSource, SecretsNamespace); err != nil {
		sugar.Error(err.Error())
		panic(err.Error())
	}
}

const (
	agentNamespaceVariable = "MY_NAMESPACE"
	secretsNamespaceSource = "the Argo CD namespace found in the cluster"
)

// checkAgentNamespace is the start-up check of the agent's own namespace and
// of the secrets namespace: when set, each must pass NAMESPACE. The error names
// where the namespace came from and never its value.
func checkAgentNamespace(source string, value string) error {
	if value == "" {
		return nil
	}
	if _, err := ParseNamespace(value); err != nil {
		return fmt.Errorf("rearm-cd stops: %s is not a Kubernetes namespace name (rule NAMESPACE)", source)
	}
	return nil
}

// isStandalone says whether the agent installs with helm itself, where the
// chart part is the Helm release name.
func isStandalone() bool {
	return !argoInfo.IsArgoEnabled
}

// helmForceConflictsArgs returns the server-side apply flags when
// HELM_FORCE_CONFLICTS is enabled, else none. Kept as a helper so every helm
// upgrade site opts in the same way rather than each growing its own
// conditional.
//
// --force-conflicts only means something under server-side apply, and helm 4
// refuses it otherwise ("forceConflicts enabled when serverSideApply
// disabled"). helm's --server-side defaults to "auto", which reuses the
// previous release's apply method, so a release last written client-side
// (installed by helm 3, or with --server-side=false) would fail every
// reconcile. --server-side=true moves such a release to server-side apply on
// the first forced upgrade; later upgrades stay server-side under "auto".
func helmForceConflictsArgs() []word {
	if ForceConflicts {
		return []word{"--server-side=true", "--force-conflicts"}
	}
	return nil
}

func SetSealedCertificateOnTheHub(cert string) {
	certPath := "workspace/sealedCert.pem"
	doSet := false
	existingCert, err := os.ReadFile(certPath)
	if err != nil && os.IsNotExist(err) {
		doSet = true
	} else if err != nil {
		doSet = true
		sugar.Error(err)
	} else if strings.Compare(cert, string(existingCert)) != 0 {
		doSet = true
	}

	if doSet {
		sugar.Info("Setting Bitnami Sealed Certificate on ReARM")
		_, err := run(newCommand(RearmCliApp, "devops", "setsecretcert").opt("--cert", cert).build())
		if err == nil {
			err := os.RemoveAll(certPath)
			if err != nil {
				sugar.Error(err)
			}
			certCheckFile, err := os.Create(certPath)
			if err != nil {
				sugar.Error(err)
			}
			certCheckFile.WriteString(cert)
			err = certCheckFile.Close()
			if err != nil {
				sugar.Error(err)
			}
		}
		sugar.Info("Set Bitnami Sealed Certificate on ReARM")
	}
}

func GetInstanceCycloneDX() (string, error) {
	res, err := run(newCommand(RearmCliApp, "devops", "exportinst").build())
	return res.Stdout, err
}

func GetSealedCert() string {
	fetchCert := newCommand(KubesealApp, "--fetch-cert").quiet().build()
	sugar.Debug("Fetching sealed cert with command: ", fetchCert.display())
	res, err := run(fetchCert)
	if err != nil {
		sugar.Error("Error fetching sealed cert: ", err, " stderr: ", res.Stderr)
	}
	cert := encodeBase64([]byte(res.Stdout))
	sugar.Debug("Sealed cert fetched, length: ", len(cert))
	return cert
}

// dockerTagSafeVersion converts a version string to be Docker tag safe
// by replacing characters that are not allowed in Docker tags with underscores.
// Docker tags must match: [\w][\w.-]{0,127}
func dockerTagSafeVersion(baseVersion string) string {
	// Replace any character that is not alphanumeric, dot, or hyphen with underscore
	re := regexp.MustCompile(`[^\w.-]`)
	return re.ReplaceAllString(baseVersion, "_")
}

// The integration types of a plan product that the agent compares with.
// Other texts are kept and written into the record as they are.
const (
	IntegrationNone      = "NONE"
	IntegrationTarget    = "TARGET"
	IntegrationUninstall = "UNINSTALL"
)

func produceAppConfigMapFromCdxComponents(cdxComponents *[]cdx.Component) map[string]appConfig {
	appConfigMap := make(map[string]appConfig)
	if nil != cdxComponents && len(*cdxComponents) > 0 {
		for _, comp := range *cdxComponents {
			if comp.Type == "application" {
				var appConfig appConfig
				appConfig.ValuesFile = defaultValuesFile

				// Check for HELM_APP_VERSION property (for external Helm charts)
				helmAppVersion := ""
				if comp.Properties != nil && len(*comp.Properties) > 0 {
					for _, prop := range *comp.Properties {
						if prop.Name == "CONFIGURATION" && prop.Value != defaultValuesSetting {
							appConfig.ValuesFile = prop.Value
						} else if prop.Name == "reliza:devops:integrationType" {
							appConfig.IntegrationType = prop.Value
						} else if prop.Name == "HELM_APP_VERSION" {
							// HELM_APP_VERSION: For external Helm charts (e.g., Jenkins 2.375.2)
							// This is the actual application version inside the Helm chart
							helmAppVersion = prop.Value
						}
					}
				}

				// Set appVersion for Chart.yaml metadata
				if helmAppVersion != "" {
					// External Helm charts: use the extracted app version (e.g., Jenkins 2.375.2)
					appConfig.AppVersion = helmAppVersion
				} else if comp.Version != "" {
					// Your own products: use the product version directly (e.g., Reliza 25.03.0.13)
					// No formatting needed - this is just metadata in Chart.yaml
					appConfig.AppVersion = comp.Version
				} else if appConfig.IntegrationType != IntegrationNone && appConfig.IntegrationType != IntegrationUninstall {
					// No version found - log error and skip this component for this loop run
					sugar.Errorw("No version found for an application component; its settings are not used in this pass",
						"component", escapeText(comp.Name),
						"group", escapeText(comp.Group))
					continue
				}

				appConfigMap[derivedText(comp.Group)] = appConfig
			}
		}
	}
	return appConfigMap
}

// DecodedExport is the export after every rule was applied to it.
type DecodedExport struct {
	Deployments []RearmDeployment // passed every rule they need; in the export's order
	Refused     []RefusedEntry    // broke a rule; nothing is done for them
	Seen        []DeploymentName  // skipped entries and refused ones: directories that stay marked
	Watch       []Namespace       // namespaces of refused entries that stay in the watcher's list
	Entries     int               // Helm components in the export
	Skipped     int               // of them: skipped by their integration type
}

// RefusedEntry is an entry of the export that broke a rule.
type RefusedEntry struct {
	Key       string // the derived text, escaped and cut
	Namespace string // as ReARM wrote it, or empty
	Rules     []Rule // the broken rules, in the fixed order
	derived   string // the derived text as it is, for the report
}

// DecodeExport decodes the export and checks every Helm entry of it. It is the
// only place where a text of the export becomes a checked value. A document
// that cannot be decoded is an error, and nothing is done in that pass.
func DecodeExport(text string) (DecodedExport, error) {
	var d DecodedExport
	bom := new(cdx.BOM)
	decoder := cdx.NewBOMDecoder(strings.NewReader(text), cdx.BOMFileFormatJSON)
	if err := decoder.Decode(bom); err != nil {
		return d, fmt.Errorf("decode the export: %w", err)
	}
	if bom.Components == nil {
		return d, nil
	}
	appConfigs := produceAppConfigMapFromCdxComponents(bom.Components)
	standalone := isStandalone()
	for _, comp := range *bom.Components {
		if comp.MIMEType != HelmMimeType {
			continue
		}
		d.Entries++
		decodeEntry(&d, comp, appConfigs[derivedText(comp.Group)], standalone)
	}
	return d, nil
}

// decodeEntry applies the rules to one Helm entry of the export, in the order
// of the README: a skipped entry is not checked, an entry to uninstall is
// checked for its name only, and every broken rule of an entry is collected.
func decodeEntry(d *DecodedExport, comp cdx.Component, app appConfig, standalone bool) {
	derived := derivedText(comp.Group)
	if app.IntegrationType == IntegrationNone || (app.IntegrationType == IntegrationTarget && comp.Version == "") {
		d.Skipped++
		if name, err := ParseDirectoryName(derived); err == nil {
			d.Seen = append(d.Seen, name)
		}
		return
	}

	var broken []Rule
	note := func(err error) {
		var ruleErr *RuleError
		if errors.As(err, &ruleErr) {
			broken = append(broken, ruleErr.Rule)
		}
	}
	rd := RearmDeployment{IntegrationType: app.IntegrationType}
	namespaceValid := false
	nsText, productText, groupErr := splitGroup(comp.Group)
	note(groupErr)
	if groupErr == nil {
		ns, nsErr := ParseNamespace(nsText)
		note(nsErr)
		product, productErr := parseProductName(productText)
		note(productErr)
		if nsErr == nil {
			rd.Namespace = ns
			namespaceValid = true
		}
		if productErr == nil {
			rd.Product = product
		}
		if nsErr == nil && productErr == nil {
			name, nameErr := deploymentNameOf(ns, product)
			note(nameErr)
			rd.Name = name
		}
	}

	if len(broken) == 0 && app.IntegrationType == IntegrationUninstall {
		// The cleanup works from the record; nothing else of the entry is used.
		d.Deployments = append(d.Deployments, rd)
		return
	}

	address, err := parseChartAddress(comp.Name, standalone)
	note(err)
	rd.ArtUri = address
	version, err := parseVersion(comp.Version)
	note(err)
	rd.ArtVersion = version
	hashAlgorithm, hashValue := noHashAlgorithm, ""
	if comp.Hashes != nil && len(*comp.Hashes) > 0 {
		first := (*comp.Hashes)[0]
		hashAlgorithm, hashValue = string(first.Algorithm), first.Value
	}
	digest, err := parseDigest(hashAlgorithm, hashValue)
	note(err)
	rd.ArtHash = digest
	values, err := parseValuesFiles(app.ValuesFile)
	note(err)
	rd.ConfigFile = values
	appVersion, err := parseAppVersion(app.AppVersion)
	note(err)
	rd.AppVersion = appVersion

	if len(broken) == 0 {
		d.Deployments = append(d.Deployments, rd)
		return
	}

	nsPiece, _, hasSeparator := strings.Cut(comp.Group, groupSeparator)
	if !hasSeparator {
		nsPiece = ""
	}
	d.Refused = append(d.Refused, RefusedEntry{
		Key:       cutEscaped(escapeText(derived), maxReportNameBytes),
		Namespace: asWrittenText(nsPiece, maxReportNameBytes),
		Rules:     sortRules(broken),
		derived:   derived,
	})
	// The claim: the directory an earlier version of the agent made for this
	// entry stays marked, so a refusal never removes a deployment.
	if name, err := ParseDirectoryName(derived); err == nil {
		d.Seen = append(d.Seen, name)
	} else if slash := strings.Index(derived, "/"); slash >= 0 {
		if name, err := ParseDirectoryName(derived[:slash]); err == nil {
			d.Seen = append(d.Seen, name)
		}
	}
	if namespaceValid {
		d.Watch = append(d.Watch, rd.Namespace)
	}
}

// GetComponentAuthByDeliverableDigest fetches deliverable download credentials
// from the hub. Returns a non-nil error on a command or unmarshal failure so
// callers can fail closed instead of proceeding with empty credentials, which
// would otherwise mask hub outages as auth-less downloads.
func GetComponentAuthByDeliverableDigest(delDigest, releaseNamespace string) (ComponentAuth, error) {
	//TODO: use --releasens when api is updated
	res, err := run(newCommand(RearmCliApp, "devops", "delsecrets").
		opt("--deldigest", delDigest).
		opt("--namespace", SecretsNamespace).
		opt("--instanceuri", releaseNamespace).
		build())
	authResp, stderr := res.Stdout, res.Stderr
	if err != nil {
		sugar.Errorw("Failed to fetch deliverable download secrets from hub",
			"deliverableDigest", delDigest,
			"namespace", releaseNamespace,
			"stderr", stderr,
			"error", err)
		return ComponentAuth{}, fmt.Errorf("fetch delsecrets for %s: %w", delDigest, err)
	}
	var componentAuth map[string]ComponentAuth
	if unmarshalErr := json.Unmarshal([]byte(authResp), &componentAuth); unmarshalErr != nil {
		// The answer holds sealed credentials: its length is logged, never its text.
		sugar.Errorw("Failed to unmarshal delsecrets response",
			"deliverableDigest", delDigest,
			"namespace", releaseNamespace,
			"responseBytes", len(authResp),
			"error", unmarshalErr)
		return ComponentAuth{}, fmt.Errorf("unmarshal delsecrets for %s: %w", delDigest, unmarshalErr)
	}
	return componentAuth["deliverableDownloadSecrets"], nil
}

func ProduceSecretYaml(w io.Writer, rd *RearmDeployment, compAuth ComponentAuth, namespace string, helmInfo HelmRepoInfo) {
	secretTmpl :=
		`apiVersion: bitnami.com/v1alpha1
kind: SealedSecret
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  annotations:
    sealedsecrets.bitnami.com/namespace-wide: "true"
  labels:
    reliza.io/type: cdresource
    reliza.io/name: {{.Name}}
    
spec:
  encryptedData:
    username: {{.Username}}
    password: {{.Password}}
  template:
    data:
      url: {{.Url}}
      name: {{.Name}}
      type: helm
      enableOCI: {{printf "%q" .EnableOci}}
    metadata:
      labels:
        reliza.io/type: cdresource
        reliza.io/name: {{.Name}}
        argocd.argoproj.io/secret-type: repository`

	var secTmplRes SecretTemplateResolver
	secTmplRes.Name = rd.Name.String()
	secTmplRes.Namespace = namespace
	secTmplRes.Username = compAuth.Login
	secTmplRes.Password = compAuth.Password
	secTmplRes.Url = helmInfo.RepoHost
	secTmplRes.EnableOci = strconv.FormatBool(helmInfo.UseOci)
	if helmInfo.UseOci {
		secTmplRes.Url = helmInfo.RepoHost
	} else {
		secTmplRes.Url = helmInfo.RepoUri
	}
	tmpl, err := template.New("secrettmpl").Parse(secretTmpl)
	if err != nil {
		panic(err)
	}

	err = tmpl.Execute(w, secTmplRes)
	if err != nil {
		panic(err)
	}
}

func ProduceNoCredSecretYaml(w io.Writer, rd *RearmDeployment, compAuth ComponentAuth, namespace string, helmInfo HelmRepoInfo) {
	secretTmpl :=
		`apiVersion: v1
kind: Secret
metadata:
  labels:
    argocd.argoproj.io/secret-type: repository
    reliza.io/type: cdresource
    reliza.io/name: {{.Name}}
  name: {{.Name}}
  namespace: {{.Namespace}}
type: Opaque
data:
  type: aGVsbQ==
  url: {{.Url}}
  name: {{.NameBase64}}
  enableOCI: {{printf "%q" .EnableOci}}`

	var secTmplRes SecretTemplateResolver
	secTmplRes.Name = rd.Name.String()
	secTmplRes.NameBase64 = base64.StdEncoding.EncodeToString([]byte(rd.Name.String()))
	secTmplRes.Namespace = namespace
	secTmplRes.Username = base64.StdEncoding.EncodeToString([]byte(compAuth.Login))
	secTmplRes.Password = base64.StdEncoding.EncodeToString([]byte(compAuth.Password))
	secTmplRes.EnableOci = base64.StdEncoding.EncodeToString([]byte(strconv.FormatBool(helmInfo.UseOci)))
	if helmInfo.UseOci {
		secTmplRes.Url = base64.StdEncoding.EncodeToString([]byte(helmInfo.RepoHost))
	} else {
		secTmplRes.Url = base64.StdEncoding.EncodeToString([]byte(helmInfo.RepoUri))
	}

	tmpl, err := template.New("secrettmpl").Parse(secretTmpl)
	if err != nil {
		panic(err)
	}

	err = tmpl.Execute(w, secTmplRes)
	if err != nil {
		panic(err)
	}
}

func ProduceEcrSecretYaml(w io.Writer, rd *RearmDeployment, compAuth ComponentAuth, namespace string) error {
	secretTmpl :=
		`apiVersion: bitnami.com/v1alpha1
kind: SealedSecret
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
  annotations:
    sealedsecrets.bitnami.com/namespace-wide: "true"
  labels:
    reliza.io/type: cdresource
    reliza.io/name: {{.Name}}
spec:
  encryptedData:
    username: {{.Username}}
    password: {{.Password}}
  template:
    data:
      url: {{.Url}}
    metadata:
      labels:
        reliza.io/name: {{.Name}}
        reliza.io/type: cdresource`

	var secTmplRes SecretTemplateResolver
	ecrName, err := rd.Name.EcrSecretName()
	if err != nil {
		return err
	}
	secTmplRes.Name = ecrName
	secTmplRes.Namespace = namespace
	secTmplRes.Username = compAuth.Login
	secTmplRes.Password = compAuth.Password
	secTmplRes.Url = rd.ArtUri.String()

	tmpl, err := template.New("secrettmpl").Parse(secretTmpl)
	if err != nil {
		panic(err)
	}

	err = tmpl.Execute(w, secTmplRes)
	if err != nil {
		panic(err)
	}
	return nil
}

func WaitUntilSecretCreated(name string, namespace string) {
	// The Secret is waited for by name, whoever made it: kept unchanged by this change.
	runUntil(newCommand(KubectlApp, "get", "secret").
		opt("--namespace", namespace).
		values(name).
		quiet().
		build(), succeeded, "the repository secret")
}

func IsFirstInstallDone(rd *RearmDeployment) bool {
	isFirstInstallDone := false

	if argoInfo.IsArgoEnabled {
		isFirstInstallDone = IsFirstArgoInstallDone(rd)
	}

	if !isFirstInstallDone {
		isFirstInstallDone = IsFirstHelmInstallDone(rd)
	}

	return isFirstInstallDone
}

func InstallApplication(groupPath string, rd *RearmDeployment) error {
	var err error

	if argoInfo.IsArgoEnabled {
		err = installArgoApplication(groupPath, rd, argoInfo.ArgoNamespace)
	} else {
		err = InstallHelmChart(groupPath, rd)
	}
	return err
}

type SecretTemplateResolver struct {
	Name       string
	Namespace  string
	Username   string
	Password   string
	Url        string
	NameBase64 string
	EnableOci  string
}

// RearmDeployment is one deployment of the export. Every field but the
// integration type has a checked type (cli/names.go); a guard test keeps it so.
type RearmDeployment struct {
	Name            DeploymentName
	Namespace       Namespace
	Product         ProductName
	ArtUri          ChartAddress
	ArtVersion      Version
	ArtHash         Digest
	ConfigFile      ValuesFiles
	AppVersion      AppVersion
	IntegrationType string
}

// ComponentAuth is the hub's answer for a deliverable's credentials. Its
// login and password are sealed texts, not secrets in the plain.
type ComponentAuth struct {
	Login    string `json:"login"`
	Password string `json:"password"`
	Type     string `json:"type"`
	Url      string
}

// RegistryCredentials are the plain credentials of a chart registry, read
// back from the repository Secret in the cluster. The login is an identifier;
// the password is a Secret and reaches helm by its standard input only.
type RegistryCredentials struct {
	Login    string
	Password Secret
	Url      string
	Type     string
}

// applySecretManifest applies a manifest held in memory: kubectl reads it from
// its standard input, and a log line names it by label. It is the one
// statement that applies a manifest from memory.
func applySecretManifest(manifest Secret, label word) error {
	_, err := runMutating(newCommand(KubectlApp, "apply", "--filename=-").secretInput(manifest, label).build())
	return err
}

// EcrTokenFunc asks AWS for a registry token with the ECR key pair.
type EcrTokenFunc func(keyID string, key Secret, registryURL string) Secret

// repositorySecretFile is the file a repository Secret is written to on the
// paths with sealed credentials. On the ECR path it would hold the token, so
// it is not written there, and an old one is removed.
const repositorySecretFile = "reposecret.yaml"

// ResolveEcrCredentials makes the repository Secret of a chart in ECR and
// reads the credentials back: the sealed ecr-<name> Secret is applied from its
// file and read back, AWS is asked for a token with that key pair, and the
// plain repository Secret is given to kubectl by its standard input. The
// steps and their order are as before; nothing holding the token is written to
// the volume.
func ResolveEcrCredentials(rd *RearmDeployment, sealed ComponentAuth, helmInfo HelmRepoInfo, token EcrTokenFunc) (RegistryCredentials, error) {
	ecrName, err := rd.Name.EcrSecretName()
	if err != nil {
		return RegistryCredentials{}, err
	}
	groupPath := rd.Name.Dir()
	ecrSecretPath := groupPath + "ecrreposecret.yaml"
	ecrSecretFile := utils.CreateFile(ecrSecretPath)
	err = ProduceEcrSecretYaml(ecrSecretFile, rd, sealed, SecretsNamespace)
	ecrSecretFile.Close()
	if err != nil {
		return RegistryCredentials{}, err
	}
	KubectlApply(ecrSecretPath)
	WaitUntilSecretCreated(ecrName, SecretsNamespace)
	ecrAuth := ResolveHelmAuthSecret(ecrName)
	// The key id is made by AWS: it is masked by value for this pass.
	maskInLogs(ecrAuth.Login)
	ecrToken := token(ecrAuth.Login, ecrAuth.Password, ecrAuth.Url)

	// An earlier version wrote the token into this file: removed on every
	// pass, under dry run too.
	if err := os.Remove(groupPath + repositorySecretFile); err != nil && !os.IsNotExist(err) {
		sugar.Error("Failed to remove the old repository Secret file: ", err)
	}
	url := helmInfo.RepoUri
	if helmInfo.UseOci {
		url = helmInfo.RepoHost
	}
	name := rd.Name.String()
	manifest, err := plainSecretManifest(
		secretMeta{
			Name:      name,
			Namespace: SecretsNamespace,
			Type:      "Opaque",
			Labels: map[string]string{
				"argocd.argoproj.io/secret-type": "repository",
				"reliza.io/type":                 "cdresource",
				"reliza.io/name":                 name,
			},
		},
		map[string]string{
			"type":      "helm",
			"url":       url,
			"name":      name,
			"username":  "AWS",
			"enableOCI": strconv.FormatBool(helmInfo.UseOci),
		},
		map[string]Secret{"password": ecrToken})
	if err != nil {
		return RegistryCredentials{}, err
	}
	applySecretManifest(manifest, "repository Secret")
	WaitUntilSecretCreated(name, SecretsNamespace)
	return ResolveHelmAuthSecret(name), nil
}

type appConfig struct {
	IntegrationType string
	ValuesFile      string
	AppVersion      string
}
