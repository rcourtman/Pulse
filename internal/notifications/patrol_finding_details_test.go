package notifications

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// The title alone does not say why a finding matters or what to do about it.
func TestPatrolFindingMessagesExplainTheFinding(t *testing.T) {
	t.Parallel()
	finding := &alerts.Alert{
		ID: "patrol-finding-1", Type: "patrol_finding", Level: alerts.AlertLevelWarning,
		ResourceName: "media", Message: "Backups of media stopped", StartTime: time.Now(),
		Metadata: map[string]interface{}{
			"description":    "The last good backup\nis 9 days old <b>.",
			"recommendation": "Free space on the backup store. " + strings.Repeat("x", 2000) + "END",
		},
	}
	cpu := &alerts.Alert{ID: "cpu", Type: "cpu", Level: alerts.AlertLevelWarning, ResourceName: "web",
		Message: "CPU high", Value: 95, Threshold: 90, StartTime: time.Now(),
		Metadata: map[string]interface{}{"description": "not a finding"}}

	_, singleHTML, singleText := EmailTemplateWithBranding([]*alerts.Alert{finding}, true, "", EmailBranding{})
	_, groupHTML, groupText := EmailTemplateWithBranding([]*alerts.Alert{finding, cpu}, false, "", EmailBranding{})
	_, apprise, _ := buildApprisePayload([]*alerts.Alert{finding, cpu}, "")
	for name, body := range map[string]string{
		"single HTML": singleHTML, "single text": singleText,
		"grouped HTML": groupHTML, "grouped text": groupText, "Apprise": apprise,
	} {
		why := "The last good backup is 9 days old <b>."
		if strings.HasSuffix(name, "HTML") {
			why = "The last good backup is 9 days old &lt;b&gt;."
		}
		for _, want := range []string{"Backups of media stopped", why, "Next step: Free space on the backup store."} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q:\n%s", name, want, body)
			}
		}
		if strings.Contains(body, "END") || strings.Contains(body, "not a finding") {
			t.Errorf("%s carries more than it should:\n%s", name, body)
		}
	}
}
