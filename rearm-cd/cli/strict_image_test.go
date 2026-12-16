package cli

// TPF-383 (child 2, TPF-389), T-5240: the Helm plug-in the image ships is the
// one the strict install names, and the Dockerfile cannot drop it or its gate
// in silence. Both files are in the image's build context (the directory
// rearm-cd/), so the test runs in the image build as well.

import (
	"os"
	"strings"
	"testing"
)

const checkPluginFile = "../helm-plugins/rearm-checkimages/plugin.yaml"

// checkPluginText is the plug-in of design 3.11 (TPF-382's sample), byte for
// byte.
const checkPluginText = `name: "rearm-checkimages"
version: "1.0.0"
type: postrenderer/v1
apiVersion: v1
runtime: subprocess
runtimeConfig:
  platformCommand:
    - command: "/app/tools/rearm"
      args: ["devops", "checkimages", "--rendered=-", "--passthrough", "--format=json"]
`

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func TestThePluginFileIsTheReviewedTextAndCarriesTheNameTheInstallCalls(t *testing.T) {
	text := readRepoFile(t, checkPluginFile)
	if text != checkPluginText {
		t.Fatalf("plugin.yaml is\n%s\nwant\n%s", text, checkPluginText)
	}
	var name string
	for _, line := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(line, "name: "); ok {
			name = strings.Trim(v, `"`)
		}
	}
	if name != checkPlugin {
		t.Fatalf("the plug-in is named %q, the install calls %q", name, checkPlugin)
	}
}

// dockerfileStage returns the lines of the stage named name, from its FROM
// line to the next FROM line.
func dockerfileStage(lines []string, name string) []string {
	var stage []string
	in := false
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.EqualFold(fields[0], "FROM") {
			in = len(fields) >= 4 && strings.EqualFold(fields[len(fields)-2], "AS") && fields[len(fields)-1] == name
		}
		if in {
			stage = append(stage, line)
		}
	}
	return stage
}

func TestTheDockerfileShipsThePluginDirectoryAndCannotBeBuiltWithoutTheStrictGate(t *testing.T) {
	lines := strings.Split(readRepoFile(t, "../Dockerfile"), "\n")
	var env, copyPlugins bool
	for _, line := range lines {
		fields := strings.Fields(line)
		if strings.TrimSpace(line) == "ENV HELM_PLUGINS=/app/helm-plugins" {
			env = true
		}
		if len(fields) >= 3 && fields[0] == "COPY" && fields[len(fields)-2] == "helm-plugins/" && fields[len(fields)-1] == "/app/helm-plugins/" {
			copyPlugins = true
		}
	}
	if !env {
		t.Errorf("the Dockerfile has no line ENV HELM_PLUGINS=/app/helm-plugins")
	}
	if !copyPlugins {
		t.Errorf("the Dockerfile has no COPY of helm-plugins/ to /app/helm-plugins/")
	}
	release := dockerfileStage(lines, "release")
	if len(release) == 0 {
		t.Fatalf("the Dockerfile has no stage release")
	}
	gate := false
	for _, line := range release {
		if strings.HasPrefix(strings.TrimSpace(line), "COPY --from=strict-gate ") {
			gate = true
		}
	}
	if !gate {
		t.Errorf("the stage release has no COPY --from=strict-gate: %q", release)
	}
}
