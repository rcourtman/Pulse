package ai

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// fillValue sets every field it can reach to a value that is not its zero.
func fillValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("set")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint64:
		v.SetUint(7)
	case reflect.Float64:
		v.SetFloat(7.5)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillValue(v.Elem())
	case reflect.Slice:
		if v.Type() == reflect.TypeOf(json.RawMessage(nil)) {
			v.SetBytes([]byte(`"set"`))
			return
		}
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillValue(v.Index(0))
	case reflect.Struct:
		if v.Type() == reflect.TypeOf(time.Time{}) {
			v.Set(reflect.ValueOf(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)))
			return
		}
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				fillValue(v.Field(i))
			}
		}
	}
}

// A restart must give back every field of a finding except the ones Pulse
// works out again. A field added later fails here until it is saved or listed.
func TestFindingKeepsEveryFieldAcrossARestart(t *testing.T) {
	t.Parallel()
	derived := map[string]bool{"Flapping": true, "MirrorsAlertID": true, "MirrorsAlertType": true}

	original := &Finding{}
	fillValue(reflect.ValueOf(original).Elem())
	dir := t.TempDir()
	if err := NewFindingsPersistenceAdapter(config.NewConfigPersistence(dir)).SaveFindings(map[string]*Finding{original.ID: original}); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewFindingsPersistenceAdapter(config.NewConfigPersistence(dir)).LoadFindings()
	if err != nil {
		t.Fatal(err)
	}
	restored := loaded[original.ID]
	if restored == nil {
		t.Fatal("the finding was not loaded")
	}
	want, got := reflect.ValueOf(original).Elem(), reflect.ValueOf(restored).Elem()
	for i := range want.NumField() {
		name := want.Type().Field(i).Name
		if derived[name] {
			continue
		}
		if !reflect.DeepEqual(want.Field(i).Interface(), got.Field(i).Interface()) {
			t.Errorf("%s was lost in the restart: saved %+v, loaded %+v", name, want.Field(i).Interface(), got.Field(i).Interface())
		}
	}
}
