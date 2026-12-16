package host

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestAPTRefreshMarkerWire(t *testing.T) {
	for _, stamp := range []time.Time{{}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} {
		b, err := json.Marshal(PackageUpdateStatus{Supported: true, Manager: "apt", APTRefreshMarkerAt: stamp})
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte("aptMetadataIssue")) || bytes.Contains(b, []byte("aptRefreshMarkerAt")) == stamp.IsZero() || !bytes.Contains(b, []byte(`"pendingCount":0`)) {
			t.Fatalf("unexpected JSON %s", b)
		}
		var restored PackageUpdateStatus
		if err := json.Unmarshal(b, &restored); err != nil || !restored.APTRefreshMarkerAt.Equal(stamp) {
			t.Fatalf("round trip %s: %v", b, err)
		}
	}
}

func TestAPTMetadataIssueWire(t *testing.T) {
	b, err := json.Marshal(PackageUpdateStatus{APTMetadataIssue: APTListsMissing})
	if err != nil || bytes.Contains(b, []byte("aptRefreshMarkerAt")) || !bytes.Contains(b, []byte(`"aptMetadataIssue":"lists-missing"`)) {
		t.Fatalf("unexpected report %s: %v", b, err)
	}
	var restored PackageUpdateStatus
	if err := json.Unmarshal(b, &restored); err != nil || restored.APTMetadataIssue != APTListsMissing {
		t.Fatalf("round trip %s: %v", b, err)
	}
}
