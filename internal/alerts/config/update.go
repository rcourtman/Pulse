package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

var errAlertConfigUpdateNotObject = errors.New("alert configuration update must be a JSON object")

// Limits on the lists of a client's update whose entries are objects. The
// request is limited in bytes, but "{}" is a whole entry there and a complete
// rule, filter or escalation level once decoded: 1 MB of empty custom rules
// took about 1 GB to apply and was saved as a 74 MB alerts.json that every
// later read of the configuration copied. Lists written by hand stay far
// below these. Overrides grow with the fleet and are left to the size limit
// of the request.
const (
	maxCustomRules       = 500
	maxCustomRuleFilters = 100
	maxEscalationLevels  = 100
)

// customRuleCount stands in for AlertConfig.CustomRules to count the rules of
// an update before any of them is decoded, because decoding is what allocates
// them. encoding/json matches the key to it the way it matches the key to the
// field, and hands it every occurrence of that key, so a list the body
// repeats or spells in another case is counted as well.
type customRuleCount struct{}

func (*customRuleCount) UnmarshalJSON(data []byte) error {
	// An entry decodes to nothing, whatever it holds. A value that is not a
	// list has no entries and is left for the decode of the update to refuse.
	var rules []struct{}
	_ = json.Unmarshal(data, &rules)
	if len(rules) > maxCustomRules {
		return fmt.Errorf("alert configuration update carries %d custom rules, at most %d are supported", len(rules), maxCustomRules)
	}
	return nil
}

// checkAlertConfigUpdateLists refuses a decoded update whose custom rule
// filters or escalation levels outgrow their limits.
func checkAlertConfigUpdateLists(update AlertConfig) error {
	for _, rule := range update.CustomRules {
		if filters := len(rule.FilterConditions.Filters); filters > maxCustomRuleFilters {
			return fmt.Errorf("alert configuration update carries a custom rule with %d filters, at most %d are supported", filters, maxCustomRuleFilters)
		}
	}
	if levels := len(update.Schedule.Escalation.Levels); levels > maxEscalationLevels {
		return fmt.Errorf("alert configuration update carries %d escalation levels, at most %d are supported", levels, maxEscalationLevels)
	}
	return nil
}

// ApplyAlertConfigUpdate decodes a client's alert configuration update onto
// the stored configuration. A setting the client sent replaces the stored
// one; a setting it left out keeps the stored value, inside a group such as
// guestDefaults or schedule as well as at the top level. An explicit null
// clears a threshold. Maps and lists, overrides included, replace the stored
// ones whole, because leaving an entry out is how a client removes it.
//
// Clients only send what they know about. The settings page has no control
// for flapping detection, alert TTL cleanup or custom rules, and an older
// browser bundle or API script predates any field added since. Decoding the
// body into a zero AlertConfig used to turn every one of those settings off
// on each save, and replacing a group whole used to remove the memory and disk
// thresholds of a client that sent only the CPU one.
//
// The body is decoded on its own, so the keys it carries mean exactly what
// encoding/json makes of them. Each setting it left out is copied from a JSON
// round trip of stored, so the result shares no maps or slices with it.
//
// An update that names a setting Pulse does not have is refused, so a
// misspelled key cannot report success. So is one whose custom rules, rule
// filters or escalation levels outgrow their limits, or that changes a setting
// to a value that could never take effect.
func ApplyAlertConfigUpdate(stored AlertConfig, update []byte) (AlertConfig, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(update, &object); err != nil {
		return AlertConfig{}, err
	}
	if object == nil {
		return AlertConfig{}, errAlertConfigUpdateNotObject
	}
	var counted struct {
		CustomRules customRuleCount `json:"customRules"`
	}
	if err := json.Unmarshal(update, &counted); err != nil {
		return AlertConfig{}, err
	}
	var result AlertConfig
	if err := json.Unmarshal(update, &result); err != nil {
		return AlertConfig{}, err
	}
	if err := checkAlertConfigUpdateLists(result); err != nil {
		return AlertConfig{}, err
	}

	sent := sentKeys{}
	if err := sent.add(update); err != nil {
		return AlertConfig{}, err
	}
	for _, key := range retiredAlertConfigKeys {
		delete(sent, key)
	}
	if err := checkAlertConfigKeys(sent, reflect.TypeOf(result), ""); err != nil {
		return AlertConfig{}, err
	}

	kept, err := CloneAlertConfig(stored)
	if err != nil {
		return AlertConfig{}, err
	}
	// Temperature is the only TrueNAS disk default, and the settings page
	// clears it by sending the group empty.
	clearTrueNASDisk := false
	if group, ok := sent.lookup("truenasDiskDefaults"); ok && len(group) == 0 {
		clearTrueNASDisk = true
	}
	keepUnsent(reflect.ValueOf(&result).Elem(), reflect.ValueOf(kept), sent)
	if clearTrueNASDisk {
		result.TrueNASDiskDefaults = ThresholdConfig{}
	}
	if err := checkAlertConfigUpdateValues(stored, result); err != nil {
		return AlertConfig{}, err
	}
	return result, nil
}

// retiredAlertConfigKeys are payload objects that earlier settings pages sent
// with every save. They never named a setting, so they are ignored rather than
// refused.
var retiredAlertConfigKeys = []string{"flapping", "aggregation", "ioNormalization"}

// sentKeys holds the keys of a JSON object, each with the keys of its own
// object value. A key the object repeats carries the keys of every occurrence,
// because encoding/json decodes them all into the same field.
type sentKeys map[string]sentKeys

func (k sentKeys) add(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return err
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key, _ := token.(string)
		if k[key] == nil {
			k[key] = sentKeys{}
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		// Only the keys of nested objects matter, and settings nest a few
		// levels at most.
		if len(value) > 0 && value[0] == '{' {
			if err := k[key].add(value); err != nil {
				return err
			}
		}
	}
	return nil
}

// lookup matches a key the way encoding/json matches it to a field: exactly,
// or else case-insensitively.
func (k sentKeys) lookup(key string) (sentKeys, bool) {
	var found sentKeys
	sent := false
	for name, nested := range k {
		if !strings.EqualFold(name, key) {
			continue
		}
		sent = true
		if found == nil {
			found = sentKeys{}
		}
		for nestedName, value := range nested {
			found[nestedName] = value
		}
	}
	return found, sent
}

// checkAlertConfigKeys refuses a sent key that names no setting of the struct
// it was sent for. Maps and lists hold names the client chose.
func checkAlertConfigKeys(sent sentKeys, target reflect.Type, path string) error {
	if target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if target.Kind() != reflect.Struct {
		return nil
	}
	names := make([]string, 0, len(sent))
	for name := range sent {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		field, ok := alertConfigField(target, name)
		if !ok {
			return fmt.Errorf("unknown alert setting %q", path+name)
		}
		if err := checkAlertConfigKeys(sent[name], field.Type, path+name+"."); err != nil {
			return err
		}
	}
	return nil
}

func alertConfigField(target reflect.Type, key string) (reflect.StructField, bool) {
	for i := 0; i < target.NumField(); i++ {
		if field := target.Field(i); strings.EqualFold(alertConfigJSONKey(field), key) {
			return field, true
		}
	}
	return reflect.StructField{}, false
}

var hysteresisThresholdType = reflect.TypeOf(HysteresisThreshold{})

// keepUnsent copies the settings the client left out from kept to result.
func keepUnsent(result, kept reflect.Value, sent sentKeys) {
	for i := 0; i < result.NumField(); i++ {
		key := alertConfigJSONKey(result.Type().Field(i))
		nested, ok := sent.lookup(key)
		if !ok {
			result.Field(i).Set(kept.Field(i))
			continue
		}
		into, from := result.Field(i), kept.Field(i)
		if into.Kind() == reflect.Pointer {
			// Null clears the setting, and one never stored has nothing to keep.
			if into.IsNil() || from.IsNil() {
				continue
			}
			into, from = into.Elem(), from.Elem()
		}
		// Only this package's structs are groups of settings. A time is a value.
		if into.Kind() != reflect.Struct || into.Type().PkgPath() != hysteresisThresholdType.PkgPath() {
			continue
		}
		if into.Type() == hysteresisThresholdType {
			// A recovery level belongs to the trigger it was saved with, so a
			// new trigger never keeps the old one.
			if _, ok := nested.lookup("trigger"); ok {
				continue
			}
		}
		keepUnsent(into, from, nested)
	}
}

// CloneAlertConfig returns a copy of config that shares no maps, slices or
// pointers with it, by the same JSON round trip config takes through
// alerts.json.
func CloneAlertConfig(config AlertConfig) (AlertConfig, error) {
	data, err := json.Marshal(config)
	if err != nil {
		return AlertConfig{}, fmt.Errorf("encode alert config: %w", err)
	}
	var clone AlertConfig
	if err := json.Unmarshal(data, &clone); err != nil {
		return AlertConfig{}, fmt.Errorf("decode alert config: %w", err)
	}
	return clone, nil
}

// alertConfigJSONKey returns the key encoding/json reads a field from.
func alertConfigJSONKey(field reflect.StructField) string {
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	if name == "" {
		return field.Name
	}
	return name
}
