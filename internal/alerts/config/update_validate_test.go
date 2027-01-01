package config

import (
	"strings"
	"testing"
)

func TestApplyAlertConfigUpdateRefusesValuesThatNeverTakeEffect(t *testing.T) {
	for update, want := range map[string]string{
		`{"activationState":"bogus"}`:                                                                                     "activationState",
		`{"schedule":{"cooldown":-5}}`:                                                                                    "schedule.cooldown",
		`{"schedule":{"maxAlertsHour":-1}}`:                                                                               "schedule.maxAlertsHour",
		`{"schedule":{"grouping":{"enabled":true,"window":-30}}}`:                                                         "schedule.grouping.window",
		`{"schedule":{"quietHours":{"enabled":true,"start":"25:99","end":"06:00"}}}`:                                      "quietHours.start",
		`{"schedule":{"quietHours":{"enabled":true,"start":"22:00","end":""}}}`:                                           "quietHours.end",
		`{"schedule":{"quietHours":{"enabled":true,"start":"22:00","end":"06:00","timezone":"Mars/Base"}}}`:               "quietHours.timezone",
		`{"schedule":{"quietHours":{"enabled":true,"start":"22:00","end":"06:00","days":{"monday":true,"funday":true}}}}`: `"funday"`,
		`{"guestDefaults":{"cpu":{"trigger":150}}}`:                                                                       "guestDefaults.cpu.trigger",
		`{"storageDefault":{"trigger":101,"clear":90}}`:                                                                   "storageDefault.trigger",
		`{"dockerDefaults":{"memory":{"trigger":900}}}`:                                                                   "dockerDefaults.memory.trigger",
		`{"diskFillByType":{"ssd":{"trigger":120}}}`:                                                                      "diskFillByType.ssd.trigger",
		`{"overrides":{"vm-1":{"disk":{"trigger":120}}}}`:                                                                 `overrides["vm-1"].disk.trigger`,
	} {
		if _, err := ApplyAlertConfigUpdate(AlertConfig{}, []byte(update)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want one naming %s", update, err, want)
		}
	}
}

func TestApplyAlertConfigUpdateAcceptsValuesInUse(t *testing.T) {
	for _, update := range []string{
		`{"activationState":""}`,
		`{"activationState":"pending_review"}`,
		`{"schedule":{"cooldown":0,"maxAlertsHour":0,"grouping":{"window":0}}}`,
		`{"schedule":{"quietHours":{"enabled":true,"start":"22:00","end":"06:00","timezone":"","days":{"monday":true,"sunday":false}}}}`,
		`{"schedule":{"quietHours":{"enabled":false,"start":"","end":"","timezone":"Mars/Base"}}}`,
		`{"guestDefaults":{"cpu":{"trigger":-1,"clear":0},"memory":{"trigger":100,"clear":95},"diskRead":{"trigger":500,"clear":400}}}`,
		`{"nodeDefaults":{"temperature":{"trigger":110,"clear":100}}}`,
	} {
		if _, err := ApplyAlertConfigUpdate(AlertConfig{}, []byte(update)); err != nil {
			t.Errorf("%s: %v", update, err)
		}
	}
}

// Settings from an older release or a hand-edited file come back unchanged
// with every save of the settings page.
func TestApplyAlertConfigUpdateIgnoresBadValuesAlreadyStored(t *testing.T) {
	stored := AlertConfig{
		ActivationState: "old",
		StorageDefault:  HysteresisThreshold{Trigger: 120, Clear: 110},
		Overrides:       map[string]ThresholdConfig{"vm-1": {CPU: &HysteresisThreshold{Trigger: 130}}},
		Schedule:        ScheduleConfig{Cooldown: -5, QuietHours: QuietHours{Enabled: true, Start: "25:99"}},
	}
	update := `{"enabled":true,"activationState":"old","storageDefault":{"trigger":120,"clear":110},
		"overrides":{"vm-1":{"cpu":{"trigger":130}}},"schedule":{"cooldown":-5,"quietHours":{"enabled":true,"start":"25:99"}}}`
	if _, err := ApplyAlertConfigUpdate(stored, []byte(update)); err != nil {
		t.Error(err)
	}
}
