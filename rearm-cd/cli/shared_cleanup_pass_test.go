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

// Pass-level tests of what the README says about taking a product out of a
// shared name or a shared release: a product renamed or moved into a refusal
// is removed under its old name and not installed under the new one, and the
// release of a product that leaves a shared release is kept for the product
// that stays, with its directory and its repository objects removed.

import (
	"os"
	"reflect"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// scOtherAddress is the chart address of the product that was renamed or moved.
const scOtherAddress = "registry.example.com/charts/other"

// scHelmCommands are the helm commands that install, upgrade or uninstall.
func scHelmCommands(cmds []cli.Rec) []cli.Rec {
	var found []cli.Rec
	for _, c := range cmds {
		if c.Program == cli.HelmApp && len(c.Args) > 0 && (c.Args[0] == "upgrade" || c.Args[0] == "uninstall") {
			found = append(found, c)
		}
	}
	return found
}

// A product renamed into a name that another product of the namespace holds,
// or moved into a namespace where its chart name is a shared release, is
// removed under its old name and namespace like any product that left them.
// The refused entries keep their directories and are not installed.
func TestAProductRenamedOrMovedIntoARefusalIsRemovedUnderItsOldName(t *testing.T) {
	for _, c := range []struct {
		name      string
		oldDir    string
		oldNs     string
		oldChart  string
		address   string
		export    []string
		refused   map[string]string // key -> the fixed sentence
		kept      []string
		untouched []string // texts that no command names
	}{
		{"renamed into a held name", "ns-a---old-name", "ns-a", "other", scOtherAddress,
			[]string{tpOkR, tpOkC, tpShopR, tpShopC, tpChart("ns-a---shop", "other")},
			map[string]string{"ns-a---shop": sharedNameSentence}, []string{"ns-a---shop"}, []string{"shop"}},
		{"moved into a namespace with a shared release", "ns-b---web", "ns-b", "shop", "registry.example.org/mirror/shop",
			[]string{tpOkR, tpOkC, tpShopR, tpShopC, spWebR, spWebC},
			map[string]string{"ns-a---shop": sharedReleaseSentence, "ns-a---web": sharedReleaseSentence},
			[]string{"ns-a---shop", "ns-a---web"}, []string{"ns-a---shop", "ns-a---web"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			inWorkspace(t)
			tpOkWorld(t)
			cli.WriteRecord(t, c.oldDir, c.oldNs, c.oldChart, c.address)
			for _, dir := range c.kept {
				installed(t, dir, "shop", "1.2.3")
				cli.WriteRecord(t, dir, "ns-a", "shop", chartAddress)
			}
			before := map[string]map[string]string{}
			for _, dir := range c.kept {
				before[dir] = spSnapshot(t, "workspace/"+dir)
			}
			p, lines := passWithLog(t, world{namespaces: "ns-a", export: tpExport(c.export...)}.answer)
			// The old name goes as any product that left: its release, its objects, its directory.
			assertRemovals(t, removals(p.Commands()), []cli.Rec{uninstallOf(c.oldNs, c.oldChart)}, deletesOf(c.oldDir))
			if exists(t, "workspace/"+c.oldDir) {
				t.Errorf("the directory of %s is still there", c.oldDir)
			}
			if got := logged(lines, "release kept"); len(got) != 0 {
				t.Errorf("a release was kept: %v", got)
			}
			// The refused names are left as they run and report their rule.
			for _, dir := range c.kept {
				if got := spSnapshot(t, "workspace/"+dir); !reflect.DeepEqual(got, before[dir]) {
					t.Errorf("the directory of %s changed: %v", dir, got)
				}
			}
			for key, sentence := range c.refused {
				events := tpEventsOf(p.Events(), key)
				if len(events) == 0 {
					t.Errorf("no report for %s: %+v", key, p.Events())
				}
				for _, e := range events {
					if e.Message != sentence {
						t.Errorf("%s: event %+v", key, e)
					}
				}
			}
			for _, text := range c.untouched {
				spNamesNone(t, p.Commands(), text)
			}
			if got := naming(p.Commands(), "ns-a---ok"); len(got) == 0 {
				t.Errorf("the unrelated entry was not installed: %v", p.Commands())
			}
		})
	}
}

// scSteady makes the directory of a product look as an earlier pass left it:
// its values did not change, so the pass does not install it again.
func scSteady(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"values-diff.yaml", "install-values.yaml"} {
		if err := os.WriteFile("workspace/"+dir+"/"+name, []byte("a: 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// scRunning answers that the release shop runs, as the world answers the rest.
func scRunning(w world) func(string, []string) (string, bool) {
	return func(program string, args []string) (string, bool) {
		if program == string(cli.HelmApp) && len(args) > 0 && args[0] == "list" {
			return "NAME\nshop\n", false
		}
		return w.answer(program, args)
	}
}

// One of two products on a shared release leaves the plan, or is set to
// UNINSTALL: the release stays for the product that stays, the directory and
// the repository objects of the one that left are removed, and the product
// that stays is not installed again in that pass.
func TestTheReleaseOfAProductThatLeftASharedReleaseIsKept(t *testing.T) {
	for _, c := range []struct {
		name   string
		export []string
		left   string
		stays  string
	}{
		{"web leaves the plan", []string{tpShopR, tpShopC}, "ns-a---web", "ns-a---shop"},
		{"shop leaves the plan", []string{spWebR, spWebC}, "ns-a---shop", "ns-a---web"},
		{"web is set to UNINSTALL", []string{tpShopR, tpShopC, tpStub("ns-a---web", "UNINSTALL")}, "ns-a---web", "ns-a---shop"},
		{"shop is set to UNINSTALL", []string{spWebR, spWebC, tpShopU}, "ns-a---shop", "ns-a---web"},
	} {
		t.Run(c.name, func(t *testing.T) {
			spReleaseWorld(t)
			scSteady(t, c.stays)
			record := tpReadFile(t, "workspace/"+c.stays+"/recorded-deployed-data.json")
			p, lines := passWithLog(t, scRunning(world{namespaces: "ns-a", export: tpExport(c.export...)}))
			assertRemovals(t, removals(p.Commands()), deletesOf(c.left))
			if exists(t, "workspace/"+c.left) {
				t.Errorf("the directory of %s is still there", c.left)
			}
			if got := spHelmNaming(p.Commands(), "shop"); len(got) != 0 {
				t.Errorf("helm commands for the release: %v", got)
			}
			if got := tpReadFile(t, "workspace/"+c.stays+"/recorded-deployed-data.json"); got != record {
				t.Errorf("the record of %s changed: %q", c.stays, got)
			}
			kept := logged(lines, "release kept, another deployment runs it")
			if len(kept) != 1 || kept[0]["level"] != "info" || kept[0]["directory"] != c.left ||
				kept[0]["owner"] != c.stays || kept[0]["namespace"] != "ns-a" || kept[0]["chart"] != "shop" {
				t.Errorf("info lines: %v", kept)
			}
			if events := tpEventsOf(p.Events(), c.stays); len(events) != 0 {
				t.Errorf("events for the product that stays: %+v", events)
			}
		})
	}
}

// A third product on the chart name of a refused pair leaves the plan: the
// refused entries are the owners of the release by what the agent recorded for
// them, so the release stays, whichever of the two rules refuses them.
func TestARefusedSharedEntryKeepsTheReleaseOfAProductThatLeft(t *testing.T) {
	for _, c := range []struct {
		name   string
		export []string
		dirs   map[string]string // directory -> chart address of its record
	}{
		{"a shared name", []string{tpOkR, tpOkC, tpShopR, tpShopC, spOtherC},
			map[string]string{"ns-a---shop": chartAddress}},
		{"a shared release", []string{tpOkR, tpOkC, tpShopR, tpShopC, spWebR, spWebC},
			map[string]string{"ns-a---shop": chartAddress, "ns-a---web": "registry.example.org/mirror/shop"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			inWorkspace(t)
			tpOkWorld(t)
			before := map[string]map[string]string{}
			for dir, address := range c.dirs {
				installed(t, dir, "shop", "1.2.3")
				cli.WriteRecord(t, dir, "ns-a", "shop", address)
				before[dir] = spSnapshot(t, "workspace/"+dir)
			}
			// ns-a---old ran the same release and left the plan.
			cli.WriteRecord(t, "ns-a---old", "ns-a", "shop", "registry.example.net/third/shop")
			p, lines := passWithLog(t, world{namespaces: "ns-a", export: tpExport(c.export...)}.answer)
			assertRemovals(t, removals(p.Commands()), deletesOf("ns-a---old"))
			if exists(t, "workspace/ns-a---old") {
				t.Error("the directory of ns-a---old is still there")
			}
			kept := logged(lines, "release kept, another deployment runs it")
			if len(kept) != 1 || kept[0]["directory"] != "ns-a---old" || kept[0]["owner"] != "ns-a---shop" ||
				kept[0]["namespace"] != "ns-a" || kept[0]["chart"] != "shop" {
				t.Errorf("info lines: %v", kept)
			}
			for dir := range c.dirs {
				if got := spSnapshot(t, "workspace/"+dir); !reflect.DeepEqual(got, before[dir]) {
					t.Errorf("the directory of %s changed: %v", dir, got)
				}
			}
		})
	}
}

// While the pair is still refused the cleanup has nothing to do for either
// directory: the release is not looked at, nothing is kept or removed.
func TestASharedReleaseThatIsStillRefusedIsLeftAlone(t *testing.T) {
	spReleaseWorld(t)
	tpOkWorld(t)
	shop, web := spSnapshot(t, "workspace/ns-a---shop"), spSnapshot(t, "workspace/ns-a---web")
	p, lines := passWithLog(t, world{namespaces: "ns-a", export: tpExport(tpOkR, tpOkC, tpShopR, tpShopC, spWebR, spWebC)}.answer)
	if got := removals(p.Commands()); len(got) != 0 {
		t.Errorf("removals: %v", got)
	}
	if got := logged(lines, "release kept"); len(got) != 0 {
		t.Errorf("a release was kept: %v", got)
	}
	if !reflect.DeepEqual(spSnapshot(t, "workspace/ns-a---shop"), shop) || !reflect.DeepEqual(spSnapshot(t, "workspace/ns-a---web"), web) {
		t.Error("a directory changed")
	}
}

// Under a dry run nothing reaches ReARM: the refusals of the shared rules are
// in the log of the pass, as in every pass, and the one line of the dry run
// counts them.
func TestASharedRefusalIsLoggedAndNotSentInADryRun(t *testing.T) {
	for _, c := range []struct {
		name   string
		world  func(t *testing.T)
		export []string
		count  int64
		rule   string
	}{
		{"one name on two charts", spShopWorld, []string{tpShopR, tpShopC, spOtherC, tpOkR, tpOkC}, 2, "SHARED_NAME"},
		{"two names on one release", spReleaseWorld, []string{tpShopR, tpShopC, spWebR, spWebC}, 2, "SHARED_RELEASE"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.world(t)
			cli.DryRun = true
			t.Cleanup(func() { cli.DryRun = false })
			p, lines := passWithLog(t, world{namespaces: "ns-a", export: tpExport(c.export...)}.answer)
			if got := p.Events(); len(got) != 0 {
				t.Errorf("events were sent: %+v", got)
			}
			refused := logged(lines, "deployment refused")
			if len(refused) != int(c.count) {
				t.Fatalf("%d lines of refusals: %v", len(refused), refused)
			}
			for _, l := range refused {
				if l["rules"] != c.rule {
					t.Errorf("line %v", l)
				}
			}
			would := logged(lines, "DRY_RUN: would report")
			if len(would) != 1 || would[0]["count"] != float64(c.count) {
				t.Errorf("lines of the dry run: %v", would)
			}
		})
	}
}
