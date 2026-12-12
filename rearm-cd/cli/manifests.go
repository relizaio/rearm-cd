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
	"encoding/base64"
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

// manifestMeta is the metadata of an object the agent applies.
type manifestMeta struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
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
// is written as null, which is what the earlier template gave for it.
type sealedCredentials struct {
	Username *string `json:"username"`
	Password *string `json:"password"`
}

type sealedSecretTemplate struct {
	Data     map[string]string `json:"data"`
	Metadata templateMeta      `json:"metadata"`
}

type templateMeta struct {
	Labels map[string]string `json:"labels"`
}

// plainSecretManifest is the plain repository Secret of the ECR path.
type plainSecretManifest struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Metadata   manifestMeta      `json:"metadata"`
	Type       string            `json:"type"`
	Data       map[string]string `json:"data"`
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

func repositorySecretOf(rd *RearmDeployment, compAuth ComponentAuth, namespace string, helmInfo HelmRepoInfo) sealedSecretManifest {
	name := rd.Name.String()
	return sealedSecretManifest{
		APIVersion: "bitnami.com/v1alpha1",
		Kind:       "SealedSecret",
		Metadata: manifestMeta{
			Name:        name,
			Namespace:   namespace,
			Annotations: map[string]string{"sealedsecrets.bitnami.com/namespace-wide": "true"},
			Labels:      map[string]string{"reliza.io/type": "cdresource", "reliza.io/name": name},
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
				Metadata: templateMeta{Labels: map[string]string{
					"reliza.io/type":                 "cdresource",
					"reliza.io/name":                 name,
					"argocd.argoproj.io/secret-type": "repository",
				}},
			},
		},
	}
}

func ecrSecretOf(rd *RearmDeployment, compAuth ComponentAuth, namespace string) (sealedSecretManifest, error) {
	name, err := rd.Name.EcrSecretName()
	if err != nil {
		return sealedSecretManifest{}, err
	}
	return sealedSecretManifest{
		APIVersion: "bitnami.com/v1alpha1",
		Kind:       "SealedSecret",
		Metadata: manifestMeta{
			Name:        name,
			Namespace:   namespace,
			Annotations: map[string]string{"sealedsecrets.bitnami.com/namespace-wide": "true"},
			Labels:      map[string]string{"reliza.io/type": "cdresource", "reliza.io/name": name},
		},
		Spec: sealedSecretSpec{
			EncryptedData: sealedCredentials{Username: sealedText(compAuth.Login), Password: sealedText(compAuth.Password)},
			Template: sealedSecretTemplate{
				Data:     map[string]string{"url": rd.ArtUri.String()},
				Metadata: templateMeta{Labels: map[string]string{"reliza.io/name": name, "reliza.io/type": "cdresource"}},
			},
		},
	}, nil
}

func plainSecretOf(rd *RearmDeployment, compAuth ComponentAuth, namespace string, helmInfo HelmRepoInfo) plainSecretManifest {
	name := rd.Name.String()
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	return plainSecretManifest{
		APIVersion: "v1",
		Kind:       "Secret",
		Metadata: manifestMeta{
			Name:      name,
			Namespace: namespace,
			Labels: map[string]string{
				"argocd.argoproj.io/secret-type": "repository",
				"reliza.io/type":                 "cdresource",
				"reliza.io/name":                 name,
			},
		},
		Type: "Opaque",
		Data: map[string]string{
			"type":      b64("helm"),
			"url":       b64(repositoryUrl(helmInfo)),
			"name":      b64(name),
			"username":  b64(compAuth.Login),
			"password":  b64(compAuth.Password),
			"enableOCI": b64(strconv.FormatBool(helmInfo.UseOci)),
		},
	}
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

func argoApplicationOf(rd *RearmDeployment, namespace string, helmInfo HelmRepoInfo, values string) argoApplicationManifest {
	name := rd.Name.String()
	return argoApplicationManifest{
		APIVersion: "argoproj.io/v1alpha1",
		Kind:       "Application",
		Metadata: manifestMeta{
			Name:       name,
			Namespace:  namespace,
			Finalizers: []string{"resources-finalizer.argocd.argoproj.io"},
			Labels:     map[string]string{"reliza.io/type": "cdresource", "reliza.io/name": name},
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
// (with credentials, and with empty ones without) to path.
func WriteRepositorySecret(path string, rd *RearmDeployment, compAuth ComponentAuth, namespace string, helmInfo HelmRepoInfo) error {
	return writeManifest(path, repositorySecretOf(rd, compAuth, namespace, helmInfo))
}

// WriteEcrSecret writes the SealedSecret of the ECR key pair, named
// ecr-<name>, to path. A name that makes ecr-<name> too long is refused and
// nothing is written.
func WriteEcrSecret(path string, rd *RearmDeployment, compAuth ComponentAuth, namespace string) error {
	doc, err := ecrSecretOf(rd, compAuth, namespace)
	if err != nil {
		return err
	}
	return writeManifest(path, doc)
}

// WritePlainSecret writes the plain repository Secret of the ECR path, with
// the login and the registry token read back from the cluster, to path.
func WritePlainSecret(path string, rd *RearmDeployment, compAuth ComponentAuth, namespace string, helmInfo HelmRepoInfo) error {
	return writeManifest(path, plainSecretOf(rd, compAuth, namespace, helmInfo))
}

// writeArgoApplication writes the Application of a deployment to path, with
// the content of install-values.yaml of groupPath as its values. A values
// file that cannot be read fails it, and nothing is written.
func writeArgoApplication(path string, rd *RearmDeployment, namespace, groupPath string) error {
	var values []byte
	d, err := openDeployment(groupPath)
	if err == nil {
		defer d.Close()
		values, err = d.readFile(InstallValues, maxValuesFileBytes)
	}
	if err != nil {
		return fmt.Errorf("read the values of the Argo CD application: %w", err)
	}
	return writeManifest(path, argoApplicationOf(rd, namespace, GetHelmRepoInfoFromDeployment(rd), string(values)))
}
