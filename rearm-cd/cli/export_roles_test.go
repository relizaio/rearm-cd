package cli

// Export of the start's part for Argo CD for the tests of the README's roles
// bullet and of whole starts (TPF-365; TPF-372). Compiled into the tests only.

import "testing"

// StartArgoAtStart runs the start's part for Argo CD in the given mode (as
// MODE gives it), with ARGO_NAMESPACE as the environment holds it. A stop at
// start does not end the test: its reason is returned.
func StartArgoAtStart(t *testing.T, mode string) (info ArgoInfo, stopReason string) {
	t.Helper()
	parsed, _ := parseMode(mode)
	x := recordStops(t)
	logs := observeLog(t)
	if !x.run(func() { info = startArgo(parsed) }) {
		return info, ""
	}
	return info, stopReasonOf(t, logs)
}

// IsArgoMode says whether MODE's text deploys through Argo CD.
func IsArgoMode(mode string) bool {
	parsed, _ := parseMode(mode)
	return parsed.isArgoMode()
}

// StartArgoForPasses runs the start's part for Argo CD in the mode with
// ARGO_NAMESPACE set to value, every read answering a uid, and takes its
// answer as init does: Argo CD on, the secrets namespace Argo CD's. The state
// is restored after the test by WithAgentState.
func StartArgoForPasses(t *testing.T, mode, value string) {
	t.Helper()
	t.Setenv("ARGO_NAMESPACE", value)
	parsed, _ := parseMode(mode)
	record(t, func(command, int) (runResult, error) {
		return runResult{Stdout: "11111111-1111-4111-8111-111111111111"}, nil
	})
	argoInfo = startArgo(parsed)
	if argoInfo.IsArgoEnabled {
		SecretsNamespace = argoInfo.ArgoNamespace
	}
}
