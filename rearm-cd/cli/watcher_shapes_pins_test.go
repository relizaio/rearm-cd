package cli

// Pins of the watcher's values file and list for texts of real shapes (second
// mutation round): the first round proved that a text reaches the values file
// with texts of one plain shape; an address or an image of a real deployment
// has capitals, a query, a fragment, a port, the scheme http, a digest, a
// registry prefix, escapes, non-ASCII text and line breaks, and a name of the
// list may be one of the names a cluster really has.

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"
)

// shapedTexts are texts the rules allow for the agent's address and for the
// watcher's image. Non-ASCII text is written as an escape.
func shapedTexts() []string {
	return []string{
		"https://Rearm.Example.com/Hub/Path?Token=AbC&x=1#Frag",
		"https://rearm.example.com/api?x=1",
		"https://rearm.example.com/#frag",
		"https://rearm.example.com/?",
		"http://rearm.example.com",
		"https://rearm.example.com:443/",
		"http://10.0.0.1:8080/",
		"https://user:pa55@rearm.example.com:8443/p",
		"http://[::1]:8080/x",
		"https://rearm.example.com/a%2Fb%41?q=%20+c",
		"https://rearm.example.com/a+b=c<d>e&f",
		"https://rearm.example.com/\u00fc/\u00df?x=\u4e2d\u6587",
		"https://rearm.example.com/\u2028\u2029x",
		"https://rearm.example.com/\U0001F600",
		"https://rearm.example.com/\nevil: 1\t# x\r\n",
		"https://rearm.example.com/" + strings.Repeat("p/", 600),
		"oci://registry.example.com:5000/Team/rearm-watcher@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"registry.example.com/library/rearm-watcher:latest",
		"docker.io/library/rearm-watcher:1.0.0",
		"Registry.Example.com/Library/Rearm-Watcher:1.0.0-RC.1+Build.5",
		"rearm-watcher",
		"localhost:5000/rearm-watcher",
		"https://rearm.example.com/a/../b..c/./d", "https://rearm.example.com/a\xffb\xc3", " ", "\n", "\t x \t",
		"a\\b", "C:\\charts\\x", "${X}", "{{ .Values.x }}", "$(id)", "`id`", "'q'", "~", "*", "!x", "a: b", "- a", "# c", "@x", "%x", "&x", "|", ">", "=",
	}
}

// asEncoded is what the encoder makes of a text: bytes that are no text become
// the replacement character.
func asEncoded(s string) string { return string([]rune(s)) }

// Every real-shaped address and image reach the values file as it was given,
// written straight and through the whole pass; a fatal line (an address that
// became empty) is a failure of the test, not the end of it.
func TestEveryRealShapedAddressAndImageReachTheValuesFileAsGiven(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	fatalAsPanic(t)
	r := record(t, nil)
	for i, s := range shapedTexts() {
		want := asEncoded(s)
		os.RemoveAll("workspace")
		watcherImage = s
		if err := writeWatcherValues("ns-a", s); err != nil {
			t.Fatalf("text %d: %v", i, err)
		}
		v := readWatcherValues(t)
		image, _ := v["image"].(map[string]interface{})
		if v["rearmUri"] != want || image["repository"] != want || v["namespace"] != "ns-a" {
			t.Errorf("written straight, text %d (%q): file holds %v", i, s, v)
		}
		os.RemoveAll("workspace")
		r.cluster = newFakeCluster(t)
		t.Setenv("REARM_URI", s)
		if endedTheAgent(func() { InstallWatcher(namespaceSet("ns-a")) }) {
			t.Errorf("through the pass, text %d (%q): the agent ended", i, s)
			continue
		}
		v = readWatcherValues(t)
		image, _ = v["image"].(map[string]interface{})
		if v["rearmUri"] != want || image["repository"] != want || v["namespace"] != "ns-a" {
			t.Errorf("through the pass, text %d (%q): file holds %v", i, s, v)
		}
	}
}

// endedTheAgent says whether f ended the agent (a fatal line, turned into a
// panic by fatalAsPanic).
func endedTheAgent(f func()) (ended bool) {
	defer func() {
		if recover() != nil {
			ended = true
		}
	}()
	f()
	return false
}

// The bytes of the file for texts that the encoder escapes: the signs of
// markup and the line separator are written as escapes, other text as it is.
func TestTheBytesOfTheValuesFileForTextsThatTheEncoderEscapes(t *testing.T) {
	inWatcherWorkspace(t)
	watcherImage = "reg.example.com/a<b>&c:1"
	if err := writeWatcherValues("ns-a", "https://rearm.example.com/?a=1&b=<2>+=\u2028\u00fc"); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"namespace\": \"ns-a\",\n" +
		"  \"rearmUri\": \"https://rearm.example.com/?a=1\\u0026b=\\u003c2\\u003e+=\\u2028\u00fc\",\n" +
		"  \"image\": {\n    \"repository\": \"reg.example.com/a\\u003cb\\u003e\\u0026c:1\"\n  }\n}\n"
	if got := readFile(t, watcherValuesPath); got != want {
		t.Fatalf("values file %q, want %q", got, want)
	}
}

// A list of 260 names (over 1700 characters), one of 63 characters, and the names a cluster really
// has reach the file whole, in order, with the counts of the line.
func TestALongListOfRealNamesReachesTheValuesFileWhole(t *testing.T) {
	inWatcherWorkspace(t)
	names := []string{"kube-system", "kube-public", "kube-node-lease", "default", "argocd", "cert-manager", "a", "1a", "123", strings.Repeat("n", 63)}
	for i := 0; i < 250; i++ {
		names = append(names, fmt.Sprintf("ns-%03d", i))
	}
	withClusterNamespaces(t, names, nil)
	r := record(t, nil)
	logs := observeLog(t)
	InstallWatcher(namespaceSet(names...))
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	if got := readWatcherValues(t)["namespace"]; got != strings.Join(sorted, ",") {
		t.Fatalf("namespace %q, want %q", got, strings.Join(sorted, ","))
	}
	if got := watcherInstalls(r); len(got) != 1 {
		t.Fatalf("installs %v", got)
	}
	assertOneLine(t, logs, "watcher namespaces checked", zapcore.InfoLevel,
		map[string]interface{}{"given": int64(260), "watched": int64(260), "refused": int64(0), "notExisting": int64(0)})
}

// The rules of the list for the names a cluster has, for a lone comma and for
// texts that look like the reserved word.
func TestTheListRulesForRealNamesAndForTextsThatLookLikeTheReservedWord(t *testing.T) {
	long := strings.Repeat("n", 63)
	for _, c := range []struct {
		what    string
		wanted  []string
		cluster []string
		want    []string
		counts  watchCounts
	}{
		{"a lone comma", []string{","}, nil, nil, watchCounts{Given: 1, Refused: 1}},
		{"commas", []string{",", ",,", "a,b", " , "}, nil, nil, watchCounts{Given: 4, Refused: 4}},
		{"a comma and a name", []string{",", "ns-a"}, []string{"ns-a"}, []string{"ns-a"}, watchCounts{Given: 2, Watched: 1, Refused: 1}},
		{"names of a cluster", []string{"kube-system", "kube-public", "kube-node-lease", "default", "argocd", "cert-manager", "ingress-nginx", "a", "1a", "123"},
			[]string{"kube-system", "kube-public", "kube-node-lease", "default", "argocd", "cert-manager", "ingress-nginx", "a", "1a", "123"},
			[]string{"123", "1a", "a", "argocd", "cert-manager", "default", "ingress-nginx", "kube-node-lease", "kube-public", "kube-system"}, watchCounts{Given: 10, Watched: 10}},
		{"the reserved word", []string{"allnamespaces", "ALLNAMESPACES", "AllNamespaces"}, []string{"allnamespaces"}, nil, watchCounts{Given: 3, Refused: 3}},
		{"names that hold the word", []string{"all-namespaces", "allnamespaces1", "xallnamespaces", "all", "allnamespace", "allnamespaces"},
			[]string{"all-namespaces", "allnamespaces1", "xallnamespaces", "all", "allnamespace"},
			[]string{"all", "all-namespaces", "allnamespace", "allnamespaces1", "xallnamespaces"}, watchCounts{Given: 6, Watched: 5, Refused: 1}},
		{"63 and 64 characters", []string{long, long + "n"}, []string{long, long + "n"}, []string{long}, watchCounts{Given: 2, Watched: 1, Refused: 1}},
		{"blanks", []string{" ", "\t", "a b", "\n"}, nil, nil, watchCounts{Given: 4, Refused: 4}},
		{"names that do not exist", []string{"ns-a", "ns-b", "ns-c"}, []string{"ns-b"}, []string{"ns-b"}, watchCounts{Given: 3, Watched: 1, NotExisting: 2}},
	} {
		withClusterNamespaces(t, c.cluster, nil)
		list, counts := watcherNamespaces(c.wanted)
		got := listTexts(list)
		if len(c.want) == 0 && len(got) == 0 {
			got = nil
		}
		if !reflect.DeepEqual(got, c.want) || counts != c.counts {
			t.Errorf("%s: list %q counts %+v, want %q %+v", c.what, got, counts, c.want, c.counts)
		}
	}
}

// 250 names are 250 names: the list is not cut after it is counted.
func TestAListOf250NamesIsNotCut(t *testing.T) {
	var names []string
	for i := 0; i < 250; i++ {
		names = append(names, fmt.Sprintf("ns-%03d", i))
	}
	withClusterNamespaces(t, names, nil)
	list, counts := watcherNamespaces(names)
	if len(list) != 250 || counts != (watchCounts{Given: 250, Watched: 250}) {
		t.Fatalf("%d names, counts %+v", len(list), counts)
	}
	if got := joinNamespaces(list); strings.Count(got, ",") != 249 || !strings.HasSuffix(got, ",ns-249") {
		t.Fatalf("joined %q", got)
	}
}

// The text of a name is joined whole, at every length up to the longest.
func TestAJoinedNameIsNeverCut(t *testing.T) {
	var list []Namespace
	var want []string
	for _, n := range []int{1, 2, 39, 40, 41, 62, 63} {
		name := strings.Repeat("a", n)
		ns, err := ParseNamespace(name)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, ns)
		want = append(want, name)
	}
	if got := joinNamespaces(list); got != strings.Join(want, ",") {
		t.Fatalf("joined %q", got)
	}
	// The join takes the names it is given: a text of 300 characters, which
	// the rule of a name never lets through, is not cut either.
	long := strings.Repeat("b", 300)
	if got := joinNamespaces([]Namespace{{text: long}, {text: "a"}}); got != long+",a" {
		t.Fatalf("joined %q", got)
	}
}

// The line of the list is the only line of a pass in which nothing else
// happens: no other line holds the list or a refused element, on the first
// pass or on the next.
func TestAPassWithARefusedElementWritesOnlyTheLineOfTheList(t *testing.T) {
	inWatcherWorkspace(t)
	withClusterNamespaces(t, []string{"ns-a"}, nil)
	writeFile(t, watcherRecordPath, "0.1.25")
	record(t, func(c command, _ int) (runResult, error) {
		if isWatcherDeploymentRead(c) {
			return watcherDeploymentAnswer("ns-a"), nil
		}
		return runResult{}, nil
	})
	logs := observeLog(t)
	InstallWatcher(namespaceSet("ns-a", "Refused-Marker", ",", "a b"))
	if logs.Len() != 1 || logs.All()[0].Message != "watcher namespaces checked" || logs.All()[0].Level != zapcore.WarnLevel {
		t.Fatalf("lines %v", logs.All())
	}
	InstallWatcher(namespaceSet("ns-a", "Refused-Marker", ",", "a b"))
	if logs.Len() != 1 {
		t.Fatalf("lines %v", logs.All())
	}
}

// The block of the image always holds its key: it is made only for an image
// that is not empty, and the key is not left out of it.
func TestTheImageBlockAlwaysHoldsItsRepositoryKey(t *testing.T) {
	data, err := json.Marshal(watcherValues{Image: &watcherImageValues{}})
	if want := `{"namespace":"","rearmUri":"","image":{"repository":""}}`; err != nil || string(data) != want {
		t.Fatalf("%s %v, want %s", data, err, want)
	}
}
