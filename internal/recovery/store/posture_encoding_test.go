package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

func TestStoredPostureTime(t *testing.T) {
	t.Parallel()
	width := 0
	for _, ns := range []int{0, 1, 100_000_000, 123_400_000, 123_456_789} {
		at := time.Date(2026, 12, 24, 17, 0, 7, ns, time.UTC)
		p := recovery.DeriveProtectionPostureAt("vm:1", nil, recovery.DefaultProtectionPosturePolicy, at)
		p.LastAttemptAt = &at
		p.EvidenceIDs = []string{"a", "b"}
		b, err := marshalStoredPosture(p)
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf(`"evaluatedAt":"2026-12-24T17:00:07.%09dZ"`, ns)
		if bytes.Count(b, []byte(`"evaluatedAt"`)) != 1 || !bytes.Contains(b, []byte(want)) {
			t.Fatalf("missing unique %s in %s", want, b)
		}
		var decoded recovery.ProtectionPosture
		if err := json.Unmarshal(b, &decoded); err != nil || !reflect.DeepEqual(p, decoded) {
			t.Fatalf("stored %s, decoded %+v, err=%v", b, decoded, err)
		}
		// Only the changing evaluation time has a fixed representation.
		p.LastAttemptAt = nil
		b, err = marshalStoredPosture(p)
		if err != nil || (width != 0 && len(b) != width) {
			t.Fatalf("length %d, want %d, err=%v", len(b), width, err)
		}
		width = len(b)
	}
	for _, year := range []int{-1, 10000} {
		p := recovery.ProtectionPosture{EvaluatedAt: time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)}
		if _, err := marshalStoredPosture(p); err == nil {
			t.Fatalf("accepted invalid evaluation year %d", year)
		}
	}
}

func TestStoredPostureWALAndRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	key := "res:vm:1"
	at := time.Unix(1_800_000_000, 123_456_789).UTC()
	p := recovery.DeriveProtectionPostureAt("vm:1", nil, recovery.DefaultProtectionPosturePolicy, at)
	for i := range 1000 {
		p.EvidenceIDs = append(p.EvidenceIDs, fmt.Sprintf("evidence-%040d", i))
	}
	measure := func(legacy bool) int64 {
		t.Helper()
		path := filepath.Join(t.TempDir(), "recovery.db")
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		var level, page, frames int
		for name, dst := range map[string]*int{"synchronous": &level, "page_size": &page, "wal_autocheckpoint": &frames} {
			if err := s.db.QueryRow("PRAGMA " + name).Scan(dst); err != nil {
				t.Fatal(err)
			}
		}
		if level != 1 || frames <= 0 || frames > 1000 || (page >= 4096 && frames > 500) {
			t.Fatalf("synchronous=%d page size=%d checkpoint frames=%d", level, page, frames)
		}
		write := func(value recovery.ProtectionPosture) {
			t.Helper()
			var raw []byte
			var err error
			if legacy {
				raw, err = json.Marshal(value)
			} else {
				raw, err = marshalStoredPosture(value)
			}
			if err != nil {
				t.Fatal(err)
			}
			ms := value.EvaluatedAt.UnixMilli()
			prepared := map[string]preparedProtectionPosture{key: {
				subjectResourceID: value.SubjectResourceID, state: string(value.State),
				postureJSON: string(raw), evaluatedAtMs: ms,
			}}
			if err := s.writePreparedProtectionPostures(ctx, []string{key}, prepared, ms); err != nil {
				t.Fatal(err)
			}
		}
		write(p)
		if _, err := s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			t.Fatal(err)
		}
		updated := p
		updated.EvaluatedAt = at.Add(time.Minute + time.Nanosecond) // one trailing zero
		write(updated)
		info, err := os.Stat(path + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		got, total, err := reopened.ListProtectionPostures(ctx, recovery.ProtectionPostureQuery{})
		if err != nil || total != 1 || len(got) != 1 || !reflect.DeepEqual(got[0], updated) {
			t.Fatalf("legacy=%v, postures changed on restart, total=%d err=%v", legacy, total, err)
		}
		return info.Size()
	}
	before, after := measure(true), measure(false)
	t.Logf("posture WAL bytes %d -> %d", before, after)
	if after == 0 || after*2 >= before {
		t.Fatalf("posture WAL bytes %d vs legacy %d", after, before)
	}
}
