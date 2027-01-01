package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rs/zerolog/log"
)

// firstSystemFileName records that this install was set up from nothing and
// has not been given a system to monitor yet. It exists only between the two:
// an install that was already in use never has it, so nothing changes there.
const firstSystemFileName = "awaiting_first_system.json"

type firstSystemRecord struct {
	SetUpAt time.Time `json:"setUpAt"`
}

// firstSystemTracker answers whether a new install still waits for its first
// system. The answer goes from yes to no once and never back, so removing
// every system later does not bring the first page back.
type firstSystemTracker struct {
	mu        sync.Mutex
	path      string
	hasSystem func(context.Context) bool
}

func newFirstSystemTracker(dataDir string, hasSystem func(context.Context) bool) *firstSystemTracker {
	return &firstSystemTracker{
		path:      filepath.Join(dataDir, firstSystemFileName),
		hasSystem: hasSystem,
	}
}

// Begin marks a completed first-run setup, unless there is something to monitor
// already. It reports whether this is a new install.
func (t *firstSystemTracker) Begin(ctx context.Context) (bool, error) {
	if t == nil || t.hasSystem(ctx) {
		return false, nil
	}
	data, err := json.Marshal(firstSystemRecord{SetUpAt: time.Now().UTC()})
	if err != nil {
		return false, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return true, os.WriteFile(t.path, data, 0o600)
}

// simpleStartAvailable is a variable so tests can stand for a build without it.
var simpleStartAvailable = featurerelease.SimpleStart

// optionalPages are the pages a new install leaves out of its navigation until
// somebody adds them.
var optionalPages = []string{"patrol", "summary"}

// startSimple prepares a new install: it waits for its first system, and its
// optional pages wait to be added. An install in use is left as it is, and so is
// one set up while the simple start is off.
func (h *SystemSettingsHandler) startSimple(ctx context.Context) error {
	if !simpleStartAvailable() {
		return nil
	}
	started, err := h.firstSystem.Begin(ctx)
	if err != nil || !started || h.persistence == nil {
		return err
	}
	_, err = h.persistence.UpdateSystemSettings(func(settings *config.SystemSettings) error {
		settings.AddedPages = make(map[string]bool, len(optionalPages))
		for _, page := range optionalPages {
			settings.AddedPages[page] = false
		}
		return nil
	})
	return err
}

// startsWithoutSetup reports whether this is the first start of an install whose
// login the deployment already set, so nobody will go through setup here. The
// demo and hosted installs bring their own content and are left as they are.
func (r *Router) startsWithoutSetup() bool {
	if r.config == nil || !r.config.NewInstall || r.hostedMode || r.config.DemoMode || mock.IsMockEnabled() {
		return false
	}
	hasLogin := r.config.AuthUser != "" && r.config.AuthPass != ""
	return hasLogin || r.config.ProxyAuthSecret != ""
}

// validateAddedPages accepts only known pages, each true or false.
func validateAddedPages(value interface{}) error {
	pages, ok := value.(map[string]interface{})
	if !ok {
		return fmt.Errorf("addedPages must be an object")
	}
	for page, added := range pages {
		if !slices.Contains(optionalPages, page) {
			return fmt.Errorf("addedPages has an unknown page")
		}
		if _, ok := added.(bool); !ok {
			return fmt.Errorf("addedPages values must be booleans")
		}
	}
	return nil
}

// mergeAddedPages changes only the pages in the request, in a new map.
func mergeAddedPages(current, requested map[string]bool) map[string]bool {
	merged := make(map[string]bool, len(current)+len(requested))
	maps.Copy(merged, current)
	maps.Copy(merged, requested)
	return merged
}

// Awaiting reports whether the first system is still to come, and forgets the
// mark as soon as there is one.
func (t *firstSystemTracker) Awaiting(ctx context.Context) bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, err := os.Stat(t.path); err != nil {
		return false
	}
	if !t.hasSystem(ctx) {
		return true
	}
	if err := os.Remove(t.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Warn().Err(err).Msg("Failed to clear the first system mark")
	}
	return false
}

// monitorsAnything reports whether the default organization has a saved
// connection, an availability check, or an agent that has reported.
func (r *Router) monitorsAnything(ctx context.Context) bool {
	config.Mu.RLock()
	configured := r.config != nil &&
		len(r.config.PVEInstances)+len(r.config.PBSInstances)+len(r.config.PMGInstances) > 0
	config.Mu.RUnlock()
	if configured {
		return true
	}
	if monitor, _ := r.currentMonitors(); monitor != nil {
		reported := monitor.GetUnifiedReadStateOrSnapshot()
		if len(reported.Hosts())+len(reported.DockerHosts())+len(reported.K8sClusters()) > 0 {
			return true
		}
	}
	if r.persistence == nil {
		return false
	}
	// A list that cannot be read may hold something, so it counts as in use.
	vmware, err := r.persistence.LoadVMwareConfig()
	if err != nil || len(vmware) > 0 {
		return true
	}
	truenas, err := r.persistence.LoadTrueNASConfig()
	if err != nil || len(truenas) > 0 {
		return true
	}
	checks, err := r.persistence.LoadAvailabilityTargets()
	return err != nil || len(checks) > 0
}
