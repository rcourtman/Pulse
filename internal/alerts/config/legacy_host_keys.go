package config

import "encoding/json"

// Alert settings for machines running the Pulse agent were stored under
// "host" names before v6 and are stored under "agent" names since.
var legacyHostConfigKeys = map[string]string{
	"hostDefaults":           "agentDefaults",
	"disableAllHosts":        "disableAllAgents",
	"disableAllHostsOffline": "disableAllAgentsOffline",
}

// MigrateLegacyHostKeys renames the host alert settings of a stored v4 or v5
// configuration to the agent names AlertConfig decodes. Without it an upgrade
// put the user's machine thresholds and delays back to the factory values and
// turned muted machine alerts back on.
//
// It is for stored documents only: the API keeps ignoring the old names. A
// setting that already has its agent name keeps that value, and a document
// that needs no change, or is not a JSON object, is returned as it is.
func MigrateLegacyHostKeys(data []byte) []byte {
	var document map[string]json.RawMessage
	if json.Unmarshal(data, &document) != nil || document == nil {
		return data
	}

	changed := false
	for legacy, canonical := range legacyHostConfigKeys {
		if renameJSONKey(document, legacy, canonical) {
			changed = true
		}
	}
	for _, key := range []string{"timeThresholds", "metricTimeThresholds"} {
		var delays map[string]json.RawMessage
		if json.Unmarshal(document[key], &delays) != nil || !renameJSONKey(delays, "host", "agent") {
			continue
		}
		encoded, err := json.Marshal(delays)
		if err != nil {
			continue
		}
		document[key] = encoded
		changed = true
	}
	if !changed {
		return data
	}

	migrated, err := json.Marshal(document)
	if err != nil {
		return data
	}
	return migrated
}

func renameJSONKey(object map[string]json.RawMessage, legacy, canonical string) bool {
	value, ok := object[legacy]
	if !ok {
		return false
	}
	delete(object, legacy)
	if _, exists := object[canonical]; !exists {
		object[canonical] = value
	}
	return true
}
