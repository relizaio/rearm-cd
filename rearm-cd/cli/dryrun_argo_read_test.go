package cli

// TPF-372 (TPF-345 child 1): the dry-run preview in an Argo mode asks the
// first-install read (an Application by name) and not helm list: a uid
// previews "unchanged", nothing previews the install, and a read that could
// not answer previews the install too (the real step fails the deployment).

import (
	"reflect"
	"testing"
)

func TestTheDryRunPreviewInAnArgoModeAsksTheApplication(t *testing.T) {
	rows := []struct {
		name   string
		answer func() (runResult, error)
		want   DryRunPreview
		line   string
	}{
		{"installed", out(tUid), PreviewUnchanged, previewUnchangedLine},
		{"absent", out(""), PreviewInstall, previewInstallLine},
		{"the read fails", func() (runResult, error) { return failWith("", "Error from server (Forbidden)") }, PreviewInstall, previewInstallLine},
		{"not a uid", out("not a uid!"), PreviewInstall, previewInstallLine},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			argoInfo = ArgoInfo{IsArgoEnabled: true, ArgoNamespace: "argocd"}
			SecretsNamespace = "argocd"
			writeFile(t, goldenDir+LastVersionFile, goldenVersion)
			writeFile(t, goldenDir+goldenChart+"/Chart.yaml", "name: shop\n")
			DryRun = true
			r := record(t, func(command, int) (runResult, error) { return row.answer() })
			logs := observeLog(t)
			if got := PreviewDeployment(goldenDeployment()); got != row.want {
				t.Errorf("preview %v, want %v", got, row.want)
			}
			want := []rec{cmdOf(KubectlApp, "get", "applications.argoproj.io", "--namespace=argocd", "--ignore-not-found",
				"--output=jsonpath={.metadata.uid}", "--", goldenDeployment().Name.String())}
			if got := r.lists(); !reflect.DeepEqual(got, want) {
				t.Errorf("commands %v, want %v", got, want)
			}
			var previews []string
			for _, e := range logs.All() {
				switch e.Message {
				case previewDownloadAndInstallLine, previewInstallLine, previewUnchangedLine:
					previews = append(previews, e.Message)
				}
			}
			if !reflect.DeepEqual(previews, []string{row.line}) {
				t.Errorf("preview lines %q, want one %q", previews, row.line)
			}
		})
	}
}
