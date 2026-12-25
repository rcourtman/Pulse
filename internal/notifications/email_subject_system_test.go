package notifications

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/stretchr/testify/require"
)

func TestEmailSubjectForPulseItselfHasNoUnknownHost(t *testing.T) {
	t.Parallel()
	delivery := &alerts.Alert{ID: alerts.SystemAlertIDPrefix + alerts.NotificationDeliveryAlertType, Type: alerts.NotificationDeliveryAlertType, ResourceName: alerts.SystemAlertResourceName}
	require.True(t, alerts.IsSystemAlert(delivery))
	require.Equal(t, "Pulse", emailSubjectIdentities([]*alerts.Alert{delivery}))

	// A monitored machine that happens to be named Pulse still shows the gap.
	machine := &alerts.Alert{ID: "vm", ResourceName: "Pulse"}
	require.Equal(t, "Pulse (unknown host)", emailSubjectIdentities([]*alerts.Alert{machine}))
}
