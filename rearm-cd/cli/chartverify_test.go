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

// TPF-343 child 1, the tests of the design in the package: the digest of a
// chart archive, the comparison, the stored archive, the download and the
// refusal. Expected values are written out: the digests of "abc" and of the
// empty input are the published test vectors, and the digests of the two
// fixture charts of testdata/ are what sha256sum printed for them.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	firstFixture = "shop-1.2.3.tgz"
	otherFixture = "shop-1.2.3-other.tgz"
	// What sha256sum prints for the two fixture charts.
	firstSha256 = "de7066b94a3dfa104329ecfc8b35508bdb92424e0e964cee61fab7b67bdc12e9"
	otherSha256 = "3030fc60cb2c69a36df7a9fd0875218ba1362770eb173a4ae64894d4482238f0"
	// The published test vectors.
	abcSha256   = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	abcSha384   = "cb00753f45a35e8bb5a03d699ac65007272c32ab0eded1631a8b605a43ff5bed8086072ba1e7cc2358baeca134c825a7"
	abcSha512   = "ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f"
	emptySha256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	// The files of the fixture charts.
	fixtureChartYaml = "apiVersion: v2\nname: shop\nversion: 1.2.3\nappVersion: 1.0.0\n"
	fixtureValues    = "replicaCount: 1\n"
	firstTemplate    = "kind: ConfigMap\nmetadata:\n  name: shop-a\n"
	otherTemplate    = "kind: ConfigMap\nmetadata:\n  name: shop-b\n"
)

// fixtureChart is the chart directory the first fixture unpacks to.
var fixtureChart = map[string]string{
	"shop":                          "dir",
	"shop/Chart.yaml":               fixtureChartYaml,
	"shop/values.yaml":              fixtureValues,
	"shop/templates":                "dir",
	"shop/templates/configmap.yaml": firstTemplate,
}

// fixtureDeployment is the golden deployment at a version, naming the digests
// given as pairs of algorithm and value.
func fixtureDeployment(version string, pairs ...string) *RearmDeployment {
	rd := goldenDeployment()
	rd.ArtVersion = uncheckedVersion(version)
	rd.Digests = uncheckedDigests(pairs...)
	rd.ArtHash = Digest{}
	if all := rd.Digests.All(); len(all) > 0 {
		rd.ArtHash = all[0]
	}
	return rd
}

// chartStep runs the chart step of the golden deployment directory.
func chartStep(rd *RearmDeployment) (ChartOutcome, error) {
	return ensureChart(goldenDir, rd, &RegistryCredentials{Type: "NOCREDS"}, GetHelmRepoInfoFromDeployment(rd))
}

// pullLeaving is an F whose helm pull leaves the bytes in its destination (or
// fails when they are nil); before it does, check runs. Other commands work.
func pullLeaving(t *testing.T, data []byte, check func()) *recorder {
	t.Helper()
	return record(t, func(c command, n int) (runResult, error) {
		if c.program != HelmApp || len(c.args) == 0 || c.args[0] != "pull" {
			return runResult{}, nil
		}
		if check != nil {
			check()
		}
		if data == nil {
			return failWith("", "the registry is down")
		}
		for _, a := range c.args {
			if dest, ok := strings.CutPrefix(a, "--destination="); ok {
				putBytes(t, dest+"/shop-1.2.3.tgz", data)
			}
		}
		return runResult{}, nil
	})
}

func putBytes(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

// treeBelow is every entry below dir: a file by its content, a directory as
// dir, a link as link.
func treeBelow(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		switch {
		case rel == ".":
		case e.Type()&fs.ModeSymlink != 0:
			out[rel] = "link"
		case e.IsDir():
			out[rel] = "dir"
		default:
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[rel] = string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// chartTree is the tree of the chart directory of the golden deployment, with
// the chart part in front.
func chartTree(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{"shop": "dir"}
	for k, v := range treeBelow(t, goldenDir+"shop") {
		out["shop/"+k] = v
	}
	return out
}

func archivesOf(t *testing.T) []string {
	t.Helper()
	d, err := openDeployment(goldenDir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	return d.archiveNames()
}

func assertNoWorkDirectories(t *testing.T) {
	t.Helper()
	for _, name := range []string{".pull", ".unpack"} {
		if _, err := os.Lstat(goldenDir + name); err == nil {
			t.Errorf("%s is still there", name)
		}
	}
}

func inGoldenDirectory(t *testing.T) {
	t.Helper()
	withAgentState(t)
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(goldenDir, 0700); err != nil {
		t.Fatal(err)
	}
}

// T-4000
func TestTheDigestOfTheArchiveIsComputedWithTheNamedAlgorithm(t *testing.T) {
	for _, c := range []struct{ algorithm, input, want string }{
		{"sha256", "abc", abcSha256},
		{"sha384", "abc", abcSha384},
		{"sha512", "abc", abcSha512},
		{"sha256", "", emptySha256},
	} {
		if got := digestOf(c.algorithm, []byte(c.input)); got != c.want {
			t.Errorf("%s of %q: %s, want %s", c.algorithm, c.input, got, c.want)
		}
	}
}

// T-4001
func TestOnlySha256Sha384AndSha512OfTheirExactLengthAreUsable(t *testing.T) {
	for _, c := range []struct {
		algorithm string
		length    int
		usable    bool
	}{
		{"sha256", 64, true}, {"sha256", 63, false}, {"sha256", 65, false},
		{"sha384", 96, true}, {"sha384", 95, false},
		{"sha512", 128, true}, {"sha512", 127, false},
		{"md5", 32, false}, {"sha1", 40, false},
	} {
		if got := usableDigest(uncheckedDigest(c.algorithm, strings.Repeat("a", c.length))); got != c.usable {
			t.Errorf("%s with %d characters: usable %v, want %v", c.algorithm, c.length, got, c.usable)
		}
	}
	// The export spells the algorithm SHA-256.
	d, err := parseDigest("SHA-256", strings.Repeat("a", 64))
	if err != nil || !usableDigest(d) {
		t.Errorf("SHA-256 as the export spells it: %v %v", usableDigest(d), err)
	}
	for _, weak := range [][2]string{{"MD5", strings.Repeat("a", 32)}, {"SHA-1", strings.Repeat("a", 40)}} {
		d, err := parseDigest(weak[0], weak[1])
		if err != nil || usableDigest(d) {
			t.Errorf("%s is usable or not read: %v", weak[0], err)
		}
	}
}

// T-4002
func TestTheArchiveMatchesWhenAtLeastOneNamedDigestIsItsDigest(t *testing.T) {
	wrong := strings.Repeat("0", 64)
	abc := []byte("abc")
	for name, ds := range map[string]Digests{
		"the sha256 in capitals":            uncheckedDigests("sha256", strings.ToUpper(abcSha256)),
		"a wrong sha256 and a right one":    uncheckedDigests("sha256", wrong, "sha256", abcSha256),
		"a wrong sha256 and a right sha512": uncheckedDigests("sha256", wrong, "sha512", abcSha512),
	} {
		if _, err := compareArchive(abc, ds); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := compareArchive(abc, uncheckedDigests("sha256", wrong))
	if !errors.Is(err, refused(RuleChartDigest)) && RuleOfRefusal(err) != RuleChartDigest {
		t.Errorf("the refusal does not name CHART_DIGEST: %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "CHART_DIGEST") || !strings.Contains(err.Error(), abcSha256) {
		t.Errorf("the refusal does not carry the computed digest in full: %v", err)
	}
	// A digest of another algorithm is not compared with the sha256 value.
	if _, err := compareArchive(abc, uncheckedDigests("sha512", abcSha256+abcSha256)); err == nil {
		t.Error("a sha512 digest matched the sha256 value twice over")
	}
}

// T-4003
func TestAStoredArchiveThatMatchesIsUnpackedWithoutAnyCommandAndKeepsItsName(t *testing.T) {
	inGoldenDirectory(t)
	putBytes(t, goldenDir+"shop-1.2.3.tgz", fixtureArchive(t, firstFixture))
	writeFile(t, goldenDir+LastVersionFile, "1.2.3\n")
	r := record(t, func(c command, n int) (runResult, error) {
		if c.program == HelmApp {
			return failWith("", "the registry is down")
		}
		return runResult{}, nil
	})
	outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
	if err != nil || outcome != ChartUnchanged {
		t.Fatalf("%v %v", outcome, err)
	}
	assertCommands(t, r)
	if got := chartTree(t); !reflect.DeepEqual(got, fixtureChart) {
		t.Errorf("the chart directory holds %v", got)
	}
	if got := archivesOf(t); !reflect.DeepEqual(got, []string{"shop-1.2.3.tgz"}) {
		t.Errorf("the archives are %v", got)
	}
}

// T-4004
func TestAChangedChartDirectoryIsNotUsedByANewProcess(t *testing.T) {
	inGoldenDirectory(t)
	putBytes(t, goldenDir+"shop-1.2.3.tgz", fixtureArchive(t, firstFixture))
	writeFile(t, goldenDir+LastVersionFile, "1.2.3\n")
	writeFile(t, goldenDir+"shop/Chart.yaml", fixtureChartYaml)
	writeFile(t, goldenDir+"shop/values.yaml", fixtureValues)
	writeFile(t, goldenDir+"shop/templates/configmap.yaml", "kind: Secret\n")
	writeFile(t, goldenDir+"shop/templates/added.yaml", "kind: Pod\n")
	r := record(t, nil)
	outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
	if err != nil || outcome != ChartUnchanged {
		t.Fatalf("%v %v", outcome, err)
	}
	assertCommands(t, r)
	if got := chartTree(t); !reflect.DeepEqual(got, fixtureChart) {
		t.Errorf("the chart directory holds %v", got)
	}
}

// T-4006
func TestAChangedStoredArchiveIsReplacedByAVerifiedOneAndMakesAnInstallDue(t *testing.T) {
	inGoldenDirectory(t)
	putBytes(t, goldenDir+"shop.tgz", fixtureArchive(t, otherFixture))
	writeFile(t, goldenDir+LastVersionFile, "1.2.3\n")
	pullLeaving(t, fixtureArchive(t, firstFixture), nil)
	outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
	if err != nil || outcome != ChartChanged {
		t.Fatalf("%v %v", outcome, err)
	}
	if got := archivesOf(t); !reflect.DeepEqual(got, []string{"shop.tgz"}) {
		t.Fatalf("the archives are %v", got)
	}
	if got := sha256Hex([]byte(readFile(t, goldenDir+"shop.tgz"))); got != firstSha256 {
		t.Errorf("the stored archive has the sha256 %s", got)
	}
	if got := chartTree(t); !reflect.DeepEqual(got, fixtureChart) {
		t.Errorf("the chart directory holds %v", got)
	}
	assertNoWorkDirectories(t)
}

// T-4008
func TestTheChartDirectoryIsComparedWithWhatWasUnpacked(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(t *testing.T)
		equal  bool
	}{
		{"one byte of a file", func(t *testing.T) { writeFile(t, goldenDir+"shop/values.yaml", "replicaCount: 2\n") }, false},
		{"a file removed", func(t *testing.T) { os.Remove(goldenDir + "shop/values.yaml") }, false},
		{"a file added", func(t *testing.T) { writeFile(t, goldenDir+"shop/templates/b.yaml", "x") }, false},
		{"a file replaced by a link to a file with the same content", func(t *testing.T) {
			writeFile(t, goldenDir+"copy.yaml", fixtureValues)
			os.Remove(goldenDir + "shop/values.yaml")
			if err := os.Symlink("../copy.yaml", goldenDir+"shop/values.yaml"); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"the custom values at the top", func(t *testing.T) { writeFile(t, goldenDir+"shop/"+CustomValuesFile, "a: 1\n") }, true},
		{"the custom values one level down", func(t *testing.T) { writeFile(t, goldenDir+"shop/templates/"+CustomValuesFile, "a: 1\n") }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			inGoldenDirectory(t)
			putBytes(t, goldenDir+"shop.tgz", fixtureArchive(t, firstFixture))
			d, err := openDeployment(goldenDir)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			archive, err := compareArchive(fixtureArchive(t, firstFixture), uncheckedDigests("sha256", firstSha256))
			if err != nil {
				t.Fatal(err)
			}
			if err := d.ensureChartDirectory(archive, "shop"); err != nil {
				t.Fatal(err)
			}
			s, ok := d.chartStateOf("shop")
			if !ok || !d.chartDirectoryMatches("shop", s.manifest) {
				t.Fatal("the unpacked chart does not match what was unpacked")
			}
			c.change(t)
			if got := d.chartDirectoryMatches("shop", s.manifest); got != c.equal {
				t.Errorf("equal %v, want %v", got, c.equal)
			}
		})
	}
}

// versionChange is the deployment directory of a version change: last_version
// 1.2.2, the stored archive shop-1.2.2.tgz with the nine bytes old-chart, and
// a chart directory.
func versionChange(t *testing.T) {
	t.Helper()
	inGoldenDirectory(t)
	writeFile(t, goldenDir+"shop-1.2.2.tgz", "old-chart")
	writeFile(t, goldenDir+LastVersionFile, "1.2.2\n")
	writeFile(t, goldenDir+"shop/Chart.yaml", "old chart\n")
}

// T-4009
func TestAVersionChangePullsComparesUnpacksBesideStoresAndSwaps(t *testing.T) {
	versionChange(t)
	oldThere := false
	r := pullLeaving(t, fixtureArchive(t, firstFixture), func() {
		oldThere = readFile(t, goldenDir+"shop-1.2.2.tgz") == "old-chart" && readFile(t, goldenDir+"shop/Chart.yaml") == "old chart\n"
	})
	outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
	if err != nil || outcome != ChartChanged {
		t.Fatalf("%v %v", outcome, err)
	}
	assertCommands(t, r, cmdOf(HelmApp, "pull", "--version=1.2.3", "--destination=workspace/ns-a---shop/.pull/pad/out", "--", "oci://registry.example.com/charts/shop"))
	if !oldThere {
		t.Error("the old archive or chart directory was gone at the pull")
	}
	if got := archivesOf(t); !reflect.DeepEqual(got, []string{"shop.tgz"}) {
		t.Errorf("the archives are %v", got)
	}
	if got := readFile(t, goldenDir+LastVersionFile); got != "1.2.3\n" {
		t.Errorf("last_version is %q", got)
	}
	if got := chartTree(t); !reflect.DeepEqual(got, fixtureChart) {
		t.Errorf("the chart directory holds %v", got)
	}
	assertNoWorkDirectories(t)
}

// T-4011
func TestAFailedPullLeavesTheStoredChartInPlace(t *testing.T) {
	versionChange(t)
	pullLeaving(t, nil, nil)
	outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
	if err == nil || outcome == ChartRefused {
		t.Fatalf("%v %v, want a failed download", outcome, err)
	}
	if readFile(t, goldenDir+"shop-1.2.2.tgz") != "old-chart" || readFile(t, goldenDir+"shop/Chart.yaml") != "old chart\n" || readFile(t, goldenDir+LastVersionFile) != "1.2.2\n" {
		t.Error("the stored chart changed")
	}
	assertNoWorkDirectories(t)
}

// T-4015
func TestEveryHashOfAnEntryIsKeptInOrderAndTheFirstIsTheLookupKey(t *testing.T) {
	withAgentState(t)
	e := goldenEntry()
	e.HashAlg, e.Hash = "SHA-256", firstSha256
	e.MoreHashes = [][2]string{{"SHA-384", abcSha384}, {"SHA-512", abcSha512}}
	d, err := DecodeExport(exportJSON(e))
	if err != nil || len(d.Deployments) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	rd := d.Deployments[0]
	var got []string
	for _, x := range rd.Digests.All() {
		got = append(got, x.String())
	}
	want := []string{"sha256:" + firstSha256, "sha384:" + abcSha384, "sha512:" + abcSha512}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the digests are %q", got)
	}
	r := record(t, func(c command, n int) (runResult, error) {
		return runResult{Stdout: `{"deliverableDownloadSecrets":{"type":"NOCREDS"}}`}, nil
	})
	if _, err := GetComponentAuthByDeliverableDigest(rd.ArtHash.String(), rd.Namespace.String()); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, r, cmdOf(RearmCliApp, "devops", "delsecrets", "--deldigest=sha256:"+firstSha256, "--namespace=rearm-cd", "--instanceuri=ns-a"))
}

// T-4016
func TestAnInstallIsDueWhenOtherBytesReplaceTheStoredArchiveOnly(t *testing.T) {
	t.Run("replaced", func(t *testing.T) {
		inGoldenDirectory(t)
		putBytes(t, goldenDir+"shop.tgz", fixtureArchive(t, firstFixture))
		writeFile(t, goldenDir+LastVersionFile, "1.2.3\n")
		pullLeaving(t, fixtureArchive(t, otherFixture), nil)
		outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", otherSha256))
		if err != nil || outcome != ChartChanged {
			t.Fatalf("%v %v", outcome, err)
		}
		if got := sha256Hex([]byte(readFile(t, goldenDir+"shop.tgz"))); got != otherSha256 {
			t.Errorf("the stored archive has the sha256 %s", got)
		}
	})
	t.Run("no stored archive", func(t *testing.T) {
		inGoldenDirectory(t)
		writeFile(t, goldenDir+LastVersionFile, "1.2.3\n")
		pullLeaving(t, fixtureArchive(t, firstFixture), nil)
		outcome, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256))
		if err != nil || outcome != ChartUnchanged {
			t.Fatalf("%v %v", outcome, err)
		}
		if got := archivesOf(t); !reflect.DeepEqual(got, []string{"shop.tgz"}) {
			t.Errorf("the archives are %v", got)
		}
	})
}

// T-4017
func TestTheStreamNamesTheStoredArchiveOnce(t *testing.T) {
	versionChange(t)
	pullLeaving(t, fixtureArchive(t, firstFixture), nil)
	if _, err := chartStep(fixtureDeployment("1.2.3", "sha256", firstSha256)); err != nil {
		t.Fatal(err)
	}
	// Archives in the work directories are not counted.
	putBytes(t, goldenDir+".pull/pad/out/shop-1.2.3.tgz", []byte("x"))
	putBytes(t, goldenDir+".unpack/shop.tgz", []byte("y"))
	if got := getHelmChartDigest(goldenDir); got != "sha256:"+firstSha256 {
		t.Errorf("the stream names %q", got)
	}
}

// T-4020
func TestEachRefusedChartIsOneLogLineWithWhatTheMessageCuts(t *testing.T) {
	withAgentState(t)
	DrainDeployFailures()
	t.Cleanup(func() { DrainDeployFailures() })
	logs := observeLog(t)
	_, err := compareArchive([]byte("abc"), uncheckedDigests("sha256", emptySha256))
	var mismatch *digestMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("%v", err)
	}
	reportChartDigestRefusal(uncheckedName("ns-a---sh\nop"), uncheckedNamespace("ns-a"), mismatch)
	rd := fixtureDeployment("1.2.3")
	if !CheckChartDigest(rd) {
		t.Fatal("an entry without a digest was not refused")
	}
	lines := logs.FilterMessage("chart refused").All()
	if len(lines) != 2 {
		t.Fatalf("the lines are %v", lines)
	}
	first := lines[0].ContextMap()
	if lines[0].Level.String() != "warn" || first["key"] != `ns-a---sh\x0aop` || first["namespace"] != "ns-a" || first["rule"] != "CHART_DIGEST" ||
		first["computed"] != "sha256:"+abcSha256 || !reflect.DeepEqual(first["named"], []any{"sha256:" + emptySha256}) {
		t.Errorf("the first line is %v", first)
	}
	second := lines[1].ContextMap()
	if lines[1].Level.String() != "warn" || second["key"] != "ns-a---shop" || second["rule"] != "CHART_NO_DIGEST" || second["reason"] != "none named" {
		t.Errorf("the second line is %v", second)
	}
}

// T-4021
func TestTheThreeSentencesAreFixedShortAndHoldNoColonOrEqualsSign(t *testing.T) {
	var named []Digest
	for i := 0; i < 16; i++ {
		named = append(named, uncheckedDigest("sha512", strings.Repeat("0", 128)))
	}
	sentences := map[string][2]string{
		"CHART_DIGEST": {chartDigestMessage(&digestMismatchError{algorithm: "sha512", computed: abcSha512, named: named}),
			"refused by rearm-cd before install, rule CHART_DIGEST. The chart archive that was pulled has sha512 ddaf35a1...a54ca49f. ReARM names sha512 00000000...00000000 for it (first of 16 usable). The deployment is left as it runs and nothing of this archive was installed. Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again."},
		"CHART_NO_DIGEST": {refusalMessage([]Rule{RuleChartNoDigest}),
			"refused by rearm-cd before any download, rule CHART_NO_DIGEST. ReARM names no sha256, sha384 or sha512 digest of the right length for this chart, and rearm-cd installs only charts that have one. The deployment is left as it runs, with no upgrade and no values change. It can still be uninstalled. Put a release of this chart on the plan that was registered with the sha256 of the chart tgz file."},
		"CREDENTIAL_HOST": {refusalMessage([]Rule{RuleCredentialHost}),
			"refused by rearm-cd before any download, rule CREDENTIAL_HOST. ReARM names another registry host for the credentials of this chart than the chart address of this entry. No credentials were sent anywhere. The deployment is left as it runs. Correct the chart address of the release."},
	}
	for rule, s := range sentences {
		got, want := s[0], s[1]
		if got != want {
			t.Errorf("%s:\n got %q\nwant %q", rule, got, want)
		}
		if len(got) > 400 || strings.ContainsAny(got, ":=") || strings.Contains(got, "neither an upgrade nor an uninstall") {
			t.Errorf("%s: %d characters, or a colon, an equals sign or the words of TPF-340", rule, len(got))
		}
	}
}
