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

// The checked values of a deployment. Every text the agent takes from ReARM's
// export, or reads back from its own volume, and later uses as a directory, a
// path, a field of a manifest, the name of an object or an argument becomes one
// of the types below first. Each type is a struct with unexported fields, and
// this file holds the only functions that make them, so a value that was not
// checked cannot be handed on: a function that takes the type does not compile
// with a text. The README section "Names and values the agent accepts" gives
// the same rules in plain words.

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Rule names one rule of the table in the README. A refusal carries the names
// of the rules a value broke, never the value.
type Rule string

const (
	RuleGroup            Rule = "GROUP"
	RuleNamespace        Rule = "NAMESPACE"
	RuleProduct          Rule = "PRODUCT"
	RuleName             Rule = "NAME"
	RuleChartAddress     Rule = "CHART_ADDRESS"
	RuleChartPart        Rule = "CHART_PART"
	RuleVersion          Rule = "VERSION"
	RuleDigest           Rule = "DIGEST"
	RuleValuesFile       Rule = "VALUES_FILE"
	RuleAppVersion       Rule = "APP_VERSION"
	RuleDirectoryName    Rule = "DIRECTORY_NAME"
	RuleRecord           Rule = "RECORD"
	RuleLastVersion      Rule = "LAST_VERSION"
	RuleChartArchive     Rule = "CHART_ARCHIVE"
	RuleCredentialHost   Rule = "CREDENTIAL_HOST"
	RuleCredentialNoHost Rule = "CREDENTIAL_NO_HOST"
	RuleChartDigest      Rule = "CHART_DIGEST"
	RuleChartNoDigest    Rule = "CHART_NO_DIGEST"
	// RuleEcrAddress is the rule of the chart address of a component with
	// credentials of the type ECR; it is not one of the rules of a value of
	// the export and is never reported with another rule.
	RuleEcrAddress Rule = "ECR_ADDRESS"
)

// ruleOrder is the fixed order in which broken rules are reported.
var ruleOrder = []Rule{
	RuleGroup, RuleNamespace, RuleProduct, RuleName, RuleChartAddress, RuleChartPart, RuleVersion,
	RuleDigest, RuleValuesFile, RuleAppVersion, RuleDirectoryName, RuleRecord, RuleLastVersion, RuleChartArchive, RuleCredentialHost, RuleCredentialNoHost,
	RuleChartDigest, RuleChartNoDigest, RuleSharedName, RuleSharedRelease,
}

// sortRules puts rule names into the fixed order and drops repeats.
func sortRules(rules []Rule) []Rule {
	held := map[Rule]bool{}
	for _, r := range rules {
		held[r] = true
	}
	var out []Rule
	for _, r := range ruleOrder {
		if held[r] {
			out = append(out, r)
		}
	}
	return out
}

// RuleError is a value that broke a rule. It carries the rule's name and never
// the value: a refused chart address may hold a password.
type RuleError struct {
	Rule Rule
}

func (e *RuleError) Error() string {
	return "the value does not pass the rule " + string(e.Rule)
}

func refused(rule Rule) error {
	return &RuleError{Rule: rule}
}

// The limits of the table.
const (
	maxLabel          = 63
	maxDeploymentName = 63
	maxChartAddress   = 512
	maxChartPart      = 53
	maxValuesPath     = 255
	maxValuesSetting  = 512
	maxValuesPaths    = 8
	maxAppVersion     = 128
	// groupSeparator is the text between the namespace and the product name in
	// the group of an export's component.
	groupSeparator = "---"
	// defaultValuesSetting is the values file setting that means values.yaml.
	defaultValuesSetting = "default"
	defaultValuesFile    = "values.yaml"
)

const (
	labelExpr     = `[a-z0-9]([-a-z0-9]*[a-z0-9])?`
	hostLabelExpr = `[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?`
	pathPartExpr  = `[A-Za-z0-9._-]+`
)

var (
	labelRe        = regexp.MustCompile(`^` + labelExpr + `$`)
	subdomainRe    = regexp.MustCompile(`^` + labelExpr + `(\.` + labelExpr + `)*$`)
	productRe      = regexp.MustCompile(`^[A-Za-z0-9 .-]+$`)
	chartAddressRe = regexp.MustCompile(`^((oci|https|http)://)?` + hostLabelExpr + `(\.` + hostLabelExpr + `)*(:[0-9]{1,5})?(/` + pathPartExpr + `)+$`)
	chartPartRe    = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)
	versionRe      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)
	digestValueRe  = regexp.MustCompile(`^[A-Fa-f0-9]{1,128}$`)
	valuesPathRe   = regexp.MustCompile(`^(\./)?` + pathPartExpr + `(/` + pathPartExpr + `)*$`)
)

// reservedFileNames are the files the agent keeps in a deployment directory.
// No chart part may be named like one of them.
var reservedFileNames = map[string]bool{
	LastVersionFile:      true,
	RecordedDeloyedData:  true,
	WorkValues:           true,
	ValuesDiff:           true,
	ValuesDiffPrev:       true,
	InstallValues:        true,
	"reposecret.yaml":    true,
	"ecrreposecret.yaml": true,
	"argo-app.yaml":      true,
}

// Namespace is a Kubernetes namespace name: an RFC 1123 label.
type Namespace struct {
	text string
}

func (n Namespace) String() string { return n.text }

// ParseNamespace checks a namespace (rule NAMESPACE).
func ParseNamespace(text string) (Namespace, error) {
	if len(text) < 1 || len(text) > maxLabel || !labelRe.MatchString(text) {
		return Namespace{}, refused(RuleNamespace)
	}
	return Namespace{text: text}, nil
}

// ProductName is the product part of a group, sent to ReARM as written.
type ProductName struct {
	text string
}

func (p ProductName) String() string { return p.text }

// parseProductName checks a product name (rule PRODUCT): ASCII letters,
// digits, the blank, the dot and the dash.
func parseProductName(text string) (ProductName, error) {
	if !productRe.MatchString(text) {
		return ProductName{}, refused(RuleProduct)
	}
	return ProductName{text: text}, nil
}

// splitGroup cuts a group once at the first separator (rule GROUP). Both
// pieces must be non-empty.
func splitGroup(group string) (string, string, error) {
	ns, product, found := strings.Cut(group, groupSeparator)
	if !found || ns == "" || product == "" {
		return "", "", refused(RuleGroup)
	}
	return ns, product, nil
}

// derivedText is the derivation of a deployment's name from its group, the
// same as every earlier version of the agent: the group in lower case with
// each blank as a dash, and nothing else.
func derivedText(group string) string {
	return strings.ReplaceAll(strings.ToLower(group), " ", "-")
}

// DeploymentName is the derived name of a deployment: its directory under
// workspace/, the name of its repository Secret and Argo Application, and the
// value of their label reliza.io/name.
type DeploymentName struct {
	text string
	ns   string
}

func (d DeploymentName) String() string { return d.text }

// Namespace is the namespace part of the name, the text before its first
// separator.
func (d DeploymentName) Namespace() Namespace { return Namespace{text: d.ns} }

// Dir is the deployment directory, workspace/<name>/.
func (d DeploymentName) Dir() string { return "workspace/" + d.text + "/" }

// EcrSecretName is the name of the ECR SealedSecret, ecr-<name>. It is a label
// value too, so it is refused (rule NAME) when it is longer than 63.
func (d DeploymentName) EcrSecretName() (string, error) {
	name := "ecr-" + d.text
	if len(name) > maxDeploymentName {
		return "", refused(RuleName)
	}
	return name, nil
}

// isDeploymentNameText is rule NAME: a lower-case DNS subdomain of at most 63.
func isDeploymentNameText(text string) bool {
	return len(text) >= 1 && len(text) <= maxDeploymentName && subdomainRe.MatchString(text)
}

// deploymentNameOf derives the name of a deployment from its checked namespace
// and product name (rule NAME).
func deploymentNameOf(ns Namespace, product ProductName) (DeploymentName, error) {
	text := derivedText(ns.text + groupSeparator + product.text)
	if !isDeploymentNameText(text) {
		return DeploymentName{}, refused(RuleName)
	}
	return DeploymentName{text: text, ns: ns.text}, nil
}

// ParseDirectoryName checks the name of a directory of the workspace (rule
// DIRECTORY_NAME): it passes NAME, and its text up to the first separator
// passes NAMESPACE.
func ParseDirectoryName(text string) (DeploymentName, error) {
	if !isDeploymentNameText(text) {
		return DeploymentName{}, refused(RuleDirectoryName)
	}
	ns, _, found := strings.Cut(text, groupSeparator)
	if !found {
		return DeploymentName{}, refused(RuleDirectoryName)
	}
	if _, err := ParseNamespace(ns); err != nil {
		return DeploymentName{}, refused(RuleDirectoryName)
	}
	return DeploymentName{text: text, ns: ns}, nil
}

// ChartAddress is the address of a chart: an optional scheme, a host, an
// optional port and at least one path part.
type ChartAddress struct {
	text string
}

func (a ChartAddress) String() string { return a.text }

// Host is the registry host of the address: the text between the optional
// scheme and the first slash, with the port when the address names one, in
// lower case. A default port is neither added nor removed.
func (a ChartAddress) Host() string {
	rest := a.text
	if _, after, found := strings.Cut(rest, "://"); found {
		rest = after
	}
	host, _, _ := strings.Cut(rest, "/")
	return strings.ToLower(host)
}

// Part is the chart part, the text after the last slash.
func (a ChartAddress) Part() ChartPart {
	return ChartPart{text: lastPart(a.text)}
}

// ChartPart is the last part of a chart address: the chart's name, its
// directory in the deployment directory and, in standalone mode, the Helm
// release name.
type ChartPart struct {
	text string
}

func (p ChartPart) String() string { return p.text }

func lastPart(text string) string {
	return text[strings.LastIndex(text, "/")+1:]
}

// parseChartAddress checks a chart address (rule CHART_ADDRESS) and, when it
// passes, its chart part (rule CHART_PART). standalone says whether the agent
// installs with helm itself, where the chart part is the release name.
func parseChartAddress(text string, standalone bool) (ChartAddress, error) {
	if len(text) > maxChartAddress || !chartAddressRe.MatchString(text) {
		return ChartAddress{}, refused(RuleChartAddress)
	}
	rest := text
	if _, after, found := strings.Cut(rest, "://"); found {
		rest = after
	}
	for _, part := range strings.Split(rest, "/")[1:] {
		if part == "." || part == ".." {
			return ChartAddress{}, refused(RuleChartAddress)
		}
	}
	if _, err := parseChartPart(lastPart(text), standalone); err != nil {
		return ChartAddress{}, err
	}
	return ChartAddress{text: text}, nil
}

// parseChartPart checks a chart part (rule CHART_PART): one path part that
// begins and ends with a letter or a digit, at most 53, not named like one of
// the agent's files and not ending in .tgz; in standalone mode also a Helm
// release name, a lower-case DNS subdomain.
func parseChartPart(text string, standalone bool) (ChartPart, error) {
	if len(text) > maxChartPart || !chartPartRe.MatchString(text) || reservedFileNames[text] || strings.HasSuffix(text, ".tgz") {
		return ChartPart{}, refused(RuleChartPart)
	}
	if standalone && !subdomainRe.MatchString(text) {
		return ChartPart{}, refused(RuleChartPart)
	}
	return ChartPart{text: text}, nil
}

// Version is the version of a chart's release.
type Version struct {
	text string
}

func (v Version) String() string { return v.text }

// parseVersion checks a version (rule VERSION).
func parseVersion(text string) (Version, error) {
	if !versionRe.MatchString(text) {
		return Version{}, refused(RuleVersion)
	}
	return Version{text: text}, nil
}

// Digest is the first hash of a chart's deliverable. The zero Digest means
// that there is none. Only its shape is checked here.
type Digest struct {
	algorithm string
	hex       string
	// exportAlgorithm is the algorithm as the export spells it, which the
	// record of a deployment keeps.
	exportAlgorithm string
}

// noHashAlgorithm is the algorithm earlier versions of the agent recorded for
// a chart without a hash, in the export's spelling.
const noHashAlgorithm = "SHA-256"

// digestAlgorithms are the algorithms ReARM writes, in the agent's spelling.
var digestAlgorithms = map[string]bool{"md5": true, "sha1": true, "sha256": true, "sha384": true, "sha512": true}

// parseDigest checks a hash of the export (rule DIGEST). An empty value is no
// digest, as it was before.
func parseDigest(algorithm string, value string) (Digest, error) {
	if value == "" {
		return Digest{exportAlgorithm: algorithm}, nil
	}
	alg := strings.ReplaceAll(strings.ToLower(algorithm), "-", "")
	if !digestAlgorithms[alg] || !digestValueRe.MatchString(value) {
		return Digest{}, refused(RuleDigest)
	}
	return Digest{algorithm: alg, hex: value, exportAlgorithm: algorithm}, nil
}

func (d Digest) Algorithm() string { return d.algorithm }
func (d Digest) Hex() string       { return d.hex }
func (d Digest) IsZero() bool      { return d.hex == "" }

// exportSpelling is the algorithm as the export spells it, for the record.
// With no hash at all the record keeps the spelling earlier versions wrote.
func (d Digest) exportSpelling() string {
	if d.exportAlgorithm == "" {
		return noHashAlgorithm
	}
	return d.exportAlgorithm
}

// String is the digest as ReARM is asked with it: <algorithm>:<value>.
func (d Digest) String() string {
	if d.IsZero() {
		return ""
	}
	return d.algorithm + ":" + d.hex
}

// maxDigests is how many hashes of an entry are kept.
const maxDigests = 16

// Digests are the hashes of a chart's deliverable that pass DIGEST, in the
// export's order, at most maxDigests. The first is the hash the hub is asked
// with; an entry whose first hash does not pass DIGEST is refused, a later one
// that does not pass is left out.
type Digests struct {
	kept []Digest
}

// All are the digests in the export's order.
func (ds Digests) All() []Digest { return append([]Digest(nil), ds.kept...) }

// Len is how many digests are kept.
func (ds Digests) Len() int { return len(ds.kept) }

// parseDigests checks the hashes of an entry, given as pairs of algorithm and
// value in the export's order. The first is checked as parseDigest checks it
// and its refusal is the entry's; the others are kept when they pass.
func parseDigests(algorithms []string, values []string) (Digests, error) {
	var ds Digests
	for i := range algorithms {
		if i >= len(values) || len(ds.kept) == maxDigests {
			break
		}
		d, err := parseDigest(algorithms[i], values[i])
		if i == 0 && err != nil {
			return Digests{}, err
		}
		if err == nil && !d.IsZero() {
			ds.kept = append(ds.kept, d)
		}
	}
	return ds, nil
}

// parseWatcherDigest checks the digest of the watcher's chart as the agent's
// chart sets it, <algorithm>:<value>: the value as parseDigest checks a hash of
// the export (rule DIGEST). A text without the colon, or with an empty value,
// is refused; it is never read as "no digest".
func parseWatcherDigest(text string) (Digests, error) {
	algorithm, value, found := strings.Cut(text, ":")
	if !found || value == "" {
		return Digests{}, refused(RuleDigest)
	}
	d, err := parseDigest(algorithm, value)
	if err != nil {
		return Digests{}, err
	}
	return Digests{kept: []Digest{d}}, nil
}

// ValuesFiles is a values file setting: one to eight paths inside the chart,
// joined by commas.
type ValuesFiles struct {
	text string
}

func (v ValuesFiles) String() string { return v.text }

// parseValuesFiles checks a values file setting (rule VALUES_FILE). The
// setting default, or none, means values.yaml.
func parseValuesFiles(text string) (ValuesFiles, error) {
	if text == "" || text == defaultValuesSetting {
		return ValuesFiles{text: defaultValuesFile}, nil
	}
	paths := strings.Split(text, ",")
	if len(text) > maxValuesSetting || len(paths) > maxValuesPaths {
		return ValuesFiles{}, refused(RuleValuesFile)
	}
	for _, p := range paths {
		if len(p) > maxValuesPath || !valuesPathRe.MatchString(p) {
			return ValuesFiles{}, refused(RuleValuesFile)
		}
		for _, part := range strings.Split(strings.TrimPrefix(p, "./"), "/") {
			if part == "." || part == ".." {
				return ValuesFiles{}, refused(RuleValuesFile)
			}
		}
	}
	return ValuesFiles{text: text}, nil
}

// AppVersion is the app version written into the chart's Chart.yaml. The zero
// AppVersion means that there is none, and Chart.yaml is not changed.
type AppVersion struct {
	text string
}

func (a AppVersion) String() string { return a.text }

// parseAppVersion checks an app version (rule APP_VERSION): printable ASCII,
// 1 to 128, no blank at either end. An empty text is no app version.
func parseAppVersion(text string) (AppVersion, error) {
	if text == "" {
		return AppVersion{}, nil
	}
	if len(text) > maxAppVersion || text[0] == ' ' || text[len(text)-1] == ' ' {
		return AppVersion{}, refused(RuleAppVersion)
	}
	for i := 0; i < len(text); i++ {
		if text[i] < 0x20 || text[i] > 0x7e {
			return AppVersion{}, refused(RuleAppVersion)
		}
	}
	return AppVersion{text: text}, nil
}

// escapeText makes a text safe for one log field or one report field:
// printable ASCII stays as it is, the backslash and every other byte become an
// escape, so a value cannot start a second line.
func escapeText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			b.WriteString(`\\`)
		case c >= 0x20 && c <= 0x7e:
			b.WriteByte(c)
		default:
			b.WriteString(`\x`)
			b.WriteByte("0123456789abcdef"[c>>4])
			b.WriteByte("0123456789abcdef"[c&0x0f])
		}
	}
	return b.String()
}

// cutEscaped cuts an escaped text to at most max bytes without cutting an
// escape in two.
func cutEscaped(s string, max int) string {
	if len(s) <= max {
		return s
	}
	end := 0
	for i := 0; i < len(s); {
		step := 1
		if s[i] == '\\' {
			step = 2
			if i+1 < len(s) && s[i+1] == 'x' {
				step = 4
			}
		}
		if i+step > max {
			break
		}
		i += step
		end = i
	}
	return s[:end]
}

// asWrittenText is a text sent as the hub wrote it when it is valid UTF-8
// without control characters, cut to at most max bytes on a character
// boundary; anything else gives the empty text.
func asWrittenText(s string, max int) string {
	if !utf8.ValidString(s) {
		return ""
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ""
		}
	}
	if len(s) <= max {
		return s
	}
	end := 0
	for i := range s {
		if i > max {
			break
		}
		end = i
	}
	return s[:end]
}
