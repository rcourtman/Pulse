package ai

import (
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/cost"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// fillRecord gives every exported field below v a value of its own.
func fillRecord(v reflect.Value, n *int) {
	*n++
	switch {
	case v.Type() == reflect.TypeOf(time.Time{}):
		v.Set(reflect.ValueOf(time.Now().UTC().Truncate(time.Second).Add(-time.Duration(*n) * time.Minute)))
		return
	case v.Type() == reflect.TypeOf(time.Duration(0)):
		v.SetInt(int64(time.Duration(*n) * time.Second))
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillRecord(v.Elem(), n)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				fillRecord(v.Field(i), n)
			}
		}
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 { // raw JSON
			v.SetBytes([]byte(`"value"`))
			return
		}
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillRecord(v.Index(0), n)
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		value := reflect.New(v.Type().Elem()).Elem()
		fillRecord(value, n)
		v.SetMapIndex(reflect.ValueOf("key").Convert(v.Type().Key()), value)
	case reflect.String:
		v.SetString("value")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int32, reflect.Int64:
		v.SetInt(int64(*n))
	case reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(*n))
	case reflect.Float64:
		v.SetFloat(float64(*n))
	case reflect.Interface:
		v.Set(reflect.ValueOf("value"))
	default:
		panic("no value known for " + v.Type().String())
	}
}

// Findings, dismissals, Patrol runs and token usage are copied field by field
// into the records on disk and back. A field missing from either copy is lost
// at the next restart, so every field has to come back.
func TestEverySavedPatrolFieldSurvivesARestart(t *testing.T) {
	fill := func(record any) { n := 0; fillRecord(reflect.ValueOf(record).Elem(), &n) }
	compare := func(t *testing.T, saved, loaded any) {
		t.Helper()
		want, got := reflect.ValueOf(saved).Elem(), reflect.ValueOf(loaded).Elem()
		for i := 0; i < want.NumField(); i++ {
			if field := want.Type().Field(i); field.IsExported() && !reflect.DeepEqual(got.Field(i).Interface(), want.Field(i).Interface()) {
				t.Errorf("%s: saved %+v, loaded %+v", field.Name, want.Field(i), got.Field(i))
			}
		}
	}
	dir := t.TempDir()
	open := func() *config.ConfigPersistence { return config.NewConfigPersistence(dir) }

	t.Run("findings and dismissals", func(t *testing.T) {
		finding, rule := &Finding{}, &SuppressionRule{}
		fill(finding)
		fill(rule)
		if err := NewFindingsPersistenceAdapter(open()).SaveFindingsAndSuppression(
			map[string]*Finding{finding.ID: finding}, map[string]*SuppressionRule{rule.ID: rule}); err != nil {
			t.Fatal(err)
		}
		findings, rules, err := NewFindingsPersistenceAdapter(open()).LoadFindingsAndSuppression()
		if err != nil {
			t.Fatal(err)
		}
		if findings[finding.ID] == nil || rules[rule.ID] == nil {
			t.Fatalf("loaded %d findings and %d rules, want both", len(findings), len(rules))
		}
		// Worked out again from the lifecycle and the active alerts.
		finding.Flapping, finding.MirrorsAlertID, finding.MirrorsAlertType = nil, "", ""
		compare(t, finding, findings[finding.ID])
		compare(t, rule, rules[rule.ID])
	})

	t.Run("patrol runs", func(t *testing.T) {
		run := PatrolRunRecord{}
		fill(&run)
		run.DurationMs = run.Duration.Milliseconds()
		if err := NewPatrolHistoryPersistenceAdapter(open()).SavePatrolRunHistory([]PatrolRunRecord{run}); err != nil {
			t.Fatal(err)
		}
		runs, err := NewPatrolHistoryPersistenceAdapter(open()).LoadPatrolRunHistory()
		if err != nil || len(runs) != 1 {
			t.Fatalf("loaded %d runs: %v", len(runs), err)
		}
		compare(t, &run, &runs[0])
	})

	t.Run("token usage", func(t *testing.T) {
		event := cost.UsageEvent{}
		fill(&event)
		if err := NewCostPersistenceAdapter(open()).SaveUsageHistory([]cost.UsageEvent{event}); err != nil {
			t.Fatal(err)
		}
		events, err := NewCostPersistenceAdapter(open()).LoadUsageHistory()
		if err != nil || len(events) != 1 {
			t.Fatalf("loaded %d events: %v", len(events), err)
		}
		compare(t, &event, &events[0])
	})
}
