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

// What the README section on shared names and releases says that a refusal
// does, and which entries it takes in, each claim read out of the README and
// checked against what the agent does. A list in the README is split into its
// items, and an item that no check here knows fails: a claim that is added,
// dropped or turned round in the README is looked at against the agent, and
// not only against a copy of its words.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// reItems splits "a, b, c and d" into its items.
func reItems(list string) []string {
	var items []string
	for _, part := range strings.Split(list, ", ") {
		part = strings.TrimPrefix(strings.TrimSpace(part), "and ")
		if i := strings.Index(part, " and "); i >= 0 {
			items = append(items, part[:i], part[i+len(" and "):])
			continue
		}
		items = append(items, part)
	}
	return items
}

// reTicked are the texts between backticks.
func reTicked(text string) []string {
	var found []string
	for i := 0; ; {
		open := strings.Index(text[i:], "`")
		if open < 0 {
			return found
		}
		open += i + 1
		end := strings.Index(text[open:], "`")
		if end < 0 {
			return found
		}
		found = append(found, text[open:open+end])
		i = open + end + 1
	}
}

// reChart is a chart component with a digest, as the export writes it.
func reChart(group, address, version, digest string) string {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	out := `{"type":"file","name":` + q(address) + `,"group":` + q(group) + `,"version":` + q(version) +
		`,"mime-type":"application/vnd.cncf.helm.config.v1+json"`
	if digest != "" {
		out += `,"hashes":[{"alg":"SHA-256","content":` + q(digest) + `}]`
	}
	return out + `}`
}

const (
	reDigestA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	reDigestB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// reDecode decodes an export of the components in a standalone agent whose
// namespace is rearm-cd, and gives the refused keys with their rules, one
// element for each refused entry, and the accepted names.
func reDecode(t *testing.T, comps ...string) (refused []string, accepted []string) {
	t.Helper()
	d, err := cli.DecodeExport(tpExport(comps...))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range d.Refused {
		var rules []string
		for _, rule := range r.Rules {
			rules = append(rules, string(rule))
		}
		refused = append(refused, r.Key+" "+strings.Join(rules, ","))
	}
	for _, rd := range d.Deployments {
		accepted = append(accepted, rd.Name.String())
	}
	return refused, accepted
}

func reWords(want ...string) []string { return want }

// reSection is the section of the README on shared names and releases.
func reSection(t *testing.T) string { return rcSharedSection(t) }

// "The agent does nothing for a refused entry, on every pass: no upgrade, no
// change of values, no uninstall, no file written, and its directory is kept."
// Each item is checked in two passes over a shared name and over a shared
// release, with the partner of the pair after an unrelated entry in the
// export.
func TestTheReadmeListOfWhatTheAgentDoesNotDoForARefusedEntryHoldsOnEveryPass(t *testing.T) {
	const open = "The agent does nothing for a refused entry, on every pass: "
	list := rcBetween(t, reSection(t), open, " (see ")
	items := reItems(list)
	if want := reWords("no upgrade", "no change of values", "no uninstall", "no file written", "its directory is kept"); !reflect.DeepEqual(items, want) {
		t.Fatalf("the items of the README: %q", items)
	}
	worlds := []struct {
		name    string
		setup   func(t *testing.T)
		export  []string
		refused []string // directories of refused entries
		texts   []string // what a command that touches them names
	}{
		{"one name on two charts", spShopWorld, []string{tpShopR, tpShopC, tpOkR, tpOkC, spOtherC},
			[]string{"ns-a---shop"}, []string{"ns-a---shop", "shop", "other"}},
		{"one release under two names", spReleaseWorld, []string{tpShopR, tpShopC, tpOkR, tpOkC, spWebR, spWebC},
			[]string{"ns-a---shop", "ns-a---web"}, []string{"ns-a---shop", "ns-a---web", "shop"}},
	}
	for _, w := range worlds {
		t.Run(w.name, func(t *testing.T) {
			w.setup(t)
			tpOkWorld(t)
			before := spSnapshot(t, "workspace")
			var valuesFiles []string
			for path := range before {
				if strings.Contains(path, "values") && !strings.HasSuffix(path, "/") {
					valuesFiles = append(valuesFiles, path)
				}
			}
			for i := 1; i <= 2; i++ {
				p := pass(t, world{namespaces: "ns-a", export: tpExport(w.export...)})
				cmds := p.Commands()
				after := spSnapshot(t, "workspace")
				for _, item := range items {
					switch item {
					case "no upgrade":
						for _, text := range w.texts {
							for _, c := range naming(cmds, text) {
								if len(c.Args) > 0 && (c.Args[0] == "upgrade" || c.Args[0] == "install") {
									t.Errorf("pass %d: %s: a command that upgrades: %v", i, item, c)
								}
							}
						}
					case "no change of values":
						for _, c := range cmds {
							for _, a := range c.Args {
								for _, dir := range w.refused {
									if strings.Contains(a, dir) && strings.Contains(a, "values") {
										t.Errorf("pass %d: %s: a command with a values file of %s: %v", i, item, dir, c)
									}
								}
							}
						}
						for _, path := range valuesFiles {
							if after[path] != before[path] {
								t.Errorf("pass %d: %s: %s changed", i, item, path)
							}
						}
					case "no uninstall":
						for _, text := range w.texts {
							for _, c := range naming(cmds, text) {
								if len(c.Args) > 0 && c.Args[0] == "uninstall" {
									t.Errorf("pass %d: %s: %v", i, item, c)
								}
							}
						}
						for _, dir := range w.refused {
							if got := naming(cmds, dir); len(got) != 0 {
								t.Errorf("pass %d: %s: a command names the directory %s: %v", i, item, dir, got)
							}
						}
					case "no file written":
						for path, text := range after {
							for _, dir := range w.refused {
								if strings.HasPrefix(path, "workspace/"+dir) && text != before[path] {
									t.Errorf("pass %d: %s: %s differs", i, item, path)
								}
							}
						}
						for path := range after {
							for _, dir := range w.refused {
								if _, was := before[path]; !was && strings.HasPrefix(path, "workspace/"+dir) {
									t.Errorf("pass %d: %s: %s is new", i, item, path)
								}
							}
						}
					case "its directory is kept":
						for _, dir := range w.refused {
							if !exists(t, filepath.Join("workspace", dir)) {
								t.Errorf("pass %d: %s: %s is gone", i, item, dir)
							}
						}
					default:
						t.Errorf("the README claims %q and no check here knows it", item)
					}
				}
			}
		})
	}
	if !strings.Contains(reSection(t), "does nothing for a refused entry, on every pass") {
		t.Error("the README does not say that this holds on every pass")
	}
}

// "An entry that has a value refused by the rules above takes no part, and
// neither does a name of the type `NONE` or `UNINSTALL`": the types the
// README names are the ones tried, and an entry refused for its value, in
// the name of a good one or on the release of a good one, makes no pair.
func TestAnEntryRefusedForItsValueAndANameOfTheTypesTheReadmeNamesTakeNoPartInTheSharedRules(t *testing.T) {
	section := reSection(t)
	inWorkspace(t)
	sentence := rcBetween(t, section, "An entry that has a value refused by the rules above ", ". ")
	if !strings.HasPrefix(sentence, "takes no part, and neither does a name of the type ") {
		t.Fatalf("the README says %q", sentence)
	}
	types := reTicked(sentence)
	if !reflect.DeepEqual(types, []string{"NONE", "UNINSTALL"}) {
		t.Fatalf("the types of the README: %q", types)
	}
	bad := reChart("ns-a---shop", "registry.example.com/charts/other", "not a version", "")
	refused, accepted := reDecode(t, tpShopR, tpShopC, bad)
	if len(refused) != 1 || strings.Contains(refused[0], "SHARED") || !reflect.DeepEqual(accepted, []string{"ns-a---shop"}) {
		t.Errorf("a name with a value refused: refused %q, accepted %q", refused, accepted)
	}
	badWeb := reChart("ns-a---web", "registry.example.org/mirror/shop", "not a version", "")
	refused, accepted = reDecode(t, tpShopR, tpShopC, tpRelease("ns-a---web"), badWeb)
	if len(refused) != 1 || strings.Contains(refused[0], "SHARED") || !reflect.DeepEqual(accepted, []string{"ns-a---shop"}) {
		t.Errorf("a release with a value refused: refused %q, accepted %q", refused, accepted)
	}
	for _, word := range types {
		stub := tpStub("ns-a---shop", word)
		for _, comps := range [][]string{
			{tpShopR, tpShopC, spOtherC, stub},
			{stub, tpShopC, spOtherC},
			{tpShopR, tpShopC, spWebR, spWebC, tpStub("ns-a---web", word)},
		} {
			refused, _ = reDecode(t, comps...)
			for _, r := range refused {
				if strings.Contains(r, "SHARED") && !strings.HasPrefix(r, "ns-a---web ") {
					t.Errorf("type %s: refused %q in %d components", word, refused, len(comps))
				}
			}
		}
	}
}

// The two rows of the table, read out of the README: what makes entries of one
// name differ (address, version, digest, each alone), that equal entries stay
// accepted, that letter case and a blank against a dash make no other name,
// that two names on a release are refused from any registry in one namespace
// and in no other, and that the chart names of rearm-cd and its watcher are
// refused in the namespace of rearm-cd, where the chart of rearm-cd itself is
// not.
func TestTheRowsOfTheReadmeTableAreWhatTheAgentRefuses(t *testing.T) {
	section := reSection(t)
	inWorkspace(t)
	name := rcBetween(t, section, "| `SHARED_NAME` | with and without Argo CD | ", " |\n")
	release := rcBetween(t, section, "| `SHARED_RELEASE` | without Argo CD only | ", " |\n")

	ns := rcBetween(t, name, "the entries of one ", " (")
	if ns != "namespace and product name" {
		t.Fatalf("the README says that the entries share %q", ns)
	}
	kinds := reItems(rcBetween(t, name, "are not all equal in ", "."))
	if !reflect.DeepEqual(kinds, []string{"address", "version", "digest"}) {
		t.Fatalf("what makes entries differ, by the README: %q", kinds)
	}
	base := func(address, version, digest string) string { return reChart("ns-a---shop", address, version, digest) }
	const a, v = "registry.example.com/charts/shop", "1.2.3"
	for _, kind := range kinds {
		other := map[string]string{
			"address": base("registry.example.org/charts/shop", v, reDigestA),
			"version": base(a, "1.2.4", reDigestA),
			"digest":  base(a, v, reDigestB),
		}[kind]
		refused, accepted := reDecode(t, tpShopR, base(a, v, reDigestA), other)
		if len(refused) != 2 || len(accepted) != 0 || !strings.HasSuffix(refused[0], " SHARED_NAME") {
			t.Errorf("entries that differ in the %s alone: refused %q, accepted %q", kind, refused, accepted)
		}
	}
	twins := []string{tpShopR, base(a, v, reDigestA), base(a, v, reDigestA)}
	if refused, accepted := reDecode(t, twins...); len(refused) != 0 || len(accepted) != 2 {
		t.Errorf("entries equal in all three: refused %q, accepted %q", refused, accepted)
	}
	if !strings.Contains(name, "Entries that are equal in all three stay accepted") {
		t.Error("the README does not say that equal entries stay accepted")
	}
	// The same product name in another namespace is another name.
	otherNs := reChart("ns-b---shop", "registry.example.org/charts/shop", v, "")
	if refused, accepted := reDecode(t, tpShopR, tpShopC, tpRelease("ns-b---shop"), otherNs); len(refused) != 0 || len(accepted) != 2 {
		t.Errorf("the same product in two namespaces: refused %q, accepted %q", refused, accepted)
	}
	// Letter case and a blank against a dash make no other name.
	if !strings.Contains(name, "letter case and a blank against a dash do not make another name") {
		t.Error("the README does not say that letter case and a blank make no other name")
	}
	spelled := reChart("ns-a---Shop Front", "registry.example.org/charts/front", v, "")
	dashed := reChart("ns-a---shop-front", "registry.example.com/charts/shop", v, "")
	if refused, _ := reDecode(t, tpRelease("ns-a---Shop Front"), spelled, tpRelease("ns-a---shop-front"), dashed); len(refused) != 2 {
		t.Errorf("a name in capitals with a blank and the same name in lower case with a dash: refused %q", refused)
	}

	// SHARED_RELEASE: two names in one namespace, from any registry.
	if !strings.HasPrefix(release, "the entries of two names in one namespace whose chart addresses end in the same name, from any registry;") {
		t.Fatalf("the README says %q", release)
	}
	for _, registry := range []string{"registry.example.org/mirror", "ghcr.io/team/charts", "registry.example.com/other"} {
		web := reChart("ns-a---web", registry+"/shop", v, "")
		refused, accepted := reDecode(t, tpShopR, tpShopC, tpRelease("ns-a---web"), web)
		if len(refused) != 2 || len(accepted) != 0 || !strings.HasSuffix(refused[0], " SHARED_RELEASE") {
			t.Errorf("a second name on the chart name shop from %s: refused %q, accepted %q", registry, refused, accepted)
		}
	}
	elsewhere := reChart("ns-b---web", "registry.example.org/mirror/shop", v, "")
	if refused, accepted := reDecode(t, tpShopR, tpShopC, tpRelease("ns-b---web"), elsewhere); len(refused) != 0 || len(accepted) != 2 {
		t.Errorf("the chart name shop in two namespaces: refused %q, accepted %q", refused, accepted)
	}
	// The namespace of rearm-cd itself: the chart names the README gives.
	names := reTicked(release)
	if !reflect.DeepEqual(names, []string{"rearm-cd", "rearm-watcher"}) {
		t.Fatalf("the chart names of the README: %q", names)
	}
	for _, chart := range names {
		mine := reChart("rearm-cd---shop", "registry.example.org/mirror/"+chart, v, "")
		refused, accepted := reDecode(t, tpRelease("rearm-cd---shop"), mine)
		if len(refused) != 1 || len(accepted) != 0 || !strings.HasSuffix(refused[0], " SHARED_RELEASE") {
			t.Errorf("a product on the chart name %s in the namespace of rearm-cd: refused %q, accepted %q", chart, refused, accepted)
		}
		elsewhere := reChart("ns-a---shop", "registry.example.org/mirror/"+chart, v, "")
		if refused, accepted := reDecode(t, tpRelease("ns-a---shop"), elsewhere); len(refused) != 0 || len(accepted) != 1 {
			t.Errorf("the chart name %s in another namespace: refused %q, accepted %q", chart, refused, accepted)
		}
	}
	own := reChart("rearm-cd---ReARM CD", "registry.relizahub.com/library/rearm-cd", "1.2.4", "")
	if refused, accepted := reDecode(t, tpRelease("rearm-cd---ReARM CD"), own); len(refused) != 0 || len(accepted) != 1 {
		t.Errorf("the chart of rearm-cd itself: refused %q, accepted %q", refused, accepted)
	}
	if !strings.Contains(release, "and that is not the chart of rearm-cd itself") {
		t.Error("the README does not except the chart of rearm-cd itself")
	}
}

// "ReARM CD names a deployment by its namespace and product name (in lower
// case, with a blank as a dash)... Without Argo CD the Helm release is named
// after the last part of the chart address", and the agent checks "the whole
// export for them before it does anything".
func TestTheReadmeNamesOfADeploymentAndOfItsReleaseAreTheNamesTheAgentMakes(t *testing.T) {
	section := reSection(t)
	inWorkspace(t)
	rule := rcBetween(t, section, "by its namespace and product name (", "),")
	if rule != "in lower case, with a blank as a dash" {
		t.Fatalf("the README says %q", rule)
	}
	d, err := cli.DecodeExport(tpExport(tpRelease("ns-a---My Shop"), reChart("ns-a---My Shop", "registry.example.com/charts/shop", "1.2.3", "")))
	if err != nil || len(d.Deployments) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	if got := d.Deployments[0].Name.String(); got != "ns-a---my-shop" {
		t.Errorf("the name of the deployment: %q", got)
	}
	const releaseSentence = "Without Argo CD the Helm release is named after the last part of the chart address."
	if !strings.Contains(section, releaseSentence) {
		t.Errorf("the README lacks %q", releaseSentence)
	}
	if got := cli.GetChartNameFromDeployment(&d.Deployments[0]); got != "shop" {
		t.Errorf("the release: %q", got)
	}

	const before = "the agent checks the whole export for them before it does anything and refuses the entries concerned."
	if !strings.Contains(section, before) {
		t.Errorf("the README lacks %q", before)
	}
	// The whole export first: the entry that stands first in the export is
	// refused for a partner that stands last, and nothing was done for it.
	refused, accepted := reDecode(t, tpShopR, tpShopC, tpOkR, tpOkC, spOtherC)
	if len(refused) != 2 || !reflect.DeepEqual(accepted, []string{"ns-a---ok"}) {
		t.Errorf("a pair with an entry between: refused %q, accepted %q", refused, accepted)
	}
}

// "The agent removes the directory and the registry credential objects of a
// product that is off the plan or set to `UNINSTALL`": each of the two ways,
// and each of the two things removed.
func TestTheReadmeSaysWhatTheAgentRemovesOfAProductThatLeftAndItDoes(t *testing.T) {
	const open = "The agent removes "
	sentence := rcBetween(t, reSection(t), open, ", and it does not uninstall")
	what, ways, ok := strings.Cut(sentence, " of a product that is ")
	if !ok {
		t.Fatalf("the README says %q", sentence)
	}
	if got := reItems(what); !reflect.DeepEqual(got, []string{"the directory", "the registry credential objects"}) {
		t.Fatalf("what is removed, by the README: %q", got)
	}
	wayList := strings.Split(ways, " or ")
	if len(wayList) != 2 || wayList[0] != "off the plan" || reTicked(wayList[1])[0] != "UNINSTALL" {
		t.Fatalf("the ways, by the README: %q", wayList)
	}
	for _, way := range wayList {
		t.Run(way, func(t *testing.T) {
			cleanupWorld(t)
			tpOkWorld(t)
			installed(t, "ns-a---shop", "shop", "1.2.3")
			export := []string{tpOkR, tpOkC, tpShopR, tpShopC}
			if strings.Contains(way, "UNINSTALL") {
				export = append(export, tpStub("ns-a---gone", "UNINSTALL"), reChart("ns-a---gone", "registry.example.com/charts/gone", "1.2.3", ""))
			}
			p := pass(t, world{namespaces: "ns-a", export: tpExport(export...)})
			cmds := p.Commands()
			for _, want := range deletesOf("ns-a---gone") {
				if !holds(cmds, want) {
					t.Errorf("%s: no %v among %v", way, want, cmds)
				}
			}
			if _, err := os.Lstat("workspace/ns-a---gone"); !os.IsNotExist(err) {
				t.Errorf("%s: the directory is still there: %v", way, err)
			}
			if !exists(t, "workspace/ns-a---shop") {
				t.Errorf("%s: the directory of a product that stays is gone", way)
			}
		})
	}
}
