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
	"regexp"
	"strconv"
	"strings"
	"time"

	cdx "github.com/CycloneDX/cyclonedx-go"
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
	// watcherHelmDigest is the digest the watcher's chart archive is compared
	// with before it is installed: <algorithm>:<hexadecimal value>.
	watcherHelmDigest string
	watcherHelmChart  string
	enableWatcher     bool
	argoInfo          ArgoInfo
	EnvMode           agentMode
	DryRun            bool
	// ForceConflicts adds --force-conflicts to helm upgrades. Off by default:
	// it makes helm's field manager seize ownership of fields another manager
	// owns, which is the right call for recovering a deployment wedged by a
	// manual kubectl edit/set-image, but the wrong default -- it would also
	// silently stomp legitimate out-of-band ownership.
	ForceConflicts bool
)

// parseEnableWatcher reads the switch ENABLE_WATCHER: false, in any case of
// letters, switches the watcher off; every other text, the empty one
// included, leaves it on.
func parseEnableWatcher(text string) bool {
	return strings.ToLower(text) != "false"
}

// readWatcherSettings reads the image, the chart's version, digest and address
// of the watcher from the environment. A variable that is absent or empty
// gives the default; the default digest moves with the default version: it is
// what sha256sum prints for that version's chart archive.
func readWatcherSettings() {
	watcherImage = os.Getenv("WATCHER_IMAGE")
	if len(os.Getenv("WATCHER_HELM_VERSION")) > 0 {
		watcherHelmVersion = os.Getenv("WATCHER_HELM_VERSION")
	} else {
		watcherHelmVersion = "0.1.25"
	}
	if len(os.Getenv("WATCHER_HELM_DIGEST")) > 0 {
		watcherHelmDigest = os.Getenv("WATCHER_HELM_DIGEST")
	} else {
		watcherHelmDigest = "sha256:b456b2fd236cdf0aa0be592922cbf9daee2752f91b2d9a220c9dbc6e92521c8f"
	}
	if len(os.Getenv("WATCHER_HELM_CHART")) > 0 {
		watcherHelmChart = os.Getenv("WATCHER_HELM_CHART")
	} else {
		watcherHelmChart = "oci://registry.relizahub.com/library/rearm-watcher"
	}
}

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

	readWatcherSettings()
	enableWatcher = parseEnableWatcher(os.Getenv("ENABLE_WATCHER"))
	var knownMode bool
	EnvMode, knownMode = parseMode(os.Getenv("MODE"))
	if !knownMode {
		sugar.Warn(unknownModeLine)
	}

	DryRun = false
	if strings.ToLower(os.Getenv("DRY_RUN")) == "true" {
		DryRun = true
	}

	// What an object without a record needs to be adopted (cli/owned.go).
	AdoptObjects = readAdoptionMode(os.Getenv("ADOPT_OBJECTS"))

	// Strict image mode: a text that is neither true nor false stops the
	// agent, so a mistyped switch never reads as off.
	mode, err := parseStrictImages(os.Getenv("STRICT_IMAGES"))
	if err != nil {
		StopAtStart(strictImagesError)
	}
	strictImages = mode
	hubURI = os.Getenv("REARM_URI")
	if strictImages == strictOn {
		sugar.Info(strictOnLine)
		if EnvMode.isArgoMode() {
			sugar.Warn(strictArgoLine)
		}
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
	sugar.Info("Running ReARM CD in " + string(EnvMode) + " mode.")
	// Argo CD by configuration: its namespace, or a stop at start.
	argoInfo = startArgo(EnvMode)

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

// IsArgoEnabled says whether the agent deploys through Argo CD.
func IsArgoEnabled() bool {
	return argoInfo.IsArgoEnabled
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

func GetInstanceCycloneDX() (string, error) {
	res, err := run(newCommand(RearmCliApp, "devops", "exportinst").build())
	return res.Stdout, err
}

// dockerTagSafeVersion converts a version string to be Docker tag safe
// by replacing characters that are not allowed in Docker tags with underscores.
// Docker tags must match: [\w][\w.-]{0,127}
func dockerTagSafeVersion(baseVersion string) string {
	// Replace any character that is not alphanumeric, dot, or hyphen with underscore
	re := regexp.MustCompile(`[^\w.-]`)
	return re.ReplaceAllString(baseVersion, "_")
}

// produceAppConfigMapFromCdxComponents gives, per derived name, the values file
// and the app version of the application components that cast no vote on the
// integration type (cli/typerule.go); among several, the later one, as
// before. A component that votes hands on no settings, wherever it stands, so
// a stub cannot hand its settings to a managed entry.
func produceAppConfigMapFromCdxComponents(cdxComponents *[]cdx.Component) map[string]appConfig {
	appConfigMap := make(map[string]appConfig)
	if nil != cdxComponents && len(*cdxComponents) > 0 {
		for _, comp := range *cdxComponents {
			if comp.Type == "application" {
				if componentVotes(comp).any() {
					continue
				}
				var appConfig appConfig
				appConfig.ValuesFile = defaultValuesFile

				// Check for HELM_APP_VERSION property (for external Helm charts)
				helmAppVersion := ""
				if comp.Properties != nil && len(*comp.Properties) > 0 {
					for _, prop := range *comp.Properties {
						if prop.Name == "CONFIGURATION" && prop.Value != defaultValuesSetting {
							appConfig.ValuesFile = prop.Value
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
				} else {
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
	// TypeNotApplied holds one element when a type is set for the agent's own
	// entry (rule OWN_CHART_TYPE). That entry is processed as a managed one and
	// is in Deployments; this list only says what is reported.
	TypeNotApplied []RefusedEntry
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
	// One walk over every application component, before the entries: the
	// type of a name does not depend on where anything stands.
	votes := votesByName(*bom.Components)
	standalone := isStandalone()
	var members []sharedMember
	for _, comp := range *bom.Components {
		if comp.MIMEType != HelmMimeType {
			continue
		}
		d.Entries++
		derived := derivedText(comp.Group)
		integrationType, conflict := votes[derived].verdict()
		if isOwnEntry(derived, comp.Name) {
			// No vote counts for the agent's own entry: it is always managed.
			if integrationType != TypeManaged || conflict {
				noteTypeNotApplied(&d, comp.Group, derived)
			}
			integrationType, conflict = TypeManaged, false
		}
		before := len(d.Deployments)
		decodeEntry(&d, comp, appConfigs[derived], integrationType, conflict, standalone)
		if len(d.Deployments) > before && integrationType != TypeUninstall {
			// An accepted entry with a chart takes part in the shared rules.
			rd := d.Deployments[before]
			members = append(members, sharedMember{
				at:      before,
				rd:      rd,
				group:   comp.Group,
				derived: derived,
				own:     isOwnEntry(derived, comp.Name),
			})
		}
	}
	refuseShared(&d, members, standalone)
	return d, nil
}

// noteTypeNotApplied records once that a type was set for the agent's own
// entry, however many entries or components name it.
func noteTypeNotApplied(d *DecodedExport, group string, derived string) {
	for _, e := range d.TypeNotApplied {
		if e.derived == derived {
			return
		}
	}
	d.TypeNotApplied = append(d.TypeNotApplied, RefusedEntry{
		Key:       cutEscaped(escapeText(derived), maxReportNameBytes),
		Namespace: asWrittenText(groupNamespacePiece(group), maxReportNameBytes),
		Rules:     []Rule{RuleOwnChartType},
		derived:   derived,
	})
}

// groupNamespacePiece is the text of a group before its first separator, as
// ReARM wrote it, or empty without a separator.
func groupNamespacePiece(group string) string {
	nsPiece, _, hasSeparator := strings.Cut(group, groupSeparator)
	if !hasSeparator {
		return ""
	}
	return nsPiece
}

// decodeEntry applies the rules to one Helm entry of the export, in the order
// of the README: an entry whose name has both types is refused with
// TYPE_CONFLICT alone, a skipped entry is not checked, an entry to uninstall
// is checked for its name only, and every broken rule of an entry is
// collected.
func decodeEntry(d *DecodedExport, comp cdx.Component, app appConfig, integrationType IntegrationType, conflict bool, standalone bool) {
	derived := derivedText(comp.Group)
	if conflict {
		// No other rule is applied: nothing will be done with its values.
		var watch *Namespace
		if nsText, _, err := splitGroup(comp.Group); err == nil {
			if ns, err := ParseNamespace(nsText); err == nil {
				watch = &ns
			}
		}
		refuseEntry(d, comp.Group, derived, []Rule{RuleTypeConflict}, watch)
		return
	}
	if integrationType == TypeNone {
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
	rd := RearmDeployment{IntegrationType: integrationType}
	var watch *Namespace
	nsText, productText, groupErr := splitGroup(comp.Group)
	note(groupErr)
	if groupErr == nil {
		ns, nsErr := ParseNamespace(nsText)
		note(nsErr)
		product, productErr := parseProductName(productText)
		note(productErr)
		if nsErr == nil {
			rd.Namespace = ns
			watch = &ns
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

	if len(broken) == 0 && integrationType == TypeUninstall {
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
	var algorithms, hashValues []string
	if comp.Hashes != nil && len(*comp.Hashes) > 0 {
		first := (*comp.Hashes)[0]
		hashAlgorithm, hashValue = string(first.Algorithm), first.Value
		for _, h := range *comp.Hashes {
			algorithms = append(algorithms, string(h.Algorithm))
			hashValues = append(hashValues, h.Value)
		}
	}
	digest, err := parseDigest(hashAlgorithm, hashValue)
	note(err)
	rd.ArtHash = digest
	// Every hash is kept for the comparison of the archive; the first stays
	// the one the hub is asked with, and its refusal is noted above.
	rd.Digests, _ = parseDigests(algorithms, hashValues)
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
	refuseEntry(d, comp.Group, derived, sortRules(broken), watch)
}

// refuseEntry puts an entry into Refused, claims the directory an earlier
// version of the agent made for it, and keeps its namespace watched when the
// namespace passes.
func refuseEntry(d *DecodedExport, group string, derived string, rules []Rule, watch *Namespace) {
	d.Refused = append(d.Refused, RefusedEntry{
		Key:       cutEscaped(escapeText(derived), maxReportNameBytes),
		Namespace: asWrittenText(groupNamespacePiece(group), maxReportNameBytes),
		Rules:     rules,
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
	if watch != nil {
		d.Watch = append(d.Watch, *watch)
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

// unsealWaitLimit is how long the agent waits for the sealed-secrets
// controller to make the Secret of a SealedSecret. A healthy controller
// answers within a second, and the loop of the agent is single-threaded.
const unsealWaitLimit = 60 * time.Second

// unsealAskAgainAfter is how long into a wait the Secret of an own
// SealedSecret that the controller reports synced, or that has no status, may
// be missing before the agent asks the controller once more.
const unsealAskAgainAfter = 5 * time.Second

// IsFirstInstallDone asks whether the deployment is installed. In an Argo
// mode the Application is the installation and helm list is not asked; in
// standalone mode it asks helm list. An error means the agent could not ask.
func IsFirstInstallDone(rd *RearmDeployment) (bool, error) {
	if argoInfo.IsArgoEnabled {
		state, err := argoApplicationState(rd.Name)
		return state == installStateInstalled, err
	}
	return IsFirstHelmInstallDone(rd), nil
}

func InstallApplication(groupPath string, rd *RearmDeployment) error {
	var err error

	if strictImages == strictOn && argoInfo.IsArgoEnabled {
		// The image check is not available in an Argo CD mode: nothing is
		// written and nothing is started; the install stays due.
		return &CheckError{Kind: ModeNotSupported}
	}
	if argoInfo.IsArgoEnabled {
		err = installArgoApplication(groupPath, rd)
	} else {
		err = InstallHelmChart(groupPath, rd)
	}
	return err
}

// RearmDeployment is one deployment of the export. Every field has a checked
// type (cli/names.go, cli/typerule.go); a guard test keeps it so.
type RearmDeployment struct {
	Name            DeploymentName
	Namespace       Namespace
	Product         ProductName
	ArtUri          ChartAddress
	ArtVersion      Version
	ArtHash         Digest
	Digests         Digests `json:"-"`
	ConfigFile      ValuesFiles
	AppVersion      AppVersion
	IntegrationType IntegrationType
}

// ComponentAuth is the hub's answer for a deliverable's credentials. Its
// login and password are sealed texts, not secrets in the plain.
type ComponentAuth struct {
	Login    string `json:"login"`
	Password string `json:"password"`
	Type     string `json:"type"`
	// RegistryHost is the host the hub names for these credentials: the host,
	// with its port when there is one, of the deliverable it resolved. The key
	// has three cases that stay apart (cli/credhost.go): absent (an older hub
	// or CLI was never asked), null (the hub knows the field and names no
	// host) and a text.
	RegistryHost NamedHost `json:"registryHost"`
	Url          string
}

// CredentialType is the kind of credentials the hub answers for a chart.
type CredentialType string

const (
	CredentialsCreds CredentialType = "CREDS"
	CredentialsEcr   CredentialType = "ECR"
	CredentialsNone  CredentialType = "NOCREDS"
)

func (t CredentialType) String() string { return string(t) }

// errUnknownCredentialType is the failure of a type that this agent does not
// know: it holds nothing of the hub's word.
var errUnknownCredentialType = errors.New("the hub answered a credential type that this rearm-cd does not know")

// ParseCredentialType reads the hub's answer once. An empty word and a word
// that is not one of the three types are errors.
func ParseCredentialType(answer string) (CredentialType, error) {
	switch t := CredentialType(answer); t {
	case CredentialsCreds, CredentialsEcr, CredentialsNone:
		return t, nil
	}
	return "", NewPhaseError(PhaseSecrets, errUnknownCredentialType, "", "")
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

// EcrTokenFunc asks AWS for a registry token with the ECR key pair, in the
// region of the registry.
type EcrTokenFunc func(region string, keyID string, key Secret) (Secret, error)

// ecrAddressRe is the host name of an ECR registry, in lower case and without
// the port: the account, the region in the bracket, the partition's suffix.
var ecrAddressRe = regexp.MustCompile(`^[0-9]{12}\.dkr\.ecr(-fips)?\.([a-z0-9-]+)\.amazonaws\.com(\.cn)?$`)

// ecrRegion is the region of the ECR registry that a chart address names. The
// host name of the address, without the scheme and the port and in lower
// case, must be that of an ECR registry; any other address is refused with
// ECR_ADDRESS, and the refusal holds nothing of the address. The region comes
// from the entry's chart address only: nothing the cluster holds takes part.
func ecrRegion(address ChartAddress) (string, error) {
	host := address.String()
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	if i := strings.Index(host, "/"); i >= 0 {
		host = host[:i]
	}
	if i := strings.LastIndex(host, ":"); i >= 0 {
		host = host[:i]
	}
	m := ecrAddressRe.FindStringSubmatch(strings.ToLower(host))
	if m == nil {
		return "", refused(RuleEcrAddress)
	}
	return m[2], nil
}

// ecrTokenFailed is the failure of the request for the token: the library's
// text is the detail of the report, after the output rule.
func ecrTokenFailed(err error) error {
	return NewPhaseError(PhaseSecrets, errors.New("the ECR token request failed"), "", err.Error())
}

// sealedSecretObject is the SealedSecret of a deployment, named name, as an
// object of the agent: its record and its evidence are in the deployment's
// directory, whatever its name. write writes its manifest with the given uid
// and request text: empty for the normal manifest, the instant of the ask for
// the write that asks the controller again.
func sealedSecretObject(rd *RearmDeployment, name string, path string, write func(uid, requestedAt string) error) objectSpec {
	return objectSpec{
		kind:      kindSealedSecret,
		namespace: SecretsNamespace,
		name:      name,
		dir:       rd.Name.Dir(),
		evidence:  LastVersionFile,
		labelled:  true,
		file:      path,
		manifest: func(uid string) (Secret, error) {
			return noSecret, write(uid, "")
		},
		requested: func(uid, requestedAt string) (Secret, error) {
			return noSecret, write(uid, requestedAt)
		},
	}
}

// ResolveSealedCredentials makes the repository SealedSecret of a chart with
// the types CREDS and NOCREDS the agent's own and writes it, waits until the
// sealed-secrets controller has made its Secret from it, and with CREDS
// reads the login and the password from that Secret. A refusal is an
// *ObjectRefusal; under dry run an entry whose SealedSecret is not there ends
// with errNoSealedSecretInDryRun.
func ResolveSealedCredentials(rd *RearmDeployment, sealed ComponentAuth, helmInfo HelmRepoInfo, credType CredentialType) (RegistryCredentials, error) {
	path := rd.Name.Dir() + RepositorySecretManifest
	owned, err := ensureObject(sealedSecretObject(rd, rd.Name.String(), path, func(uid, requestedAt string) error {
		return WriteRepositorySecret(path, rd, sealed, SecretsNamespace, helmInfo, uid, requestedAt)
	}))
	if err != nil {
		return RegistryCredentials{}, err
	}
	login, password, err := awaitUnsealed(owned, credType == CredentialsCreds)
	if err != nil {
		return RegistryCredentials{}, err
	}
	return RegistryCredentials{Login: login, Password: password, Url: rd.ArtUri.String(), Type: credType.String()}, nil
}

// IsDryRunWithoutSealedSecret says whether an entry ended under dry run
// because its SealedSecret is not there; that is no failure.
func IsDryRunWithoutSealedSecret(err error) bool {
	return errors.Is(err, errNoSealedSecretInDryRun)
}

// ResolveEcrCredentials makes the repository Secret of a chart in ECR: the
// region comes first, from the chart address; the sealed ecr-<name> Secret is
// made the agent's own and written, the controller's Secret of it is read
// once when it is controlled by it, AWS is asked for a token with that key
// pair, and the plain repository Secret is made the agent's own and written
// from the standard input. The login is AWS and the token is held in memory:
// nothing holding the token is written to the volume, and the Secret is not
// read back. Every result is used: a failed step ends the entry.
func ResolveEcrCredentials(rd *RearmDeployment, sealed ComponentAuth, helmInfo HelmRepoInfo, token EcrTokenFunc) (RegistryCredentials, error) {
	ecrName, err := rd.Name.EcrSecretName()
	if err != nil {
		return RegistryCredentials{}, err
	}
	region, err := ecrRegion(rd.ArtUri)
	if err != nil {
		return RegistryCredentials{}, err
	}
	groupPath := rd.Name.Dir()
	ecrSecretPath := groupPath + EcrSecretManifest
	owned, err := ensureObject(sealedSecretObject(rd, ecrName, ecrSecretPath, func(uid, requestedAt string) error {
		return WriteEcrSecret(ecrSecretPath, rd, sealed, SecretsNamespace, uid, requestedAt)
	}))
	if err != nil {
		return RegistryCredentials{}, err
	}
	keyID, key, err := awaitUnsealed(owned, true)
	if err != nil {
		return RegistryCredentials{}, err
	}
	// The key id is made by AWS: it is masked by value for this pass.
	maskInLogs(keyID)
	ecrToken, err := token(region, keyID, key)
	if err != nil {
		return RegistryCredentials{}, ecrTokenFailed(err)
	}

	// An earlier version wrote the token into this file: removed on every
	// pass that is not a dry run. A dry run does not enter the deployment
	// step, so it removes nothing on the volume.
	if err := removeInDeployment(groupPath, RepositorySecretManifest); err != nil {
		sugar.Error("Failed to remove the old repository Secret file: ", err)
	}
	url := helmInfo.RepoUri
	if helmInfo.UseOci {
		url = helmInfo.RepoHost
	}
	name := rd.Name.String()
	_, err = ensureObject(objectSpec{
		kind:      kindSecret,
		namespace: SecretsNamespace,
		name:      name,
		dir:       groupPath,
		evidence:  LastVersionFile,
		labelled:  true,
		label:     "repository Secret",
		manifest: func(uid string) (Secret, error) {
			return plainSecretManifest(
				secretMeta{
					Name:        name,
					Namespace:   SecretsNamespace,
					UID:         uid,
					Type:        "Opaque",
					Annotations: agentAnnotation(),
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
		},
	})
	if err != nil {
		return RegistryCredentials{}, err
	}
	// Argo CD reads the Secret the agent has just written; the agent does not
	// wait for it and does not read it back: the login and the token are held.
	return RegistryCredentials{Login: "AWS", Password: ecrToken, Url: rd.ArtUri.String(), Type: CredentialsEcr.String()}, nil
}

type appConfig struct {
	ValuesFile string
	AppVersion string
}
