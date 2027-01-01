package updates

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/edition"
	"github.com/rs/zerolog/log"
)

const (
	proAutoUpdateStateFileName = "pro-auto-update-state.json"
	proAutoUpdateWindowStartHr = 2
	proAutoUpdateWindowEndHr   = 6
	proAutoUpdateWindowMinutes = (proAutoUpdateWindowEndHr - proAutoUpdateWindowStartHr) * 60
	proAutoUpdatePollInterval  = 1 * time.Minute
	proAutoUpdateCheckTimeout  = 2 * time.Minute
	proAutoUpdateApplyTimeout  = 90 * time.Minute
)

// ProAutoUpdatePending tracks an in-flight unattended Pro replacement so the
// next boot can confirm whether the target version came up cleanly or suppress
// a broken release from retrying every night.
type ProAutoUpdatePending struct {
	TargetVersion   string    `json:"targetVersion"`
	PreviousVersion string    `json:"previousVersion"`
	Channel         string    `json:"channel"`
	StartedAt       time.Time `json:"startedAt"`
}

// ProAutoUpdateState is persisted atomically under DataPath.
type ProAutoUpdateState struct {
	InstallID         string                `json:"installId"`
	LastAttemptDate   string                `json:"lastAttemptDate,omitempty"`
	SuppressedVersion string                `json:"suppressedVersion,omitempty"`
	SuppressedReason  string                `json:"suppressedReason,omitempty"`
	Pending           *ProAutoUpdatePending `json:"pending,omitempty"`
}

// ProAutoUpdateDeps bundles injectable dependencies for deterministic testing.
type ProAutoUpdateDeps struct {
	Now              func() time.Time
	IsPro            func() bool
	IsEnvDisabled    func() bool
	GetVersion       func() (*VersionInfo, error)
	CheckForUpdate   func(ctx context.Context, channel string) (*UpdateInfo, error)
	ApplyUpdate      func(ctx context.Context, req ApplyUpdateRequest) error
	DrainBeforeApply func(ctx context.Context) error
}

func (m *Manager) proAutoUpdateStatePath() string {
	dataDir := ""
	if m.config != nil {
		dataDir = strings.TrimSpace(m.config.DataPath)
	}
	if dataDir == "" {
		dataDir = defaultUpdateHistoryDataDir
	}
	return filepath.Join(dataDir, proAutoUpdateStateFileName)
}

func loadProAutoUpdateState(path string) (ProAutoUpdateState, error) {
	var state ProAutoUpdateState
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return state, nil
		}
		return state, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return state, nil
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return ProAutoUpdateState{}, fmt.Errorf("parse %s: %w", proAutoUpdateStateFileName, err)
	}
	return state, nil
}

func saveProAutoUpdateState(path string, state ProAutoUpdateState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("prepare pro auto-update state directory: %w", err)
	}
	encoded, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(dir, ".pro-auto-update-state-*.tmp")
	if err != nil {
		return fmt.Errorf("stage pro auto-update state: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("commit pro auto-update state: %w", err)
	}
	cleanup = false
	return nil
}

func ensureProInstallID(state *ProAutoUpdateState) bool {
	if strings.TrimSpace(state.InstallID) != "" {
		return false
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Fallback to timestamp entropy if rand.Read fails unexpectedly.
		binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixNano()))
	}
	state.InstallID = hex.EncodeToString(b[:])
	return true
}

// proAutoUpdateSlotMinute deterministically maps an install ID into the daily
// 02:00..05:59 local overnight window (offset 0..239 minutes after 02:00).
func proAutoUpdateSlotMinute(installID string) int {
	sum := sha256.Sum256([]byte("pulse-pro-auto-update:" + installID))
	return int(binary.BigEndian.Uint32(sum[:4]) % proAutoUpdateWindowMinutes)
}

func isWithinOvernightSlot(now time.Time, slotOffsetMinutes int) bool {
	localNow := now.Local()
	minuteOfDay := localNow.Hour()*60 + localNow.Minute()
	slotStart := proAutoUpdateWindowStartHr*60 + slotOffsetMinutes
	windowEnd := proAutoUpdateWindowEndHr * 60
	return minuteOfDay >= slotStart && minuteOfDay < windowEnd
}

func (m *Manager) defaultProAutoUpdateDeps() ProAutoUpdateDeps {
	return ProAutoUpdateDeps{
		Now:           time.Now,
		IsPro:         edition.IsPro,
		IsEnvDisabled: config.IsAutoUpdateDisabledByEnv,
		GetVersion:    GetCurrentVersion,
		CheckForUpdate: func(ctx context.Context, channel string) (*UpdateInfo, error) {
			return m.CheckForUpdatesWithOptions(ctx, UpdateCheckOptions{
				Channel: channel,
				Force:   true,
			})
		},
		ApplyUpdate: m.ApplyUpdate,
	}
}

// ReconcilePendingProAutoUpdate inspects any persisted in-flight Pro update
// from before restart. Matching running version confirms startup; mismatch
// suppresses the failed target version so it never loops nightly.
func (m *Manager) ReconcilePendingProAutoUpdate() {
	m.reconcilePendingProAutoUpdateWithDeps(m.defaultProAutoUpdateDeps())
}

func (m *Manager) reconcilePendingProAutoUpdateWithDeps(deps ProAutoUpdateDeps) {
	if deps.IsPro != nil && !deps.IsPro() {
		return
	}
	statePath := m.proAutoUpdateStatePath()
	state, err := loadProAutoUpdateState(statePath)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to read Pro auto-update state during startup reconciliation")
		return
	}
	dirty := ensureProInstallID(&state)
	if state.Pending != nil {
		currentInfo, vErr := deps.GetVersion()
		runningVer := ""
		if vErr == nil && currentInfo != nil {
			runningVer = strings.TrimPrefix(strings.TrimSpace(currentInfo.Version), "v")
		}
		targetVer := strings.TrimPrefix(strings.TrimSpace(state.Pending.TargetVersion), "v")
		if runningVer != "" && runningVer == targetVer {
			log.Info().
				Str("version", targetVer).
				Str("channel", state.Pending.Channel).
				Msg("Confirmed unattended Pulse Pro update after restart")
			state.SuppressedVersion = ""
			state.SuppressedReason = ""
		} else {
			log.Warn().
				Str("expectedVersion", targetVer).
				Str("runningVersion", runningVer).
				Msg("Unattended Pulse Pro update did not activate on restart; suppressing version until a newer release is published")
			state.SuppressedVersion = targetVer
			state.SuppressedReason = "startup_mismatch_or_interrupted"
		}
		state.Pending = nil
		dirty = true
	}
	if dirty {
		if err := saveProAutoUpdateState(statePath, state); err != nil {
			log.Warn().Err(err).Msg("Failed to persist Pro auto-update state during startup reconciliation")
		}
	}
}

func (m *Manager) snapshotProAutoUpdatePolicy(isEnvDisabled func() bool) (channel string, allowed bool) {
	if isEnvDisabled != nil && isEnvDisabled() {
		return "stable", false
	}
	if m.config == nil {
		return "stable", false
	}
	config.Mu.RLock()
	channel = config.EffectiveUpdateChannel(m.config.UpdateChannel, "")
	enabled := m.config.AutoUpdateEnabled
	previewConsent := m.config.AutoUpdatePreviewConsent
	proConsent := m.config.AutoUpdateProConsent
	config.Mu.RUnlock()
	allowed = config.EffectiveAutoUpdateEnabledForEdition(channel, enabled, previewConsent, true, proConsent)
	return channel, allowed
}

// StartProAutoUpdater launches the single cancellable overnight auto-update
// loop for supported Pulse Pro systemd/Proxmox VE installations.
func (m *Manager) StartProAutoUpdater(ctx context.Context) {
	if !edition.IsPro() {
		return
	}
	currentInfo, err := GetCurrentVersion()
	if err != nil || currentInfo == nil || currentInfo.IsDocker || currentInfo.IsSourceBuild {
		return
	}
	deployment := strings.ToLower(strings.TrimSpace(currentInfo.DeploymentType))
	if deployment != "systemd" && deployment != "proxmoxve" {
		return
	}
	m.proSchedulerStopMu.Lock()
	if m.proSchedulerStarted {
		m.proSchedulerStopMu.Unlock()
		return
	}
	m.proSchedulerStarted = true
	m.proSchedulerStopMu.Unlock()

	m.ReconcilePendingProAutoUpdate()

	deps := m.defaultProAutoUpdateDeps()
	go func() {
		ticker := time.NewTicker(proAutoUpdatePollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-m.shutdownCh:
				return
			case <-ticker.C:
				m.maybeRunProAutoUpdate(ctx, deps)
			}
		}
	}()
}

func (m *Manager) maybeRunProAutoUpdate(ctx context.Context, deps ProAutoUpdateDeps) {
	now := deps.Now()
	statePath := m.proAutoUpdateStatePath()
	state, err := loadProAutoUpdateState(statePath)
	if err != nil {
		log.Warn().Err(err).Msg("Skipping unattended Pulse Pro update: state file unreadable")
		return
	}
	if ensureProInstallID(&state) {
		if err := saveProAutoUpdateState(statePath, state); err != nil {
			log.Warn().Err(err).Msg("Skipping unattended Pulse Pro update: could not initialize state file")
			return
		}
	}
	today := now.Local().Format("2006-01-02")
	if state.LastAttemptDate == today {
		return
	}
	if !isWithinOvernightSlot(now, proAutoUpdateSlotMinute(state.InstallID)) {
		return
	}
	_ = m.runProAutoUpdateOnce(ctx, deps)
}

// runProAutoUpdateOnce executes one gated Pro unattended check and apply cycle.
func (m *Manager) runProAutoUpdateOnce(ctx context.Context, deps ProAutoUpdateDeps) error {
	if deps.IsPro != nil && !deps.IsPro() {
		return nil
	}
	channel, allowed := m.snapshotProAutoUpdatePolicy(deps.IsEnvDisabled)
	if !allowed {
		return nil
	}
	if !m.HasProUpdateCredentials() {
		log.Debug().Msg("Skipping unattended Pulse Pro update: activation credentials unavailable")
		return nil
	}

	currentInfo, err := deps.GetVersion()
	if err != nil || currentInfo == nil {
		return fmt.Errorf("cannot verify current version for unattended Pro update: %w", err)
	}
	if currentInfo.IsDocker || currentInfo.IsSourceBuild {
		return nil
	}

	statePath := m.proAutoUpdateStatePath()
	state, err := loadProAutoUpdateState(statePath)
	if err != nil {
		return fmt.Errorf("load pro auto-update state: %w", err)
	}
	ensureProInstallID(&state)
	today := deps.Now().Local().Format("2006-01-02")

	checkCtx, checkCancel := context.WithTimeout(ctx, proAutoUpdateCheckTimeout)
	info, err := deps.CheckForUpdate(checkCtx, channel)
	checkCancel()
	if err != nil {
		log.Warn().Err(err).Str("channel", channel).Msg("Unattended Pulse Pro update check failed")
		// A refused licence stays refused; only an outage is worth asking about
		// again a minute later.
		if isProBrokerRefusal(err) {
			state.LastAttemptDate = today
			_ = saveProAutoUpdateState(statePath, state)
		}
		return err
	}

	state.LastAttemptDate = today
	if info == nil || !info.Available || strings.TrimSpace(info.DownloadURL) == "" {
		_ = saveProAutoUpdateState(statePath, state)
		return nil
	}

	targetVersion := strings.TrimPrefix(strings.TrimSpace(info.LatestVersion), "v")
	if info.IsMajorUpgrade {
		log.Info().
			Str("current", currentInfo.Version).
			Str("latest", targetVersion).
			Msg("Skipping unattended Pulse Pro major upgrade")
		_ = saveProAutoUpdateState(statePath, state)
		return nil
	}
	if state.SuppressedVersion != "" && state.SuppressedVersion == targetVersion {
		log.Info().
			Str("version", targetVersion).
			Str("reason", state.SuppressedReason).
			Msg("Skipping suppressed Pulse Pro update version until a newer release ships")
		_ = saveProAutoUpdateState(statePath, state)
		return nil
	}
	if m.userRolledBackFrom(targetVersion) {
		log.Info().
			Str("version", targetVersion).
			Msg("Skipping Pulse Pro update version that was rolled back until a newer release ships")
		_ = saveProAutoUpdateState(statePath, state)
		return nil
	}

	// Record the attempt before it starts. If Pulse is killed during it, for
	// example for lack of memory, the restarted process must not begin the same
	// update again and again for the rest of the night.
	if err := saveProAutoUpdateState(statePath, state); err != nil {
		return fmt.Errorf("failed to persist Pro update attempt: %w", err)
	}

	applyCtx, applyCancel := context.WithTimeout(ctx, proAutoUpdateApplyTimeout)
	defer applyCancel()

	applyErr := deps.ApplyUpdate(applyCtx, ApplyUpdateRequest{
		DownloadURL:        info.DownloadURL,
		Channel:            channel,
		ExpectedVersion:    targetVersion,
		RejectMajorUpgrade: true,
		InitiatedBy:        InitiatedByAuto,
		InitiatedVia:       InitiatedViaProScheduler,
		Notes:              "Scheduled overnight Pulse Pro update",
		PreApplyCheck: func(checkCtx context.Context, resolvedVersion string) error {
			// Re-verify consent, channel, env veto, and Pro activation right before mutation.
			latestChannel, stillAllowed := m.snapshotProAutoUpdatePolicy(deps.IsEnvDisabled)
			if !stillAllowed || latestChannel != channel {
				return fmt.Errorf("auto-update consent or channel changed before installation")
			}
			if !m.HasProUpdateCredentials() {
				return fmt.Errorf("Pulse Pro activation credentials are no longer available")
			}
			if deps.DrainBeforeApply != nil {
				if err := deps.DrainBeforeApply(checkCtx); err != nil {
					return fmt.Errorf("deferring unattended update because active work did not drain: %w", err)
				}
			}
			// Durably record pending attempt BEFORE mutating binary; fail closed on write error.
			state.LastAttemptDate = today
			state.Pending = &ProAutoUpdatePending{
				TargetVersion:   strings.TrimPrefix(strings.TrimSpace(resolvedVersion), "v"),
				PreviousVersion: strings.TrimPrefix(strings.TrimSpace(currentInfo.Version), "v"),
				Channel:         channel,
				StartedAt:       deps.Now().UTC(),
			}
			if err := saveProAutoUpdateState(statePath, state); err != nil {
				return fmt.Errorf("failed to persist pending Pro update state: %w", err)
			}
			return nil
		},
	})
	if applyErr != nil {
		log.Warn().Err(applyErr).Str("targetVersion", targetVersion).Msg("Unattended Pulse Pro update failed")
		state.Pending = nil
		state.LastAttemptDate = today
		if shouldSuppressFailedProVersion(applyErr) {
			state.SuppressedVersion = targetVersion
			state.SuppressedReason = "apply_failed"
		}
		_ = saveProAutoUpdateState(statePath, state)
		return applyErr
	}
	return nil
}

// userRolledBackFrom reports whether Update History holds a finished rollback
// that left this version. The community updater script applies the same rule.
func (m *Manager) userRolledBackFrom(version string) bool {
	if m.history == nil {
		return false
	}
	for _, entry := range m.history.ListEntries(HistoryFilter{Action: "rollback", Status: StatusSuccess}) {
		if strings.TrimPrefix(strings.TrimSpace(entry.VersionFrom), "v") == version {
			return true
		}
	}
	return false
}

// shouldSuppressFailedProVersion reports whether a failure says something about
// the release itself. A full disk or an unwritable file does not, and the same
// version is tried again the next night.
func shouldSuppressFailedProVersion(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{
		"pre-install validation",
		"expected pulse pro edition",
		"signature verification failed",
		"checksum",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}
