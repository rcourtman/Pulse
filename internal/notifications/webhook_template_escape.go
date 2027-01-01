package notifications

import (
	"encoding/json"
	"reflect"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// escapeUnescapedFields prepares data for a custom template that puts values
// into JSON without jsonString, where a quote in a machine name or a line
// break in a message would otherwise lose the alert. Each value that breaks the
// JSON on its own is escaped. The rest stay as they are, because the template
// escapes them itself and a second time would show backslashes.
func escapeUnescapedFields(source string, data WebhookPayloadData) WebhookPayloadData {
	escaped := data
	// Everything that cannot break JSON, to test one value at a time.
	harmless := data
	escapedAlerts := make([]*alerts.Alert, len(data.Alerts))
	harmlessAlerts := make([]*alerts.Alert, len(data.Alerts))
	alertsDiffer := false
	for i, alert := range data.Alerts {
		if alert == nil {
			continue
		}
		escapedAlert, harmlessAlert := *alert, *alert
		alertsDiffer = mapStringFields(&escapedAlert, escapeJSONText) || alertsDiffer
		mapStringFields(&harmlessAlert, dropJSONSpecials)
		escapedAlerts[i], harmlessAlerts[i] = &escapedAlert, &harmlessAlert
	}
	mapStringFields(&harmless, dropJSONSpecials)
	harmless.Alerts = harmlessAlerts

	original, probe, target := reflect.ValueOf(data), reflect.ValueOf(&harmless).Elem(), reflect.ValueOf(&escaped).Elem()
	for i := 0; i < original.NumField(); i++ {
		if original.Field(i).Kind() != reflect.String {
			continue
		}
		value := original.Field(i).String()
		quoted := escapeJSONText(value)
		if quoted == value {
			continue
		}
		safe := probe.Field(i).String()
		probe.Field(i).SetString(value)
		if !rendersValidJSON(source, harmless) {
			target.Field(i).SetString(quoted)
		}
		probe.Field(i).SetString(safe)
	}
	if alertsDiffer {
		harmless.Alerts = data.Alerts
		if !rendersValidJSON(source, harmless) {
			escaped.Alerts = escapedAlerts
		}
	}
	return escaped
}

// mapStringFields changes the string fields of a struct in place and reports
// whether any of them changed.
func mapStringFields(target any, change func(string) string) bool {
	changed := false
	fields := reflect.ValueOf(target).Elem()
	for i := 0; i < fields.NumField(); i++ {
		field := fields.Field(i)
		if field.Kind() != reflect.String || !field.CanSet() {
			continue
		}
		if value := change(field.String()); value != field.String() {
			field.SetString(value)
			changed = true
		}
	}
	return changed
}

// escapeJSONText escapes what a JSON string cannot hold. Unlike json.Marshal
// it leaves <, > and & alone, which are valid as they are.
func escapeJSONText(value string) string {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return value
	}
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(out.String()), `"`), `"`)
}

func dropJSONSpecials(value string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == '"' || r == '\\' {
			return -1
		}
		return r
	}, value)
}
