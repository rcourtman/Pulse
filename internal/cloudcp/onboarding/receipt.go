// Package onboarding records local, content-free evidence in an opted-in
// evaluation workspace. Only the control plane can send a platform snapshot.
package onboarding

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
)

const (
	UntilEnv = "PULSE_MSP_ONBOARDING_UNTIL"
	file     = ".msp-onboarding.json"
	Week     = 7 * 24 * time.Hour
)

type Evidence struct {
	First     time.Time
	AfterWeek time.Time
	Generated time.Time
}

// No file content is copied into an outbound request. Bound reads from the
// less privileged runtime and reject links, devices and damaged records.
func Read(dir string) (Evidence, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Evidence{}, err
	}
	defer root.Close()
	info, err := root.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return Evidence{}, nil
	}
	if err != nil {
		return Evidence{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 512 {
		return Evidence{}, os.ErrInvalid
	}
	f, err := root.Open(file)
	if err != nil {
		return Evidence{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 513))
	if err != nil || len(raw) > 512 {
		return Evidence{}, os.ErrInvalid
	}
	var e Evidence
	err = json.Unmarshal(raw, &e)
	return e, err
}

func Save(dir, name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".onboarding-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func Consented(dir, id string) bool {
	if dir == "" || id == "" || !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." {
		return false
	}
	if config.TelemetryDisabledByDoNotTrack() {
		return false
	}
	if v := os.Getenv("PULSE_TELEMETRY"); v != "" && v != "1" && v != "true" {
		return false
	}
	gen := config.TelemetryConsentGeneration()
	return config.ConfirmTelemetryDiskConsentAtGen(dir, gen) && config.ConfirmTelemetryDiskConsentAtGen(filepath.Join(dir, "orgs", id), gen)
}

// One process serves exactly one provisioned workspace. Avoid disk I/O on
// the steady-state ingestion path between the two report milestones.
var local struct {
	sync.Mutex
	dir  string
	next time.Time
}

func Accepted(org string, at time.Time) { record(org, at, false) }
func Generated(at time.Time)            { record(os.Getenv("PULSE_TENANT_ID"), at, true) }

func record(org string, at time.Time, generated bool) {
	until := os.Getenv(UntilEnv)
	if until == "" || !licensing.IsProviderHostedWorkspace(org) || mock.IsMockEnabled() {
		return
	}
	dir := os.Getenv("PULSE_DATA_DIR")
	local.Lock()
	defer local.Unlock()
	if !generated && dir == local.dir && at.Before(local.next) {
		return
	}
	end, err := time.Parse(time.RFC3339Nano, until)
	if err != nil || !at.Before(end) || !time.Now().Before(end) {
		return
	}
	release := config.AcquireTelemetryDiskWriteBarrier(dir)
	defer release()
	if !Consented(dir, org) {
		return
	}
	e, err := Read(dir)
	if err != nil {
		return
	}
	at = at.UTC()
	switch {
	case generated:
		if !e.Generated.IsZero() {
			return
		}
		e.Generated = at
	case e.First.IsZero():
		e.First = at
	case !at.Before(e.First.Add(Week)) && e.AfterWeek.IsZero():
		e.AfterWeek = at
	default:
		local.dir, local.next = dir, e.First.Add(Week)
		if !e.AfterWeek.IsZero() {
			local.next = end
		}
		return
	}
	if Save(dir, file, e) != nil || generated {
		return
	}
	local.dir = dir
	local.next = e.First.Add(Week)
	if !e.AfterWeek.IsZero() {
		local.next = end
	}
}
