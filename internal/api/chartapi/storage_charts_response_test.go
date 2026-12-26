package chartapi

import (
	"encoding/json"
	"testing"
)

// Decode the wire objects without normalizing missing or null collections.
func storageChartObjects(t *testing.T, body []byte) (map[string]json.RawMessage, map[string]json.RawMessage) {
	t.Helper()
	var response struct {
		Pools map[string]json.RawMessage `json:"pools"`
		Disks map[string]json.RawMessage `json:"disks"`
		Stats map[string]json.RawMessage `json:"stats"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatal(err)
	}
	if response.Pools == nil || response.Disks == nil || response.Stats == nil {
		t.Fatalf("expected pools, disks and stats objects, got %s", body)
	}
	return response.Pools, response.Disks
}

func TestEmptyStorageChartsResponseJSON(t *testing.T) {
	body, err := json.Marshal(EmptyStorageChartsResponse())
	if err != nil {
		t.Fatal(err)
	}
	pools, disks := storageChartObjects(t, body)
	if len(pools) != 0 || len(disks) != 0 {
		t.Fatalf("expected empty storage charts, got %s", body)
	}
}
