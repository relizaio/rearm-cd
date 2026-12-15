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

// Every chart is compared with the digests ReARM names for it before it is
// installed. What is compared is the chart archive, the .tgz file, whole: its
// SHA-256, SHA-384 or SHA-512, which is what the build registers. The stored
// archive of a deployment is compared at the start of every pass, a pulled one
// before anything of the deployment directory changes, and the chart directory
// is only ever what this process unpacked from compared bytes.

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"strings"
	"sync"
	"time"
)

// unpackDirName is the directory beside the chart directory into which a chart
// is unpacked before it takes the chart directory's place. It begins with a
// dot, so it is no chart directory and no archive.
const unpackDirName = ".unpack"

// refusedPullWait is how long a deployment whose pulled archive was refused is
// not pulled again, while its named digests and its version stay the same.
const refusedPullWait = 10 * time.Minute

// usableLengths are the algorithms whose digests are compared, each with the
// exact number of hexadecimal characters of its value.
var usableLengths = map[string]int{"sha256": 64, "sha384": 96, "sha512": 128}

// The reasons of the rule CHART_NO_DIGEST, as the log line names them.
const (
	reasonNoneNamed   = "none named"
	reasonWeakOnly    = "only md5 or sha1"
	reasonWrongLength = "wrong length"
)

// usableDigest tells whether a named digest can be compared: sha256, sha384 or
// sha512, with the exact length of its algorithm.
func usableDigest(d Digest) bool {
	n, ok := usableLengths[d.Algorithm()]
	return ok && len(d.Hex()) == n
}

// usableDigests are the usable digests of an entry, in the export's order.
func usableDigests(ds Digests) []Digest {
	var out []Digest
	for _, d := range ds.All() {
		if usableDigest(d) {
			out = append(out, d)
		}
	}
	return out
}

// noUsableDigestReason gives the reason of the rule CHART_NO_DIGEST and true
// when the entry names no usable digest.
func noUsableDigestReason(ds Digests) (string, bool) {
	all := ds.All()
	if len(all) == 0 {
		return reasonNoneNamed, true
	}
	reason := reasonWeakOnly
	for _, d := range all {
		if usableDigest(d) {
			return "", false
		}
		if _, strong := usableLengths[d.Algorithm()]; strong {
			reason = reasonWrongLength
		}
	}
	return reason, true
}

// newHash is the hash of an algorithm of usableLengths.
func newHash(algorithm string) hash.Hash {
	switch algorithm {
	case "sha384":
		return sha512.New384()
	case "sha512":
		return sha512.New()
	}
	return sha256.New()
}

// digestOf is the digest of the bytes with the algorithm, in lower-case
// hexadecimal.
func digestOf(algorithm string, data []byte) string {
	h := newHash(algorithm)
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// checkedArchive holds the bytes of a chart archive that matched a digest ReARM
// names, with the algorithm and value that matched. It is made only by
// compareArchive and its fields are written nowhere else; the unpacking takes
// nothing else (a guard test, T-4018, keeps it so).
type checkedArchive struct {
	checkedBytes     []byte
	checkedAlgorithm string
	checkedValue     string
}

// digestMismatchError is the refusal of an archive that matches none of the
// usable digests ReARM names (rule CHART_DIGEST). It carries the digest of the
// archive in the algorithm of the first usable named digest, and the usable
// named digests.
type digestMismatchError struct {
	algorithm string
	computed  string
	named     []Digest
}

func (e *digestMismatchError) Error() string {
	return "the chart archive matches no digest ReARM names, rule " + string(RuleChartDigest) +
		"; the archive has " + e.algorithm + " " + e.computed
}

// Unwrap makes the refusal a RuleError of CHART_DIGEST.
func (e *digestMismatchError) Unwrap() error { return refused(RuleChartDigest) }

// compareArchive compares the bytes of an archive with the usable digests of
// an entry. Each algorithm that a usable digest names is computed once; the
// archive matches when at least one usable digest equals the value of its
// algorithm, letters compared without regard to case and in a time that does
// not depend on the values.
func compareArchive(data []byte, ds Digests) (checkedArchive, error) {
	usable := usableDigests(ds)
	if len(usable) == 0 {
		return checkedArchive{}, refused(RuleChartNoDigest)
	}
	computed := map[string]string{}
	for _, u := range usable {
		if _, done := computed[u.Algorithm()]; !done {
			computed[u.Algorithm()] = digestOf(u.Algorithm(), data)
		}
	}
	for _, u := range usable {
		value := computed[u.Algorithm()]
		if subtle.ConstantTimeCompare([]byte(value), []byte(strings.ToLower(u.Hex()))) == 1 {
			return checkedArchive{checkedBytes: data, checkedAlgorithm: u.Algorithm(), checkedValue: value}, nil
		}
	}
	first := usable[0].Algorithm()
	return checkedArchive{}, &digestMismatchError{algorithm: first, computed: computed[first], named: usable}
}

// chartManifest is what this process unpacked into a chart directory: every
// file by its path (below the deployment directory, the chart part first) with
// the SHA-256 of its content, and every directory.
type chartManifest struct {
	files map[string]string
	dirs  map[string]bool
}

func newChartManifest() chartManifest {
	return chartManifest{files: map[string]string{}, dirs: map[string]bool{}}
}

// chartState is what this process knows of one chart directory: the SHA-256 of
// the archive it last unpacked there and what it unpacked.
type chartState struct {
	archiveSha256 string
	manifest      chartManifest
}

// refusedPull is a pulled archive that was refused, by its digest or by the
// unpacking: for which digests and version, when, and the refusal.
type refusedPull struct {
	digests string
	version string
	at      time.Time
	err     error
}

var (
	chartMu      sync.Mutex
	chartStates  = map[string]chartState{}
	refusedPulls = map[string]refusedPull{}
	// chartClock is the time of the ten-minute limit; a test sets it.
	chartClock = time.Now
)

func chartKey(d *deploymentDir, chart string) string { return d.path + chart }

func (d *deploymentDir) chartStateOf(chart string) (chartState, bool) {
	chartMu.Lock()
	defer chartMu.Unlock()
	s, ok := chartStates[chartKey(d, chart)]
	return s, ok
}

func (d *deploymentDir) rememberChart(chart string, s chartState) {
	chartMu.Lock()
	chartStates[chartKey(d, chart)] = s
	chartMu.Unlock()
}

// forgetChart forgets what this process unpacked into a chart directory.
func (d *deploymentDir) forgetChart(chart string) {
	chartMu.Lock()
	delete(chartStates, chartKey(d, chart))
	chartMu.Unlock()
}

// digestsKey is the named digests of an entry as one text.
func digestsKey(ds Digests) string {
	var parts []string
	for _, d := range ds.All() {
		parts = append(parts, strings.ToLower(d.String()))
	}
	return strings.Join(parts, " ")
}

// heldRefusal gives the refusal of the last pulled archive of the deployment
// when it is less than ten minutes old and the entry names the same digests
// and version.
func (d *deploymentDir) heldRefusal(chart string, rd *RearmDeployment) (error, bool) {
	chartMu.Lock()
	defer chartMu.Unlock()
	r, ok := refusedPulls[chartKey(d, chart)]
	if !ok || r.digests != digestsKey(rd.Digests) || r.version != rd.ArtVersion.String() {
		return nil, false
	}
	if !chartClock().Before(r.at.Add(refusedPullWait)) {
		return nil, false
	}
	return r.err, true
}

func (d *deploymentDir) rememberRefusedPull(chart string, rd *RearmDeployment, err error) {
	chartMu.Lock()
	refusedPulls[chartKey(d, chart)] = refusedPull{
		digests: digestsKey(rd.Digests),
		version: rd.ArtVersion.String(),
		at:      chartClock(),
		err:     err,
	}
	chartMu.Unlock()
}

func (d *deploymentDir) forgetRefusedPull(chart string) {
	chartMu.Lock()
	delete(refusedPulls, chartKey(d, chart))
	chartMu.Unlock()
}

// readStoredArchive reads the stored archive of the deployment directory: the
// one regular file whose name ends in .tgz and does not begin with a dot, of
// at most maxArchiveBytes. None, several, a link or a larger file: there is no
// stored archive.
func (d *deploymentDir) readStoredArchive() ([]byte, bool) {
	names := d.archiveNames()
	if len(names) != 1 {
		return nil, false
	}
	info, err := d.root.Lstat(names[0])
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxArchiveBytes {
		return nil, false
	}
	data, err := d.readFile(names[0], maxArchiveBytes)
	if err != nil {
		return nil, false
	}
	return data, true
}

// chartDirectoryMatches walks the chart directory and compares it with the
// manifest: the same paths, each a directory or a regular file with the same
// content, nothing else. rearm-custom-values.yaml at the top of the chart
// directory, a regular file, is allowed beside: the agent writes it there.
func (d *deploymentDir) chartDirectoryMatches(chart string, m chartManifest) bool {
	info, err := d.root.Lstat(chart)
	if err != nil || !info.IsDir() {
		return false
	}
	sub, err := d.root.OpenRoot(chart)
	if err != nil {
		return false
	}
	defer sub.Close()
	seenFiles, seenDirs := 0, 0
	walkErr := fs.WalkDir(sub.FS(), ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		full := chart
		if p != "." {
			full = chart + "/" + p
		}
		switch {
		case e.IsDir():
			if !m.dirs[full] {
				return errNotRegular
			}
			seenDirs++
		case e.Type().IsRegular():
			want, listed := m.files[full]
			if !listed {
				if full == chart+"/"+CustomValuesFile {
					return nil
				}
				return errNotRegular
			}
			f, err := sub.Open(p)
			if err != nil {
				return err
			}
			h := sha256.New()
			_, copyErr := io.Copy(h, io.LimitReader(f, maxUnpackedBytes+1))
			f.Close()
			if copyErr != nil || hex.EncodeToString(h.Sum(nil)) != want {
				return errNotRegular
			}
			seenFiles++
		default:
			return errNotRegular
		}
		return nil
	})
	return walkErr == nil && seenFiles == len(m.files) && seenDirs == len(m.dirs)
}

// swapChart puts <dir>.unpack/<chart> in the place of the chart directory and
// records what it holds; .unpack is removed.
func (d *deploymentDir) swapChart(archive checkedArchive, chart string, m chartManifest) error {
	defer d.removeAll(unpackDirName)
	d.forgetChart(chart)
	if err := d.removeAll(chart); err != nil {
		return err
	}
	if err := d.root.Rename(unpackDirName+"/"+chart, chart); err != nil {
		return err
	}
	d.rememberChart(chart, chartState{archiveSha256: sha256Text(archive.checkedBytes), manifest: m})
	return nil
}

// sha256Text is the SHA-256 of the bytes in lower-case hexadecimal.
func sha256Text(data []byte) string { return digestOf("sha256", data) }

// ensureChartDirectory leaves the chart directory as it is when this process
// unpacked it from an archive with these bytes and it still holds what was
// unpacked; otherwise it unpacks the archive afresh beside it and swaps.
func (d *deploymentDir) ensureChartDirectory(archive checkedArchive, chart string) error {
	if s, ok := d.chartStateOf(chart); ok && s.archiveSha256 == sha256Text(archive.checkedBytes) &&
		d.chartDirectoryMatches(chart, s.manifest) {
		return nil
	}
	m, err := d.unpackChart(archive, chart)
	if err != nil {
		return err
	}
	return d.swapChart(archive, chart, m)
}

// ChartOutcome is what the chart step did for a deployment.
type ChartOutcome int

const (
	// ChartUnchanged: the chart in place was compared and is used; nothing
	// makes an install due.
	ChartUnchanged ChartOutcome = iota
	// ChartChanged: another chart is in place, an install is due.
	ChartChanged
	// ChartRefused: the pulled archive matches no digest ReARM names; nothing
	// of the deployment changed and it is reported.
	ChartRefused
)

// EnsureChart puts a chart that matches a digest ReARM names in place for the
// deployment, or refuses it (rule CHART_DIGEST, reported here). An error is a
// failed step of the deployment.
func EnsureChart(groupPath string, rd *RearmDeployment, pa *RegistryCredentials, hri HelmRepoInfo) (ChartOutcome, error) {
	outcome, err := ensureChart(groupPath, rd, pa, hri)
	var mismatch *digestMismatchError
	if outcome == ChartRefused && errors.As(err, &mismatch) {
		reportChartDigestRefusal(rd.Name, rd.Namespace, mismatch)
		return ChartRefused, nil
	}
	return outcome, err
}

// ensureChart does the steps of the chart for one deployment:
//  1. the stored archive is read;
//  2. when last_version is the entry's version and the stored archive matches,
//     the chart directory is checked against what this process unpacked, and
//     unpacked afresh from those bytes when it differs or is not known;
//  3. otherwise a download is due: within ten minutes of a refused pull with the
//     same digests and version the refusal is given again without a pull; else
//     the chart is pulled, compared, unpacked beside, stored and swapped in.
//
// An install is due after a download when the version changed or a stored
// archive with other bytes was replaced.
func ensureChart(groupPath string, rd *RearmDeployment, pa *RegistryCredentials, hri HelmRepoInfo) (ChartOutcome, error) {
	d, err := openDeployment(groupPath)
	if err != nil {
		return ChartUnchanged, err
	}
	defer d.Close()
	chart := rd.ArtUri.Part().String()
	lastVersion := lastVersionOf(d)
	stored, hasStored := d.readStoredArchive()
	if hasStored && lastVersion == rd.ArtVersion.String() {
		if archive, err := compareArchive(stored, rd.Digests); err == nil {
			return ChartUnchanged, d.ensureChartDirectory(archive, chart)
		}
	}
	if held, ok := d.heldRefusal(chart, rd); ok {
		return outcomeOfRefusal(held), held
	}
	archive, err := d.downloadChart(rd, pa, hri, chart)
	if err != nil {
		if pulledRefusal(err) {
			d.rememberRefusedPull(chart, rd, err)
		}
		return outcomeOfRefusal(err), err
	}
	d.forgetRefusedPull(chart)
	if lastVersion != rd.ArtVersion.String() || (hasStored && !bytes.Equal(stored, archive.checkedBytes)) {
		return ChartChanged, nil
	}
	return ChartUnchanged, nil
}

// lastVersionOf is the version in last_version, or none.
func lastVersionOf(d *deploymentDir) string {
	v := strings.Replace(readLastVersion(d), "\n", "", -1)
	if _, err := parseVersion(v); err != nil {
		return noLastVersion
	}
	return v
}

// outcomeOfRefusal is ChartRefused for a refusal by the digest, else
// ChartUnchanged (the error says what failed).
func outcomeOfRefusal(err error) ChartOutcome {
	var mismatch *digestMismatchError
	if errors.As(err, &mismatch) {
		return ChartRefused
	}
	return ChartUnchanged
}

// unpackRefusal marks a refusal of the unpacking of a pulled archive, which
// the ten-minute limit holds like a refusal by the digest.
type unpackRefusal struct{ err error }

func (e *unpackRefusal) Error() string { return e.err.Error() }
func (e *unpackRefusal) Unwrap() error { return e.err }

// pulledRefusal tells whether a download error is a refusal of the pulled
// archive by its digest or by the unpacking, which the limit holds.
func pulledRefusal(err error) bool {
	var mismatch *digestMismatchError
	var unpack *unpackRefusal
	return errors.As(err, &mismatch) || errors.As(err, &unpack)
}

// downloadChart pulls the chart, looks at what came out (one regular .tgz of
// at most maxArchiveBytes), and then:
//
//	A. compares it; no match removes .pull and refuses (CHART_DIGEST);
//	B. unpacks it beside, into .unpack/<chart>/; a refusal removes .unpack and
//	   .pull and fails (CHART_ARCHIVE);
//	C. stores it as <chart>.tgz and removes every other archive;
//	D. swaps the chart directory and writes last_version.
//
// Nothing of the deployment directory changes before C.
func (d *deploymentDir) downloadChart(rd *RearmDeployment, pa *RegistryCredentials, hri HelmRepoInfo, chart string) (checkedArchive, error) {
	// The download and unpack directories go with every way out.
	defer d.removeAll(downloadDirName)
	defer d.removeAll(unpackDirName)
	pulled, err := d.pullChart(rd, pa, hri)
	if err != nil {
		return checkedArchive{}, err
	}
	data, err := d.readArchive(downloadDestination + "/" + pulled)
	if err != nil {
		return checkedArchive{}, err
	}
	archive, err := compareArchive(data, rd.Digests)
	if err != nil {
		return checkedArchive{}, err
	}
	m, err := d.unpackChart(archive, chart)
	if err != nil {
		return checkedArchive{}, &unpackRefusal{err: err}
	}
	if err := d.storeDownload(pulled, chart); err != nil {
		return checkedArchive{}, err
	}
	if err := d.swapChart(archive, chart, m); err != nil {
		return checkedArchive{}, err
	}
	if err := writeLastVersion(d, rd.ArtVersion.String()); err != nil {
		return checkedArchive{}, err
	}
	return archive, nil
}

// The counts of the pass for the summary line.
var (
	chartCountMu    sync.Mutex
	withoutDigestN  int
	digestMismatchN int
)

// ResetChartRefusalCounts empties the counts of the pass. The controller calls
// it at the top of every pass.
func ResetChartRefusalCounts() {
	chartCountMu.Lock()
	withoutDigestN, digestMismatchN = 0, 0
	chartCountMu.Unlock()
}

func chartRefusalCounts() (int, int) {
	chartCountMu.Lock()
	defer chartCountMu.Unlock()
	return withoutDigestN, digestMismatchN
}

// CheckChartDigest refuses an entry that names no usable digest (rule
// CHART_NO_DIGEST): it is reported and counted here, and true is returned. It
// runs before any program of the entry.
func CheckChartDigest(rd *RearmDeployment) bool {
	reason, none := noUsableDigestReason(rd.Digests)
	if !none {
		return false
	}
	chartCountMu.Lock()
	withoutDigestN++
	chartCountMu.Unlock()
	RecordRefusal(rd.Name.String(), rd.Namespace.String(), PhaseHelmInstall, []Rule{RuleChartNoDigest})
	sugar.Warnw("chart refused",
		"key", escapeText(rd.Name.String()),
		"namespace", escapeText(rd.Namespace.String()),
		"rule", string(RuleChartNoDigest),
		"reason", reason)
	return true
}

// reportChartDigestRefusal reports a pulled archive that matches no named
// digest: one line with both digests in full, one event with the fixed
// sentence, and the count of the pass.
func reportChartDigestRefusal(name DeploymentName, namespace Namespace, e *digestMismatchError) {
	chartCountMu.Lock()
	digestMismatchN++
	chartCountMu.Unlock()
	var named []string
	for _, n := range e.named {
		named = append(named, n.Algorithm()+":"+strings.ToLower(n.Hex()))
	}
	recordRefusalSentence(name.String(), namespace.String(), PhaseHelmInstall, chartDigestMessage(e))
	sugar.Warnw("chart refused",
		"key", escapeText(name.String()),
		"namespace", escapeText(namespace.String()),
		"rule", string(RuleChartDigest),
		"computed", e.algorithm+":"+e.computed,
		"named", named)
}

// digestEnd is how many characters of each end of a digest the sentence shows.
const digestEnd = 8

// digestCut is what the sentence shows of a digest: its first eight
// characters, three full stops and its last eight, in lower case. Both texts
// it is given are whole digests of 64, 96 or 128 characters.
func digestCut(digest string) string {
	digest = strings.ToLower(digest)
	return digest[:digestEnd] + "..." + digest[len(digest)-digestEnd:]
}

// chartDigestMessage is the sentence of rule CHART_DIGEST: the first eight
// and the last eight characters of the archive's digest and of the first
// usable named digest, in the algorithm of that digest, and how many usable
// digests ReARM names. When the two cuts are equal the named digest differs
// between these ends, and the sentence says so instead of showing the same
// text twice; the choice decides only the wording.
func chartDigestMessage(e *digestMismatchError) string {
	computed, named := digestCut(e.computed), digestCut(e.named[0].Hex())
	namedText := e.algorithm + " " + named
	if named == computed {
		namedText = "a " + e.algorithm + " that differs between these ends"
	}
	return fmt.Sprintf("refused by rearm-cd before install, rule CHART_DIGEST."+
		" The chart archive that was pulled has %s %s."+
		" ReARM names %s for it (first of %d usable)."+
		" The deployment is left as it runs and nothing of this archive was installed."+
		" Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again.",
		e.algorithm, computed, namedText, len(e.named))
}
