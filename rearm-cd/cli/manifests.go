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

// The manifests the agent applies are written by encoding/json from the
// structs below, one per document. kubectl reads a file whose first byte is
// { as JSON, so the files keep their names. A value is always one JSON
// string: it cannot add a field or an object, and a text such as 123 or 1.10
// stays a text.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// The file names of the manifests in a deployment directory.
const (
	RepositorySecretManifest = "reposecret.yaml"
	EcrSecretManifest        = "ecrreposecret.yaml"
	ArgoApplicationManifest  = "argo-app.yaml"
)

// manifestMeta is the metadata of an object the agent writes. The uid is
// left out when empty: a create carries none, and every write over an own
// object carries the uid the agent recorded for it (cli/owned.go).
type manifestMeta struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	UID         string            `json:"uid,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
	Finalizers  []string          `json:"finalizers,omitempty"`
	Labels      map[string]string `json:"labels"`
}

// sealedSecretManifest is a SealedSecret: the repository secret, or the ECR
// key pair.
type sealedSecretManifest struct {
	APIVersion string           `json:"apiVersion"`
	Kind       string           `json:"kind"`
	Metadata   manifestMeta     `json:"metadata"`
	Spec       sealedSecretSpec `json:"spec"`
}

type sealedSecretSpec struct {
	EncryptedData sealedCredentials    `json:"encryptedData"`
	Template      sealedSecretTemplate `json:"template"`
}

// sealedCredentials are the two sealed texts the hub answered. An empty text
// is left out, so a SealedSecret without credentials has an empty object as
// its encryptedData, which is what the cluster stored for the earlier
// template's nulls.
type sealedCredentials struct {
	Username *string `json:"username,omitempty"`
	Password *string `json:"password,omitempty"`
}

type sealedSecretTemplate struct {
	Data     map[string]string `json:"data"`
	Metadata templateMeta      `json:"metadata"`
}

type templateMeta struct {
	Annotations map[string]string `json:"annotations,omitempty"`
	Labels      map[string]string `json:"labels"`
}

// argoApplicationManifest is the Argo CD Application of a deployment.
type argoApplicationManifest struct {
	APIVersion string              `json:"apiVersion"`
	Kind       string              `json:"kind"`
	Metadata   manifestMeta        `json:"metadata"`
	Spec       argoApplicationSpec `json:"spec"`
}

type argoApplicationSpec struct {
	SyncPolicy  argoSyncPolicy  `json:"syncPolicy"`
	Destination argoDestination `json:"destination"`
	Project     string          `json:"project"`
	Source      argoSource      `json:"source"`
}

type argoSyncPolicy struct {
	Automated struct{} `json:"automated"`
}

type argoDestination struct {
	Namespace string `json:"namespace"`
	Server    string `json:"server"`
}

type argoSource struct {
	Chart          string   `json:"chart"`
	Helm           argoHelm `json:"helm"`
	RepoURL        string   `json:"repoURL"`
	TargetRevision string   `json:"targetRevision"`
}

type argoHelm struct {
	Values string `json:"values"`
}

// sealedText is a sealed text of the hub's answer, or nil when it is empty.
func sealedText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// repositoryUrl is the address of the chart's repository as the repository
// secret and the Application name it: the host and path of a registry, or the
// URL of a classic repository.
func repositoryUrl(helmInfo HelmRepoInfo) string {
	if helmInfo.UseOci {
		return helmInfo.RepoHost
	}
	return helmInfo.RepoUri
}

// agentNamespaceAnnotation names the namespace of the agent that wrote an
// object. An object that names another agent's namespace is never adopted.
const agentNamespaceAnnotation = "reliza.io/agent-namespace"

// agentAnnotation is the annotation of the agent on an object it writes.
func agentAnnotation() map[string]string {
	return map[string]string{agentNamespaceAnnotation: RearmCdNamespace}
}

// unsealRequestAnnotation is the annotation under spec.template.metadata of
// the one write of a wait that asks the sealed-secrets controller to act on
// an own SealedSecret again; its value is the agent's clock in UTC.
const unsealRequestAnnotation = "reliza.io/unseal-requested-at"

// templateAnnotations are the annotations of a SealedSecret's template: the
// agent's own, and with a request text the annotation of the ask.
func templateAnnotations(requestedAt string) map[string]string {
	annotations := agentAnnotation()
	if requestedAt != "" {
		annotations[unsealRequestAnnotation] = requestedAt
	}
	return annotations
}

func repositorySecretOf(rd *RearmDeployment, compAuth ComponentAuth, namespace string, helmInfo HelmRepoInfo, uid string, requestedAt string) sealedSecretManifest {
	name := rd.Name.String()
	return sealedSecretManifest{
		APIVersion: "bitnami.com/v1alpha1",
		Kind:       "SealedSecret",
		Metadata: manifestMeta{
			Name:      name,
			Namespace: namespace,
			UID:       uid,
			Annotations: map[string]string{
				"sealedsecrets.bitnami.com/namespace-wide": "true",
				agentNamespaceAnnotation:                   RearmCdNamespace,
			},
			Labels: map[string]string{"reliza.io/type": "cdresource", "reliza.io/name": name},
		},
		Spec: sealedSecretSpec{
			EncryptedData: sealedCredentials{Username: sealedText(compAuth.Login), Password: sealedText(compAuth.Password)},
			Template: sealedSecretTemplate{
				Data: map[string]string{
					"url":       repositoryUrl(helmInfo),
					"name":      name,
					"type":      "helm",
					"enableOCI": strconv.FormatBool(helmInfo.UseOci),
				},
				Metadata: templateMeta{
					Annotations: templateAnnotations(requestedAt),
					Labels: map[string]string{
						"reliza.io/type":                 "cdresource",
						"reliza.io/name":                 name,
						"argocd.argoproj.io/secret-type": "repository",
					},
				},
			},
		},
	}
}

func ecrSecretOf(rd *RearmDeployment, compAuth ComponentAuth, namespace string, uid string, requestedAt string) (sealedSecretManifest, error) {
	name, err := rd.Name.EcrSecretName()
	if err != nil {
		return sealedSecretManifest{}, err
	}
	return sealedSecretManifest{
		APIVersion: "bitnami.com/v1alpha1",
		Kind:       "SealedSecret",
		Metadata: manifestMeta{
			Name:      name,
			Namespace: namespace,
			UID:       uid,
			Annotations: map[string]string{
				"sealedsecrets.bitnami.com/namespace-wide": "true",
				agentNamespaceAnnotation:                   RearmCdNamespace,
			},
			Labels: map[string]string{"reliza.io/type": "cdresource", "reliza.io/name": name},
		},
		Spec: sealedSecretSpec{
			EncryptedData: sealedCredentials{Username: sealedText(compAuth.Login), Password: sealedText(compAuth.Password)},
			Template: sealedSecretTemplate{
				Data:     map[string]string{"url": rd.ArtUri.String()},
				Metadata: templateMeta{Annotations: templateAnnotations(requestedAt), Labels: map[string]string{"reliza.io/name": name, "reliza.io/type": "cdresource"}},
			},
		},
	}, nil
}

// argoValuesText is the values text of the Application as the earlier
// template's literal block gave it: blanks and line breaks trimmed at both
// ends, every line ending a line feed, and one line feed at the end. An empty
// content stays empty.
func argoValuesText(content string) string {
	s := strings.TrimSpace(content)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if s == "" {
		return ""
	}
	return s + "\n"
}

func argoApplicationOf(rd *RearmDeployment, namespace string, helmInfo HelmRepoInfo, values string, uid string) argoApplicationManifest {
	name := rd.Name.String()
	return argoApplicationManifest{
		APIVersion: "argoproj.io/v1alpha1",
		Kind:       "Application",
		Metadata: manifestMeta{
			Name:        name,
			Namespace:   namespace,
			UID:         uid,
			Annotations: agentAnnotation(),
			Finalizers:  []string{"resources-finalizer.argocd.argoproj.io"},
			Labels:      map[string]string{"reliza.io/type": "cdresource", "reliza.io/name": name},
		},
		Spec: argoApplicationSpec{
			Destination: argoDestination{Namespace: rd.Namespace.String(), Server: "https://kubernetes.default.svc"},
			Project:     "default",
			Source: argoSource{
				Chart:          helmInfo.ChartName,
				Helm:           argoHelm{Values: argoValuesText(values)},
				RepoURL:        repositoryUrl(helmInfo),
				TargetRevision: rd.ArtVersion.String(),
			},
		},
	}
}

// encodeJSON encodes a value as JSON with two blanks of indent and a line
// feed at the end. <, > and & are written as they are.
func encodeJSON(v any, indent bool) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// jsonString is a text as one JSON string, which YAML reads as a
// double-quoted text.
func jsonString(s string) string {
	data, err := encodeJSON(s, false)
	if err != nil {
		// A string always encodes; kept so that no path panics.
		return strconv.Quote(s)
	}
	return strings.TrimSuffix(string(data), "\n")
}

// writeManifest writes one manifest to its file. A file that cannot be
// written is an error for the caller to report; nothing panics.
func writeManifest(path string, doc any) error {
	data, err := encodeJSON(doc, true)
	if err != nil {
		return fmt.Errorf("encode the manifest %s: %w", path, err)
	}
	dir, name := filepath.Split(path)
	d, err := openDeployment(dir)
	if err == nil {
		defer d.Close()
		err = d.writeFile(name, data, 0600)
	}
	if err != nil {
		return fmt.Errorf("write the manifest %s: %w", path, err)
	}
	return nil
}

// WriteRepositorySecret writes the repository SealedSecret of a deployment
// (with credentials, and with empty ones without) to path, with the uid the
// agent recorded for it, or none for a create. A request text adds the
// annotation of the ask to the template; an empty one writes the normal
// manifest.
func WriteRepositorySecret(path string, rd *RearmDeployment, compAuth ComponentAuth, namespace string, helmInfo HelmRepoInfo, uid string, requestedAt string) error {
	return writeManifest(path, repositorySecretOf(rd, compAuth, namespace, helmInfo, uid, requestedAt))
}

// WriteEcrSecret writes the SealedSecret of the ECR key pair, named
// ecr-<name>, to path, with the recorded uid or none. A name that makes
// ecr-<name> too long is refused and nothing is written. A request text adds
// the annotation of the ask to the template.
func WriteEcrSecret(path string, rd *RearmDeployment, compAuth ComponentAuth, namespace string, uid string, requestedAt string) error {
	doc, err := ecrSecretOf(rd, compAuth, namespace, uid, requestedAt)
	if err != nil {
		return err
	}
	return writeManifest(path, doc)
}

// writeArgoApplication writes the Application of a deployment to path, with
// the content of install-values.yaml of groupPath as its values. A values
// file that cannot be read fails it, and nothing is written. The uid is the
// one the agent recorded, or none for a create.
func writeArgoApplication(path string, rd *RearmDeployment, namespace, groupPath string, uid string) error {
	var values []byte
	d, err := openDeployment(groupPath)
	if err == nil {
		defer d.Close()
		values, err = d.readFile(InstallValues, maxValuesFileBytes)
	}
	if err != nil {
		return fmt.Errorf("read the values of the Argo CD application: %w", err)
	}
	return writeManifest(path, argoApplicationOf(rd, namespace, GetHelmRepoInfoFromDeployment(rd), string(values), uid))
}
