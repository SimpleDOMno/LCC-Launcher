package launcher

import (
	"strings"
	"testing"
)

func TestInstallStringsComplete(t *testing.T) {
	for _, row := range installTable {
		if len(row) != len(installTrOrder)+1 {
			t.Errorf("%q: %d columns, want %d", row[0], len(row), len(installTrOrder)+1)
			continue
		}
		verbs := strings.Count(row[0], "%s")
		for i, v := range row[1:] {
			if v == "" {
				t.Errorf("%q: empty %s", row[0], installTrOrder[i])
			}
			if strings.Count(v, "%s") != verbs {
				t.Errorf("%q: %s has %d %%s, want %d", row[0], installTrOrder[i], strings.Count(v, "%s"), verbs)
			}
		}
	}
	for _, l := range SupportedLauncherLanguages() {
		if l != "en" && TrCount(l) != len(installTable) {
			t.Errorf("%s: %d of %d strings", l, TrCount(l), len(installTable))
		}
	}
	if Tr("de", "unknown string") != "unknown string" || Tr("xx", "Install") != "Install" || Tr("de", "Install") != "Installieren" {
		t.Error("Tr fallback")
	}
}
