package cli

// Exports of the strict image mode rig for the tests of whole passes
// (strict_pass_test.go, package cli_test). Compiled into the tests only.

import "testing"

// CheckDirs counts the directories of the strict installs of a test.
type CheckDirs = checkDirs

// Calls is how many times makeCheckDir was called.
func (c *checkDirs) Calls() int { return c.calls() }

// CountCheckDirs counts the calls of makeCheckDir for one test.
func CountCheckDirs(t *testing.T) *CheckDirs { return countCheckDirs(t) }

// WithStrictImages turns strict image mode on for one test, with the hub
// address uri and a hub key of example texts.
func WithStrictImages(t *testing.T, uri string) *CheckDirs { return withStrictImages(t, uri) }

// SetStrictImagesOff turns the mode off; WithStrictImages restores it after
// the test.
func SetStrictImagesOff() { strictImages = strictOff }

// ResultPathOf is the result path an install command names, or none.
var ResultPathOf = resultPathOf

// CheckPassText is a passing result.
var CheckPassText = checkPassText

// CheckFailText is a refusing result with the failures.
var CheckFailText = checkFailText

// CheckFailure is one failure of a result.
var CheckFailure = failure

// OwnChartWithoutModeMessage is the message of a refused own chart.
const OwnChartWithoutModeMessage = ownChartWithoutModeMessage

// ModeNotSupportedMessage is the message of a deployment in an Argo CD mode
// while the mode is on.
const ModeNotSupportedMessage = modeNotSupportedMessage

// StrictChartArchive is a good archive of a chart with the values file given.
func StrictChartArchive(t testing.TB, chart string, values string) []byte {
	return buildArchive(t,
		tarEntry{name: chart + "/Chart.yaml", body: "apiVersion: v2\nname: " + chart + "\nversion: 1.2.3\nappVersion: 1.0.0\n"},
		tarEntry{name: chart + "/values.yaml", body: values},
		tarEntry{name: chart + "/templates/", typeflag: 53}, // tar.TypeDir
		tarEntry{name: chart + "/templates/a.yaml", body: "kind: ConfigMap\n"},
	)
}
