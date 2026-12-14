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

// Pass-level test of a refused name with capitals and a blank: the cleanup
// keeps the directory of its derived name.

import (
	"reflect"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

func TestTheCleanupKeepsTheDirectoryOfARefusedNameWithCapitalsAndBlanks(t *testing.T) {
	const address = "registry.example.com/charts/shop"
	const mirror = "registry.example.org/mirror/shop"
	for _, c := range []struct {
		name    string
		entries []string
		kept    []string
	}{
		{"one name on two charts",
			[]string{tpRelease("ns-a---My Shop"), tpChart("ns-a---My Shop", "shop"),
				tpRelease("ns-a---MY SHOP"), tpChart("ns-a---MY SHOP", "other")},
			[]string{"ns-a---my-shop"}},
		{"two names on one release",
			[]string{tpRelease("ns-a---My Shop"), tpChart("ns-a---My Shop", "shop"),
				tpRelease("ns-a---Web App"), tpComp("file", "ns-a---Web App", mirror, "1.2.3")},
			[]string{"ns-a---my-shop", "ns-a---web-app"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// ns-a---gone left the export. cleanupWorld is not used: its
			// ns-a---shop would leave it too, with the same release name.
			inWorkspace(t)
			cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
			tpOkWorld(t)
			before := map[string]map[string]string{}
			for _, dir := range c.kept {
				installed(t, dir, "shop", "1.2.3")
				cli.WriteRecord(t, dir, "ns-a", "shop", address)
				before[dir] = spSnapshot(t, "workspace/"+dir)
			}
			p := pass(t, world{namespaces: "ns-a", export: tpExport(append([]string{tpOkR, tpOkC}, c.entries...)...)})
			// The cleanup ran, and removed only what left the export.
			if !holds(p.Commands(), uninstallGone) || exists(t, "workspace/ns-a---gone") {
				t.Fatalf("ns-a---gone was not uninstalled and removed: %v", p.Commands())
			}
			if holds(p.Commands(), uninstallShop) {
				t.Errorf("the release of a refused name was uninstalled: %v", p.Commands())
			}
			for _, dir := range c.kept {
				if !exists(t, "workspace/"+dir) {
					t.Errorf("the directory of %s was removed", dir)
				} else if got := spSnapshot(t, "workspace/"+dir); !reflect.DeepEqual(got, before[dir]) {
					t.Errorf("the directory of %s changed: %v", dir, got)
				}
				if events := tpEventsOf(p.Events(), dir); len(events) == 0 {
					t.Errorf("no report for %s: %+v", dir, p.Events())
				}
			}
		})
	}
}
