package cli_test

// TPF-365, mutation round 5 (mutant coder): the roles bullet of the README is
// checked against what the agent does, not against its own words. This file
// runs whole passes of the agent with the recorder in place of the programs and
// derives, from the commands, which request each of them sends to the cluster
// API: the kind, the namespace and the verb. The facts are the kubectl and Helm
// rules for the programs the agent starts (kubectl apply reads the object,
// creates it when it is absent and sends a patch when it differs; kubectl
// delete with a selector lists and deletes, and waits for an object with a
// finalizer by watching it; Helm's release storage is made of Secrets).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/relizaio/rearm-cd/cli"
	"github.com/relizaio/rearm-cd/controller"
)

const (
	rolesSecretsNs = "secrets-ns"
	rolesArgoNs    = "argo-ns"
	rolesAgentNs   = "agent-ns"
	helmStorage    = "Secret (Helm release storage)"
)

// roleFact is one request the agent sends: a verb on a kind in a namespace
// ("" is the cluster).
type roleFact struct{ ns, kind, verb string }

func (f roleFact) String() string { return f.verb + " " + f.kind + " in " + f.ns }

type roleFacts map[roleFact]bool

func (f roleFacts) add(ns, kind string, verbs ...string) {
	for _, v := range verbs {
		f[roleFact{ns, kind, v}] = true
	}
}

func (f roleFacts) sorted() []string {
	var out []string
	for k := range f {
		out = append(out, k.String())
	}
	sort.Strings(out)
	return out
}

// verbsOf are the verbs of one kind in one namespace.
func (f roleFacts) verbsOf(ns, kind string) []string {
	var out []string
	for k := range f {
		if k.ns == ns && k.kind == kind {
			out = append(out, k.verb)
		}
	}
	sort.Strings(out)
	return out
}

// kindsIn are the kinds the agent sends requests for in one namespace.
func (f roleFacts) kindsIn(ns string) []string {
	seen := map[string]bool{}
	for k := range f {
		if k.ns == ns {
			seen[k.kind] = true
		}
	}
	var out []string
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func manifestOf(data []byte) (kind, ns string) {
	var m struct {
		Kind     string `json:"kind"`
		Metadata struct {
			Namespace string `json:"namespace"`
		} `json:"metadata"`
	}
	if json.Unmarshal(data, &m) != nil {
		return "?", "?"
	}
	return m.Kind, m.Metadata.Namespace
}

func optionOf(args []string, prefix string) string {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, prefix); ok {
			return v
		}
	}
	return ""
}

// factsOf derives the requests of one command. files holds the manifests the
// agent applied from a file, read at the time of the command.
func factsOf(c cli.Rec, files map[string][]byte, into roleFacts) {
	a := c.Args
	switch {
	case c.Program == cli.KubectlApp && len(a) > 1 && (a[0] == "apply" || a[0] == "create" || a[0] == "replace") && strings.HasPrefix(a[1], "--filename="):
		var data []byte
		if f := optionOf(a, "--filename="); f == "-" {
			data = []byte(c.SecretInput)
		} else {
			data = files[f]
		}
		kind, ns := manifestOf(data)
		switch a[0] {
		case "apply":
			// kubectl apply reads the object and sends a patch when it differs
			// (or creates it when it is absent).
			into.add(ns, kind, "get", "create", "patch")
		case "create":
			into.add(ns, kind, "create")
		case "replace":
			// kubectl replace reads the live object for its resource version
			// and sends one update (PUT).
			into.add(ns, kind, "get", "update")
		}
	case c.Program == cli.KubectlApp && len(a) > 1 && a[0] == "get" && (a[1] == "secret" || a[1] == "deployment" || a[1] == "sealedsecrets.bitnami.com" || a[1] == "applications.argoproj.io"):
		kind := map[string]string{"secret": "Secret", "deployment": "Deployment", "sealedsecrets.bitnami.com": "SealedSecret", "applications.argoproj.io": "Application"}[a[1]]
		into.add(optionOf(a, "--namespace="), kind, "get")
	case c.Program == cli.KubectlApp && len(a) > 2 && a[0] == "delete":
		kind := map[string]string{"secret": "Secret", "sealedsecret": "SealedSecret", "application": "Application"}[a[1]]
		into.add(optionOf(a, "--namespace="), kind, "list", "delete")
		if a[1] == "application" {
			// The Application carries a finalizer, and kubectl waits for it.
			into.add(optionOf(a, "--namespace="), kind, "watch")
		}
	case c.Program == cli.KubectlApp && len(a) > 2 && a[0] == "get" && a[1] == "configmaps" && a[2] == "--all-namespaces":
		// Every namespace at once: the start's search for Argo CD without a value.
		into.add("*", "ConfigMap", "list")
	case c.Program == cli.KubectlApp && len(a) > 1 && a[0] == "get" && (a[1] == "configmap" || a[1] == "applications.argoproj.io"):
		// A read by name: Argo CD's settings at the start, an Application in a pass.
		kind := map[string]string{"configmap": "ConfigMap", "applications.argoproj.io": "Application"}[a[1]]
		into.add(optionOf(a, "--namespace="), kind, "get")
	case c.Program == cli.KubectlApp && len(a) > 1 && a[0] == "get" && (a[1] == "ns" || a[1] == "namespaces"):
		into.add("", "Namespace", "get", "list")
	case c.Program == cli.KubectlApp && len(a) > 1 && a[0] == "create" && a[1] == "ns":
		into.add("", "Namespace", "create")
	case c.Program == cli.HelmApp && len(a) > 0 && (a[0] == "upgrade" || a[0] == "uninstall"):
		into.add(optionOf(a, "--namespace="), helmStorage, "get", "list", "create", "update", "delete")
	case c.Program == cli.HelmApp && len(a) > 0 && a[0] == "list":
		into.add(optionOf(a, "--namespace="), helmStorage, "list")
	}
}

// rolesRig is a pass of the agent with a CREDS, a NOCREDS and an ECR
// deployment (ns-a---app1 to app3) and an obsolete one, in standalone or Argo
// CD mode, dry or not. The secrets namespace and the agent's own namespace are
// two different names, so that a request in the wrong one shows.
type rolesRig struct {
	t     *testing.T
	w     world
	files map[string][]byte
	// deployment is the answer to a read of the watcher's Deployment ("" fails).
	deployment string
	// argo: the Applications of an earlier version are in the cluster before
	// the first pass (seeded once).
	argo, seeded bool
}

func newRolesRig(t *testing.T, argo, dry bool) *rolesRig {
	t.Helper()
	inWorkspace(t)
	origSecrets, origAgent, origDry := cli.SecretsNamespace, cli.RearmCdNamespace, cli.DryRun
	t.Cleanup(func() { cli.SecretsNamespace, cli.RearmCdNamespace, cli.DryRun = origSecrets, origAgent, origDry })
	cli.SecretsNamespace, cli.RearmCdNamespace = rolesSecretsNs, rolesAgentNs
	if argo {
		cli.WithArgo(t)
		cli.SecretsNamespace = rolesArgoNs
	}
	cli.DryRun = dry
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		fmt.Fprint(w, `{"authorizationData":[{"authorizationToken":"`+r2Base64("AWS:tok")+`","proxyEndpoint":"`+r2EcrUrl+`"}]}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("AWS_ENDPOINT_URL_ECR", srv.URL)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent/config")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/nonexistent/credentials")
	cli.WriteRecord(t, "ns-a---gone", "ns-a", "gone", "registry.example.com/charts/gone")
	// Three charts of three names: without Argo CD the chart name is the
	// Helm release name, and two entries of one namespace may not share it.
	creds, ecr := credsEntry("ns-a---app1", chartAddress), credsEntry("ns-a---app3", ecrChartAddress+"c")
	if argo {
		// An Application needs the values of the pass in its directory.
		for g, chart := range map[string]string{"ns-a---app1": "shop", "ns-a---app2": "shopb", "ns-a---app3": "shopc"} {
			installed(t, g, chart, "1.2.3")
			if err := os.WriteFile("workspace/"+g+"/install-values.yaml", []byte("a: 1\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return &rolesRig{t: t, argo: argo, w: world{export: cli.ExportJSON(creds, entry("ns-a---app2", chartAddress+"b"), ecr), namespaces: "ns-a"}}
}

// pass runs one pass. deny gives the standard error of a command that the
// role forbids (and whether it does).
func (r *rolesRig) pass(deny func(program string, args []string) (string, bool)) *cli.PassRecorder {
	r.t.Helper()
	r.files = map[string][]byte{}
	p := cli.RecordPassErr(r.t, func(program string, args []string) (string, string, bool) {
		joined := strings.Join(args, " ")
		if deny != nil {
			if stderr, forbidden := deny(program, args); forbidden {
				return "", stderr, true
			}
		}
		switch {
		case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops delsecrets"):
			typ := "NOCREDS"
			for hash, answer := range map[string]string{cli.DigestOfGoodChart("shop"): "CREDS", cli.DigestOfGoodChart("shopc"): "ECR"} {
				if strings.Contains(joined, hash) {
					typ = answer
				}
			}
			return `{"deliverableDownloadSecrets":{"login":"u","password":"p","type":"` + typ + `"}}`, "", false
		case program == string(cli.RearmCliApp) && strings.HasPrefix(joined, "devops replacetags"):
			// The values of the pass are the same on every pass.
			if out := optionOf(args, "--outfile="); out != "" {
				if err := os.WriteFile(out, []byte("a: 1\n"), 0600); err != nil {
					r.t.Errorf("the values of the pass: %v", err)
				}
			}
		case program == string(cli.KubectlApp) && strings.HasPrefix(joined, "get deployment") && r.deployment != "":
			return r.deployment, "", false
		case program == string(cli.KubectlApp) && len(args) > 1 && strings.HasPrefix(args[1], "--filename=workspace/"):
			if data, err := os.ReadFile(strings.TrimPrefix(args[1], "--filename=")); err == nil {
				r.files[strings.TrimPrefix(args[1], "--filename=")] = data
			}
		}
		out, failed := r.w.answer(program, args)
		return out, "", failed
	})
	if r.argo && !r.seeded {
		// The Applications an earlier version wrote, with the agent's two
		// labels: the first pass takes each over (adoption KNOWN, last_version
		// is there) and applies it, and every later pass reads it by name.
		r.seeded = true
		for i, g := range []string{"ns-a---app1", "ns-a---app2", "ns-a---app3"} {
			p.Cluster().Put("applications.argoproj.io", rolesArgoNs, g, fmt.Sprintf(`{"apiVersion":"argoproj.io/v1alpha1","kind":"Application",`+
				`"metadata":{"name":%q,"namespace":%q,"uid":"5555555%d-5555-4555-8555-555555555555","labels":{"reliza.io/type":"cdresource","reliza.io/name":%q}}}`, g, rolesArgoNs, i, g))
		}
	}
	controller.RunPass()
	return p
}

// rolesPasses are the facts of two passes of one scenario.
type rolesPasses struct {
	facts roleFacts
	cmds  [][]cli.Rec
}

func runRolesScenario(t *testing.T, argo, dry bool) rolesPasses {
	t.Helper()
	rig := newRolesRig(t, argo, dry)
	out := rolesPasses{facts: roleFacts{}}
	for pass := 0; pass < 2; pass++ {
		p := rig.pass(nil)
		for _, c := range p.Full() {
			factsOf(c, rig.files, out.facts)
		}
		out.cmds = append(out.cmds, p.Full())
	}
	return out
}
