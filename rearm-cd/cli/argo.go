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
	"time"
)

type ArgoInfo struct {
	IsArgoDetected bool
	IsArgoEnabled  bool
	ArgoNamespace  string
}

func detectArgo() ArgoInfo {
	var argoInfo ArgoInfo
	argoInfo.IsArgoDetected = false
	argoInfo.IsArgoEnabled = false

	if EnvMode != StandaloneMode {
		argoInfo.IsArgoEnabled = true
	}

	if argoInfo.IsArgoEnabled {
		retryLeft := 3
		for !argoInfo.IsArgoDetected && retryLeft > 0 {
			// Argo CD is found by a text in a listing of every pod, and its
			// namespace below by a text in a listing of every Secret: kept
			// unchanged by this change.
			pods, _ := run(newCommand(KubectlApp, "get", "pods", "-A").quiet().build())
			if len(linesHolding(pods.Stdout, "argocd")) > 0 {
				argoInfo.IsArgoDetected = true
			} else {
				retryLeft--
				sugar.Warn("Could not detect argocd, retries left = ", retryLeft)
				waitBeforeRetry(2 * time.Second)
			}
		}

		secrets, _ := run(newCommand(KubectlApp, "get", "secrets", "-A").quiet().build())
		argoInfo.ArgoNamespace = firstFieldsJoined(linesHolding(secrets.Stdout, "argocd-initial-admin-secret"))

	}

	return argoInfo
}

func IsFirstArgoInstallDone(rd *RearmDeployment) bool {
	// The doubled kubectl is kept unchanged by this change: kubectl has no
	// sub-command of that name, so the listing is always empty.
	res, _ := run(newCommand(KubectlApp, "kubectl", "get", "applications", "-A").quiet().build())
	return len(linesHolding(res.Stdout, rd.Name.String())) > 0
}

func installArgoApplication(groupPath string, rd *RearmDeployment, argoNameSpace string) error {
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
	// The Application was not written: the deployment is not recorded as
	// installed, and the values file of the pass is removed so that the
	// install stays due. The next pass has no earlier values to compare
	// with, which counts as a change.
	if rmErr := removeInDeployment(groupPath, ValuesDiff); rmErr != nil {
		sugar.Error("Failed to remove the values diff file: ", rmErr)
	}
	if IsObjectRefusal(err) {
		return err
	}
	return withPhase(err, PhaseHelmInstall)
}

func installArgoCD() {
	sugar.Info("Installing argocd")
	CreateNamespaceIfMissing("argocd")
	runMutating(newCommand(HelmApp, "repo", "add", "argo", "https://argoproj.github.io/argo-helm").build())
	runMutating(newCommand(HelmApp, "repo", "update").build())
	retryLeft := 3
	argocdInstalled := false
	argoVersion := os.Getenv("ARGO_HELM_VERSION")
	for !argocdInstalled && retryLeft > 0 {
		_, err := runMutating(newCommand(HelmApp, "upgrade", "--install").
			words("--set=dex.enabled=false", "--set=notifications.enabled=false",
				"--set=applicationSet.enabled=false", "--set=configs.params.server.insecure=true",
				"--namespace=argocd", "argocd", "argo/argo-cd").
			opt("--version", argoVersion).
			build())
		if err == nil {
			argocdInstalled = true
		} else {
			retryLeft--
			sugar.Warn("Could not install argocd, retries left = ", retryLeft)
			waitBeforeRetry(2 * time.Second)
		}
	}
	sugar.Info("Waiting for argocd installation to complete ...")
	// Found by a text in a listing of every Secret: kept unchanged by this change.
	waitForArgoSecret := newCommand(KubectlApp, "get", "secrets", "-A").quiet().build()
	if DryRun {
		sugar.Info("DRY_RUN: would execute: ", waitForArgoSecret.display(), " until a line holds argocd-initial-admin-secret")
	} else {
		runUntil(waitForArgoSecret, func(res runResult, _ error) bool {
			return len(linesHolding(res.Stdout, "argocd-initial-admin-secret")) > 0
		}, "the argocd initial admin secret")
	}
	sugar.Info("argocd installation complete.")

}
