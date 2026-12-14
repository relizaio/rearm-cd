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

// TPF-398 (TPF-346 child 2): what the cleanup of one obsolete directory
// removes. Tests T-5620 to T-5631 of the design. No test starts a program: the
// recorder answers for Helm and kubectl.

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const (
	shopChart  = "registry.example.com/charts/shop"
	otherChart = "registry.example.com/charts/other"
)

// deletesOf are the three deletes of the repository objects of a name, each
// with the one selector of both labels.
func deletesOf(name string) []cli.Rec {
	var out []cli.Rec
	for _, d := range [][2]string{{"sealedsecret", name}, {"sealedsecret", "ecr-" + name}, {"secret", name}} {
		out = append(out, cli.CmdOf(cli.KubectlApp, "delete", d[0], "--selector=reliza.io/type=cdresource,reliza.io/name="+d[1], "--namespace=rearm-cd"))
	}
	return out
}

func uninstallOf(ns, release string) cli.Rec {
	return cli.CmdOf(cli.HelmApp, "uninstall", "--namespace="+ns, "--ignore-not-found", "--", release)
}

func applicationOf(name string) cli.Rec {
	return cli.CmdOf(cli.KubectlApp, "delete", "application", "--selector=reliza.io/type=cdresource,reliza.io/name="+name, "--namespace=rearm-cd")
}

func join(lists ...[]cli.Rec) []cli.Rec {
	var out []cli.Rec
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func assertRemovals(t *testing.T, got []cli.Rec, want ...[]cli.Rec) {
	t.Helper()
	w := join(want...)
	if !reflect.DeepEqual(got, w) {
		t.Errorf("removal commands\n got %v\nwant %v", got, w)
	}
}

// bareDirectory is an obsolete directory the agent holds no record for.
func bareDirectory(t *testing.T, name string) {
	t.Helper()
	if err := os.MkdirAll("workspace/"+name, 0700); err != nil {
		t.Fatal(err)
	}
}

// okWorld is the export of one working deployment, which lets the cleanup run.
func okWorld(t *testing.T, extra ...cli.TestEntry) world {
	t.Helper()
	installed(t, "ns-a---ok1", "ok", "1.2.3")
	if err := os.WriteFile("workspace/ns-a---ok1/install-values.yaml", []byte("a: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return world{export: cli.ExportJSON(append([]cli.TestEntry{entry("ns-a---ok1", okChart)}, extra...)...), namespaces: "ns-a"}
}

// T-5620: without a record the objects go, the workload stays.
func TestADirectoryWithoutARecordLosesItsObjectsAndNoWorkload(t *testing.T) {
	inWorkspace(t)
	bareDirectory(t, "ns-a---gone")
	p, lines := passWithLog(t, okWorld(t).answer)
	assertRemovals(t, removals(p.Commands()), deletesOf("ns-a---gone"))
	if exists(t, "workspace/ns-a---gone") {
		t.Error("the directory is still there")
	}
	warn := logged(lines, "no release or Application is removed")
	if len(warn) != 1 || warn[0]["level"] != "warn" {
		t.Errorf("warn lines: %v", warn)
	}
	if got := naming(p.Commands(), "uninstall"); len(got) != 0 {
		t.Errorf("a Helm command ran: %v", got)
	}
}

// T-5621: the same in an Argo CD mode.
func TestADirectoryWithoutARecordLosesItsObjectsAlsoWithArgoCD(t *testing.T) {
	inWorkspace(t)
	cli.WithArgo(t)
	bareDirectory(t, "ns-a---gone")
	p := pass(t, okWorld(t))
	assertRemovals(t, removals(p.Commands()), deletesOf("ns-a---gone"))
	if exists(t, "workspace/ns-a---gone") {
		t.Error("the directory is still there")
	}
}

// T-5622: with a record the workload goes first, the objects next, the
// directory last.
func TestADirectoryWithARecordLosesItsWorkloadFirst(t *testing.T) {
	t.Run("standalone", func(t *testing.T) {
		inWorkspace(t)
		cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
		p := pass(t, okWorld(t))
		assertRemovals(t, removals(p.Commands()), []cli.Rec{uninstallOf("ns-a", "gone")}, deletesOf("ns-a---gone"))
		if exists(t, "workspace/ns-a---gone") {
			t.Error("the directory is still there")
		}
	})
	t.Run("argo", func(t *testing.T) {
		inWorkspace(t)
		cli.WithArgo(t)
		cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
		p := pass(t, okWorld(t))
		assertRemovals(t, removals(p.Commands()), []cli.Rec{applicationOf("ns-a---gone")}, deletesOf("ns-a---gone"))
		if exists(t, "workspace/ns-a---gone") {
			t.Error("the directory is still there")
		}
	})
}

// passAnswering runs one pass with the answers of the function.
func passAnswering(t *testing.T, answer func(string, []string) (string, bool)) *cli.PassRecorder {
	t.Helper()
	p := cli.RecordPass(t, answer)
	controller.RunPass()
	return p
}

func deleteOfNameFails(label string) func(string, string) bool {
	return func(program, joined string) bool {
		return program == string(cli.KubectlApp) && strings.HasPrefix(joined, "delete ") && strings.Contains(joined, "reliza.io/name="+label+" ")
	}
}

// T-5623: a failed delete keeps the directory, is reported once, does not stop
// the other directories, and the next pass does it all again.
func TestAFailedDeleteKeepsTheDirectoryAndTheNextPassTriesAgain(t *testing.T) {
	for _, withRecord := range []bool{false, true} {
		name := "with a record"
		if !withRecord {
			name = "without a record"
		}
		t.Run(name, func(t *testing.T) {
			inWorkspace(t)
			for _, dir := range []string{"ns-a---aaa", "ns-a---bbb"} {
				if withRecord {
					cli.WriteRecord(t, dir, "ns-a", strings.TrimPrefix(dir, "ns-a---"), "registry.example.com/charts/"+strings.TrimPrefix(dir, "ns-a---"))
				} else {
					bareDirectory(t, dir)
				}
			}
			w := okWorld(t)
			p := passAnswering(t, failing(w, deleteOfNameFails("ecr-ns-a---aaa")))
			var pre []cli.Rec
			if withRecord {
				pre = []cli.Rec{uninstallOf("ns-a", "aaa")}
			}
			var preB []cli.Rec
			if withRecord {
				preB = []cli.Rec{uninstallOf("ns-a", "bbb")}
			}
			assertRemovals(t, removals(p.Commands()),
				pre, deletesOf("ns-a---aaa")[:2],
				preB, deletesOf("ns-a---bbb"))
			if !exists(t, "workspace/ns-a---aaa") {
				t.Error("the directory of the failed cleanup is gone")
			}
			if withRecord && !exists(t, "workspace/ns-a---aaa/recorded-deployed-data.json") {
				t.Error("its record is gone")
			}
			if exists(t, "workspace/ns-a---bbb") {
				t.Error("the other directory was not cleaned")
			}
			events := holdEvents(p.Events())
			if len(events) != 1 || events[0].DeploymentName != "ns-a---aaa" || events[0].Namespace != "ns-a" {
				t.Errorf("events %+v", events)
			}

			p = pass(t, w)
			assertRemovals(t, removals(p.Commands()), pre, deletesOf("ns-a---aaa"))
			if exists(t, "workspace/ns-a---aaa") {
				t.Error("the directory is still there after the second pass")
			}
			if got := holdEvents(p.Events()); len(got) != 0 {
				t.Errorf("events of the second pass %+v", got)
			}
		})
	}
}

// T-5624: a failed uninstall starts no delete and keeps the directory.
func TestAFailedUninstallStartsNoDeleteAndKeepsTheDirectory(t *testing.T) {
	inWorkspace(t)
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	w := okWorld(t)
	p := passAnswering(t, failing(w, func(program, joined string) bool {
		return program == string(cli.HelmApp) && strings.HasPrefix(joined, "uninstall")
	}))
	assertRemovals(t, removals(p.Commands()), []cli.Rec{uninstallOf("ns-a", "gone")})
	if !exists(t, "workspace/ns-a---gone/recorded-deployed-data.json") {
		t.Error("the directory or its record is gone")
	}
	events := holdEvents(p.Events())
	if len(events) != 1 || events[0].DeploymentName != "ns-a---gone" {
		t.Errorf("events %+v", events)
	}
}

// T-5625: a name of 63 characters has no ecr- object.
func TestAnObsoleteNameOf63CharactersHasNoEcrDelete(t *testing.T) {
	inWorkspace(t)
	name := "ns-a---" + strings.Repeat("x", 56)
	bareDirectory(t, name)
	p := pass(t, okWorld(t))
	want := deletesOf(name)
	assertRemovals(t, removals(p.Commands()), []cli.Rec{want[0], want[2]})
	if exists(t, "workspace/"+name) {
		t.Error("the directory is still there")
	}
}

// T-5626: the directories are cleaned in the order of their names.
func TestObsoleteDirectoriesAreCleanedInTheOrderOfTheirNames(t *testing.T) {
	inWorkspace(t)
	for _, dir := range []string{"ns-a---c", "ns-a---a", "ns-a---b"} {
		bareDirectory(t, dir)
	}
	p := pass(t, okWorld(t))
	assertRemovals(t, removals(p.Commands()), deletesOf("ns-a---a"), deletesOf("ns-a---b"), deletesOf("ns-a---c"))
}

// sharedRelease is the world of a renamed product: ns-a---old-shop is obsolete
// and its record names the release shop of ns-a.
func sharedRelease(t *testing.T) {
	t.Helper()
	inWorkspace(t)
	cli.WriteRecord(t, "ns-a---old-shop", "ns-a", "shop", shopChart)
}

// T-5627: a renamed product keeps its release.
func TestARenamedProductKeepsItsRelease(t *testing.T) {
	sharedRelease(t)
	installed(t, "ns-a---new-shop", "shop", "1.2.3")
	cli.WriteRecord(t, "ns-a---new-shop", "ns-a", "shop", shopChart)
	p, lines := passWithLog(t, world{export: cli.ExportJSON(entry("ns-a---new-shop", shopChart))}.answer)
	assertRemovals(t, removals(p.Commands()), deletesOf("ns-a---old-shop"))
	if exists(t, "workspace/ns-a---old-shop") {
		t.Error("the old directory is still there")
	}
	if !exists(t, "workspace/ns-a---new-shop/recorded-deployed-data.json") {
		t.Error("the new name's directory or record is gone")
	}
	kept := logged(lines, "release kept, another deployment runs it")
	if len(kept) != 1 || kept[0]["level"] != "info" || kept[0]["directory"] != "ns-a---old-shop" ||
		kept[0]["owner"] != "ns-a---new-shop" || kept[0]["namespace"] != "ns-a" || kept[0]["chart"] != "shop" {
		t.Errorf("info lines: %v", kept)
	}
}

// T-5628: the owner is known by its record alone.
func TestAHeldOrRefusedOwnerKeepsTheReleaseByItsRecord(t *testing.T) {
	held := func() cli.TestEntry {
		e := entry("ns-a---new-shop", shopChart)
		e.Integration = "NONE"
		return e
	}
	for _, c := range []struct {
		name      string
		other     cli.TestEntry
		hasRecord bool
		uninstall bool
	}{
		{"held with NONE", held(), true, false},
		{"refused at decode", refusedVersion("ns-a---new-shop"), true, false},
		{"held, no record", held(), false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			sharedRelease(t)
			if c.hasRecord {
				cli.WriteRecord(t, "ns-a---new-shop", "ns-a", "shop", shopChart)
			} else {
				bareDirectory(t, "ns-a---new-shop")
			}
			installed(t, "ns-a---ok1", "ok", "1.2.3")
			p := pass(t, world{export: cli.ExportJSON(c.other, entry("ns-a---ok1", okChart))})
			want := [][]cli.Rec{deletesOf("ns-a---old-shop")}
			if c.uninstall {
				want = [][]cli.Rec{{uninstallOf("ns-a", "shop")}, deletesOf("ns-a---old-shop")}
			}
			assertRemovals(t, removals(p.Commands()), want...)
			if exists(t, "workspace/ns-a---old-shop") {
				t.Error("the obsolete directory is still there")
			}
			if !exists(t, "workspace/ns-a---new-shop") {
				t.Error("the owner's directory is gone")
			}
		})
	}
}

// T-5629: what is no owner keeps no release.
func TestWhatIsNoOwnerDoesNotKeepTheRelease(t *testing.T) {
	typed := func(e cli.TestEntry, integration string) cli.TestEntry {
		e.Integration = integration
		return e
	}
	for _, c := range []struct {
		name  string
		setup func(t *testing.T) []cli.TestEntry
		want  [][]cli.Rec
	}{
		{"another namespace", func(t *testing.T) []cli.TestEntry {
			installed(t, "ns-b---new-shop", "shop", "1.2.3")
			return []cli.TestEntry{entry("ns-b---new-shop", shopChart)}
		}, nil},
		{"another chart part", func(t *testing.T) []cli.TestEntry {
			installed(t, "ns-a---new-shop", "other", "1.2.3")
			return []cli.TestEntry{entry("ns-a---new-shop", otherChart)}
		}, nil},
		{"an entry of the type UNINSTALL", func(t *testing.T) []cli.TestEntry {
			installed(t, "ns-a---ok1", "ok", "1.2.3")
			return []cli.TestEntry{entry("ns-a---ok1", okChart), typed(entry("ns-a---new-shop", shopChart), "UNINSTALL")}
		}, nil},
		{"a second obsolete directory", func(t *testing.T) []cli.TestEntry {
			cli.WriteRecord(t, "ns-a---older-shop", "ns-a", "shop", shopChart)
			installed(t, "ns-a---ok1", "ok", "1.2.3")
			return []cli.TestEntry{entry("ns-a---ok1", okChart)}
		}, [][]cli.Rec{{uninstallOf("ns-a", "shop")}, deletesOf("ns-a---old-shop"), {uninstallOf("ns-a", "shop")}, deletesOf("ns-a---older-shop")}},
		{"a directory whose name does not pass", func(t *testing.T) []cli.TestEntry {
			cli.WriteRecord(t, "ns-a---Bad_Name", "ns-a", "shop", shopChart)
			installed(t, "ns-a---ok1", "ok", "1.2.3")
			return []cli.TestEntry{entry("ns-a---ok1", okChart)}
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			sharedRelease(t)
			entries := c.setup(t)
			p := pass(t, world{export: cli.ExportJSON(entries...), namespaces: "ns-a\nns-b"})
			// Two obsolete directories of one release both start the
			// uninstall, in the order of their names.
			want := [][]cli.Rec{{uninstallOf("ns-a", "shop")}, deletesOf("ns-a---old-shop")}
			if c.want != nil {
				want = c.want
			}
			assertRemovals(t, removals(p.Commands()), want...)
			if exists(t, "workspace/ns-a---old-shop") {
				t.Error("the obsolete directory is still there")
			}
			if c.want != nil && exists(t, "workspace/ns-a---older-shop") {
				t.Error("the second obsolete directory is still there")
			}
		})
	}
}

// T-5630: with Argo CD there is no owner check.
func TestAnApplicationIsDeletedAlsoWhenAnotherNameHasTheSameChart(t *testing.T) {
	sharedRelease(t)
	cli.WithArgo(t)
	installed(t, "ns-a---new-shop", "shop", "1.2.3")
	if err := os.WriteFile("workspace/ns-a---new-shop/install-values.yaml", []byte("a: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p := pass(t, world{export: cli.ExportJSON(entry("ns-a---new-shop", shopChart)), namespaces: "ns-a"})
	if got := p.Events(); len(got) != 0 {
		t.Fatalf("events %+v", got)
	}
	assertRemovals(t, removals(p.Commands()), []cli.Rec{applicationOf("ns-a---old-shop")}, deletesOf("ns-a---old-shop"))
	if exists(t, "workspace/ns-a---old-shop") {
		t.Error("the directory is still there")
	}
}

// T-5631: a record that names the agent's own release or the watcher's
// uninstalls neither.
func TestARecordOfTheAgentsOwnOrTheWatchersReleaseUninstallsNeither(t *testing.T) {
	inWorkspace(t)
	cli.WriteRecord(t, "rearm-cd---old-agent", "rearm-cd", "agent", "registry.example.com/library/rearm-cd")
	cli.WriteRecord(t, "rearm-cd---old-watcher", "rearm-cd", "watcher", "registry.example.com/library/rearm-watcher")
	p, lines := passWithLog(t, okWorld(t).answer)
	assertRemovals(t, removals(p.Commands()), deletesOf("rearm-cd---old-agent"), deletesOf("rearm-cd---old-watcher"))
	for _, dir := range []string{"rearm-cd---old-agent", "rearm-cd---old-watcher"} {
		if exists(t, "workspace/"+dir) {
			t.Errorf("%s is still there", dir)
		}
	}
	kept := logged(lines, "release kept, another deployment runs it")
	if len(kept) != 2 || kept[0]["owner"] != "rearm-cd" || kept[1]["owner"] != "rearm-cd" {
		t.Errorf("info lines: %v", kept)
	}
}
