package cli

// Export of the start's search for Argo CD for the tests of the README's roles
// bullet (TPF-365, mutation round 5). Compiled into the tests only.

// DetectArgoAtStart runs the search for Argo CD that the start runs, in the
// given mode (STANDALONE, EXISTING_ARGO or NEW_ARGO), and restores the mode.
func DetectArgoAtStart(mode string) ArgoInfo {
	orig := EnvMode
	EnvMode = mode
	defer func() { EnvMode = orig }()
	return detectArgo()
}
