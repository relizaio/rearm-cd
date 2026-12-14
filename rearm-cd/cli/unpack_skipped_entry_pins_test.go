package cli

import (
	"strings"
	"testing"
)

// T-4 of the TPF-359 mutant tester: the data of a skipped entry (a regular
// file named . or ./) is read to reach the next header, so it counts toward
// the unpacked limit like the data of every other entry.
func TestTheDataOfASkippedEntryCountsTowardTheUnpackedLimit(t *testing.T) {
	for _, skipped := range []string{".", "./."} {
		t.Run("name "+skipped, func(t *testing.T) {
			// header 512 + data 100, then header 512 + a file of 0 bytes: 1124.
			entries := []tarEntry{{name: skipped, body: strings.Repeat("x", 100)}, {name: "shop/Chart.yaml"}}
			limits(t, 1124, 10000)
			dir, d := storedIn(t, buildArchive(t, entries...))
			if err := d.unpackChartArchive("shop"); err != nil {
				t.Fatalf("at the limit: %v", err)
			}
			if !exists(dir + "shop/Chart.yaml") {
				t.Error("the file is not unpacked")
			}
			limits(t, 1123, 10000)
			dir, d = storedIn(t, buildArchive(t, entries...))
			assertRefused(t, d.unpackChartArchive("shop"))
			if exists(dir + "shop") {
				t.Error("the chart directory is there")
			}
		})
	}
	t.Run("a big skipped entry alone", func(t *testing.T) {
		limits(t, 4096, 10000)
		dir, d := storedIn(t, buildArchive(t, tarEntry{name: ".", body: strings.Repeat("x", 1<<20)}, tarEntry{name: "shop/Chart.yaml"}))
		assertRefused(t, d.unpackChartArchive("shop"))
		if exists(dir + "shop") {
			t.Error("the chart directory is there")
		}
	})
}
