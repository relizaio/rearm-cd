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

// TPF-399 (TPF-346 child 3): a dry run writes nothing to the volume, the
// cluster or the hub. Tests T-5635 and T-5636 of the design. No test starts a
// program: the recorder answers for Helm, kubectl and the ReARM CLI.

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

func runOnePass() { controller.RunPass() }

// treeOf is the workspace as names, kinds, modes and contents.
func treeOf(t *testing.T) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir("workspace", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		content := ""
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			content = string(data)
		}
		tree[path] = info.Mode().String() + "|" + content
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// changesTheWorld is true for a command that is not a read: everything but
// kubectl get, helm list and the ReARM CLI's export.
func changesTheWorld(c cli.Rec) bool {
	if len(c.Args) == 0 {
		return true
	}
	joined := strings.Join(c.Args, " ")
	switch c.Program {
	case cli.KubectlApp:
		return c.Args[0] != "get"
	case cli.HelmApp:
		return c.Args[0] != "list"
	case cli.RearmCliApp:
		return !strings.HasPrefix(joined, "devops exportinst")
	}
	return true
}

// dryRunWorld is the world of T-5635: a deployment installed at 1.2.3 whose
// entry asks for 2.0.0, a new entry with a registry login, an obsolete
// directory with a record, and a refused entry.
func dryRunWorld(t *testing.T) world {
	t.Helper()
	inWorkspace(t)
	installed(t, "ns-a---up", "up", "1.2.3")
	cli.WriteRecord(t, "ns-a---up", "ns-a", "up", "registry.example.com/charts/up")
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	upgraded := entry("ns-a---up", "registry.example.com/charts/up")
	upgraded.Version = "2.0.0"
	fresh := entry("ns-a---new", "registry.example.com/charts/new")
	fresh.HashAlg, fresh.Hash = "SHA-256", "abc123"
	return world{
		export:     cli.ExportJSON(upgraded, fresh, refusedVersion("ns-a---bad")),
		namespaces: "ns-a",
		delsecrets: `{"deliverableDownloadSecrets":{"login":"u","password":"p","type":"CREDS"}}`,
	}
}

// unpacking answers as the world does and, as Helm and tar would, leaves an
// archive after a pull and the unpacked chart after the unpack.
func unpacking(w world) func(string, []string) (string, bool) {
	return func(program string, args []string) (string, bool) {
		switch {
		case program == string(cli.HelmApp) && len(args) > 2 && args[0] == "pull":
			dest := strings.TrimPrefix(args[2], "--destination=")
			chart := args[len(args)-1][strings.LastIndex(args[len(args)-1], "/")+1:]
			os.WriteFile(dest+chart+"-2.0.0.tgz", []byte("x"), 0600)
		case program == string(cli.KubectlApp) && len(args) > 2 && args[0] == "get" && args[1] == "secret" && strings.HasPrefix(args[2], "--output=jsonpath="):
			return map[string]string{
				"--output=jsonpath={.data.username}": "dQ==",
				"--output=jsonpath={.data.password}": "cA==",
				"--output=jsonpath={.data.url}":      "b2NpOi8vcmVnaXN0cnkuZXhhbXBsZS5jb20vY2hhcnRz",
			}[args[2]], false
		case program == string(cli.TarApp):
			dest := args[len(args)-1]
			archive := filepath.Base(args[1])
			chart := archive[:strings.Index(archive, "-")]
			os.MkdirAll(dest+chart, 0700)
			os.WriteFile(dest+chart+"/Chart.yaml", []byte("apiVersion: v2\nname: "+chart+"\nversion: 2.0.0\n"), 0600)
		}
		return w.answer(program, args)
	}
}

// T-5635: a dry run starts only reading commands, sends nothing to the hub
// and leaves the tree under workspace/ as it was; the lines are there.
func TestADryRunChangesNothingOnTheVolumeTheClusterOrTheHub(t *testing.T) {
	w := dryRunWorld(t)
	cli.DryRun = true
	before := treeOf(t)
	logs := cli.ObserveLog(t)
	var all []cli.Rec
	for pass := 0; pass < 2; pass++ {
		p := cli.RecordPass(t, unpacking(w))
		runOnePass()
		all = append(all, p.Commands()...)
		if len(p.Events()) != 0 {
			t.Fatalf("events were sent: %+v", p.Events())
		}
	}
	for _, c := range all {
		if changesTheWorld(c) {
			t.Errorf("a command that changes something was started: %v", c)
		}
		if c.Program == cli.RearmCliApp && len(c.Args) > 1 && (c.Args[1] == "delsecrets" || c.Args[1] == "instdata" || c.Args[1] == "instevent") {
			t.Errorf("the hub was called: %v", c)
		}
	}
	if after := treeOf(t); !reflect.DeepEqual(before, after) {
		for k, v := range after {
			if before[k] != v {
				t.Errorf("changed or new: %s", k)
			}
		}
		for k := range before {
			if _, ok := after[k]; !ok {
				t.Errorf("removed: %s", k)
			}
		}
	}
	messages := map[string]int{}
	for _, e := range logs.All() {
		messages[e.Message]++
	}
	for _, want := range []string{
		"DRY_RUN: would download and install", // two entries, two passes
		"DRY_RUN: would remove the directory", // one directory, two passes
		"DRY_RUN: would report",               // one line a pass
	} {
		want2 := 2
		if want == "DRY_RUN: would download and install" {
			want2 = 4
		}
		if messages[want] != want2 {
			t.Errorf("%q logged %d times, want %d", want, messages[want], want2)
		}
	}
}

// T-5636: the same world, then a pass that is not a dry run.
func TestTheNextPassAfterADryRunInstallsAndCleansUp(t *testing.T) {
	w := dryRunWorld(t)
	cli.DryRun = true
	p := cli.RecordPass(t, unpacking(w))
	runOnePass()
	if len(p.Commands()) == 0 {
		t.Fatal("the dry pass read nothing")
	}
	cli.DryRun = false
	p = cli.RecordPass(t, unpacking(w))
	runOnePass()
	cmds := p.Commands()
	var pulled, upgraded, uninstalled, instdata bool
	for _, c := range cmds {
		joined := strings.Join(c.Args, " ")
		switch {
		case c.Program == cli.HelmApp && strings.HasPrefix(joined, "pull") && strings.Contains(joined, "charts/up"):
			pulled = true
		case c.Program == cli.HelmApp && c.Args[0] == "upgrade" && strings.Contains(joined, "workspace/ns-a---up/up"):
			upgraded = true
		case c.Program == cli.HelmApp && c.Args[0] == "uninstall" && strings.Contains(joined, "gone"):
			uninstalled = true
		case c.Program == cli.RearmCliApp && len(c.Args) > 1 && c.Args[1] == "instdata":
			instdata = true
		}
	}
	if !pulled || !upgraded || !uninstalled || !instdata {
		t.Errorf("pulled %v upgraded %v uninstalled %v instdata %v in %v", pulled, upgraded, uninstalled, instdata, cmds)
	}
	if got := strings.TrimSpace(readText(t, "workspace/ns-a---up/last_version")); got != "2.0.0" {
		t.Errorf("last_version %q", got)
	}
	if !exists(t, "workspace/ns-a---new") {
		t.Error("the new entry was not installed")
	}
	if exists(t, "workspace/ns-a---gone") {
		t.Error("the obsolete directory is still there")
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
