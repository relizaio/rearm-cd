/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
*/
package cli_test

// The cleanup of obsolete directories in a whole pass: a managed entry keeps
// its release without a record of its own, and every step of the cleanup that
// fails stops the steps after it and keeps the directory.

import (
	"os"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// A managed entry that the pass does not install again writes no record, so
// only the entry itself can keep the release of a renamed product.
func TestAManagedEntryWithoutARecordKeepsTheReleaseInAPass(t *testing.T) {
	sharedRelease(t)
	installed(t, "ns-a---new-shop", "shop", "1.2.3")
	// The values did not change since the last pass and Helm lists the
	// release, so the pass does not install it again.
	if err := os.WriteFile("workspace/ns-a---new-shop/values-diff.yaml", []byte("a: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w := world{export: cli.ExportJSON(entry("ns-a---new-shop", shopChart)), namespaces: "ns-a"}
	p, lines := passWithLog(t, func(program string, args []string) (string, bool) {
		if program == string(cli.HelmApp) && len(args) > 0 && args[0] == "list" {
			return "NAME\nshop\n", false
		}
		return w.answer(program, args)
	})
	if exists(t, "workspace/ns-a---new-shop/recorded-deployed-data.json") {
		t.Fatal("the pass installed ns-a---new-shop: the world does not hold a managed entry without a record")
	}
	if got := p.Events(); len(got) != 0 {
		t.Fatalf("events %+v", got)
	}
	assertRemovals(t, removals(p.Commands()), deletesOf("ns-a---old-shop"))
	if exists(t, "workspace/ns-a---old-shop") {
		t.Error("the old directory is still there")
	}
	kept := logged(lines, "release kept, another deployment runs it")
	if len(kept) != 1 || kept[0]["owner"] != "ns-a---new-shop" {
		t.Errorf("info lines: %v", kept)
	}
	// A marked directory without a record is no owner and no error: its
	// record is not read.
	if got := logged(lines, "Failed to read the record"); len(got) != 0 {
		t.Errorf("error lines: %v", got)
	}
}

// Each step of the cleanup that fails stops the steps after it: the directory
// and its record stay and one HELM_UNINSTALL event names the directory.
func TestEveryFailedStepOfTheCleanupStopsTheStepsAfterIt(t *testing.T) {
	deleteFails := func(kind, label string) func(string, string) bool {
		return func(program, joined string) bool {
			return program == string(cli.KubectlApp) && strings.HasPrefix(joined, "delete "+kind+" ") && strings.Contains(joined, "reliza.io/name="+label+" ")
		}
	}
	for _, c := range []struct {
		name string
		argo bool
		fail func(string, string) bool
		want []cli.Rec
	}{
		{"the Application's delete", true, deleteFails("application", "ns-a---gone"),
			[]cli.Rec{applicationOf("ns-a---gone")}},
		{"the first SealedSecret delete", false, deleteFails("sealedsecret", "ns-a---gone"),
			[]cli.Rec{uninstallOf("ns-a", "gone"), deletesOf("ns-a---gone")[0]}},
		{"the Secret delete", false, deleteFails("secret", "ns-a---gone"),
			append([]cli.Rec{uninstallOf("ns-a", "gone")}, deletesOf("ns-a---gone")...)},
	} {
		t.Run(c.name, func(t *testing.T) {
			inWorkspace(t)
			if c.argo {
				cli.WithArgo(t)
			}
			cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
			p := passAnswering(t, failing(okWorld(t), c.fail))
			assertRemovals(t, removals(p.Commands()), c.want)
			if !exists(t, "workspace/ns-a---gone/recorded-deployed-data.json") {
				t.Error("the directory or its record is gone")
			}
			events := holdEvents(p.Events())
			if len(events) != 1 || events[0].DeploymentName != "ns-a---gone" || events[0].Namespace != "ns-a" {
				t.Errorf("events %+v", events)
			}
		})
	}
}
