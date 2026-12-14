package cli

// TPF-365, mutation round 4 (mutant coder): ECR_ADDRESS is a rule of its own.
// It is not one of the rules of a value of the export, so the fixed order of
// those rules does not hold it, and its sentence belongs to it alone: a list
// of rules that holds it with another rule gets the general sentence.

import (
	"reflect"
	"strings"
	"testing"
)

func TestEcrAddressIsNoRuleOfAValueAndItsSentenceBelongsToItAlone(t *testing.T) {
	if got := sortRules([]Rule{RuleEcrAddress, RuleGroup, RuleVersion}); !reflect.DeepEqual(got, []Rule{RuleGroup, RuleVersion}) {
		t.Errorf("the fixed order holds %v", got)
	}
	if got := sortRules([]Rule{RuleEcrAddress}); len(got) != 0 {
		t.Errorf("the fixed order holds %v for ECR_ADDRESS alone", got)
	}
	if got := refusalMessage([]Rule{RuleEcrAddress}); got != ecrAddressSentence {
		t.Errorf("the sentence of ECR_ADDRESS alone is\n%s", got)
	}
	others := append([]Rule{RuleTypeConflict, RuleOwnChartType}, ruleOrder...)
	for _, other := range others {
		for _, list := range [][]Rule{{RuleEcrAddress, other}, {other, RuleEcrAddress}} {
			got := refusalMessage(list)
			if got == ecrAddressSentence || !strings.HasPrefix(got, "refused by rearm-cd before any command, rules "+string(list[0])+", "+string(list[1])+".") {
				t.Errorf("%v gave\n%s", list, got)
			}
		}
	}
}
