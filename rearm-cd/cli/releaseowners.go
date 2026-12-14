package cli

// releaseKept is the info line of a cleanup that leaves a Helm release to
// another owner.
const releaseKept = "release kept, another deployment runs it"

// releaseOwner is one runner of a Helm release: the name that owns it and the
// pair that makes the release without Argo CD, the namespace and the last part
// of the chart address.
type releaseOwner struct {
	name      string
	namespace string
	chart     string
}

// ReleaseOwners are the owners of the releases in one pass. The zero value
// has none.
type ReleaseOwners struct {
	list []releaseOwner
}

func (o *ReleaseOwners) add(name, namespace, chart string) {
	o.list = append(o.list, releaseOwner{name: name, namespace: namespace, chart: chart})
}

// otherThan gives the name of an owner of the release (namespace, chart) that
// is not the directory except.
func (o ReleaseOwners) otherThan(except DeploymentName, namespace string, chart ChartPart) (string, bool) {
	for _, w := range o.list {
		if w.name != except.String() && w.namespace == namespace && w.chart == chart.String() {
			return w.name, true
		}
	}
	return "", false
}

// OwnersOfPass makes the owners of the releases of a pass, without Argo CD:
// the managed entries (any type but UNINSTALL), the marked directories whose
// own record passes the rule RECORD (a held or a refused entry counts by what
// the agent recorded for it, never by its export values), and the agent's own
// release and the watcher's. With Argo CD there are none: the Application is found
// by the label of the directory's own name. It reads files and starts nothing.
func OwnersOfPass(managed []RearmDeployment, marked []DeploymentName) ReleaseOwners {
	var owners ReleaseOwners
	if !isStandalone() {
		return owners
	}
	for i := range managed {
		rd := &managed[i]
		if rd.IntegrationType == TypeUninstall {
			continue
		}
		owners.add(rd.Name.String(), rd.Namespace.String(), GetChartNameFromDeployment(rd))
	}
	for _, name := range marked {
		d, err := openDeployment(name.Dir())
		if err != nil {
			continue
		}
		if d.exists(RecordedDeloyedData) {
			if chart, ok := checkedRecord(d, name); ok {
				owners.add(name.String(), name.Namespace().String(), chart.String())
			}
		}
		d.Close()
	}
	owners.add("rearm-cd", RearmCdNamespace, ownChartPart)
	owners.add("rearm-cd", RearmCdNamespace, watcherReleaseName)
	return owners
}

// HasRecord says whether the directory of a name holds a record file.
func HasRecord(name DeploymentName) bool {
	d, err := openDeployment(name.Dir())
	if err != nil {
		return false
	}
	defer d.Close()
	return d.exists(RecordedDeloyedData)
}
