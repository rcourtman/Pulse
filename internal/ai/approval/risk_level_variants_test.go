package approval

import "testing"

// Option order and apt-get do not change a command's risk label.
func TestDestructiveCommandVariantsAreNotShownAsLowRisk(t *testing.T) {
	for command, want := range map[string]RiskLevel{
		"rm -fr /srv/data":                   RiskHigh,
		"rm -rfv /srv/data":                  RiskHigh,
		"rm -f -r /srv/data":                 RiskHigh,
		"rm --force --recursive /srv/data":   RiskHigh,
		"rm -r /srv/data":                    RiskHigh,
		"apt-get purge postgresql":           RiskHigh,
		"apt-get -y remove postgresql":       RiskHigh,
		"apt-get install htop":               RiskMedium,
		"apt -y upgrade":                     RiskMedium,
		"rm -f /tmp/report-r.txt":            RiskLow,
		"apt list --upgradable":              RiskLow,
		"journalctl -u confirm -r -n 20":     RiskLow,
		"apt-get --simulate dist-upgrade -s": RiskLow,
	} {
		if got := AssessRiskLevel(command, "vm"); got != want {
			t.Errorf("AssessRiskLevel(%q) = %s, want %s", command, got, want)
		}
	}
}
