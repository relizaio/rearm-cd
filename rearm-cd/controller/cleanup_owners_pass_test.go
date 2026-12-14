package controller

// TPF-359 mutation round 7: the owners of a pass are made once, and only when an obsolete directory
// holds a record. They are read from the files of the marked directories, so the one visible trace
// is the error line of a record that cannot be read (a marked directory whose record is a link). The
// log of the package cli cannot be replaced from here, so the pass runs in a copy of the test binary
// and its standard error is read. The programs of the cleanup are not there (they fail); the pass
// does not depend on that.

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
)

const ownersCaseEnv = "REARM_CD_OWNERS_PASS_CASE"

// TestOwnersPassHelper is the pass of the child process: it does nothing in a normal run.
func TestOwnersPassHelper(t *testing.T) {
	c := os.Getenv(ownersCaseEnv)
	if c == "" {
		t.Skip("only the child process of TestTheOwnersOfAPassAreMadeOnceAndOnlyWhenAnObsoleteDirectoryHoldsARecord runs it")
	}
	t.Chdir(t.TempDir())
	cli.SecretsNamespace, cli.RearmCdNamespace = "rearm-cd", "rearm-cd"
	var obsolete []cli.DeploymentName
	existing := map[cli.DeploymentName]bool{}
	for _, n := range []string{"one", "two"} {
		name, err := cli.ParseDirectoryName("ns-a---" + n)
		if err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(name.Dir(), 0700)
		if c == "records" {
			rec := `{"Name":"ns-a---` + n + `","Namespace":"ns-a","ArtUri":"registry.example.com/charts/` + n + `"}`
			os.WriteFile(name.Dir()+"recorded-deployed-data.json", []byte(rec), 0600)
		}
		obsolete = append(obsolete, name)
		existing[name] = false
	}
	linked, _ := cli.ParseDirectoryName("ns-a---linked")
	os.MkdirAll(linked.Dir(), 0700)
	os.WriteFile("workspace/target.json", []byte("{}"), 0600)
	os.Symlink("../target.json", linked.Dir()+"recorded-deployed-data.json")
	existing[linked] = true
	deleteObsoleteDeployments(obsolete, existing, nil)
}

func TestTheOwnersOfAPassAreMadeOnceAndOnlyWhenAnObsoleteDirectoryHoldsARecord(t *testing.T) {
	const line = "Failed to read the record of an obsolete deployment: "
	for _, c := range []struct {
		what string
		env  string
		want int
	}{
		{"two obsolete directories with a record", "records", 1},
		{"two obsolete directories without a record", "norecords", 0},
	} {
		t.Run(c.what, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestOwnersPassHelper$", "-test.count=1")
			cmd.Env = append(os.Environ(), ownersCaseEnv+"="+c.env)
			cmd.Dir = t.TempDir()
			out, _ := cmd.CombinedOutput()
			if n := strings.Count(string(out), line); n != c.want {
				t.Errorf("%d lines for a record that cannot be read, want %d", n, c.want)
			}
			if !strings.Contains(string(out), "Cleanup of an obsolete deployment failed") && !strings.Contains(string(out), "no release or Application is removed") {
				t.Errorf("the pass did not reach the cleanup: %.300s", out)
			}
		})
	}
}
