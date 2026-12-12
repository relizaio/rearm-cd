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
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	watcherPath                 = "workspace/watcher/"
	watcherHelmLastKnownVersion = watcherPath + "lastKnownWatcherHelmVersion"
	watcherDeploymentName       = "rearm-watcher-deployment"
)

func InstallWatcher(namespacesForWatcher *map[string]bool) {
	namespacesForWatcher = onlyExistingNamespaces(namespacesForWatcher)
	namespacesForWatcherStr := ""
	if nil != *namespacesForWatcher && len(*namespacesForWatcher) > 0 {
		namespacesForWatcherStr = constructNamespaceStringFromMap(namespacesForWatcher)
	}

	isWatcherConfigUpdated := isWatcherConfigUpdated(namespacesForWatcherStr)

	if isWatcherConfigUpdated {
		sugar.Info("Watcher config was updated, proceeding with install")
		installWatcherRoutine(namespacesForWatcherStr)
		recordWatcherConfig()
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
	// Check live namespace config from the running watcher deployment
	// namespacesForWatcherStr uses \, as helm --set separator; live deployment stores plain ,
	// Sort both sides before comparing to avoid false positives from ordering differences
	currentNamespaces := GetWatcherCurrentNamespaces()
	desiredNamespaces := strings.ReplaceAll(namespacesForWatcherStr, `\,`, ",")
	if strings.Compare(sortNamespaceString(desiredNamespaces), sortNamespaceString(currentNamespaces)) != 0 {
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

func installWatcherRoutine(namespacesForWatcherStr string) {
	applyWatcherSecret()
	rearmUri := os.Getenv("REARM_URI")
	if len(rearmUri) < 1 {
		sugar.Fatal("URI environment variable must be defined for watcher installation")
	}
	retryLeft := 3
	watcherInstalled := false
	for !watcherInstalled && retryLeft > 0 {
		// The namespace list goes to helm in one --set, where a comma inside a
		// name would be helm's separator: kept unchanged by this change.
		upgrade := newCommand(HelmApp, "upgrade", "--install").
			words(helmForceConflictsArgs()...).
			opt("--namespace", RearmCdNamespace).
			opt("--set", "namespace="+namespacesForWatcherStr).
			opt("--set", "rearmUri="+rearmUri)
		if len(watcherImage) > 0 {
			upgrade.opt("--set", "image.repository="+watcherImage)
		}
		_, err := runMutating(upgrade.
			opt("--version", watcherHelmVersion).
			values("rearm-watcher", watcherHelmChart).
			build())
		if err == nil {
			watcherInstalled = true
		} else {
			retryLeft--
			sugar.Warn("Could not install watcher, retries left = ", retryLeft)
			waitBeforeRetry(2 * time.Second)
		}
	}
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

// applyWatcherSecret makes the watcher's Secret from the agent's key: the
// manifest is made in memory and given to kubectl on its standard input, so
// the key is on no argument list and on no log line. A key id that is not set
// gives an empty value, and the Secret is still applied. Under DRY_RUN the
// command is logged with its input named, and nothing starts.
func applyWatcherSecret() error {
	manifest, err := plainSecretManifest(
		secretMeta{Name: "rearm-watcher", Namespace: RearmCdNamespace},
		nil,
		map[string]Secret{"rearm-api-id": hubKeyID, "rearm-api-key": hubKey})
	if err != nil {
		sugar.Error(err.Error())
		return err
	}
	return applySecretManifest(manifest, "Secret rearm-watcher")
}

func sortNamespacesForWatcher(namespacesForWatcher *map[string]bool) []string {
	var sortedNamespaces []string
	for nskey := range *namespacesForWatcher {
		sortedNamespaces = append(sortedNamespaces, nskey)
	}
	if len(sortedNamespaces) > 1 {
		sort.Slice(sortedNamespaces, func(i, j int) bool {
			return sortedNamespaces[i] < sortedNamespaces[j]
		})
	}
	return sortedNamespaces
}

func sortNamespaceString(namespacesStr string) string {
	if namespacesStr == "" {
		return ""
	}
	parts := strings.Split(namespacesStr, ",")
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func constructNamespaceStringFromMap(namespacesForWatcher *map[string]bool) string {
	sortedNamespaces := sortNamespacesForWatcher(namespacesForWatcher)
	namespacenamespacesForWatcherStr := ""
	for _, nskey := range sortedNamespaces {
		namespacenamespacesForWatcherStr += nskey + "\\,"
	}
	re := regexp.MustCompile(`\\,$`)
	nsByteArr := re.ReplaceAll([]byte(namespacenamespacesForWatcherStr), []byte(""))
	namespacenamespacesForWatcherStr = string(nsByteArr)
	return namespacenamespacesForWatcherStr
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
