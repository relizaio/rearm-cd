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

// Mutation pins of TPF-397, the set the cleanup takes: every obsolete
// directory however many there are, whatever its name looks like, in the
// order of the whole names.

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

// removalsOf are the commands that remove one deployment, in their order.
func removalsOf(ns, name, release string) []cli.Rec {
	found := []cli.Rec{cli.CmdOf(cli.HelmApp, "uninstall", "--namespace="+ns, "--ignore-not-found", "--", release)}
	kinds := [][2]string{{"sealedsecret", name}, {"sealedsecret", "ecr-" + name}, {"secret", name}}
	if len(name) > 59 {
		// ecr-<name> cannot be a label value: no such object was made.
		kinds = [][2]string{{"sealedsecret", name}, {"secret", name}}
	}
	for _, d := range kinds {
		found = append(found, cli.CmdOf(cli.KubectlApp, "delete", d[0], "--selector=reliza.io/type=cdresource,reliza.io/name="+d[1], "--namespace=rearm-cd"))
	}
	return found
}

type obsoleteDir struct{ name, release string }

// assertAllRemoved runs a pass without a failure over the directories, given
// in the order of their removal, and compares everything the cleanup did.
func assertAllRemoved(t *testing.T, dirs []obsoleteDir) {
	inWorkspace(t)
	installed(t, "ns-a---ok1", "ok", "1.2.3")
	want := []cli.Rec{}
	for _, d := range dirs {
		ns, product, _ := strings.Cut(d.name, "---")
		cli.WriteRecord(t, d.name, ns, product, "registry.example.com/charts/"+d.release)
		want = append(want, removalsOf(ns, d.name, d.release)...)
	}
	p := pass(t, world{export: cli.ExportJSON(entry("ns-a---ok1", okChart)), namespaces: "ns-a"})
	if got := removals(p.Commands()); !reflect.DeepEqual(got, want) {
		t.Errorf("%d removal commands, want %d\n got %v\nwant %v", len(got), len(want), got, want)
	}
	for _, d := range dirs {
		if exists(t, "workspace/"+d.name) {
			t.Errorf("%s was not removed", d.name)
		}
	}
	if !exists(t, "workspace/ns-a---ok1") {
		t.Error("the deployment of the export was removed")
	}
	if got := p.Events(); len(got) != 0 {
		t.Errorf("events %+v", got)
	}
}

// More than the bound of the hold events, and more than a hundred.
func TestEveryOneOfManyObsoleteDirectoriesIsRemoved(t *testing.T) {
	var dirs []obsoleteDir
	for i := 0; i < 120; i++ {
		release := fmt.Sprintf("g%03d", i)
		dirs = append(dirs, obsoleteDir{"ns-a---" + release, release})
	}
	assertAllRemoved(t, dirs)
}

// The longest name a deployment can have, 63 characters.
func TestAnObsoleteDirectoryWithTheLongestNameIsRemoved(t *testing.T) {
	name := "ns-a---" + strings.Repeat("x", 56)
	if _, err := cli.ParseDirectoryName(name + "x"); err == nil {
		t.Fatal("the name is not the longest")
	}
	assertAllRemoved(t, []obsoleteDir{{name, "long"}})
}

// The agent's own directory is told by its whole name, not by its length.
func TestAnObsoleteNameAsLongAsTheAgentsOwnIsRemoved(t *testing.T) {
	assertAllRemoved(t, []obsoleteDir{
		{"bearm-cd---rearm-cd", "first"},
		{"rearm-cd---rearm-ce", "last"},
	})
}

// The order is that of the whole names, whatever their namespaces: a---z is
// before a-b---a, though its release is after.
func TestObsoleteDirectoriesOfTwoNamespacesGoInTheOrderOfTheirNames(t *testing.T) {
	assertAllRemoved(t, []obsoleteDir{{"a---z", "z"}, {"a-b---a", "a"}})
}
