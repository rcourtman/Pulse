package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

const hostContinuityFileName = "host_continuity.json"

// HostContinuityEntry stores the minimum durable identity and report watermark
// needed to recognise an existing standalone host and reject older telemetry
// across restart and upgrade boundaries before the next live report arrives.
type HostContinuityEntry struct {
	HostID            string   `json:"hostId"`
	ReportHostID      string   `json:"reportHostId,omitempty"`
	AgentReportedID   string   `json:"agentReportedId,omitempty"`
	Hostname          string   `json:"hostname,omitempty"`
	DisplayName       string   `json:"displayName,omitempty"`
	MachineID         string   `json:"machineId,omitempty"`
	TokenID           string   `json:"tokenId,omitempty"`
	TokenHash         string   `json:"tokenHash,omitempty"`
	RemovedTokenHash  string   `json:"removedTokenHash,omitempty"`
	DeniedTokenIDs    []string `json:"deniedTokenIds,omitempty"`
	AgentVersion      string   `json:"agentVersion,omitempty"`
	APTCheckState     string   `json:"aptCheckState,omitempty"`
	Platform          string   `json:"platform,omitempty"`
	NodeLinkSource    string   `json:"nodeLinkSource,omitempty"`
	LinkedNodeID      string   `json:"linkedNodeId,omitempty"`
	LinkedVMID        string   `json:"linkedVmId,omitempty"`
	LinkedContainerID string   `json:"linkedContainerId,omitempty"`
	IsLegacy          bool     `json:"isLegacy,omitempty"`
	// SharesMachineID records that another machine was seen reporting this
	// entry's machine ID while this one was too, so they are clones and not
	// one machine under an old and a new hostname. It never reverts.
	SharesMachineID bool      `json:"sharesMachineId,omitempty"`
	LastSeen        time.Time `json:"lastSeen,omitempty"`
	IntervalSeconds int       `json:"intervalSeconds,omitempty"`
	// Report ordering and transport activity are persisted independently from
	// accepted telemetry freshness. LastSeen is the server receipt time of the
	// last accepted report; ReportLastReceivedAt includes rejected stale or
	// duplicate arrivals, while ReportObservedAt is the agent-authored clock.
	ReportObservedAt       time.Time `json:"reportObservedAt,omitempty"`
	ReportLastReceivedAt   time.Time `json:"reportLastReceivedAt,omitempty"`
	ReportStreamID         string    `json:"reportStreamId,omitempty"`
	ReportSequence         uint64    `json:"reportSequence,omitempty"`
	RetiredReportStreamIDs []string  `json:"retiredReportStreamIds,omitempty"`
	RemovedAt              time.Time `json:"removedAt,omitempty"`
	// DockerAllowed records that the operator let the Docker host of this
	// removed entry report again without the host agent.
	DockerAllowed bool `json:"dockerAllowed,omitempty"`
}

// hostContinuityLivenessFlushDelay bounds how long a report's liveness-only
// change waits in memory before the journal is rewritten. Every accepted or
// rejected host report used to rewrite the whole journal, and the journal
// grows with the fleet, so its write volume grew with the square of the host
// count (about 1.5 GiB/day at 30 agents).
var hostContinuityLivenessFlushDelay = 15 * time.Second

// HostContinuityStore persists recent standalone host identity and report
// ordering so licensing, grandfather-floor, and telemetry-transition
// continuity survive process restarts.
type HostContinuityStore struct {
	mu       sync.RWMutex
	entries  map[string]HostContinuityEntry
	dataPath string
	fs       FileSystem
	loadErr  error
	copy     journalCopy

	// dirty marks liveness-only changes held in memory but not yet written.
	// flushGeneration invalidates a scheduled flush that Flush or Close has
	// already covered. After Close, observations are written synchronously.
	dirty           bool
	flushScheduled  bool
	flushGeneration uint64
	closed          bool
}

func NewHostContinuityStore(dataPath string, fs FileSystem) *HostContinuityStore {
	store := &HostContinuityStore{
		entries:  make(map[string]HostContinuityEntry),
		dataPath: dataPath,
		fs:       fs,
	}
	if store.fs == nil {
		store.fs = defaultFileSystem{}
	}
	if err := store.Load(); err != nil {
		store.mu.Lock()
		store.loadErr = err
		store.mu.Unlock()
		if logging.FirstWithin(repeatedLoadFailureInterval, filepath.Join(dataPath, "host_continuity.json")+err.Error()) {
			log.Warn().Err(err).Msg("Failed to load host continuity state")
		}
	}
	return store
}

func normalizeHostContinuityEntry(entry HostContinuityEntry) (HostContinuityEntry, bool) {
	entry.HostID = strings.TrimSpace(entry.HostID)
	if entry.HostID == "" {
		return HostContinuityEntry{}, false
	}

	entry.ReportHostID = strings.TrimSpace(entry.ReportHostID)
	entry.AgentReportedID = strings.TrimSpace(entry.AgentReportedID)
	entry.Hostname = strings.TrimSpace(entry.Hostname)
	entry.DisplayName = strings.TrimSpace(entry.DisplayName)
	entry.MachineID = strings.TrimSpace(entry.MachineID)
	entry.TokenID = strings.TrimSpace(entry.TokenID)
	entry.TokenHash = strings.TrimSpace(entry.TokenHash)
	entry.RemovedTokenHash = strings.TrimSpace(entry.RemovedTokenHash)
	entry.DeniedTokenIDs = uniqueTrimmedStrings(entry.DeniedTokenIDs...)
	sort.Strings(entry.DeniedTokenIDs)
	entry.AgentVersion = strings.TrimSpace(entry.AgentVersion)
	entry.Platform = strings.TrimSpace(entry.Platform)
	entry.LinkedNodeID = strings.TrimSpace(entry.LinkedNodeID)
	entry.LinkedVMID = strings.TrimSpace(entry.LinkedVMID)
	entry.LinkedContainerID = strings.TrimSpace(entry.LinkedContainerID)
	entry.ReportStreamID = strings.TrimSpace(entry.ReportStreamID)
	entry.RetiredReportStreamIDs = uniqueTrimmedStrings(entry.RetiredReportStreamIDs...)
	if len(entry.RetiredReportStreamIDs) > 8 {
		entry.RetiredReportStreamIDs = append([]string(nil), entry.RetiredReportStreamIDs[len(entry.RetiredReportStreamIDs)-8:]...)
	}
	if entry.ReportStreamID == "" {
		entry.ReportSequence = 0
	}
	if !entry.LastSeen.IsZero() {
		entry.LastSeen = entry.LastSeen.UTC()
	}
	if !entry.ReportObservedAt.IsZero() {
		entry.ReportObservedAt = entry.ReportObservedAt.UTC()
	}
	if !entry.ReportLastReceivedAt.IsZero() {
		entry.ReportLastReceivedAt = entry.ReportLastReceivedAt.UTC()
	}
	if !entry.RemovedAt.IsZero() {
		entry.RemovedAt = entry.RemovedAt.UTC()
	}
	return entry, true
}

// LoadError returns the error observed while loading the continuity journal.
// Once removal tombstones are present this journal is security-sensitive:
// callers must not silently start with an empty blocklist when it is unreadable.
func (s *HostContinuityStore) LoadError() error {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadErr
}

func (s *HostContinuityStore) Load() error {
	var entries map[string]HostContinuityEntry
	if err := loadJournal(s.fs, s.dataPath, hostContinuityFileName, maxHostContinuityFileSizeBytes, func(data []byte) error {
		entries = nil
		return json.Unmarshal(data, &entries)
	}); err != nil {
		return err
	}

	normalized := make(map[string]HostContinuityEntry, len(entries))
	for _, entry := range entries {
		if normalizedEntry, ok := normalizeHostContinuityEntry(entry); ok {
			normalized[normalizedEntry.HostID] = normalizedEntry
		}
	}

	s.mu.Lock()
	s.entries = normalized
	s.loadErr = nil
	s.mu.Unlock()
	return nil
}

// save writes the whole journal, including any pending liveness changes.
func (s *HostContinuityStore) save() error {
	return s.saveWithSync(false)
}

func (s *HostContinuityStore) saveWithSync(durable bool) error {
	return s.saveWithin(maxHostContinuityFileSizeBytes, durable)
}

// saveWithin writes a change to a host's identity, credentials or links.
func (s *HostContinuityStore) saveWithin(maxBytes int64, durable bool) error {
	return s.write(maxBytes, durable, true)
}

func (s *HostContinuityStore) write(maxBytes int64, durable, changed bool) error {
	data, err := json.Marshal(s.entries)
	if err != nil {
		return fmt.Errorf("failed to marshal continuity: %w", err)
	}
	if err := checkMetadataFileSize(hostContinuityFileName, data, maxBytes); err != nil {
		return err
	}
	if err := s.copy.save(s.fs, s.dataPath, hostContinuityFileName, data, changed); err != nil {
		return err
	}
	if durable {
		path := filepath.Join(s.dataPath, hostContinuityFileName)
		if err := writeConfigFileAtomicDurable(s.fs, path, data, 0600); err != nil {
			return err
		}
	} else {
		if err := persistMetadata(s.fs, s.dataPath, hostContinuityFileName, data); err != nil {
			return err
		}
	}
	s.dirty = false
	return nil
}

// ObserveReport records the continuity entry derived from one host report.
// A new host, or any change to identity, credentials, links, legacy state or
// the report stream, is written before it returns, exactly as Upsert does. A
// change confined to receipt times, the accepted time and the sequence within
// the same stream updates memory at once, so ordering decisions in this
// process see it immediately, and reaches disk within
// hostContinuityLivenessFlushDelay, at the next synchronous write, or on
// Flush/Close. A crash can therefore lose at most that delay of watermark
// advance. If it leaves the journal unreadable, the copy described at
// journalCopy takes over.
func (s *HostContinuityStore) ObserveReport(entry HostContinuityEntry) error {
	normalized, ok := normalizeHostContinuityEntry(entry)
	if !ok {
		return fmt.Errorf("host continuity entry requires host ID")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	previous, existed := s.entries[normalized.HostID]
	if s.closed || !existed || !hostContinuityLivenessOnlyChange(previous, normalized) {
		maxBytes := maxHostContinuityFileSizeBytes
		if !existed {
			maxBytes = maxHostContinuityNewHostBytes
		} else if hostContinuityEntryGrows(previous, normalized) {
			maxBytes = maxHostContinuityReportBytes
		}
		s.entries[normalized.HostID] = normalized
		if err := s.saveWithin(maxBytes, false); err != nil {
			if existed {
				s.entries[normalized.HostID] = previous
			} else {
				delete(s.entries, normalized.HostID)
			}
			return err
		}
		return nil
	}

	s.entries[normalized.HostID] = normalized
	s.dirty = true
	if !s.flushScheduled {
		s.flushScheduled = true
		generation := s.flushGeneration
		time.AfterFunc(hostContinuityLivenessFlushDelay, func() { s.flushScheduledWrite(generation) })
	}
	return nil
}

// hostContinuityEntryGrows ignores receipt times and sequence numbers, whose
// length varies from one report to the next.
func hostContinuityEntryGrows(previous, next HostContinuityEntry) bool {
	if hostContinuityLivenessOnlyChange(previous, next) {
		return false
	}
	before, beforeErr := json.Marshal(previous)
	after, afterErr := json.Marshal(next)
	return beforeErr != nil || afterErr != nil || len(after) > len(before)
}

func (s *HostContinuityStore) flushScheduledWrite(generation uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if generation != s.flushGeneration {
		return
	}
	s.flushScheduled = false
	if !s.dirty {
		return
	}
	if err := s.write(maxHostContinuityFileSizeBytes, false, false); err != nil {
		// Memory stays authoritative; the next observation schedules another
		// attempt and Flush/Close report the failure.
		log.Warn().Err(err).Msg("Failed to persist deferred host continuity state")
	}
}

// Flush writes pending liveness changes now.
func (s *HostContinuityStore) Flush() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

// Close flushes pending liveness changes and makes later observations write
// synchronously, so no deferred write can land after shutdown.
func (s *HostContinuityStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return s.flushLocked()
}

func (s *HostContinuityStore) flushLocked() error {
	s.flushGeneration++
	s.flushScheduled = false
	if !s.dirty {
		return nil
	}
	return s.write(maxHostContinuityFileSizeBytes, false, false)
}

// hostContinuityLivenessOnlyChange reports whether next differs from previous
// only in fields every report advances. A changed or newly retired report
// stream is an ordering boundary and is never deferred.
func hostContinuityLivenessOnlyChange(previous, next HostContinuityEntry) bool {
	if previous.ReportStreamID != next.ReportStreamID ||
		!slices.Equal(previous.RetiredReportStreamIDs, next.RetiredReportStreamIDs) ||
		!slices.Equal(previous.DeniedTokenIDs, next.DeniedTokenIDs) {
		return false
	}
	for _, entry := range []*HostContinuityEntry{&previous, &next} {
		entry.LastSeen = time.Time{}
		entry.ReportObservedAt = time.Time{}
		entry.ReportLastReceivedAt = time.Time{}
		entry.ReportSequence = 0
		entry.RetiredReportStreamIDs = nil
		entry.DeniedTokenIDs = nil
	}
	return reflect.DeepEqual(previous, next)
}

func (s *HostContinuityStore) Upsert(entry HostContinuityEntry) error {
	return s.upsertWithSync(entry, false)
}

// UpsertDurable writes and fsyncs the continuity file and parent directory so
// removal tombstones survive a power loss or crash.
func (s *HostContinuityStore) UpsertDurable(entry HostContinuityEntry) error {
	return s.upsertWithSync(entry, true)
}

func (s *HostContinuityStore) upsertWithSync(entry HostContinuityEntry, durable bool) error {
	normalized, ok := normalizeHostContinuityEntry(entry)
	if !ok {
		return fmt.Errorf("host continuity entry requires host ID")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	previous, existed := s.entries[normalized.HostID]
	s.entries[normalized.HostID] = normalized
	if err := s.saveWithSync(durable); err != nil {
		if existed {
			s.entries[normalized.HostID] = previous
		} else {
			delete(s.entries, normalized.HostID)
		}
		return err
	}
	return nil
}

func (s *HostContinuityStore) DeleteDurable(hostID string) error {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	previous, existed := s.entries[hostID]
	delete(s.entries, hostID)
	if err := s.saveWithSync(true); err != nil {
		if existed {
			s.entries[hostID] = previous
		}
		return err
	}
	return nil
}

func (s *HostContinuityStore) Delete(hostID string) error {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	previous, existed := s.entries[hostID]
	delete(s.entries, hostID)
	if err := s.save(); err != nil {
		if existed {
			s.entries[hostID] = previous
		}
		return err
	}
	return nil
}

// ClearRemoval atomically converts a tombstone back into an active continuity
// entry. The identity metadata is retained so an explicitly re-enrolled agent
// keeps its canonical host ID across the transition.
func (s *HostContinuityStore) ClearRemoval(
	hostID string,
	replacementTokenID string,
	clearDeniedTokens bool,
) (bool, error) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return false, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.entries[hostID]
	if !ok || entry.RemovedAt.IsZero() {
		return false, nil
	}
	previous := entry
	entry.RemovedAt = time.Time{}
	entry.RemovedTokenHash = ""
	entry.DockerAllowed = false
	if replacementTokenID = strings.TrimSpace(replacementTokenID); replacementTokenID != "" {
		entry.TokenID = replacementTokenID
		entry.TokenHash = ""
	}
	if clearDeniedTokens {
		entry.DeniedTokenIDs = nil
	}
	s.entries[hostID] = entry
	if err := s.save(); err != nil {
		s.entries[hostID] = previous
		return false, err
	}
	return true, nil
}

// AllowRemovedDocker lets the Docker host beside a removed entry report again.
// The entry stays removed.
func (s *HostContinuityStore) AllowRemovedDocker(hostID string) error {
	hostID = strings.TrimSpace(hostID)
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.entries[hostID]
	if !ok || entry.RemovedAt.IsZero() || entry.DockerAllowed {
		return nil
	}
	previous := entry
	entry.DockerAllowed = true
	s.entries[hostID] = entry
	if err := s.save(); err != nil {
		s.entries[hostID] = previous
		return err
	}
	return nil
}

func (s *HostContinuityStore) Get(hostID string) (HostContinuityEntry, bool) {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return HostContinuityEntry{}, false
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.entries[hostID]
	return entry, ok
}

// SameMachine returns the entry of the machine that reports machineID and
// hostname under tokenID, whatever ID it is kept under and however long ago it
// reported. A removed entry is returned only when no enrolled one matches.
func (s *HostContinuityStore) SameMachine(tokenID, machineID, hostname string) (HostContinuityEntry, bool) {
	tokenID = strings.TrimSpace(tokenID)
	var best HostContinuityEntry
	found := false
	if tokenID == "" {
		return best, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, entry := range s.entries {
		if entry.TokenID != tokenID ||
			!hostContinuityIdentityMatches(entry.MachineID, machineID) ||
			!hostContinuityHostnameMatches(entry.Hostname, hostname) {
			continue
		}
		if found {
			if enrolled := entry.RemovedAt.IsZero(); enrolled != best.RemovedAt.IsZero() {
				if !enrolled {
					continue
				}
			} else if !entry.LastSeen.After(best.LastSeen) {
				continue
			}
		}
		best, found = entry, true
	}
	return best, found
}

func (s *HostContinuityStore) RecentEntries(since time.Time) []HostContinuityEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]HostContinuityEntry, 0, len(s.entries))
	for _, entry := range s.entries {
		if !entry.RemovedAt.IsZero() {
			continue
		}
		if !since.IsZero() && entry.LastSeen.Before(since) {
			continue
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastSeen.Equal(out[j].LastSeen) {
			return out[i].HostID < out[j].HostID
		}
		return out[i].LastSeen.After(out[j].LastSeen)
	})
	return out
}

// RemovedEntries returns all persisted removal tombstones, newest first.
func (s *HostContinuityStore) RemovedEntries() []HostContinuityEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]HostContinuityEntry, 0, len(s.entries))
	for _, entry := range s.entries {
		if entry.RemovedAt.IsZero() {
			continue
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RemovedAt.Equal(out[j].RemovedAt) {
			return out[i].HostID < out[j].HostID
		}
		return out[i].RemovedAt.After(out[j].RemovedAt)
	})
	return out
}

func (s *HostContinuityStore) Match(
	reportHostID string,
	machineID string,
	agentID string,
	hostname string,
	tokenID string,
	since time.Time,
) (HostContinuityEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	candidates := uniqueTrimmedStrings(reportHostID, machineID, agentID)
	hostname = strings.TrimSpace(hostname)
	tokenID = strings.TrimSpace(tokenID)
	machineID = strings.TrimSpace(machineID)

	var best HostContinuityEntry
	matched := false
	bestExactID := false
	// An alias can name more than one record: a token refused another host's
	// identity reports under a derived ID that keeps the ID it asked for as an
	// alias. The reporting token's own record wins over a newer one, and when
	// neither belongs to the reporting token (such as a fresh install token
	// after a restart), an exact HostID match beats a forked alias match so a
	// derived record never captures the host it was forked from.
	preferred := func(entry HostContinuityEntry, exactID bool) bool {
		if !matched {
			return true
		}
		own := tokenID != "" && entry.TokenID == tokenID
		if bestOwn := tokenID != "" && best.TokenID == tokenID; own != bestOwn {
			return own
		}
		if exactID != bestExactID {
			return exactID
		}
		return entry.LastSeen.After(best.LastSeen)
	}

	for _, entry := range s.entries {
		if !entry.RemovedAt.IsZero() {
			continue
		}
		if !since.IsZero() && entry.LastSeen.Before(since) {
			continue
		}

		matchedByAlias := false
		exactIDMatch := false
		for _, candidate := range candidates {
			if hostContinuityIdentityMatches(entry.HostID, candidate) {
				matchedByAlias = true
				exactIDMatch = true
				break
			}
			if hostContinuityIdentityMatches(entry.ReportHostID, candidate) ||
				hostContinuityIdentityMatches(entry.MachineID, candidate) ||
				hostContinuityIdentityMatches(entry.AgentReportedID, candidate) {
				matchedByAlias = true
			}
		}

		if matchedByAlias {
			if preferred(entry, exactIDMatch) {
				best = entry
				matched = true
				bestExactID = exactIDMatch
			}
			continue
		}
		if !hostContinuityHostnameMatches(entry.Hostname, hostname) {
			continue
		}
		if tokenID != "" && (entry.TokenID == "" || entry.TokenID != tokenID) {
			continue
		}
		// Hostname+token alone must not adopt another machine's identity: two
		// standalone sites reusing one short hostname and one shared install
		// token are distinct machines, and folding them here is what collapsed
		// the reporter's estate in #1753. A recorded machine ID that disagrees
		// with the report's machine ID is proof of a different machine.
		if machineID != "" && strings.TrimSpace(entry.MachineID) != "" && !strings.EqualFold(strings.TrimSpace(entry.MachineID), machineID) {
			continue
		}
		if preferred(entry, false) {
			best = entry
			matched = true
			bestExactID = false
		}
	}

	return best, matched
}

func hostContinuityIdentityMatches(left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	return left != "" && right != "" && strings.EqualFold(left, right)
}

func hostContinuityHostnameMatches(left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" || right == "" {
		return false
	}
	return strings.EqualFold(left, right) || unifiedresources.HostnamesEquivalent(left, right)
}

func uniqueTrimmedStrings(values ...string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

// SetNodeLinkIntents writes all affected links as one journal transaction.
// It preserves report watermarks, credentials and removal tombstones.
func (s *HostContinuityStore) SetNodeLinkIntents(links []HostContinuityEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return s.loadErr
	}
	previous := make(map[string]HostContinuityEntry, len(s.entries))
	for id, entry := range s.entries {
		previous[id] = entry
	}
	for _, link := range links {
		// An operator can replace an owner which has not reported since restart.
		// Persist that owner's unlink too, so it cannot reclaim the selection.
		if link.NodeLinkSource == "manual" && link.LinkedNodeID != "" {
			for id, prior := range s.entries {
				if id != link.HostID && prior.LinkedNodeID == link.LinkedNodeID && prior.RemovedAt.IsZero() {
					prior.LinkedNodeID, prior.NodeLinkSource = "", "unlinked"
					s.entries[id] = prior
				}
			}
		}
		entry, ok := s.entries[link.HostID]
		if !ok {
			entry = link
		}
		entry.LinkedNodeID = link.LinkedNodeID
		entry.LinkedVMID, entry.LinkedContainerID = "", ""
		entry.NodeLinkSource = link.NodeLinkSource
		s.entries[link.HostID] = entry
	}
	if err := s.save(); err != nil {
		s.entries = previous
		return err
	}
	return nil
}

// NodeLinkReservedByOther protects an operator-selected node even before its
// owner reconnects after restart. Removal releases the reservation.
func (s *HostContinuityStore) NodeLinkReservedByOther(hostID, nodeID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for id, entry := range s.entries {
		if id != hostID && entry.NodeLinkSource == "manual" &&
			entry.LinkedNodeID == nodeID && entry.RemovedAt.IsZero() {
			return true
		}
	}
	return false
}
