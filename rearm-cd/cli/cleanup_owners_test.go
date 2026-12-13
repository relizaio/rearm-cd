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
package cli

// The owners of a pass, each kind on its own, and what the cleanup of one
// directory gives back. OwnersOfPass and DeleteObsoleteDeployment are called
// directly; no program starts, the recorder answers.

import (
	"errors"
	"os"
	"testing"
)

// obsoleteWithRecord writes the record of a directory as an install would.
func obsoleteWithRecord(t *testing.T, name, ns, address string) DeploymentName {
	t.Helper()
	rd := uncheckedDeployment(name, ns, "p", address, goldenVersion, goldenValues, goldenAppVer)
	if err := os.MkdirAll(rd.Name.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	RecordDeployedData(rd.Name.Dir(), rd)
	return rd.Name
}

func ownerDeletes(name string) []rec {
	var out []rec
	for _, d := range []struct{ kind, name string }{{"sealedsecret", name}, {"sealedsecret", "ecr-" + name}, {"secret", name}} {
		out = append(out, cmdOf(KubectlApp, "delete", d.kind, "--selector=reliza.io/type=cdresource,reliza.io/name="+d.name, "--namespace="+goldenAgentNs))
	}
	return out
}

// Every kind of owner keeps the release on its own, and what is no owner does
// not: a test fails when any one kind is dropped from OwnersOfPass, or when
// the directory itself counts as its own owner.
func TestEachKindOfOwnerKeepsTheReleaseOnItsOwn(t *testing.T) {
	uninstall := cmdOf(HelmApp, "uninstall", "--namespace="+goldenNs, "--ignore-not-found", "--", goldenChart)
	for _, c := range []struct {
		name  string
		build func(t *testing.T) ReleaseOwners
		kept  bool
	}{
		{"a managed entry of another name", func(t *testing.T) ReleaseOwners {
			return OwnersOfPass([]RearmDeployment{*uncheckedDeployment("ns-a---new-shop", goldenNs, "p", goldenChartUri, goldenVersion, goldenValues, goldenAppVer)}, nil)
		}, true},
		{"a managed entry of the type UNINSTALL", func(t *testing.T) ReleaseOwners {
			rd := uncheckedDeployment("ns-a---new-shop", goldenNs, "p", goldenChartUri, goldenVersion, goldenValues, goldenAppVer)
			rd.IntegrationType = TypeUninstall
			return OwnersOfPass([]RearmDeployment{*rd}, nil)
		}, false},
		{"a managed entry of the directory's own name", func(t *testing.T) ReleaseOwners {
			return OwnersOfPass([]RearmDeployment{*uncheckedDeployment(goldenName, goldenNs, "p", goldenChartUri, goldenVersion, goldenValues, goldenAppVer)}, nil)
		}, false},
		{"a marked directory with a good record", func(t *testing.T) ReleaseOwners {
			other := obsoleteWithRecord(t, "ns-a---new-shop", goldenNs, goldenChartUri)
			return OwnersOfPass(nil, []DeploymentName{other})
		}, true},
		{"a marked directory without a record", func(t *testing.T) ReleaseOwners {
			if err := os.MkdirAll("workspace/ns-a---new-shop", 0700); err != nil {
				t.Fatal(err)
			}
			return OwnersOfPass(nil, []DeploymentName{uncheckedName("ns-a---new-shop")})
		}, false},
		{"the directory itself as a marked one", func(t *testing.T) ReleaseOwners {
			return OwnersOfPass(nil, []DeploymentName{uncheckedName(goldenName)})
		}, false},
		{"no owner at all", func(t *testing.T) ReleaseOwners {
			return OwnersOfPass(nil, nil)
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			name := obsoleteWithRecord(t, goldenName, goldenNs, goldenChartUri)
			owners := c.build(t)
			r := record(t, nil)
			if err := DeleteObsoleteDeployment(name, owners); err != nil {
				t.Fatalf("the cleanup failed: %v", err)
			}
			want := ownerDeletes(goldenName)
			if !c.kept {
				want = append([]rec{uninstall}, want...)
			}
			assertCommands(t, r, want...)
			if exists(goldenDir) {
				t.Error("the directory is still there")
			}
		})
	}
}

// The agent and the watcher own their releases only in the agent's namespace:
// a record of another namespace whose chart ends in rearm-cd or rearm-watcher
// is uninstalled like any other.
func TestTheAgentsReleaseNamesKeepNothingInAnotherNamespace(t *testing.T) {
	for _, chart := range []string{"rearm-cd", "rearm-watcher"} {
		t.Run(chart, func(t *testing.T) {
			withAgentState(t)
			t.Chdir(t.TempDir())
			name := obsoleteWithRecord(t, "ns-a---"+chart, goldenNs, "registry.example.com/library/"+chart)
			r := record(t, nil)
			if err := DeleteObsoleteDeployment(name, OwnersOfPass(nil, nil)); err != nil {
				t.Fatalf("the cleanup failed: %v", err)
			}
			assertCommands(t, r, append([]rec{cmdOf(HelmApp, "uninstall", "--namespace="+goldenNs, "--ignore-not-found", "--", chart)}, ownerDeletes("ns-a---"+chart)...)...)
		})
	}
}

// The cleanup of a directory gives back the failure of its first failed step
// (phase HELM_UNINSTALL, the program's standard error as the detail), and nil
// when every step worked.
func TestTheCleanupOfADirectoryGivesBackItsFailure(t *testing.T) {
	withAgentState(t)
	t.Chdir(t.TempDir())
	DrainDeployFailures()
	name := obsoleteWithRecord(t, goldenName, goldenNs, goldenChartUri)
	record(t, func(c command, _ int) (runResult, error) {
		if c.program == HelmApp {
			return failWith("uninstall: progress", "uninstall: cluster unreachable")
		}
		return runResult{}, nil
	})
	err := DeleteObsoleteDeployment(name, ReleaseOwners{})
	var pe *PhaseError
	if !errors.As(err, &pe) || pe.Phase != PhaseHelmUninstall || pe.Detail != "uninstall: cluster unreachable" {
		t.Errorf("the failed cleanup gave back %#v, want a %s phase error with the standard error as its detail", err, PhaseHelmUninstall)
	}
	DrainDeployFailures()

	record(t, nil)
	if err := DeleteObsoleteDeployment(name, ReleaseOwners{}); err != nil {
		t.Errorf("the cleanup that worked gave back %v", err)
	}
	if exists(goldenDir) {
		t.Error("the directory is still there")
	}
}
