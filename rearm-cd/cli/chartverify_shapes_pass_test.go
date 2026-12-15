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
package cli_test

// TPF-343 child 1, mutation round: the digests of an entry as the hub writes
// them (the algorithm in the export's spelling, capitals, prefixes, padding,
// several hashes), through whole passes over the fixture charts. What
// installs, what is refused by the rule DIGEST at decoding, and what is
// refused with CHART_NO_DIGEST or CHART_DIGEST, with the exact sentence of the
// event, and the lookup key the hub is asked with.

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// cvStd is the digest of the bytes in the algorithm (sha256, sha384, sha512),
// in lower-case hexadecimal, computed with the standard library.
func cvStd(algorithm string, data []byte) string {
	switch algorithm {
	case "sha384":
		s := sha512.Sum384(data)
		return hex.EncodeToString(s[:])
	case "sha512":
		s := sha512.Sum512(data)
		return hex.EncodeToString(s[:])
	}
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// cvDigestEntry is the entry ns-a---shop at 1.2.3 naming the hashes: pairs of
// an algorithm in the export's spelling and a value.
func cvDigestEntry(pairs ...string) cli.TestEntry {
	e := cvEntry("1.2.3", "")
	e.HashAlg, e.Hash = "", ""
	for i := 0; i+1 < len(pairs); i += 2 {
		if i == 0 {
			e.HashAlg, e.Hash = pairs[0], pairs[1]
			continue
		}
		e.MoreHashes = append(e.MoreHashes, [2]string{pairs[i], pairs[i+1]})
	}
	return e
}

// cvMismatchSentence is the sentence of CHART_DIGEST for the pulled first
// fixture, the first usable named digest of the algorithm with the value, and
// the count of usable digests named.
func cvMismatchSentence(algorithm, named string, usable int) string {
	return fmt.Sprintf("refused by rearm-cd before install, rule CHART_DIGEST. The chart archive that was pulled has %s %s. ReARM names %s %s for it (first of %d usable). The deployment is left as it runs and nothing of this archive was installed. Put a release on the plan that was registered with the sha256 of the chart tgz file, or publish the chart again.",
		algorithm, cvEnds(cvStd(algorithm, cvFixtureBytes)), algorithm, cvEnds(named), usable)
}

// cvEnds is what the sentence of CHART_DIGEST shows of a whole digest: the
// first eight characters, three full stops and the last eight, in lower case.
// It builds only the expected text of a test.
func cvEnds(digest string) string {
	digest = strings.ToLower(digest)
	return digest[:8] + "..." + digest[len(digest)-8:]
}

var cvFixtureBytes = func() []byte {
	// A child process of the test binary starts in another directory and
	// never uses the bytes.
	data, _ := os.ReadFile("testdata/shop-1.2.3.tgz")
	return data
}()

var cvOtherBytes = func() []byte {
	// A child process of the test binary starts in another directory and
	// never uses the bytes.
	data, _ := os.ReadFile("testdata/shop-1.2.3-other.tgz")
	return data
}()

// cvInstallsFrom asserts that a pass over the entry pulled once, installed
// once from the pulled chart, and reported nothing.
func cvInstallsFrom(t *testing.T, e cli.TestEntry, lookup string) {
	t.Helper()
	inWorkspace(t)
	p := cvPass(t, cvWorld{export: cli.ExportJSON(e), pull: cvFixtureBytes, values: cvValues})
	if n := pullsIn(p.Commands()); n != 1 {
		t.Errorf("%d pulls", n)
	}
	if ups := upgradesIn(p.Commands()); len(ups) != 1 || !reflect.DeepEqual(ups[0], shopUpgrade) {
		t.Errorf("the upgrades are %v", ups)
	}
	if len(p.Events()) != 0 {
		t.Errorf("events %+v", p.Events())
	}
	if lookup != "" {
		want := cli.CmdOf(cli.RearmCliApp, "devops", "delsecrets", "--deldigest="+lookup, "--namespace=rearm-cd", "--instanceuri=ns-a")
		if !holds(p.Commands(), want) {
			t.Errorf("the hub was not asked with %s: %v", lookup, p.Commands())
		}
	}
	if got := cvArchives(t); !reflect.DeepEqual(got, []string{"shop.tgz"}) || cvRead(t, cvDir+"shop.tgz") != string(cvFixtureBytes) {
		t.Errorf("the archives are %v", got)
	}
	if got := cvRead(t, cvDir+"last_version"); got != "1.2.3\n" {
		t.Errorf("last_version is %q", got)
	}
}

// What the hub writes for a digest: the algorithm as CycloneDX spells it, the
// value in lower or upper case, and the lookup key as it stands.
func TestADigestInTheSpellingOfTheHubIsComparedWithTheArchiveItsAlgorithmNames(t *testing.T) {
	for _, c := range []struct{ name, alg, value string }{
		{"SHA-256 lower", "SHA-256", cvStd("sha256", cvFixtureBytes)},
		{"SHA-256 upper", "SHA-256", strings.ToUpper(cvStd("sha256", cvFixtureBytes))},
		{"sha256 without a dash", "sha256", cvStd("sha256", cvFixtureBytes)},
		{"Sha-256 mixed", "Sha-256", cvStd("sha256", cvFixtureBytes)},
		{"SHA-384 lower", "SHA-384", cvStd("sha384", cvFixtureBytes)},
		{"SHA-384 upper", "SHA-384", strings.ToUpper(cvStd("sha384", cvFixtureBytes))},
		{"SHA-512 lower", "SHA-512", cvStd("sha512", cvFixtureBytes)},
		{"SHA-512 upper", "SHA-512", strings.ToUpper(cvStd("sha512", cvFixtureBytes))},
		{"sha512 mixed case value", "sha512", strings.ToUpper(cvStd("sha512", cvFixtureBytes)[:64]) + cvStd("sha512", cvFixtureBytes)[64:]},
	} {
		t.Run(c.name, func(t *testing.T) {
			alg := strings.ToLower(strings.ReplaceAll(c.alg, "-", ""))
			cvInstallsFrom(t, cvDigestEntry(c.alg, c.value), alg+":"+c.value)
		})
	}
}

// The same spellings, with the value of the OTHER chart: refused with the
// sentence of CHART_DIGEST in the algorithm of the named digest.
func TestAnArchiveThatIsNotTheNamedDigestOfAnySpellingIsRefusedInThatAlgorithm(t *testing.T) {
	for _, c := range []struct{ alg, std string }{{"SHA-256", "sha256"}, {"sha384", "sha384"}, {"SHA-512", "sha512"}} {
		for _, upper := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s upper %v", c.alg, upper), func(t *testing.T) {
				inWorkspace(t)
				named := cvStd(c.std, cvOtherBytes)
				if upper {
					named = strings.ToUpper(named)
				}
				p := cvPass(t, cvWorld{export: cli.ExportJSON(cvDigestEntry(c.alg, named)), pull: cvFixtureBytes, values: cvValues})
				assertRefusedAtThePull(t, p)
				assertOneEvent(t, p, cvMismatchSentence(c.std, named, 1))
				if got := cvArchives(t); len(got) != 0 {
					t.Errorf("the archives are %v", got)
				}
				assertNoWorkDirs(t)
			})
		}
	}
}

// A hash that does not pass the rule DIGEST (a prefix, a line break, a blank,
// a tab, a letter that is no hexadecimal digit, 129 characters) in the first
// place refuses the entry at decoding: no command for it at all.
func TestAFirstHashThatIsNoHexadecimalTextRefusesTheEntryBeforeAnyCommand(t *testing.T) {
	good := cvStd("sha256", cvFixtureBytes)
	sentence := "refused by rearm-cd before any command, rule DIGEST. The value does not pass the rule of that name in the rearm-cd README. The deployment is left as it runs and rearm-cd does nothing for this entry, neither an upgrade nor an uninstall, until the value is corrected on ReARM."
	for name, value := range map[string]string{
		"a sha256: prefix": "sha256:" + good,
		"a line break":     good + "\n",
		"a leading blank":  " " + good,
		"a trailing blank": good + " ",
		"a tab":            good + "\t",
		"a non-hex letter": good[:63] + "g",
		"129 characters":   strings.Repeat("a", 129),
		"a carriage":       good + "\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			inWorkspace(t)
			p := cvPass(t, cvWorld{export: cli.ExportJSON(cvDigestEntry("SHA-256", value)), pull: cvFixtureBytes, values: cvValues})
			if mine := ofTheDeployment(p.Commands()); len(mine) != 0 {
				t.Errorf("commands for the entry: %v", mine)
			}
			events := p.Events()
			if len(events) != 1 || events[0].DeploymentName != "ns-a---shop" || events[0].Namespace != "ns-a" || events[0].Phase != "UNKNOWN" || events[0].Message != sentence {
				t.Errorf("events %+v", events)
			}
			if exists(t, cvDir) {
				t.Error("a directory was made")
			}
		})
	}
}

// A later hash that does not pass is left out and the first is the one: the
// entry is accepted, the hub is asked with the first, and a good later hash
// is compared.
func TestALaterHashThatIsNoHexadecimalTextIsLeftOutAndTheOthersAreKept(t *testing.T) {
	good := cvStd("sha256", cvFixtureBytes)
	wrong := cvStd("sha256", cvOtherBytes)
	for _, bad := range []string{good + "\n", "sha256:" + good, " " + good, good[:63] + "g", ""} {
		t.Run(fmt.Sprintf("%q", bad), func(t *testing.T) {
			cvInstallsFrom(t, cvDigestEntry("SHA-256", wrong, "SHA-256", bad, "SHA-256", good), "sha256:"+wrong)
		})
	}
	t.Run("only a bad later hash after a wrong first", func(t *testing.T) {
		inWorkspace(t)
		p := cvPass(t, cvWorld{export: cli.ExportJSON(cvDigestEntry("SHA-256", wrong, "SHA-256", good+"\n")), pull: cvFixtureBytes, values: cvValues})
		assertRefusedAtThePull(t, p)
		assertOneEvent(t, p, cvMismatchSentence("sha256", wrong, 1))
	})
}

// An entry none of whose hashes can be compared is refused with
// CHART_NO_DIGEST before any command, whatever the position of the hashes of
// each kind; the reason is in the log and the count in the summary.
func TestAnEntryWithoutAUsableDigestIsRefusedBeforeAnyCommandAtAnyPosition(t *testing.T) {
	kinds := [][2]string{
		{"MD5", strings.Repeat("a", 32)},
		{"SHA-1", strings.Repeat("b", 40)},
		{"SHA-256", strings.Repeat("c", 63)},
		{"SHA-256", strings.Repeat("d", 65)},
		{"SHA-384", strings.Repeat("e", 95)},
		{"SHA-512", strings.Repeat("f", 127)},
	}
	reasons := map[int]string{0: "only md5 or sha1", 1: "only md5 or sha1", 2: "wrong length", 3: "wrong length", 4: "wrong length", 5: "wrong length"}
	for _, n := range []int{1, 2, 3, 4, 5, 6} {
		for k := 0; k < len(kinds); k++ {
			// n hashes of kind (k+j) mod 6.
			var pairs []string
			reason := "only md5 or sha1"
			for j := 0; j < n; j++ {
				kind := (k + j) % len(kinds)
				pairs = append(pairs, kinds[kind][0], kinds[kind][1])
				if reasons[kind] == "wrong length" {
					reason = "wrong length"
				}
			}
			t.Run(fmt.Sprintf("n=%d from kind %d", n, k), func(t *testing.T) {
				inWorkspace(t)
				logs := cli.ObserveLog(t)
				p := cvPass(t, cvWorld{export: cli.ExportJSON(cvDigestEntry(pairs...)), pull: cvFixtureBytes, values: cvValues})
				if mine := ofTheDeployment(p.Commands()); len(mine) != 0 {
					t.Errorf("commands for the entry: %v", mine)
				}
				assertOneEvent(t, p, cvNoDigestSentence)
				if exists(t, cvDir) {
					t.Error("a directory was made")
				}
				lines := logs.FilterMessage("chart refused").All()
				if len(lines) != 1 || lines[0].Level.String() != "warn" ||
					!reflect.DeepEqual(lines[0].ContextMap(), map[string]any{"key": "ns-a---shop", "namespace": "ns-a", "rule": "CHART_NO_DIGEST", "reason": reason}) {
					t.Errorf("the lines are %v", lines)
				}
				sum := logs.FilterMessage("export checked").All()
				if len(sum) != 1 || sum[0].ContextMap()["withoutDigest"] != int64(1) || sum[0].ContextMap()["digestMismatch"] != int64(0) {
					t.Errorf("the summary is %v", sum)
				}
			})
		}
	}
}

// Up to sixteen hashes of an entry are kept, in order, and the hub is asked
// with the first. Only entry k is the digest of the chart; N and k as the
// position tables of the unit tests. With 17 hashes the 17th is not kept.
func TestAnyOneOfNHashesOfAnEntryAtAnyPositionLetsThePassInstall(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 6, 10, 16, 17} {
		for k := 1; k <= n; k++ {
			var pairs []string
			for j := 1; j <= n; j++ {
				alg := []string{"SHA-256", "SHA-384", "SHA-512"}[(j-1)%3]
				value := cvStd(strings.ToLower(strings.ReplaceAll(alg, "-", "")), cvOtherBytes)
				if j == k {
					value = cvStd(strings.ToLower(strings.ReplaceAll(alg, "-", "")), cvFixtureBytes)
				}
				pairs = append(pairs, alg, value)
			}
			t.Run(fmt.Sprintf("n=%d k=%d", n, k), func(t *testing.T) {
				if k == 17 {
					inWorkspace(t)
					p := cvPass(t, cvWorld{export: cli.ExportJSON(cvDigestEntry(pairs...)), pull: cvFixtureBytes, values: cvValues})
					assertRefusedAtThePull(t, p)
					assertOneEvent(t, p, cvMismatchSentence("sha256", pairs[1], 16))
					return
				}
				cvInstallsFrom(t, cvDigestEntry(pairs...), "sha256:"+pairs[1])
			})
		}
	}
}

// In an Argo mode a chart without a usable digest is not handed to Argo CD
// either: no command for the entry, the application of the last install as it
// was.
func TestInAnArgoModeAChartWithoutADigestWritesNoApplicationAndRunsNoCommand(t *testing.T) {
	inWorkspace(t)
	cli.WithArgo(t)
	cvInstalled(t, "shop.tgz", cvFixture(t, cvFirst), "1.2.3")
	cvPut(t, cvDir+"argo-app.yaml", []byte("the application of the last install\n"))
	p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", "")), pull: cvFixtureBytes, values: cvChangedValues, released: true})
	if mine := ofTheDeployment(p.Commands()); len(mine) != 0 {
		t.Errorf("commands for the entry: %v", mine)
	}
	assertOneEvent(t, p, cvNoDigestSentence)
	if cvRead(t, cvDir+"argo-app.yaml") != "the application of the last install\n" {
		t.Error("the application was written")
	}
}

// The same refusal is reported on every pass, with the same bytes, and the
// pass has no error: an obsolete directory is cleaned up in each of them.
func TestAChartWithoutADigestIsReportedOnEveryPassWithTheSameSentence(t *testing.T) {
	inWorkspace(t)
	cvRefusedWithoutDigest(t)
	for pass := 1; pass <= 3; pass++ {
		withObsolete(t)
		p := cvPass(t, cvWorld{export: cli.ExportJSON(cvEntry("1.2.3", "")), pull: cvFixtureBytes, values: cvChangedValues, released: true})
		assertOneEvent(t, p, cvNoDigestSentence)
		assertObsoleteRemoved(t, p)
		if !exists(t, cvDir+"shop.tgz") || !exists(t, cvDir+"recorded-deployed-data.json") {
			t.Errorf("pass %d: the directory of the refused chart was cleaned up", pass)
		}
	}
}
