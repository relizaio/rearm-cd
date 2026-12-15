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

// TPF-343 child 1, mutation round: the comparison looks at a LIST of digests
// (an entry names up to sixteen). A test with one or two digests pins the loops
// only up to two, so every table here runs N = 1 to 6, 10 and 16 digests and
// lets exactly one entry k, for every k, be the one that differs. The digests
// are computed with the standard library over real chart archives made with
// archive/tar and compress/gzip.

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
)

var positionSizes = []int{1, 2, 3, 4, 5, 6, 10, 16}

// stdDigest is the digest of the bytes in lower-case hexadecimal, computed
// with the standard library.
func stdDigest(algorithm string, data []byte) string {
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

// notTheDigest is a digest of the algorithm that is not the digest of the
// archive: the digest of another archive, as a registry that serves another
// chart would leave.
func notTheDigest(algorithm string, i int) string {
	return stdDigest(algorithm, goodArchive(nil, fmt.Sprintf("other%d", i)))
}

var positionAlgorithms = []string{"sha256", "sha384", "sha512"}

// positionArchive is a chart archive with a non-ASCII chart name, a capital
// and a long template, as a chart of a product may be.
func positionArchive(t *testing.T) []byte {
	t.Helper()
	return buildArchive(t,
		tarEntry{name: "Caf\u00e9-Shop.v2/Chart.yaml", body: "apiVersion: v2\nname: Caf\u00e9-Shop.v2\nversion: 1.2.3+build.5\nappVersion: v1.0.0\n"},
		tarEntry{name: "Caf\u00e9-Shop.v2/templates/"},
		tarEntry{name: "Caf\u00e9-Shop.v2/templates/a.yaml", body: strings.Repeat("kind: ConfigMap\n", 400)},
	)
}

// Every position of N named digests can be the one that matches, in every
// algorithm, in lower and upper case; the others are digests of other charts.
func TestAnyOneOfNNamedDigestsAtAnyPositionMakesTheArchiveMatch(t *testing.T) {
	archive := positionArchive(t)
	for _, n := range positionSizes {
		for k := 1; k <= n; k++ {
			alg := positionAlgorithms[(k-1)%3]
			var pairs []string
			for j := 1; j <= n; j++ {
				a := positionAlgorithms[(j-1)%3]
				v := notTheDigest(a, j)
				if j == k {
					v = stdDigest(a, archive)
					if k%2 == 0 {
						v = strings.ToUpper(v)
					}
				}
				pairs = append(pairs, a, v)
			}
			checked, err := compareArchive(archive, uncheckedDigests(pairs...))
			if err != nil {
				t.Errorf("N=%d, only entry %d is the digest of the archive: %v", n, k, err)
				continue
			}
			if checked.checkedAlgorithm != alg || checked.checkedValue != stdDigest(alg, archive) {
				t.Errorf("N=%d, k=%d: matched %s %s, want %s %s", n, k, checked.checkedAlgorithm, checked.checkedValue, alg, stdDigest(alg, archive))
			}
			if string(checked.checkedBytes) != string(archive) {
				t.Errorf("N=%d, k=%d: the checked bytes are not the archive", n, k)
			}
		}
	}
}

// No entry matches: the refusal is CHART_DIGEST, it names every usable digest
// and shows the digest of the archive in the algorithm of the FIRST of them.
func TestNNamedDigestsThatAllDifferGiveOneRefusalNamingAllOfThem(t *testing.T) {
	archive := positionArchive(t)
	for _, n := range positionSizes {
		for first := 0; first < 3; first++ {
			var pairs []string
			for j := 1; j <= n; j++ {
				a := positionAlgorithms[(first+j-1)%3]
				pairs = append(pairs, a, notTheDigest(a, j))
			}
			_, err := compareArchive(archive, uncheckedDigests(pairs...))
			var mismatch *digestMismatchError
			if !errors.As(err, &mismatch) || RuleOfRefusal(err) != RuleChartDigest {
				t.Errorf("N=%d: %v", n, err)
				continue
			}
			alg := positionAlgorithms[first]
			if mismatch.algorithm != alg || mismatch.computed != stdDigest(alg, archive) {
				t.Errorf("N=%d first=%s: shows %s %s", n, alg, mismatch.algorithm, mismatch.computed)
			}
			if len(mismatch.named) != n {
				t.Errorf("N=%d: %d digests named", n, len(mismatch.named))
				continue
			}
			for j, d := range mismatch.named {
				if d.Algorithm() != pairs[2*j] || d.Hex() != pairs[2*j+1] {
					t.Errorf("N=%d: named[%d] is %s %s", n, j, d.Algorithm(), d.Hex())
				}
			}
		}
	}
}

// unusableShapes are digests of an entry that cannot be compared: the weak
// algorithms and the strong ones with a wrong length.
func unusableShape(j int) (string, string) {
	switch j % 6 {
	case 0:
		return "md5", strings.Repeat("a", 32)
	case 1:
		return "sha1", strings.Repeat("b", 40)
	case 2:
		return "sha256", strings.Repeat("c", 63)
	case 3:
		return "sha256", strings.Repeat("d", 65)
	case 4:
		return "sha384", strings.Repeat("e", 95)
	}
	return "sha512", strings.Repeat("f", 127)
}

// Only entry k is usable. It is the only digest that is compared: when it is
// right the archive matches, when it is wrong the refusal names it alone and
// shows the archive's digest in ITS algorithm, wherever it stands.
func TestOnlyTheUsableOneOfNNamedDigestsIsComparedAtAnyPosition(t *testing.T) {
	archive := positionArchive(t)
	for _, n := range positionSizes {
		for k := 1; k <= n; k++ {
			for _, right := range []bool{true, false} {
				alg := positionAlgorithms[(k-1)%3]
				var pairs []string
				for j := 1; j <= n; j++ {
					if j != k {
						a, v := unusableShape(j)
						pairs = append(pairs, a, v)
						continue
					}
					v := notTheDigest(alg, j)
					if right {
						v = stdDigest(alg, archive)
					}
					pairs = append(pairs, alg, v)
				}
				ds := uncheckedDigests(pairs...)
				if got := usableDigests(ds); len(got) != 1 || got[0].Algorithm() != alg || got[0].Hex() != pairs[2*(k-1)+1] {
					t.Errorf("N=%d k=%d: the usable digests are %v", n, k, got)
				}
				if reason, none := noUsableDigestReason(ds); none {
					t.Errorf("N=%d k=%d: no usable digest, reason %q", n, k, reason)
				}
				checked, err := compareArchive(archive, ds)
				if right {
					if err != nil || checked.checkedAlgorithm != alg {
						t.Errorf("N=%d k=%d right: %v %s", n, k, err, checked.checkedAlgorithm)
					}
					continue
				}
				var mismatch *digestMismatchError
				if !errors.As(err, &mismatch) || len(mismatch.named) != 1 || mismatch.algorithm != alg ||
					mismatch.computed != stdDigest(alg, archive) || mismatch.named[0].Hex() != pairs[2*(k-1)+1] {
					t.Errorf("N=%d k=%d wrong: %v", n, k, err)
				}
			}
		}
	}
}

// No entry is usable: CHART_NO_DIGEST, and the reason is "wrong length" when
// ANY entry has a strong algorithm of the wrong length, at any position.
func TestNNamedDigestsOfWhichNoneIsUsableGiveTheReasonOfTheWholeList(t *testing.T) {
	archive := positionArchive(t)
	for _, n := range positionSizes {
		// Only weak ones: md5 and sha1.
		var weak []string
		for j := 1; j <= n; j++ {
			if j%2 == 0 {
				weak = append(weak, "sha1", strings.Repeat("1", 40))
			} else {
				weak = append(weak, "md5", strings.Repeat("2", 32))
			}
		}
		ds := uncheckedDigests(weak...)
		if reason, none := noUsableDigestReason(ds); !none || reason != reasonWeakOnly {
			t.Errorf("N=%d weak only: %q %v", n, reason, none)
		}
		if _, err := compareArchive(archive, ds); RuleOfRefusal(err) != RuleChartNoDigest {
			t.Errorf("N=%d weak only: %v", n, err)
		}
		// One strong digest of the wrong length at position k, weak ones elsewhere.
		for k := 1; k <= n; k++ {
			pairs := append([]string(nil), weak...)
			pairs[2*(k-1)], pairs[2*(k-1)+1] = positionAlgorithms[(k-1)%3], strings.Repeat("3", 10+k)
			ds := uncheckedDigests(pairs...)
			if reason, none := noUsableDigestReason(ds); !none || reason != reasonWrongLength {
				t.Errorf("N=%d k=%d: %q %v", n, k, reason, none)
			}
			if usable := usableDigests(ds); len(usable) != 0 {
				t.Errorf("N=%d k=%d: usable %v", n, k, usable)
			}
		}
	}
	if reason, none := noUsableDigestReason(Digests{}); !none || reason != reasonNoneNamed {
		t.Errorf("none named: %q %v", reason, none)
	}
	// A digest of no algorithm and no characters is no usable digest.
	if usableDigest(Digest{}) {
		t.Error("the empty digest is usable")
	}
}

// The export's hashes become the digests of the entry: every one that passes
// the rule, in order, at most sixteen; one that does not pass is left out, and
// it does not count towards the sixteen.
func TestEveryPositionOfTheHashesOfAnEntryIsKeptInOrderUpToSixteen(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 6, 10, 15, 16, 17, 18, 20} {
		var algs, vals []string
		for j := 1; j <= n; j++ {
			a := []string{"SHA-256", "sha-384", "SHA-512"}[(j-1)%3]
			algs = append(algs, a)
			vals = append(vals, notTheDigest(positionAlgorithms[(j-1)%3], j))
		}
		keep := min(n, 16)
		ds, err := parseDigests(algs, vals)
		if err != nil || ds.Len() != keep {
			t.Fatalf("N=%d: %d digests, %v", n, ds.Len(), err)
		}
		for j, d := range ds.All() {
			if d.Algorithm() != positionAlgorithms[j%3] || d.Hex() != vals[j] {
				t.Errorf("N=%d: digest %d is %s %s", n, j+1, d.Algorithm(), d.Hex())
			}
		}
		// One that does not pass, at every position k.
		for k := 1; k <= n; k++ {
			bad := append([]string(nil), vals...)
			bad[k-1] = bad[k-1][:len(bad[k-1])-1] + "g"
			got, err := parseDigests(algs, bad)
			if k == 1 {
				if err == nil || RuleOfRefusal(err) != RuleDigest || got.Len() != 0 {
					t.Errorf("N=%d: the first hash does not pass: %v %d", n, err, got.Len())
				}
				continue
			}
			if err != nil {
				t.Errorf("N=%d k=%d: %v", n, k, err)
				continue
			}
			var want []string
			for j := 1; j <= n && len(want) < 16; j++ {
				if j != k {
					want = append(want, vals[j-1])
				}
			}
			if got.Len() != len(want) {
				t.Errorf("N=%d k=%d: %d kept, want %d", n, k, got.Len(), len(want))
				continue
			}
			for j, d := range got.All() {
				if d.Hex() != want[j] {
					t.Errorf("N=%d k=%d: kept[%d] is %s", n, k, j, d.Hex())
				}
			}
		}
	}
}

// The whole value is compared: the digest of the archive with one character
// changed, for every character position of the value in every algorithm
// (64, 96 and 128 positions, so the first and the last character, n-1 and n of
// the length), in the case the hub writes it and in capitals, is no match.
// The unchanged value is the control, in lower case, in capitals and with the
// case mixed.
func TestOneCharacterOfTheNamedDigestThatDiffersAtAnyPositionIsNoMatch(t *testing.T) {
	archive := positionArchive(t)
	for _, alg := range positionAlgorithms {
		want := stdDigest(alg, archive)
		for _, spell := range []func(string) string{strings.ToLower, strings.ToUpper} {
			for p := 0; p < len(want); p++ {
				flipped := []byte(want)
				if flipped[p] == '0' {
					flipped[p] = '1'
				} else {
					flipped[p] = '0'
				}
				_, err := compareArchive(archive, uncheckedDigests(alg, spell(string(flipped))))
				var mismatch *digestMismatchError
				if !errors.As(err, &mismatch) {
					t.Fatalf("%s: position %d of %d changed: %v", alg, p+1, len(want), err)
				}
			}
		}
		mixed := []byte(want)
		for i := range mixed {
			if i%2 == 0 {
				mixed[i] = strings.ToUpper(string(mixed[i]))[0]
			}
		}
		for _, v := range []string{want, strings.ToUpper(want), string(mixed)} {
			if _, err := compareArchive(archive, uncheckedDigests(alg, v)); err != nil {
				t.Errorf("%s %s: %v", alg, v, err)
			}
		}
	}
}
