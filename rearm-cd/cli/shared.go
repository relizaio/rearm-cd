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
package cli

// The two rules for entries that share what the agent derives from a name.
// Entries are decided per deployment name, after every entry was decoded and
// before anything is written or run:
//
//   - SHARED_NAME (every mode): the accepted entries of one deployment name
//     are not all equal in chart address, version and digest. Equal entries
//     (twins) stay accepted.
//   - SHARED_RELEASE (standalone mode only, where the chart part is the Helm
//     release name): two deployment names have entries with one namespace and
//     one chart part, or an entry that is not the agent's own stands in the
//     agent's namespace on the chart part of the agent or of its watcher.
//
// Every entry of a name that breaks a rule is refused. The agent's own entry
// is never refused by these rules. No state is kept between passes.

// The rules of the shared name and the shared release. They name no value.
const (
	RuleSharedName    Rule = "SHARED_NAME"
	RuleSharedRelease Rule = "SHARED_RELEASE"
)

// sharedMember is an accepted entry that takes part in the rules, with what
// refuseEntry needs when the entry is refused.
type sharedMember struct {
	at      int // position in DecodedExport.Deployments
	rd      RearmDeployment
	group   string
	derived string
	own     bool
}

// sharedRelease is the pair that names a Helm release without Argo CD.
type sharedRelease struct {
	namespace string
	part      string
}

// refuseShared takes the members of every name that breaks a rule out of
// d.Deployments and refuses them. members are the entries of d.Deployments
// that came from a Helm entry with a chart, in the export's order.
func refuseShared(d *DecodedExport, members []sharedMember, standalone bool) {
	if len(members) == 0 {
		return
	}
	byName := make(map[string][]int)
	for i, m := range members {
		byName[m.derived] = append(byName[m.derived], i)
	}

	// The rules are decided for a name; every member of it that is not the
	// agent's own entry carries them.
	broken := make(map[string][]Rule)
	mark := func(name string, rule Rule) {
		for _, r := range broken[name] {
			if r == rule {
				return
			}
		}
		broken[name] = append(broken[name], rule)
	}

	for name, idxs := range byName {
		if membersDiffer(members, idxs) {
			mark(name, RuleSharedName)
		}
	}

	if standalone {
		holders := make(map[sharedRelease]map[string]bool)
		for _, m := range members {
			rel := releaseOf(m)
			if holders[rel] == nil {
				holders[rel] = make(map[string]bool)
			}
			holders[rel][m.derived] = true
		}
		for _, m := range members {
			if m.own {
				continue
			}
			rel := releaseOf(m)
			if len(holders[rel]) > 1 || holdsAgentRelease(rel) {
				mark(m.derived, RuleSharedRelease)
			}
		}
	}

	refused := func(m sharedMember) bool {
		return !m.own && len(broken[m.derived]) > 0
	}
	gone := make(map[int]bool)
	for _, m := range members {
		if refused(m) {
			gone[m.at] = true
		}
	}
	if len(gone) == 0 {
		return
	}
	kept := make([]RearmDeployment, 0, len(d.Deployments))
	for at, rd := range d.Deployments {
		if !gone[at] {
			kept = append(kept, rd)
		}
	}
	d.Deployments = kept
	for _, m := range members {
		if !refused(m) {
			continue
		}
		ns := m.rd.Namespace
		refuseEntry(d, m.group, m.derived, sortRules(broken[m.derived]), &ns)
	}
}

// releaseOf is the Helm release a member names without Argo CD.
func releaseOf(m sharedMember) sharedRelease {
	return sharedRelease{namespace: m.rd.Namespace.String(), part: m.rd.ArtUri.Part().String()}
}

// holdsAgentRelease says whether the pair is the release of the agent itself
// or of its watcher.
func holdsAgentRelease(rel sharedRelease) bool {
	return rel.namespace == RearmCdNamespace && (rel.part == ownChartPart || rel.part == watcherReleaseName)
}

// membersDiffer says whether the members at idxs are not all equal in chart
// address, version and digest.
func membersDiffer(members []sharedMember, idxs []int) bool {
	first := members[idxs[0]].rd
	for _, i := range idxs[1:] {
		rd := members[i].rd
		if rd.ArtUri.String() != first.ArtUri.String() ||
			rd.ArtVersion.String() != first.ArtVersion.String() ||
			rd.ArtHash.String() != first.ArtHash.String() {
			return true
		}
	}
	return false
}
