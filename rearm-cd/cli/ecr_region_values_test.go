package cli

// TPF-365, mutation round 4 (mutant coder): the region of an ECR registry,
// with the region names that exist and the shapes a chart address can have.
// Every row is a chart address that the export's rule CHART_ADDRESS accepts.

import (
	"strings"
	"testing"
)

func TestTheRegionIsTakenFromEveryShapeOfRegionNameAChartAddressCanHold(t *testing.T) {
	account := "123456789012"
	for _, c := range []struct{ address, region string }{
		// Regions of the partitions: fourteen letters, four-letter prefix, two or
		// three words, a digit at the end, the China suffix.
		{account + ".dkr.ecr.ap-southeast-1.amazonaws.com/charts/shop", "ap-southeast-1"},
		{account + ".dkr.ecr.ap-southeast-4.amazonaws.com/charts/shop", "ap-southeast-4"},
		{account + ".dkr.ecr.eusc-de-east-1.amazonaws.com/charts/shop", "eusc-de-east-1"},
		{account + ".dkr.ecr.il-central-1.amazonaws.com/charts/shop", "il-central-1"},
		{account + ".dkr.ecr.me-south-1.amazonaws.com/charts/shop", "me-south-1"},
		{account + ".dkr.ecr.sa-east-1.amazonaws.com/charts/shop", "sa-east-1"},
		{account + ".dkr.ecr-fips.us-gov-east-1.amazonaws.com/charts/shop", "us-gov-east-1"},
		{account + ".dkr.ecr.cn-northwest-1.amazonaws.com.cn/charts/shop", "cn-northwest-1"},
		// Capitals, a scheme, a port and a path with capitals, dots and dashes.
		{"oci://" + account + ".DKR.ECR-FIPS.US-GOV-WEST-1.AMAZONAWS.COM:5000/Charts/Shop.v2-rc", "us-gov-west-1"},
		{"https://" + account + ".dkr.ecr.eu-west-3.amazonaws.com:443/A.b-c_d/e", "eu-west-3"},
		{"http://000000000123.dkr.ecr.AP-NORTHEAST-3.amazonaws.com/x", "ap-northeast-3"},
		// A number of two digits, and a name of one letter: the form is
		// [a-z0-9-]+ and nothing else is checked of it.
		{account + ".dkr.ecr.us-east-10.amazonaws.com/charts/shop", "us-east-10"},
		{account + ".dkr.ecr.a.amazonaws.com/charts/shop", "a"},
		// A label of 63 letters, and one longer: the address allows both, so the
		// rule must not bound the region.
		{account + ".dkr.ecr." + strings.Repeat("r", 63) + ".amazonaws.com/charts/shop", strings.Repeat("r", 63)},
		{account + ".dkr.ecr." + strings.Repeat("r", 100) + ".amazonaws.com/charts/shop", strings.Repeat("r", 100)},
	} {
		if _, err := parseChartAddress(c.address, false); err != nil {
			t.Errorf("%q is not a chart address the export accepts: %v", c.address, err)
			continue
		}
		got, err := ecrRegion(uncheckedAddress(c.address))
		if err != nil || got != c.region {
			t.Errorf("%q: region %q, error %v, want %q", c.address, got, err, c.region)
		}
	}
}
