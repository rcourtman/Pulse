package config

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
)

var quietHoursDays = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

// checkAlertConfigUpdateValues refuses a setting that Pulse would save but
// never act on, such as quiet hours from "25:99", which never start. Only
// settings the update changes are checked, so one that is already stored
// cannot block an unrelated save.
func checkAlertConfigUpdateValues(stored, result AlertConfig) error {
	switch result.ActivationState {
	case stored.ActivationState, "", ActivationPending, ActivationActive, ActivationSnoozed:
	default:
		return fmt.Errorf("activationState %q is not supported; use %s, %s or %s",
			result.ActivationState, ActivationActive, ActivationPending, ActivationSnoozed)
	}
	if err := checkScheduleUpdate(stored.Schedule, result.Schedule); err != nil {
		return err
	}
	return checkPercentTriggers(stored, result)
}

func checkScheduleUpdate(stored, result ScheduleConfig) error {
	for _, setting := range []struct {
		name          string
		stored, value int
	}{
		{"cooldown", stored.Cooldown, result.Cooldown},
		{"maxAlertsHour", stored.MaxAlertsHour, result.MaxAlertsHour},
		{"grouping.window", stored.Grouping.Window, result.Grouping.Window},
	} {
		if setting.value < 0 && setting.value != setting.stored {
			return fmt.Errorf("schedule.%s must not be negative", setting.name)
		}
	}

	quiet := result.QuietHours
	if !quiet.Enabled || reflect.DeepEqual(quiet, stored.QuietHours) {
		return nil
	}
	for _, clock := range []struct{ name, value string }{{"start", quiet.Start}, {"end", quiet.End}} {
		if _, err := time.Parse("15:04", clock.value); err != nil {
			return fmt.Errorf("schedule.quietHours.%s %q is not a time; use 24-hour HH:MM", clock.name, clock.value)
		}
	}
	if _, err := time.LoadLocation(quiet.Timezone); err != nil {
		return fmt.Errorf("schedule.quietHours.timezone %q is not a known time zone; use a name such as Europe/London", quiet.Timezone)
	}
	for _, day := range slices.Sorted(maps.Keys(quiet.Days)) {
		if !slices.Contains(quietHoursDays, day) {
			return fmt.Errorf("schedule.quietHours.days has an unknown day %q; use %s", day, strings.Join(quietHoursDays, ", "))
		}
	}
	return nil
}

// checkPercentTriggers refuses a usage threshold over 100%, which no reading
// can reach. Zero or less turns a threshold off.
func checkPercentTriggers(stored, result AlertConfig) error {
	before := percentTriggers(stored)
	after := percentTriggers(result)
	for _, name := range slices.Sorted(maps.Keys(after)) {
		if trigger := after[name]; trigger > 100 && trigger != before[name] {
			return fmt.Errorf("%s.trigger is %g; a percentage cannot be over 100", name, trigger)
		}
	}
	return nil
}

func percentTriggers(config AlertConfig) map[string]float64 {
	triggers := map[string]float64{
		"storageDefault":        config.StorageDefault.Trigger,
		"dockerDefaults.cpu":    config.DockerDefaults.CPU.Trigger,
		"dockerDefaults.memory": config.DockerDefaults.Memory.Trigger,
		"dockerDefaults.disk":   config.DockerDefaults.Disk.Trigger,
	}
	for kind, threshold := range config.DiskFillByType {
		triggers["diskFillByType."+kind] = threshold.Trigger
	}
	add := func(group string, thresholds ThresholdConfig) {
		for metric, threshold := range map[string]*HysteresisThreshold{
			"cpu": thresholds.CPU, "memory": thresholds.Memory, "disk": thresholds.Disk, "usage": thresholds.Usage,
		} {
			if threshold != nil {
				triggers[group+"."+metric] = threshold.Trigger
			}
		}
	}
	add("guestDefaults", config.GuestDefaults)
	add("nodeDefaults", config.NodeDefaults)
	add("agentDefaults", config.AgentDefaults)
	add("pbsDefaults", config.PBSDefaults)
	add("kubernetesDefaults", config.KubernetesDefaults)
	add("truenasDefaults", config.TrueNASDefaults)
	add("vmwareDefaults", config.VMwareDefaults)
	for id, override := range config.Overrides {
		add(fmt.Sprintf("overrides[%q]", id), override)
	}
	return triggers
}
