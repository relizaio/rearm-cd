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

// The integration type of a deployment name. The type is decided by one rule
// that reads no position: every application component of the export whose
// derived name is the deployment's name may vote, NONE to hold and UNINSTALL
// to remove. No vote gives a managed deployment, votes of one kind give that
// kind, and votes of both kinds are a conflict, which refuses the entry (rule
// TYPE_CONFLICT). The agent's own entry, the Helm release rearm-cd in the
// namespace rearm-cd, is always managed: a type set for it is not applied and
// is reported (rule OWN_CHART_TYPE). This file holds the only place where a
// text becomes an IntegrationType; a guard test keeps it so.

import (
	cdx "github.com/CycloneDX/cyclonedx-go"
)

// IntegrationType is what the agent does with the deployments of a name. Its
// texts are the words the record recorded-deployed-data.json keeps.
type IntegrationType string

const (
	TypeManaged   IntegrationType = ""          // no component votes: installed or upgraded
	TypeNone      IntegrationType = "NONE"      // hold: marked as seen, nothing else
	TypeUninstall IntegrationType = "UNINSTALL" // remove: left unmarked for the cleanup
)

// integrationTypeProperty is the property of an application component that
// carries its integration type.
const integrationTypeProperty = "reliza:devops:integrationType"

// The agent's own entry: the name under which ReARM exports the agent's own
// chart and the last part of that chart's address. Together they are the Helm
// release rearm-cd in the namespace rearm-cd. ReARM writes the group
// rearm-cd---ReARM CD and the address registry.relizahub.com/library/rearm-cd
// as constants of its own.
const (
	ownDeploymentName = "rearm-cd---rearm-cd"
	ownChartPart      = "rearm-cd"
)

// IsOwnDirectory says whether a deployment directory is the agent's own. The
// cleanup never takes it: the agent does not remove its own release.
func IsOwnDirectory(name DeploymentName) bool {
	return name.String() == ownDeploymentName
}

// The rules of the type rule. They name no value, as every rule does.
const (
	RuleTypeConflict Rule = "TYPE_CONFLICT"
	RuleOwnChartType Rule = "OWN_CHART_TYPE"
)

// isOwnEntry says whether a chart entry is the agent's own: its derived name
// and the last part of its chart address, both compared exactly.
func isOwnEntry(derivedText string, chartAddress string) bool {
	return derivedText == ownDeploymentName && lastPart(chartAddress) == ownChartPart
}

// typeVotes are the two facts about one derived name: some application
// component of that name votes to hold, some votes to remove.
type typeVotes struct {
	hold, remove bool
}

// componentVotes are the votes of one component. Only the exact words NONE
// and UNINSTALL vote; any other text, an empty one or no such property is no
// vote. A component that carries the property twice casts both.
func componentVotes(comp cdx.Component) typeVotes {
	var v typeVotes
	if comp.Properties == nil {
		return v
	}
	for _, prop := range *comp.Properties {
		if prop.Name != integrationTypeProperty {
			continue
		}
		switch IntegrationType(prop.Value) {
		case TypeNone:
			v.hold = true
		case TypeUninstall:
			v.remove = true
		}
	}
	return v
}

func (v typeVotes) any() bool { return v.hold || v.remove }

// votesByName walks every application component of the export once and gives,
// per derived name, whether any of them votes to hold and whether any votes to
// remove. Where a component stands, and how many vote, is not read.
func votesByName(components []cdx.Component) map[string]typeVotes {
	votes := make(map[string]typeVotes)
	for _, comp := range components {
		if comp.Type != cdx.ComponentTypeApplication {
			continue
		}
		key := derivedText(comp.Group)
		v := votes[key]
		cast := componentVotes(comp)
		v.hold = v.hold || cast.hold
		v.remove = v.remove || cast.remove
		votes[key] = v
	}
	return votes
}

// verdict is the type of a name: managed without votes, NONE or UNINSTALL with
// votes of one kind, and a conflict with votes of both kinds. A conflict is no
// type of a deployment: its entry is refused.
func (v typeVotes) verdict() (t IntegrationType, conflict bool) {
	switch {
	case v.hold && v.remove:
		return TypeManaged, true
	case v.hold:
		return TypeNone, false
	case v.remove:
		return TypeUninstall, false
	}
	return TypeManaged, false
}
