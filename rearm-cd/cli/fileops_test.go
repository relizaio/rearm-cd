package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// writeVersion writes last_version as the download does (TPF-343: the chart
// step writes it after the swap).
func writeVersion(t *testing.T, dir, version string) {
	t.Helper()
	d, err := openDeployment(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := writeLastVersion(d, version); err != nil {
		t.Fatal(err)
	}
}

func TestLastVersionIsWrittenAndReadAsBefore(t *testing.T) {
	r := record(t, nil)
	dir := t.TempDir() + "/"
	rd := goldenDeployment()
	writeVersion(t, dir, rd.ArtVersion.String())
	if got := readFile(t, dir+LastVersionFile); got != "1.2.3\n" {
		t.Fatalf("written %q", got)
	}
	if got := GetLastHelmVersion(dir); got != "1.2.3" {
		t.Fatalf("read %q", got)
	}
	if got := GetLastHelmVersion(t.TempDir() + "/"); got != "none" {
		t.Fatalf("no file read %q", got)
	}
	// The form the previous version of the agent wrote.
	old := t.TempDir() + "/"
	writeFile(t, old+LastVersionFile, "1.2.3\n")
	if got := GetLastHelmVersion(old); got != "1.2.3" {
		t.Fatalf("old file read %q", got)
	}
	// A content that does not pass VERSION reads as none: every shape does.
	forShapes(t, func(t *testing.T, s string) {
		writeVersion(t, dir, s)
		if got := GetLastHelmVersion(dir); got != "none" {
			t.Fatalf("read %q", got)
		}
	})
	assertCommands(t, r)
}

func TestPreviousValuesAreCopiedOrMarkedMissing(t *testing.T) {
	dir := t.TempDir() + "/"
	writeFile(t, dir+ValuesDiff, "a: 1\n")
	if err := ResolvePreviousDiffFile(dir); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dir+ValuesDiffPrev); got != "a: 1\n" {
		t.Fatalf("copied %q", got)
	}
	os.Remove(dir + ValuesDiff)
	if err := ResolvePreviousDiffFile(dir); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dir+ValuesDiffPrev); got != "no prev values file present yet\n" {
		t.Fatalf("marked %q", got)
	}
	if err := copyPrevValuesAt(dir+ValuesDiffPrev, dir+"missing/"+ValuesDiffPrev); err == nil {
		t.Fatal("a destination in a missing directory must be an error")
	}
}

func TestChartFilesAreRemovedButNeverAboveTheDirectory(t *testing.T) {
	base := t.TempDir()
	dir := base + "/workspace/ns-a---shop/"
	writeFile(t, dir+"shop/Chart.yaml", "name: shop\n")
	writeFile(t, dir+"shop-1.2.3.tgz", "x")
	writeFile(t, dir+"other-1.0.0.tgz", "x")
	writeFile(t, dir+LastVersionFile, "1.2.3\n")
	writeFile(t, base+"/workspace/marker", "x")

	logs := observeLog(t)
	for _, chart := range []string{".", ".."} {
		removeChartFiles(dir, chart)
		for _, f := range []string{dir + "shop/Chart.yaml", dir + "shop-1.2.3.tgz", dir + "other-1.0.0.tgz", dir + LastVersionFile, base + "/workspace/marker"} {
			if !exists(f) {
				t.Fatalf("chart part %q removed %s", chart, f)
			}
		}
	}
	if len(logs.FilterLevelExact(zapcore.ErrorLevel).All()) != 2 {
		t.Fatalf("expected an error per refused chart part, got %v", logs.All())
	}

	cleanupHelmChart(dir, uncheckedAddress(goldenChartUri).Part())
	if exists(dir + "shop") {
		t.Fatal("the chart directory is still there")
	}
	// The archives are replaced by the download, not removed with the chart.
	for _, f := range []string{dir + "shop-1.2.3.tgz", dir + "other-1.0.0.tgz", dir + LastVersionFile, base + "/workspace/marker"} {
		if !exists(f) {
			t.Fatalf("%s was removed", f)
		}
	}
}

func TestChartArchivesAreFoundWithoutReadingAPattern(t *testing.T) {
	dir := t.TempDir() + "/"
	for _, n := range []string{"b.tgz", "a.tgz", ".hidden.tgz", "c.txt"} {
		writeFile(t, dir+n, "x")
	}
	if got := chartArchives(dir); !reflect.DeepEqual(got, []string{dir + "a.tgz", dir + "b.tgz"}) {
		t.Fatalf("archives %q", got)
	}
	odd := t.TempDir() + "/ns*[a]---shop/"
	writeFile(t, odd+"shop-1.tgz", "x")
	writeFile(t, filepath.Dir(filepath.Dir(odd))+"/nsa---shop/other.tgz", "x")
	if got := chartArchives(odd); !reflect.DeepEqual(got, []string{odd + "shop-1.tgz"}) {
		t.Fatalf("archives %q", got)
	}
}

func TestChartDigestsAreTheSha256OfEachArchive(t *testing.T) {
	sum := func(s string) string {
		h := sha256.Sum256([]byte(s))
		return hex.EncodeToString(h[:])
	}
	dir := t.TempDir() + "/"
	if got := chartDigests(dir); got != "" {
		t.Fatalf("no archive: %q", got)
	}
	writeFile(t, dir+"b.tgz", "bbb")
	if got := chartDigests(dir); got != sum("bbb") {
		t.Fatalf("one archive: %q", got)
	}
	writeFile(t, dir+"a.tgz", "aaa")
	if got := chartDigests(dir); got != sum("aaa")+sum("bbb") {
		t.Fatalf("two archives: %q", got)
	}
}

func TestChartAppVersionIsSetLikeSedWithoutItsSurprises(t *testing.T) {
	r := record(t, nil)
	dir := t.TempDir() + "/"
	rd := goldenDeployment()
	chartFile := dir + goldenChart + "/Chart.yaml"
	set := func(t *testing.T, content, version string) (string, error) {
		t.Helper()
		writeFile(t, chartFile, content)
		rd.AppVersion = uncheckedAppVersion(version)
		err := SetHelmChartAppVersion(dir, rd)
		return readFile(t, chartFile), err
	}
	// The line is the version as a double-quoted text: the
	// shapes, a slash, an ampersand and a backslash, written out.
	quoted := map[string]string{
		"2.0.1": `"2.0.1"`, "a b": `"a b"`, "a'b": `"a'b"`, `a"b`: `"a\"b"`, "a;b": `"a;b"`, "$x": `"$x"`, "-x": `"-x"`,
		"a/b": `"a/b"`, "a&b": `"a&b"`, `a\b`: `"a\\b"`,
	}
	if len(quoted) != len(shapes)+4 {
		t.Fatalf("the table misses a shape: %d rows", len(quoted))
	}
	for v, line := range quoted {
		got, err := set(t, "name: shop\nappVersion: 0.0.1\nversion: 1.0.0\n", v)
		if err != nil || got != "name: shop\nappVersion: "+line+"\nversion: 1.0.0\n" {
			t.Fatalf("%q: %v %q", v, err, got)
		}
		got, err = set(t, "name: shop\r\nappVersion: 0.0.1\r\nversion: 1.0.0\r\n", v)
		if err != nil || got != "name: shop\r\nappVersion: "+line+"\nversion: 1.0.0\r\n" {
			t.Fatalf("%q with carriage returns: %v %q", v, err, got)
		}
	}
	without := "name: shop\nversion: 1.0.0\n"
	if got, err := set(t, without, "2.0.1"); err != nil || got != without {
		t.Fatalf("no appVersion line: %v %q", err, got)
	}
	before := "name: shop\nappVersion: 0.0.1\n"
	if got, err := set(t, before, "2.0.1\nkind: x"); err == nil || got != before {
		t.Fatalf("a line break must be refused: %v %q", err, got)
	}
	os.RemoveAll(dir + goldenChart)
	rd.AppVersion = uncheckedAppVersion("2.0.1")
	if err := SetHelmChartAppVersion(dir, rd); err == nil {
		t.Fatal("no file must be an error")
	}
	writeFile(t, chartFile, before)
	SetHelmChartAppVersion(dir, rd)
	entries, _ := os.ReadDir(dir + goldenChart)
	if len(entries) != 1 {
		t.Fatalf("a temporary file was left: %v", entries)
	}
	assertCommands(t, r)
}

func TestTextHelpersCountAndPickLines(t *testing.T) {
	for in, want := range map[string]int{"": 0, "a": 0, "a\n": 1, "a\nb\n": 2} {
		if got := countLines(in); got != want {
			t.Fatalf("countLines(%q) = %d", in, got)
		}
	}
	listing := "ns1 argocd-initial-admin-secret Opaque\nkube-system other Opaque\nns2 argocd-initial-admin-secret Opaque\n"
	held := linesHolding(listing, "argocd-initial-admin-secret")
	if len(held) != 2 || !strings.HasPrefix(held[0], "ns1") || !strings.HasPrefix(held[1], "ns2") {
		t.Fatalf("lines %q", held)
	}
	if got := firstFieldsJoined(held); got != "ns1ns2" {
		t.Fatalf("first fields %q", got)
	}
}

func TestBase64HelpersMatchTheUtility(t *testing.T) {
	if got := encodeBase64([]byte("PEM\n")); got != "UEVNCg==" {
		t.Fatalf("encoded %q", got)
	}
	if got := decodeBase64Text("UEVNCg==\n"); got != "PEM\n" {
		t.Fatalf("decoded %q", got)
	}
	if got := decodeBase64Text("not base64!"); got != "" {
		t.Fatalf("decoded %q", got)
	}
}
