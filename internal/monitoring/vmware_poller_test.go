package monitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
)

func assertPlatformPollInflight(t *testing.T, kind string, want int) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	r.Header.Set("Accept", "text/plain; version=0.0.4")
	promhttp.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("metrics status = %d", w.Code)
	}
	prefix := fmt.Sprintf("pulse_monitor_poll_inflight{instance_type=%q} ", kind)
	for line := range strings.SplitSeq(w.Body.String(), "\n") {
		if strings.HasPrefix(line, prefix) {
			if line != fmt.Sprintf("%s%d", prefix, want) {
				t.Fatalf("scraped %s, want %d", line, want)
			}
			t.Logf("scraped %s", line)
			return
		}
	}
	t.Fatalf("missing metrics series %q", prefix)
}

type vmwareProviderWithHeldRecords struct {
	vmwarePollerProvider
	readingRecords chan struct{}
	releaseRecords chan struct{}
}

func (p *vmwareProviderWithHeldRecords) Records() []unifiedresources.IngestRecord {
	close(p.readingRecords)
	<-p.releaseRecords
	return p.vmwarePollerProvider.Records()
}

func TestVMwarePollInflightIncludesInventoryPublication(t *testing.T) {
	previous := vmware.IsFeatureEnabled()
	vmware.SetFeatureEnabled(true)
	t.Cleanup(func() { vmware.SetFeatureEnabled(previous) })

	poller := NewVMwarePoller(nil, time.Minute)
	provider := &vmwareProviderWithHeldRecords{
		vmwarePollerProvider: vmware.NewProvider(vmware.InventorySnapshot{
			ConnectionID: "fixture",
			Hosts:        []vmware.InventoryHost{{Host: "host-1", Name: "esxi-01"}},
		}),
		readingRecords: make(chan struct{}),
		releaseRecords: make(chan struct{}),
	}
	poller.providersByOrg["default"] = map[string]vmwarePollerProvider{"fixture": provider}
	before := scrapeVMwarePollResults(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		poller.pollAll(t.Context())
	}()
	released := false
	defer func() {
		if !released {
			close(provider.releaseRecords)
		}
		<-done
	}()
	select {
	case <-provider.readingRecords:
	case <-time.After(3 * time.Second):
		t.Fatal("poll did not reach inventory publication")
	}
	assertPlatformPollInflight(t, "vmware", 1)
	assertVMwarePollResultDelta(t, before, nil)
	close(provider.releaseRecords)
	released = true
	<-done
	assertPlatformPollInflight(t, "vmware", 0)
	assertVMwarePollResultDelta(t, before, map[string]float64{"published": 1})
	if records := poller.GetCurrentRecordsForOrg("default"); len(records) != 1 {
		t.Fatalf("published inventory has %d records, want one host", len(records))
	}
}

func scrapeVMwarePollResults(t *testing.T) map[string]float64 {
	t.Helper()
	getPollMetrics()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	results := make(map[string]float64, 3)
	for _, family := range families {
		if family.GetName() != "pulse_monitor_vmware_poll_results_total" {
			continue
		}
		for _, metric := range family.GetMetric() {
			labels := metric.GetLabel()
			require.Len(t, labels, 1, "vSphere poll results must not expose connection or tenant identities")
			require.Equal(t, "result", labels[0].GetName())
			require.NotNil(t, metric.GetCounter())
			results[labels[0].GetValue()] = metric.GetCounter().GetValue()
		}
	}
	require.ElementsMatch(t, []string{"published", "timeout", "error"}, slices.Collect(maps.Keys(results)))
	return results
}

func assertVMwarePollResultDelta(t *testing.T, before, want map[string]float64) {
	t.Helper()
	after := scrapeVMwarePollResults(t)
	for result, count := range after {
		require.Equal(t, want[result], count-before[result], "vSphere result %q", result)
	}
}

type vmwareProviderWithRefresh struct {
	vmwarePollerProvider
	refresh func(context.Context) error
}

func (p *vmwareProviderWithRefresh) Refresh(ctx context.Context) error {
	return p.refresh(ctx)
}

func TestVMwarePollResultsDistinguishFailureRecoveryAndDiscard(t *testing.T) {
	previous := vmware.IsFeatureEnabled()
	vmware.SetFeatureEnabled(true)
	t.Cleanup(func() { vmware.SetFeatureEnabled(previous) })
	t.Setenv("PULSE_VMWARE_POLL_TIMEOUT", "1s")
	const org, id = "synthetic-org", "synthetic-connection"
	poller := NewVMwarePoller(nil, time.Minute)
	provider := &vmwareProviderWithRefresh{
		vmwarePollerProvider: vmware.NewProvider(vmware.InventorySnapshot{
			ConnectionID: id,
			Hosts:        []vmware.InventoryHost{{Host: "host-1", Name: "esxi-01"}},
		}),
	}
	poller.providersByOrg[org] = map[string]vmwarePollerProvider{id: provider}
	before := scrapeVMwarePollResults(t)

	provider.refresh = func(ctx context.Context) error {
		<-ctx.Done()
		return &vmware.ConnectionError{Category: "network", Message: "synthetic redacted deadline"}
	}
	synctest.Test(t, func(t *testing.T) { poller.pollAll(t.Context()) })
	assertVMwarePollResultDelta(t, before, map[string]float64{"timeout": 1})

	provider.refresh = func(context.Context) error {
		return fmt.Errorf("wrapped DNS error: %w", &net.DNSError{IsTimeout: true})
	}
	poller.pollAll(t.Context())
	assertVMwarePollResultDelta(t, before, map[string]float64{"timeout": 2})

	rejected := errors.New("synthetic connection failure")
	provider.refresh = func(context.Context) error { return rejected }
	poller.pollAll(t.Context())
	assertVMwarePollResultDelta(t, before, map[string]float64{"timeout": 2, "error": 1})

	provider.refresh = func(context.Context) error { return nil }
	poller.pollAll(t.Context())
	want := map[string]float64{"timeout": 2, "error": 1, "published": 1}
	require.Len(t, poller.GetCurrentRecordsForOrg(org), 1)
	assertVMwarePollResultDelta(t, before, want)

	// A manual test reaches the same status ledger, but not the poll counters.
	poller.RecordConnectionTestFailure(org, id, rejected, time.Now())
	poller.RecordConnectionTestSuccess(org, id, nil, time.Now())
	assertVMwarePollResultDelta(t, before, want)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	provider.refresh = func(context.Context) error {
		cancel()
		return rejected
	}
	poller.pollAll(ctx)
	assertVMwarePollResultDelta(t, before, want)

	for _, err := range []error{nil, rejected} {
		poller.providersByOrg[org][id] = provider
		provider.refresh = func(context.Context) error {
			// Simulate a replacement winning while the old refresh is away.
			poller.mu.Lock()
			poller.providersByOrg[org][id] = provider.vmwarePollerProvider
			poller.mu.Unlock()
			return err
		}
		poller.pollAll(t.Context())
		assertVMwarePollResultDelta(t, before, want)
	}
}

func TestVMwarePollerCachedReadCopiesInConnectionOrder(t *testing.T) {
	t.Parallel()
	poller := NewVMwarePoller(nil, time.Minute)
	at := time.Unix(100, 0).UTC()
	cachedAt := at
	poller.cachedRecordsByOrg["default"] = map[string][]unifiedresources.IngestRecord{
		"c": {{SourceID: "c:vm"}},
		"b": nil,
		"a": {{SourceID: "a:host"}, {SourceID: "a:vm"}},
	}
	poller.cachedChangesByOrg["default"] = map[string][]unifiedresources.ResourceChange{
		"c": {{ID: "c:event"}},
		"b": {},
		"a": {{ID: "a:event", OccurredAt: &cachedAt, RelatedResources: []string{"a:vm"}, Metadata: map[string]any{"state": "complete"}}},
	}
	poller.cachedRecordsByOrg["other"] = map[string][]unifiedresources.IngestRecord{
		"a": {{SourceID: "other:vm"}},
	}
	poller.cachedChangesByOrg["other"] = map[string][]unifiedresources.ResourceChange{
		"a": {{ID: "other:event"}},
	}
	if poller.SupplementalRecords(nil, "missing") != nil || poller.SupplementalChanges(nil, "missing") != nil {
		t.Fatal("an unknown org returned cached data")
	}
	records := poller.SupplementalRecords(nil, " ")
	recordIDs := make([]string, 0, len(records))
	for _, item := range records {
		recordIDs = append(recordIDs, item.SourceID)
	}
	if !slices.Equal(recordIDs, []string{"a:host", "a:vm", "c:vm"}) {
		t.Fatalf("record order or scope changed: %v", recordIDs)
	}
	changes := poller.SupplementalChanges(nil, " ")
	if len(changes) != 2 || changes[0].ID != "a:event" || changes[1].ID != "c:event" {
		t.Fatalf("activity order or scope changed: %+v", changes)
	}
	records[0].SourceID = "mutated"
	changes[0].ID = "mutated"
	*changes[0].OccurredAt = time.Time{}
	changes[0].RelatedResources[0] = "mutated"
	changes[0].Metadata["state"] = "mutated"

	if got := poller.SupplementalRecords(nil, "default")[0].SourceID; got != "a:host" {
		t.Fatalf("record write changed the cache: %q", got)
	}
	original := poller.SupplementalChanges(nil, "default")[0]
	if original.ID != "a:event" || !original.OccurredAt.Equal(at) ||
		original.RelatedResources[0] != "a:vm" || original.Metadata["state"] != "complete" {
		t.Fatalf("activity write changed the cache: %+v", original)
	}
}

func TestVMwarePollerCachedReadsDuringReplacementAndRemoval(t *testing.T) {
	t.Parallel()
	poller := NewVMwarePoller(nil, time.Minute)
	records := make(map[string][]unifiedresources.IngestRecord)
	changes := make(map[string][]unifiedresources.ResourceChange)
	poller.cachedRecordsByOrg["default"] = records
	poller.cachedChangesByOrg["default"] = changes

	start := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-start
		for i := range 256 {
			generation := fmt.Sprint(i)
			poller.mu.Lock()
			records["conn"] = []unifiedresources.IngestRecord{{SourceID: generation}, {SourceID: generation}}
			changes["conn"] = []unifiedresources.ResourceChange{{ID: generation}, {ID: generation}}
			poller.mu.Unlock()
			poller.mu.Lock()
			delete(records, "conn")
			delete(changes, "conn")
			poller.mu.Unlock()
		}
	}()
	close(start)
	t.Cleanup(func() { <-done })
	for range 256 {
		if got := poller.SupplementalRecords(nil, "default"); got != nil && (len(got) != 2 || got[0].SourceID != got[1].SourceID) {
			t.Fatalf("inventory read mixed batches: %+v", got)
		}
		if got := poller.SupplementalChanges(nil, "default"); got != nil && (len(got) != 2 || got[0].ID != got[1].ID) {
			t.Fatalf("activity read mixed batches: %+v", got)
		}
	}
	<-done
	if poller.SupplementalRecords(nil, "default") != nil || poller.SupplementalChanges(nil, "default") != nil {
		t.Fatal("a new read after retirement returned discarded data")
	}
}

func TestVMwarePollerPollsConfiguredConnections(t *testing.T) {
	previous := vmware.IsFeatureEnabled()
	vmware.SetFeatureEnabled(true)
	t.Cleanup(func() { vmware.SetFeatureEnabled(previous) })

	mtp, persistence := newTestTenantPersistence(t)
	connection := config.NewVMwareVCenterInstance()
	connection.ID = "vc-1"
	connection.Name = "Lab VC"
	connection.Host = "vc.lab.local"
	connection.Username = "administrator@vsphere.local"
	connection.Password = "super-secret"

	if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
		t.Fatalf("SaveVMwareConfig() error = %v", err)
	}

	poller := NewVMwarePoller(mtp, 20*time.Millisecond)
	poller.newProvider = func(instance config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
		return vmware.NewProvider(vmware.InventorySnapshot{
			ConnectionID:   instance.ID,
			ConnectionName: instance.Name,
			VCenterHost:    instance.Host,
			CollectedAt:    time.Now().UTC(),
			Hosts: []vmware.InventoryHost{{
				Host:            "host-101",
				Name:            "esxi-01.lab.local",
				ConnectionState: "CONNECTED",
				PowerState:      "POWERED_ON",
				HostUUID:        "uuid-host-1",
				RecentTasks: []vmware.InventoryTask{{
					Task:      "task-11",
					Name:      "Reconnect host",
					State:     "running",
					StartedAt: time.Now().UTC().Add(-time.Minute),
				}},
			}},
			VMs: []vmware.InventoryVM{{
				VM:            "vm-201",
				Name:          "app-01",
				PowerState:    "POWERED_ON",
				CPUCount:      2,
				MemorySizeMiB: 4096,
				RecentEvents: []vmware.InventoryEvent{{
					Event:     "event-201",
					Type:      "VmMessageEvent",
					Message:   "Snapshot completed successfully",
					User:      "vpxuser",
					CreatedAt: time.Now().UTC().Add(-2 * time.Minute),
				}},
			}},
			Datastores: []vmware.InventoryDatastore{{
				Datastore: "datastore-11",
				Name:      "nvme-primary",
				Type:      "VMFS",
				FreeSpace: 50,
				Capacity:  100,
			}},
		}), nil
	}
	poller.Start(context.Background())
	t.Cleanup(poller.Stop)

	waitForCondition(t, 2*time.Second, func() bool {
		return len(poller.GetCurrentRecordsForOrg("default")) == 3
	}, "expected VMware poller to ingest projected records")

	records := poller.GetCurrentRecordsForOrg("default")
	if len(records) != 3 {
		t.Fatalf("expected 3 VMware records, got %d", len(records))
	}
	gotSourceIDs := make([]string, 0, len(records))
	for _, record := range records {
		gotSourceIDs = append(gotSourceIDs, record.SourceID)
	}
	wantSourceIDs := []string{
		"vc-1:host:host-101",
		"vc-1:vm:vm-201",
		"vc-1:datastore:datastore-11",
	}
	for i, want := range wantSourceIDs {
		if gotSourceIDs[i] != want {
			t.Fatalf("record %d sourceID = %q, want %q", i, gotSourceIDs[i], want)
		}
	}

	ownedSources := poller.SnapshotOwnedSourcesForOrg("default")
	if len(ownedSources) != 1 || ownedSources[0] != unifiedresources.SourceVMware {
		t.Fatalf("owned sources = %#v, want [%q]", ownedSources, unifiedresources.SourceVMware)
	}

	changes := poller.GetCurrentChangesForOrg("default")
	if len(changes) != 2 {
		t.Fatalf("expected 2 VMware activity changes, got %d", len(changes))
	}
	if changes[0].Kind != unifiedresources.ChangeActivity {
		t.Fatalf("latest VMware change kind = %q, want %q", changes[0].Kind, unifiedresources.ChangeActivity)
	}
	if changes[0].SourceAdapter != unifiedresources.AdapterVMware {
		t.Fatalf("latest VMware change source adapter = %q, want %q", changes[0].SourceAdapter, unifiedresources.AdapterVMware)
	}
	if supplemental := poller.SupplementalChanges(nil, "default"); len(supplemental) != 2 {
		t.Fatalf("expected SupplementalChanges to mirror cached VMware changes, got %d", len(supplemental))
	}

	waitForCondition(t, 2*time.Second, func() bool {
		summary, ok := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
		return ok && summary.Poll != nil && summary.Poll.LastSuccessAt != nil && summary.Observed != nil
	}, "expected VMware poller to publish connection summary")

	summary := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
	if summary.Poll == nil || summary.Poll.IntervalSeconds != 60 {
		t.Fatalf("expected VMware poll interval 60, got %+v", summary.Poll)
	}
	if summary.Observed == nil || summary.Observed.Hosts != 1 || summary.Observed.VMs != 1 || summary.Observed.Datastores != 1 {
		t.Fatalf("unexpected observed summary: %+v", summary.Observed)
	}
}

func TestVMwarePollerSupplementalInventoryReadyAtUsesPersistedActiveConnections(t *testing.T) {
	t.Parallel()
	mtp, persistence := newTestTenantPersistence(t)

	connection := config.NewVMwareVCenterInstance()
	connection.ID = "vc-ready"
	connection.Host = "vc-ready.lab.local"
	connection.Username = "administrator@vsphere.local"
	connection.Password = "secret"
	if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
		t.Fatalf("SaveVMwareConfig() error = %v", err)
	}

	poller := NewVMwarePoller(mtp, time.Second)

	if readyAt, settled := poller.SupplementalInventoryReadyAt(nil, "default"); settled || !readyAt.IsZero() {
		t.Fatalf("SupplementalInventoryReadyAt() before any attempt = (%v, %t), want (zero, false)", readyAt, settled)
	}

	attemptedAt := time.Now().UTC()
	poller.RecordConnectionTestSuccess("default", connection.ID, &vmware.InventorySummary{}, attemptedAt)

	readyAt, settled := poller.SupplementalInventoryReadyAt(nil, "default")
	if !settled {
		t.Fatal("expected readiness to settle after the first recorded attempt")
	}
	if !readyAt.Equal(attemptedAt) {
		t.Fatalf("SupplementalInventoryReadyAt() = %v, want %v", readyAt, attemptedAt)
	}
}

func TestVMwarePollerFeatureFlagGate(t *testing.T) {
	previous := vmware.IsFeatureEnabled()
	vmware.SetFeatureEnabled(false)
	t.Cleanup(func() { vmware.SetFeatureEnabled(previous) })

	mtp, persistence := newTestTenantPersistence(t)
	connection := config.NewVMwareVCenterInstance()
	connection.ID = "vc-flag-off"
	connection.Host = "vc.disabled.local"
	connection.Username = "user"
	connection.Password = "secret"

	if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
		t.Fatalf("SaveVMwareConfig() error = %v", err)
	}

	poller := NewVMwarePoller(mtp, 20*time.Millisecond)
	initialStopped := poller.stopped
	poller.Start(context.Background())

	if poller.cancel != nil {
		t.Fatal("expected Start() to be a no-op with feature flag disabled")
	}
	if poller.stopped != initialStopped {
		t.Fatal("expected stopped channel to remain unchanged when Start() is gated")
	}
	if records := poller.GetCurrentRecordsForOrg("default"); len(records) != 0 {
		t.Fatalf("expected no VMware records when feature flag is disabled, got %d", len(records))
	}
}

func TestVMwarePollerConnectionSummariesCaptureFailuresWithoutClearingObservedSummary(t *testing.T) {
	t.Parallel()
	poller := NewVMwarePoller(nil, time.Minute)
	connection := config.NewVMwareVCenterInstance()
	connection.ID = "vc-1"
	connection.Host = "vc.lab.local"
	connection.Username = "administrator@vsphere.local"
	connection.Password = "secret"

	successAt := time.Date(2026, 3, 31, 9, 0, 0, 0, time.UTC)
	failureAt := successAt.Add(5 * time.Minute)
	poller.RecordConnectionTestSuccess("default", connection.ID, &vmware.InventorySummary{
		Hosts:      2,
		VMs:        14,
		Datastores: 3,
		Networks:   5,
		VIRelease:  "8.0.3",
	}, successAt)
	poller.RecordConnectionTestFailure("default", connection.ID, &vmware.ConnectionError{
		Category: "permission",
		Message:  "VMware permissions are insufficient for vmware performance metrics",
	}, failureAt)

	summary := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
	if summary.Poll == nil || summary.Poll.LastError == nil {
		t.Fatalf("expected poll failure summary, got %+v", summary.Poll)
	}
	if summary.Poll.ConsecutiveFailures != 1 || summary.Poll.LastError.Category != "permission" {
		t.Fatalf("unexpected poll failure details: %+v", summary.Poll)
	}
	if summary.Observed == nil || summary.Observed.VMs != 14 || summary.Observed.Networks != 5 || summary.Observed.VIRelease != "8.0.3" {
		t.Fatalf("expected observed summary to be preserved after failure, got %+v", summary.Observed)
	}
}

func TestVMwarePollerSyncRecordsProviderConstructionFailure(t *testing.T) {
	t.Parallel()
	mtp, persistence := newTestTenantPersistence(t)
	connection := config.NewVMwareVCenterInstance()
	connection.ID = "vc-build-fail"
	connection.Host = "vc.build-fail.local"
	connection.Username = "administrator@vsphere.local"
	connection.Password = "secret"
	if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
		t.Fatalf("SaveVMwareConfig() error = %v", err)
	}

	poller := NewVMwarePoller(mtp, time.Minute)
	poller.newProvider = func(config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
		return nil, &vmware.ConnectionError{
			Category: "auth",
			Message:  "VMware credentials were rejected",
		}
	}

	poller.syncConnections()
	poller.syncConnections()

	if providers := poller.providersByOrg["default"]; len(providers) != 0 {
		t.Fatalf("expected provider construction failure to leave no providers, got %d", len(providers))
	}

	summary := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
	if summary.Poll == nil || summary.Poll.LastAttemptAt == nil || summary.Poll.LastError == nil {
		t.Fatalf("expected provider construction failure in poll summary, got %+v", summary.Poll)
	}
	if summary.Poll.ConsecutiveFailures != 2 {
		t.Fatalf("consecutive failures = %d, want 2", summary.Poll.ConsecutiveFailures)
	}
	if summary.Poll.LastError.Category != "auth" || !strings.Contains(summary.Poll.LastError.Message, "credentials were rejected") {
		t.Fatalf("unexpected provider construction error summary: %+v", summary.Poll.LastError)
	}
}

// The connection editor's VMs, Hosts and Datastores checkboxes must reach the
// client, and toggling one must rebuild the provider, or the old client keeps
// collecting the surface the operator just turned off.
func TestVMwarePollerHonorsCollectionScope(t *testing.T) {
	t.Parallel()
	base := config.NewVMwareVCenterInstance()
	if cfg := vmwareClientConfig(base); cfg.SkipVMs || cfg.SkipHosts || cfg.SkipDatastores {
		t.Fatalf("default scope must collect everything, got %+v", cfg)
	}
	for name, tc := range map[string]struct {
		mutate func(*config.VMwareVCenterInstance)
		skips  func(vmware.ClientConfig) bool
	}{
		"vms":        {func(i *config.VMwareVCenterInstance) { i.MonitorVMs = false }, func(c vmware.ClientConfig) bool { return c.SkipVMs && !c.SkipHosts && !c.SkipDatastores }},
		"hosts":      {func(i *config.VMwareVCenterInstance) { i.MonitorHosts = false }, func(c vmware.ClientConfig) bool { return c.SkipHosts && !c.SkipVMs && !c.SkipDatastores }},
		"datastores": {func(i *config.VMwareVCenterInstance) { i.MonitorDatastores = false }, func(c vmware.ClientConfig) bool { return c.SkipDatastores && !c.SkipVMs && !c.SkipHosts }},
	} {
		next := base
		tc.mutate(&next)
		if !tc.skips(vmwareClientConfig(next)) {
			t.Fatalf("turning %s off must skip exactly that surface, got %+v", name, vmwareClientConfig(next))
		}
	}

	mtp, persistence := newTestTenantPersistence(t)
	connection := config.NewVMwareVCenterInstance()
	connection.ID = "vc-scope"
	connection.Host = "vc.scope.local"
	connection.Username = "administrator@vsphere.local"
	connection.Password = "secret"
	if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
		t.Fatalf("SaveVMwareConfig() error = %v", err)
	}

	var built []config.VMwareVCenterInstance
	poller := NewVMwarePoller(mtp, time.Minute)
	poller.newProvider = func(instance config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
		built = append(built, instance)
		return &failingVMwarePollerProvider{}, nil
	}

	poller.syncConnections()
	poller.syncConnections()
	if len(built) != 1 {
		t.Fatalf("unchanged config built %d providers, want 1", len(built))
	}

	connection.MonitorVMs = false
	if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
		t.Fatalf("SaveVMwareConfig() error = %v", err)
	}
	poller.syncConnections()
	if len(built) != 2 {
		t.Fatalf("turning VMs off built %d providers, want a rebuild", len(built))
	}
	if !vmwareClientConfig(built[1]).SkipVMs {
		t.Fatal("rebuilt provider still collects VMs")
	}
}

type failingVMwarePollerProvider struct {
	err error
}

func (p *failingVMwarePollerProvider) Refresh(context.Context) error            { return p.err }
func (p *failingVMwarePollerProvider) Records() []unifiedresources.IngestRecord { return nil }
func (p *failingVMwarePollerProvider) ActivityChanges() []unifiedresources.ResourceChange {
	return nil
}
func (p *failingVMwarePollerProvider) Snapshot() *vmware.InventorySnapshot { return nil }
func (p *failingVMwarePollerProvider) Close()                              {}

func TestVMwarePollerLiveFailureKeepsCachedRecords(t *testing.T) {
	previous := vmware.IsFeatureEnabled()
	vmware.SetFeatureEnabled(true)
	t.Cleanup(func() { vmware.SetFeatureEnabled(previous) })

	mtp, persistence := newTestTenantPersistence(t)
	connection := config.NewVMwareVCenterInstance()
	connection.ID = "vc-live-fail"
	connection.Host = "vc.fail.local"
	connection.Username = "administrator@vsphere.local"
	connection.Password = "secret"
	if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
		t.Fatalf("SaveVMwareConfig() error = %v", err)
	}

	providerCalls := 0
	poller := NewVMwarePoller(mtp, 20*time.Millisecond)
	poller.newProvider = func(instance config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
		providerCalls++
		if providerCalls == 1 {
			return vmware.NewProvider(vmware.InventorySnapshot{
				ConnectionID: instance.ID,
				CollectedAt:  time.Now().UTC(),
				VIRelease:    "8.0.3",
				Hosts:        []vmware.InventoryHost{{Host: "host-1", Name: "esxi-01"}},
			}), nil
		}
		return &failingVMwarePollerProvider{
			err: errors.New("refresh vmware inventory: VMware permissions are insufficient for vmware performance metrics"),
		}, nil
	}
	poller.syncConnections()
	poller.pollAll(context.Background())

	initialRecords := poller.GetCurrentRecordsForOrg("default")
	if len(initialRecords) != 1 {
		t.Fatalf("expected initial cached VMware records, got %d", len(initialRecords))
	}

	poller.providersByOrg["default"][connection.ID] = &failingVMwarePollerProvider{
		err: &vmware.ConnectionError{Category: "permission", Message: "VMware permissions are insufficient for vmware performance metrics"},
	}
	poller.pollAll(context.Background())

	recordsAfterFailure := poller.GetCurrentRecordsForOrg("default")
	if len(recordsAfterFailure) != 1 {
		t.Fatalf("expected cached VMware records to survive live failure, got %d", len(recordsAfterFailure))
	}
	summary := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
	if summary.Poll == nil || summary.Poll.LastError == nil || summary.Poll.LastError.Category != "permission" {
		t.Fatalf("expected permission poll error after live failure, got %+v", summary.Poll)
	}
}

func TestVMwarePollerPublishesDegradedObservedSummaryOnPartialSuccess(t *testing.T) {
	t.Parallel()
	poller := NewVMwarePoller(nil, time.Minute)
	connection := config.NewVMwareVCenterInstance()
	connection.ID = "vc-partial"
	connection.Host = "vc.partial.local"
	connection.Username = "administrator@vsphere.local"
	connection.Password = "secret"

	collectedAt := time.Date(2026, 3, 31, 10, 0, 0, 0, time.UTC)
	poller.newProvider = func(instance config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
		return vmware.NewProvider(vmware.InventorySnapshot{
			ConnectionID: instance.ID,
			CollectedAt:  collectedAt,
			VIRelease:    "8.0.3",
			Hosts:        []vmware.InventoryHost{{Host: "host-101", Name: "esxi-01"}},
			EnrichmentIssues: []vmware.InventoryEnrichmentIssue{
				{Stage: "signals", EntityType: "host", EntityID: "host-101", Category: "permission", Message: "VMware permissions are insufficient for HostSystem overall status"},
				{Stage: "signals", EntityType: "vm", EntityID: "vm-201", Category: "permission", Message: "VMware permissions are insufficient for HostSystem overall status"},
				{Stage: "topology", EntityType: "vm", EntityID: "vm-201", Category: "unavailable", Message: "VMware vm guest identity is temporarily unavailable"},
			},
		}), nil
	}
	poller.providersByOrg["default"] = map[string]vmwarePollerProvider{}
	provider, err := poller.newProvider(connection)
	if err != nil {
		t.Fatalf("newProvider() error = %v", err)
	}
	poller.providersByOrg["default"][connection.ID] = provider
	poller.configsByOrg["default"] = map[string]config.VMwareVCenterInstance{connection.ID: connection}

	poller.pollAll(context.Background())

	summary := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
	if summary.Poll == nil || summary.Poll.LastSuccessAt == nil || summary.Poll.LastError != nil {
		t.Fatalf("expected successful degraded poll summary, got %+v", summary.Poll)
	}
	if summary.Observed == nil || !summary.Observed.Degraded || summary.Observed.IssueCount != 3 {
		t.Fatalf("expected degraded observed summary, got %+v", summary.Observed)
	}
	if len(summary.Observed.Issues) != 2 {
		t.Fatalf("expected aggregated observed issues, got %+v", summary.Observed.Issues)
	}
	if summary.Observed.Issues[0].Occurrences != 2 || summary.Observed.Issues[0].Category != "permission" {
		t.Fatalf("expected aggregated permission issue first, got %+v", summary.Observed.Issues[0])
	}
}

type sequencedVMwarePollerProvider struct {
	snapshots []*vmware.InventorySnapshot
	index     int
	current   *vmware.InventorySnapshot
}

func (p *sequencedVMwarePollerProvider) Refresh(context.Context) error {
	if len(p.snapshots) == 0 {
		p.current = nil
		return nil
	}
	if p.index >= len(p.snapshots) {
		p.current = p.snapshots[len(p.snapshots)-1]
		return nil
	}
	p.current = p.snapshots[p.index]
	p.index++
	return nil
}

func (p *sequencedVMwarePollerProvider) Records() []unifiedresources.IngestRecord { return nil }
func (p *sequencedVMwarePollerProvider) ActivityChanges() []unifiedresources.ResourceChange {
	return nil
}
func (p *sequencedVMwarePollerProvider) Snapshot() *vmware.InventorySnapshot { return p.current }
func (p *sequencedVMwarePollerProvider) Close()                              {}

func TestVMwarePollerLogsDegradedTransitionsOnlyWhenStateChanges(t *testing.T) {
	logs := captureVMwarePollerLogs(t)
	poller := NewVMwarePoller(nil, time.Minute)
	connection := config.NewVMwareVCenterInstance()
	connection.ID = "vc-log"
	connection.Host = "vc.log.local"
	connection.Username = "administrator@vsphere.local"
	connection.Password = "secret"

	issueA := vmware.InventoryEnrichmentIssue{
		Stage:    "signals",
		Category: "permission",
		Message:  "VMware permissions are insufficient for HostSystem overall status",
	}
	issueB := vmware.InventoryEnrichmentIssue{
		Stage:    "topology",
		Category: "unavailable",
		Message:  "VMware vm guest identity is temporarily unavailable",
	}
	provider := &sequencedVMwarePollerProvider{
		snapshots: []*vmware.InventorySnapshot{
			{
				ConnectionID:     connection.ID,
				CollectedAt:      time.Date(2026, 3, 31, 11, 0, 0, 0, time.UTC),
				Hosts:            []vmware.InventoryHost{{Host: "host-101", Name: "esxi-01"}},
				EnrichmentIssues: []vmware.InventoryEnrichmentIssue{issueA, issueA},
			},
			{
				ConnectionID:     connection.ID,
				CollectedAt:      time.Date(2026, 3, 31, 11, 1, 0, 0, time.UTC),
				Hosts:            []vmware.InventoryHost{{Host: "host-101", Name: "esxi-01"}},
				EnrichmentIssues: []vmware.InventoryEnrichmentIssue{issueA, issueA},
			},
			{
				ConnectionID:     connection.ID,
				CollectedAt:      time.Date(2026, 3, 31, 11, 2, 0, 0, time.UTC),
				Hosts:            []vmware.InventoryHost{{Host: "host-101", Name: "esxi-01"}},
				EnrichmentIssues: []vmware.InventoryEnrichmentIssue{issueB},
			},
			{
				ConnectionID: connection.ID,
				CollectedAt:  time.Date(2026, 3, 31, 11, 3, 0, 0, time.UTC),
				Hosts:        []vmware.InventoryHost{{Host: "host-101", Name: "esxi-01"}},
			},
		},
	}

	entry := vmwarePollerProviderEntry{
		orgID:        "default",
		connectionID: connection.ID,
		provider:     provider,
	}
	for i := 0; i < 4; i++ {
		poller.pollConnection(context.Background(), entry)
	}

	output := logs.String()
	if got := strings.Count(output, `"action":"refresh_partial"`); got != 1 {
		t.Fatalf("expected one refresh_partial warning, got %d logs: %s", got, output)
	}
	if got := strings.Count(output, `"action":"refresh_partial_changed"`); got != 1 {
		t.Fatalf("expected one refresh_partial_changed warning, got %d logs: %s", got, output)
	}
	if got := strings.Count(output, `"action":"refresh_recovered"`); got != 1 {
		t.Fatalf("expected one refresh_recovered info log, got %d logs: %s", got, output)
	}

	summary := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
	if summary.Observed == nil || summary.Observed.Degraded {
		t.Fatalf("expected recovered observed summary after final healthy poll, got %+v", summary.Observed)
	}
}

func captureVMwarePollerLogs(t *testing.T) *monitoringLogCapture {
	t.Helper()
	return newMonitoringLogCapture(t)
}

func TestVMwarePollerStorageIdentityDiscovery(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, metadata, peerMetadata string }{
		{name: "normal_missing_metadata"},
		{name: "malformed_metadata", metadata: "{broken"},
		{name: "missing_metadata_id", metadata: `{}`},
		{name: "metadata_redirect", metadata: `{"id":"metadata-redirect"}`},
		{name: "unrelated_malformed_metadata", peerMetadata: "{broken"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mtp, persistence := newTestTenantPersistence(t)
			connection := config.NewVMwareVCenterInstance()
			connection.ID = "vc-storage-id"
			connection.Host = "fixture-vcenter"
			connection.Username = "fixture-owner"
			connection.Password = "fixture-password"
			if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
				t.Fatal(err)
			}
			if tc.metadata != "" {
				setDiscoveryOrgMetadata(t, persistence, tc.metadata)
			}
			if tc.peerMetadata != "" {
				setDiscoveryOrgMetadata(t, discoveryTenant(t, mtp, "broken-peer"), tc.peerMetadata)
			}
			poller := NewVMwarePoller(mtp, 0)
			poller.newProvider = func(instance config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
				return vmware.NewProvider(vmware.InventorySnapshot{
					ConnectionID: instance.ID, CollectedAt: time.Now().UTC(),
					Hosts: []vmware.InventoryHost{{Host: "host-1", Name: "storage-owned-host"}},
				}), nil
			}
			t.Cleanup(func() {
				for _, byConnection := range poller.providersByOrg {
					for _, provider := range byConnection {
						provider.Close()
					}
				}
			})
			poller.syncConnections()
			poller.pollAll(context.Background())
			summary := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
			if summary.Poll == nil || summary.Poll.LastSuccessAt == nil || summary.Observed == nil ||
				summary.Observed.Hosts != 1 || len(poller.GetCurrentRecordsForOrg("default")) != 1 {
				t.Fatalf("saved VMware config was not discovered independently of metadata: %+v", summary)
			}
			if _, err := os.Stat(filepath.Join(mtp.BaseDataDir(), "orgs", "metadata-redirect")); !os.IsNotExist(err) {
				t.Fatal("metadata created an unrelated tenant directory")
			}
		})
	}
}

func TestVMwarePollerStorageDiscoveryAppliesRevocationWithBrokenPeerMetadata(t *testing.T) {
	for _, action := range []string{"disable", "remove", "unreadable_config"} {
		t.Run(action, func(t *testing.T) {
			mtp, persistence := newTestTenantPersistence(t)
			connection := config.NewVMwareVCenterInstance()
			connection.ID = "vc-storage-id"
			connection.Host = "fixture-vcenter"
			connection.Username = "fixture-owner"
			connection.Password = "fixture-password"
			if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
				t.Fatal(err)
			}
			poller := NewVMwarePoller(mtp, 0)
			poller.newProvider = func(instance config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
				return vmware.NewProvider(vmware.InventorySnapshot{
					ConnectionID: instance.ID, CollectedAt: time.Now().UTC(),
					Hosts: []vmware.InventoryHost{{Host: "host-1", Name: "storage-owned-host"}},
				}), nil
			}
			poller.syncConnections()
			poller.pollAll(context.Background())
			if len(poller.GetCurrentRecordsForOrg("default")) != 1 {
				t.Fatal("initial fixture did not poll")
			}
			setDiscoveryOrgMetadata(t, discoveryTenant(t, mtp, "broken-peer"), "{broken")
			switch action {
			case "disable":
				connection.Enabled = false
				if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
					t.Fatal(err)
				}
			case "remove":
				if err := persistence.SaveVMwareConfig(nil); err != nil {
					t.Fatal(err)
				}
			case "unreadable_config":
				if err := os.WriteFile(filepath.Join(persistence.GetConfigDir(), "vmware.enc"), []byte("{broken"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			poller.syncConnections()
			poller.pollAll(context.Background())
			if poller.providersByOrg["default"][connection.ID] != nil || len(poller.GetCurrentRecordsForOrg("default")) != 0 {
				t.Fatal("unrelated metadata blocked fail-closed config reconciliation")
			}
		})
	}
}

// Parsing never removes the whole-refresh bound or copies arbitrary environment
// text into a warning. Tests do not contact a vCenter or alter a live poller.
func testVMwarePollTimeoutConfiguration(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		want    time.Duration
		warning bool
	}{
		{"", 20 * time.Second, false}, {" \t", 20 * time.Second, false},
		{"120s", 2 * time.Minute, false}, {" 2m ", 2 * time.Minute, false},
		{"250ms", 250 * time.Millisecond, false},
		{"0", 20 * time.Second, true}, {"-1s", 20 * time.Second, true},
		{"synthetic-private-value", 20 * time.Second, true},
		{"9999999999999999999h", 20 * time.Second, true},
	} {
		t.Run(fmt.Sprintf("case-%d", len(tc.raw))+"/"+tc.want.String(), func(t *testing.T) {
			t.Setenv("PULSE_VMWARE_POLL_TIMEOUT", tc.raw)
			captured := captureVMwarePollerLogs(t)
			if got := vmwarePollTimeout(); got != tc.want {
				t.Fatalf("timeout=%s want %s", got, tc.want)
			}
			text := captured.String()
			if strings.Contains(text, "synthetic-private-value") {
				t.Fatal("warning copied environment contents")
			}
			if strings.Contains(text, "Invalid PULSE_VMWARE_POLL_TIMEOUT") != tc.warning {
				t.Fatalf("warning=%q want warning=%t", text, tc.warning)
			}
		})
	}
}

type timedVMwarePollerProvider struct {
	vmwarePollerProvider
	mu                *sync.Mutex // guards the counters that fixtures share
	delay             time.Duration
	active, maxActive *int
	order             *[]string
	id                string
}

func (p *timedVMwarePollerProvider) Refresh(ctx context.Context) error {
	p.mu.Lock()
	*p.active++
	*p.maxActive = max(*p.maxActive, *p.active)
	*p.order = append(*p.order, p.id)
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		*p.active--
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(p.delay):
		return p.vmwarePollerProvider.Refresh(ctx)
	}
}

// retainedVMwareRecords reports that after a failed poll the records are those
// that were read before, apart from the note of why the poll failed.
func retainedVMwareRecords(read, retained []unifiedresources.IngestRecord, reason string) bool {
	return reflect.DeepEqual(retained, withRecordSourceStatus(read, unifiedresources.SourceVMware,
		func(status *unifiedresources.SourceStatus) { status.Error = reason }))
}

// A vCenter that fails after Pulse has read it leaves the last readings in
// place. They go stale with the reason, as for TrueNAS.
func TestVMwarePollerFailureIsCarriedOnRetainedRecords(t *testing.T) {
	collectedAt := time.Now().UTC()
	for category, want := range map[string]string{
		"auth":     "vCenter refused the sign-in",
		"network":  "Pulse could not reach vCenter, or it did not answer in time",
		"endpoint": "the last check of vCenter failed",
	} {
		poller := NewVMwarePoller(nil, time.Minute)
		poller.cachedRecordsByOrg["default"] = map[string][]unifiedresources.IngestRecord{"vc": {{
			SourceID: "vc:host:host-1",
			Resource: unifiedresources.Resource{Type: unifiedresources.ResourceTypeAgent, Name: "esxi-01", LastSeen: collectedAt},
		}}}
		before := poller.GetCurrentRecords()
		handedOut := poller.cachedRecordsByOrg["default"]["vc"]
		poller.recordConnectionFailureLocked("default", "vc", &vmware.ConnectionError{Category: category, Message: "raw text about vc.example"}, collectedAt.Add(time.Minute))
		if handedOut[0].Resource.SourceStatus != nil || !retainedVMwareRecords(before, poller.GetCurrentRecords(), want) {
			t.Fatalf("%s: records = %+v", category, poller.GetCurrentRecords())
		}
		registry := unifiedresources.NewRegistry(nil)
		registry.IngestRecords(unifiedresources.SourceVMware, poller.GetCurrentRecords())
		registry.MarkStale(collectedAt.Add(10*time.Minute), nil)
		resources := registry.List()
		if len(resources) != 1 {
			t.Fatalf("%s: resources = %d, want 1", category, len(resources))
		}
		if status := resources[0].SourceStatus[unifiedresources.SourceVMware]; status.Status != "stale" || status.Error != want {
			t.Fatalf("%s: source status = %+v, want stale with %q", category, status, want)
		}
	}
}

// A real twenty-one-second refresh crosses the unchanged default twenty-second
// outer bound under Go's virtual clock. The configured budget admits it, but
// never lengthens the parent deadline, holds up other connections or drops the last
// complete inventory on failure. Production provider -> registry rows are the
// payloads consumed by the browser proof; these are not installed observations.
func testVMwarePollRefreshBudgetAndProjection(t *testing.T) {
	previous := vmware.IsFeatureEnabled()
	vmware.SetFeatureEnabled(true)
	t.Cleanup(func() { vmware.SetFeatureEnabled(previous) })
	t.Setenv("PULSE_VMWARE_POLL_TIMEOUT", "")
	synctest.Test(t, func(t *testing.T) {
		connection := config.NewVMwareVCenterInstance()
		connection.ID, connection.Name, connection.Host = "budget-vcenter", "Budget vCenter", "vcenter.example.invalid"
		poller := NewVMwarePoller(nil, time.Minute)
		snapshot := func(name string) vmware.InventorySnapshot {
			return vmware.InventorySnapshot{ConnectionID: connection.ID, ConnectionName: connection.Name, VCenterHost: connection.Host, CollectedAt: time.Now().UTC(), VIRelease: "8.0.3",
				VMs: []vmware.InventoryVM{{VM: "vm-101", Name: name, PowerState: "POWERED_ON", CPUCount: 2, MemorySizeMiB: 4096}},
			}
		}
		entry := vmwarePollerProviderEntry{orgID: "default", connectionID: connection.ID, provider: vmware.NewProvider(snapshot("app-before-timeout"))}
		poller.pollConnection(context.Background(), entry)
		original := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
		oldRows := poller.GetCurrentRecords()
		if original.Poll.LastSuccessAt == nil || len(oldRows) != 1 {
			t.Fatal("fixture did not seed a complete inventory")
		}
		project := func(phase string) {
			adapter := unifiedresources.NewMonitorAdapter(nil)
			adapter.PopulateSupplementalRecords(unifiedresources.SourceVMware, poller.GetCurrentRecords())
			payload, err := json.Marshal(struct {
				Phase     string                      `json:"phase"`
				Summary   VMwareConnectionSummary     `json:"summary"`
				Resources []unifiedresources.Resource `json:"resources"`
			}{phase, poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID], adapter.GetAll()})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("VMWARE_BUDGET_PROJECTION_JSON=%s", payload)
		}
		var counters sync.Mutex
		active, maximum := 0, 0
		order := []string{}
		slow := &timedVMwarePollerProvider{mu: &counters, vmwarePollerProvider: vmware.NewProvider(snapshot("app-after-timeout")), delay: 21 * time.Second, active: &active, maxActive: &maximum, order: &order, id: "primary"}
		entry.provider = slow
		started := time.Now()
		poller.pollConnection(context.Background(), entry)
		failed := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
		if time.Since(started) != 20*time.Second || failed.Poll.ConsecutiveFailures != 1 || failed.Poll.LastError == nil || !failed.Poll.LastSuccessAt.Equal(*original.Poll.LastSuccessAt) || !retainedVMwareRecords(oldRows, poller.GetCurrentRecords(), "the last check of vCenter failed") {
			t.Fatalf("default timeout dropped/renewed accepted inventory or lost failure: %+v", failed)
		}
		project("default-timeout-retains-inventory")
		t.Setenv("PULSE_VMWARE_POLL_TIMEOUT", "30s")
		started = time.Now()
		poller.pollConnection(context.Background(), entry)
		recovered := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
		if time.Since(started) != 21*time.Second || recovered.Poll.ConsecutiveFailures != 0 || recovered.Poll.LastError != nil || !recovered.Poll.LastSuccessAt.After(*original.Poll.LastSuccessAt) || reflect.DeepEqual(oldRows, poller.GetCurrentRecords()) {
			t.Fatalf("configured budget did not recover a complete refresh: %+v", recovered)
		}
		project("configured-refresh-recovers")
		acceptedRows := poller.GetCurrentRecords()
		parent, cancel := context.WithTimeout(context.Background(), time.Second)
		started = time.Now()
		poller.pollConnection(parent, entry)
		cancel()
		if time.Since(started) != time.Second || !retainedVMwareRecords(acceptedRows, poller.GetCurrentRecords(), "the last check of vCenter failed") {
			t.Fatal("configured refresh ignored parent or dropped the accepted inventory")
		}
		cancelled := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{connection})[connection.ID]
		if cancelled.Poll.LastError == nil || !strings.Contains(cancelled.Poll.LastError.Message, context.DeadlineExceeded.Error()) || !cancelled.Poll.LastSuccessAt.Equal(*recovered.Poll.LastSuccessAt) {
			t.Fatalf("parent deadline renewed success: %+v", cancelled)
		}
		project("short-parent-retains-inventory")
		// Connections are read side by side, so a slow one holds up no other, but
		// never more than four at once and each only once in a pass. The primary
		// failed last time, so it starts when the first sibling is done.
		fixture := func(id string, delay time.Duration) *timedVMwarePollerProvider {
			return &timedVMwarePollerProvider{mu: &counters, vmwarePollerProvider: vmware.NewProvider(snapshot(id)), delay: delay, active: &active, maxActive: &maximum, order: &order, id: id}
		}
		poller.providersByOrg["default"] = map[string]vmwarePollerProvider{connection.ID: slow}
		want := []string{"primary"}
		for _, id := range []string{"sibling-1", "sibling-2", "sibling-3", "sibling-4", "sibling-5"} {
			poller.providersByOrg["default"][id] = fixture(id, time.Second)
			want = append(want, id)
		}
		order, maximum = nil, 0
		started = time.Now()
		poller.pollAll(context.Background())
		slices.Sort(order)
		if active != 0 || maximum != platformPollConcurrency || time.Since(started) != 22*time.Second || !reflect.DeepEqual(order, want) {
			t.Fatalf("active/max/took/order=%d/%d/%s/%v, want 0/%d/22s/%v", active, maximum, time.Since(started), order, platformPollConcurrency, want)
		}
	})
}

func TestVMwarePollerPrunesFailedInitConfigAndStatusWhenDisabledOrDeleted(t *testing.T) {
	t.Parallel()
	mtp, persistence := newTestTenantPersistence(t)
	goodConn := config.NewVMwareVCenterInstance()
	goodConn.ID = "vc-good"
	goodConn.Name = "Good vCenter"
	goodConn.Host = "vc-good.lab.local"
	goodConn.Username = "administrator@vsphere.local"
	goodConn.Password = "secret"

	badConn := config.NewVMwareVCenterInstance()
	badConn.ID = "vc-bad"
	badConn.Name = "Broken vCenter"
	badConn.Host = "vc-bad.lab.local"
	badConn.Username = "administrator@vsphere.local"
	badConn.Password = "secret"

	if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{goodConn, badConn}); err != nil {
		t.Fatalf("SaveVMwareConfig() error = %v", err)
	}

	failBad := true
	poller := NewVMwarePoller(mtp, time.Minute)
	poller.newProvider = func(instance config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
		if instance.ID == badConn.ID && failBad {
			return nil, &vmware.ConnectionError{Category: "auth", Message: "rejected credentials"}
		}
		return vmware.NewProvider(vmware.InventorySnapshot{
			ConnectionID:   instance.ID,
			ConnectionName: instance.Name,
			VCenterHost:    instance.Host,
			CollectedAt:    time.Now().UTC(),
			Hosts:          []vmware.InventoryHost{{Host: "host-1", Name: "esxi-01"}},
		}), nil
	}

	poller.syncConnections()
	if _, ok := poller.configsByOrg["default"][badConn.ID]; !ok {
		t.Fatal("expected broken VMware connection to be tracked in configsByOrg before disable")
	}
	if _, ok := poller.statusByOrg["default"][badConn.ID]; !ok {
		t.Fatal("expected broken VMware connection to record status before disable")
	}

	// Disable badConn while goodConn stays active; failed-init maps must still be pruned.
	badConn.Enabled = false
	if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{goodConn, badConn}); err != nil {
		t.Fatalf("SaveVMwareConfig(disable) error = %v", err)
	}
	poller.syncConnections()

	if _, ok := poller.configsByOrg["default"][badConn.ID]; ok {
		t.Fatal("expected disabled failed-init VMware connection to be pruned from configsByOrg")
	}
	if _, ok := poller.statusByOrg["default"][badConn.ID]; ok {
		t.Fatal("expected disabled failed-init VMware connection to be pruned from statusByOrg")
	}

	poller.pollAll(context.Background())
	if readyAt, settled := poller.SupplementalInventoryReadyAt(nil, "default"); !settled || readyAt.IsZero() {
		t.Fatalf("expected SupplementalInventoryReadyAt to settle with only goodConn active, got (%v, %t)", readyAt, settled)
	}

	// Editing goodConn to a config whose provider construction fails must clear stale observed counts.
	beforeEdit := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{goodConn})[goodConn.ID]
	if beforeEdit.Observed == nil || beforeEdit.Observed.Hosts != 1 {
		t.Fatalf("expected goodConn observed summary before edit, got %+v", beforeEdit)
	}
	poller.newProvider = func(config.VMwareVCenterInstance) (vmwarePollerProvider, error) {
		return nil, &vmware.ConnectionError{Category: "configuration", Message: "invalid host"}
	}
	goodConn.Host = "vc-invalid.lab.local"
	if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{goodConn}); err != nil {
		t.Fatalf("SaveVMwareConfig(edit) error = %v", err)
	}
	poller.syncConnections()

	afterEdit := poller.ConnectionSummaries("default", []config.VMwareVCenterInstance{goodConn})[goodConn.ID]
	if afterEdit.Poll == nil || afterEdit.Poll.LastError == nil || afterEdit.Observed != nil {
		t.Fatalf("expected failed config edit to preserve error and clear stale observed summary, got %+v", afterEdit)
	}
}
