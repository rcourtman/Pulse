package monitoring

import (
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

type pollWorkStage uint8

const (
	pollWorkWaitingForSlot pollWorkStage = iota
	pollWorkRunning
	pollWorkStageCount
)

var pollWorkStageNames = [pollWorkStageCount]string{"waiting_for_slot", "running"}

type pollWorkBudget uint8

const (
	pollWorkWithinBudget pollWorkBudget = iota
	pollWorkOverdue
	pollWorkBudgetCount
)

var pollWorkBudgetNames = [pollWorkBudgetCount]string{"within", "overdue"}

// Keep one fixed bucket for unrecognised task types. This metric must not
// acquire labels from connection names, config, or extension-defined types.
type pollWorkProvider uint8

const (
	pollWorkUnknown pollWorkProvider = iota
	pollWorkPVE
	pollWorkPBS
	pollWorkPMG
	pollWorkAvailability
	pollWorkProviderCount
)

var pollWorkProviderNames = [pollWorkProviderCount]string{
	pollWorkUnknown:      "unknown",
	pollWorkPVE:          string(InstanceTypePVE),
	pollWorkPBS:          string(InstanceTypePBS),
	pollWorkPMG:          string(InstanceTypePMG),
	pollWorkAvailability: string(InstanceTypeAvailability),
}

func pollWorkProviderFor(kind InstanceType) pollWorkProvider {
	switch kind {
	case InstanceTypePVE:
		return pollWorkPVE
	case InstanceTypePBS:
		return pollWorkPBS
	case InstanceTypePMG:
		return pollWorkPMG
	case InstanceTypeAvailability:
		return pollWorkAvailability
	default:
		return pollWorkUnknown
	}
}

type pollWorkDeadline struct {
	provider pollWorkProvider
	stage    pollWorkStage
	deadline time.Time
}

type pollWorkPhase uint8

const (
	pollWorkPlanning pollWorkPhase = iota
	pollWorkPostPlan
	pollWorkAvailabilityPlanning
	pollWorkPhaseCount
)

var pollWorkPhaseNames = [pollWorkPhaseCount]string{"planning", "post_plan", "availability_planning"}

var connectionAlertObservationTypes = [...]alerts.ConnectionType{
	alerts.ConnectionTypePVE, alerts.ConnectionTypePBS, alerts.ConnectionTypePMG,
	alerts.ConnectionTypeVMware, alerts.ConnectionTypeTrueNAS,
}

type pollWorkPhaseEntry struct {
	phase     pollWorkPhase
	startedAt time.Time
}

// pollWorkProgress tracks active cycle phases, claimed tasks, PBS backup scans,
// agent report applies and alert checks, never the scheduled inventory. Its
// lock is not held during queue, provider or state work. A scrape can measure
// work even when it never returns.
type pollWorkProgress struct {
	overdue                 *prometheus.Desc
	claimedPollCount        *prometheus.Desc
	claimedPollCountByType  *prometheus.Desc
	planningAge             *prometheus.Desc
	postPlanAge             *prometheus.Desc
	phaseAge                *prometheus.Desc
	phaseActive             *prometheus.Desc
	pbsBackupScanAge        *prometheus.Desc
	pbsBackupScanActive     *prometheus.Desc
	reportAge               *prometheus.Desc
	connectionAlertCheckAge *prometheus.Desc
	connectionAlertObserved *prometheus.Desc
	deliveryHealthCheckAge  *prometheus.Desc
	mu                      sync.Mutex
	lastID                  uint64
	active                  map[uint64]pollWorkDeadline
	phases                  map[uint64]pollWorkPhaseEntry
	pbsBackupScans          map[uint64]time.Time
	reports                 map[uint64]time.Time
	connectionAlertChecks   map[uint64]time.Time
	connectionObservations  [len(connectionAlertObservationTypes)]uint64
	deliveryHealthChecks    map[uint64]time.Time
}

func newPollWorkProgress() *pollWorkProgress {
	return &pollWorkProgress{
		overdue: prometheus.NewDesc(
			"pulse_scheduler_claimed_poll_overdue_seconds",
			"Seconds past one poll task timeout for the most overdue claimed poll in each stage; zero if none.",
			[]string{"stage"}, nil,
		),
		claimedPollCount: prometheus.NewDesc(
			"pulse_scheduler_claimed_poll_count",
			"Number of outstanding claimed polls in each stage, split by whether one task timeout has been exceeded.",
			[]string{"stage", "budget"}, nil,
		),
		claimedPollCountByType: prometheus.NewDesc(
			"pulse_scheduler_claimed_poll_count_by_type",
			"Number of outstanding claimed polls by scheduler instance type and stage, split by whether one task timeout has been exceeded.",
			[]string{"instance_type", "stage", "budget"}, nil,
		),
		planningAge: prometheus.NewDesc(
			"pulse_scheduler_poll_planning_age_seconds",
			"Age in seconds of the oldest poll planning pass still running; zero if none.",
			nil, nil,
		),
		postPlanAge: prometheus.NewDesc(
			"pulse_scheduler_poll_post_plan_age_seconds",
			"Age in seconds of the oldest poll cycle still in post-plan work (client count, statistics or alert state sync); zero if none.",
			nil, nil,
		),
		phaseAge: prometheus.NewDesc(
			"pulse_scheduler_poll_phase_age_seconds",
			"Age in seconds of the oldest active poll cycle or detached Availability plan in each phase; zero if none.",
			[]string{"phase"}, nil,
		),
		phaseActive: prometheus.NewDesc(
			"pulse_scheduler_poll_phase_active",
			"Number of active poll cycles or detached Availability plans in each phase.",
			[]string{"phase"}, nil,
		),
		pbsBackupScanAge: prometheus.NewDesc(
			"pulse_monitor_pbs_backup_scan_age_seconds",
			"Age in seconds of the oldest unfinished background PBS backup history scan; zero if none.",
			nil, nil,
		),
		pbsBackupScanActive: prometheus.NewDesc(
			"pulse_monitor_pbs_backup_scan_active",
			"Number of unfinished background PBS backup history scans.",
			nil, nil,
		),
		reportAge: prometheus.NewDesc(
			"pulse_monitor_agent_report_apply_age_seconds",
			"Age in seconds of the oldest active agent report apply; zero if none.",
			nil, nil,
		),
		connectionAlertCheckAge: prometheus.NewDesc(
			"pulse_monitor_connection_alert_check_age_seconds",
			"Age in seconds of the oldest unfinished periodic connection alert check; zero if none.",
			nil, nil,
		),
		connectionAlertObserved: prometheus.NewDesc(
			"pulse_monitor_connection_alert_observations_total",
			"Enabled platform connection observations whose periodic alert check returned, by instance type.",
			[]string{"instance_type"}, nil,
		),
		deliveryHealthCheckAge: prometheus.NewDesc(
			"pulse_monitor_notification_delivery_health_check_age_seconds",
			"Age in seconds of the oldest unfinished notification delivery-health check; zero if none.",
			nil, nil,
		),
		active:                make(map[uint64]pollWorkDeadline),
		phases:                make(map[uint64]pollWorkPhaseEntry),
		pbsBackupScans:        make(map[uint64]time.Time),
		reports:               make(map[uint64]time.Time),
		connectionAlertChecks: make(map[uint64]time.Time),
		deliveryHealthChecks:  make(map[uint64]time.Time),
	}
}

func (p *pollWorkProgress) beginPBSBackupScan(at time.Time) uint64 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastID++
	p.pbsBackupScans[p.lastID] = at
	return p.lastID
}

func (p *pollWorkProgress) finishPBSBackupScan(id uint64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	delete(p.pbsBackupScans, id)
	p.mu.Unlock()
}

func (p *pollWorkProgress) beginDeliveryHealthCheck(at time.Time) uint64 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastID++
	p.deliveryHealthChecks[p.lastID] = at
	return p.lastID
}

func (p *pollWorkProgress) finishDeliveryHealthCheck(id uint64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	delete(p.deliveryHealthChecks, id)
	p.mu.Unlock()
}

func (p *pollWorkProgress) beginConnectionAlertCheck(at time.Time) uint64 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastID++
	p.connectionAlertChecks[p.lastID] = at
	return p.lastID
}

func (p *pollWorkProgress) finishConnectionAlertCheck(id uint64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	delete(p.connectionAlertChecks, id)
	p.mu.Unlock()
}

// Count only returned checks on observed states, not pending or paused rows.
// Returning can mean policy suppression; this is not a firing or threshold
// evaluation counter, and no source identifiers enter the series.
func (p *pollWorkProgress) recordConnectionAlertObservation(snap alerts.ConnectionSnapshot) {
	if p == nil || !snap.Enabled || strings.TrimSpace(snap.ID) == "" {
		return
	}
	switch snap.State {
	case alerts.ConnectionStateActive, alerts.ConnectionStateStale, alerts.ConnectionStateDegraded,
		alerts.ConnectionStateUnreachable, alerts.ConnectionStateUnauthorized:
	default:
		return
	}
	for i, kind := range connectionAlertObservationTypes {
		if snap.Type == kind {
			p.mu.Lock()
			p.connectionObservations[i]++
			p.mu.Unlock()
			return
		}
	}
}

func (p *pollWorkProgress) beginReportApply(at time.Time) uint64 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastID++
	p.reports[p.lastID] = at
	return p.lastID
}

func (p *pollWorkProgress) finishReportApply(id uint64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	delete(p.reports, id)
	p.mu.Unlock()
}

func (p *pollWorkProgress) beginPhase(phase pollWorkPhase, at time.Time) uint64 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastID++
	p.phases[p.lastID] = pollWorkPhaseEntry{phase: phase, startedAt: at}
	return p.lastID
}

// startPostPlan moves the same cycle between phases in one step, so a scrape
// cannot count it twice or report a vacant slot during the handoff.
func (p *pollWorkProgress) startPostPlan(id uint64, at time.Time) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.phases[id] = pollWorkPhaseEntry{phase: pollWorkPostPlan, startedAt: at}
	p.mu.Unlock()
}

func (p *pollWorkProgress) finishPhase(id uint64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	delete(p.phases, id)
	p.mu.Unlock()
}

func (p *pollWorkProgress) begin(kind InstanceType, stage pollWorkStage, deadline time.Time) uint64 {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastID++
	p.active[p.lastID] = pollWorkDeadline{provider: pollWorkProviderFor(kind), stage: stage, deadline: deadline}
	return p.lastID
}

func (p *pollWorkProgress) start(id uint64, deadline time.Time) {
	if p == nil {
		return
	}
	p.mu.Lock()
	work := p.active[id]
	work.stage, work.deadline = pollWorkRunning, deadline
	p.active[id] = work
	p.mu.Unlock()
}

func (p *pollWorkProgress) finish(id uint64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	delete(p.active, id)
	p.mu.Unlock()
}

func (p *pollWorkProgress) Describe(ch chan<- *prometheus.Desc) {
	ch <- p.overdue
	ch <- p.claimedPollCount
	ch <- p.claimedPollCountByType
	ch <- p.planningAge
	ch <- p.postPlanAge
	ch <- p.phaseAge
	ch <- p.phaseActive
	ch <- p.pbsBackupScanAge
	ch <- p.pbsBackupScanActive
	ch <- p.reportAge
	ch <- p.connectionAlertCheckAge
	ch <- p.connectionAlertObserved
	ch <- p.deliveryHealthCheckAge
}

func (p *pollWorkProgress) Collect(ch chan<- prometheus.Metric) {
	var overdue [pollWorkStageCount]time.Duration
	var claimedCount [pollWorkStageCount][pollWorkBudgetCount][pollWorkProviderCount]int
	var phaseAge [pollWorkPhaseCount]time.Duration
	var phaseActive [pollWorkPhaseCount]int
	p.mu.Lock()
	now := time.Now()
	for _, work := range p.active {
		pastDeadline := now.Sub(work.deadline)
		if pastDeadline > 0 {
			overdue[work.stage] = max(overdue[work.stage], pastDeadline)
			claimedCount[work.stage][pollWorkOverdue][work.provider]++
		} else {
			claimedCount[work.stage][pollWorkWithinBudget][work.provider]++
		}
	}
	for _, entry := range p.phases {
		phaseAge[entry.phase] = max(phaseAge[entry.phase], now.Sub(entry.startedAt))
		phaseActive[entry.phase]++
	}
	pbsBackupScanAge := oldestWorkAge(now, p.pbsBackupScans)
	pbsBackupScanActive := len(p.pbsBackupScans)
	reportAge := oldestWorkAge(now, p.reports)
	connectionAlertCheckAge := oldestWorkAge(now, p.connectionAlertChecks)
	connectionObservations := p.connectionObservations
	deliveryHealthCheckAge := oldestWorkAge(now, p.deliveryHealthChecks)
	p.mu.Unlock()

	for stage, wait := range overdue {
		ch <- prometheus.MustNewConstMetric(p.overdue, prometheus.GaugeValue, wait.Seconds(), pollWorkStageNames[stage])
		for budget, counts := range claimedCount[stage] {
			total := 0
			for provider, count := range counts {
				total += count
				ch <- prometheus.MustNewConstMetric(p.claimedPollCountByType, prometheus.GaugeValue, float64(count),
					pollWorkProviderNames[provider], pollWorkStageNames[stage], pollWorkBudgetNames[budget])
			}
			ch <- prometheus.MustNewConstMetric(p.claimedPollCount, prometheus.GaugeValue, float64(total), pollWorkStageNames[stage], pollWorkBudgetNames[budget])
		}
	}
	planningAge := max(phaseAge[pollWorkPlanning], phaseAge[pollWorkAvailabilityPlanning])
	ch <- prometheus.MustNewConstMetric(p.planningAge, prometheus.GaugeValue, planningAge.Seconds())
	ch <- prometheus.MustNewConstMetric(p.postPlanAge, prometheus.GaugeValue, phaseAge[pollWorkPostPlan].Seconds())
	for phase, age := range phaseAge {
		ch <- prometheus.MustNewConstMetric(p.phaseAge, prometheus.GaugeValue, age.Seconds(), pollWorkPhaseNames[phase])
		ch <- prometheus.MustNewConstMetric(p.phaseActive, prometheus.GaugeValue, float64(phaseActive[phase]), pollWorkPhaseNames[phase])
	}
	ch <- prometheus.MustNewConstMetric(p.pbsBackupScanAge, prometheus.GaugeValue, pbsBackupScanAge.Seconds())
	ch <- prometheus.MustNewConstMetric(p.pbsBackupScanActive, prometheus.GaugeValue, float64(pbsBackupScanActive))
	ch <- prometheus.MustNewConstMetric(p.reportAge, prometheus.GaugeValue, reportAge.Seconds())
	ch <- prometheus.MustNewConstMetric(p.connectionAlertCheckAge, prometheus.GaugeValue, connectionAlertCheckAge.Seconds())
	for i, count := range connectionObservations {
		ch <- prometheus.MustNewConstMetric(p.connectionAlertObserved, prometheus.CounterValue, float64(count), string(connectionAlertObservationTypes[i]))
	}
	ch <- prometheus.MustNewConstMetric(p.deliveryHealthCheckAge, prometheus.GaugeValue, deliveryHealthCheckAge.Seconds())
}

func oldestWorkAge(now time.Time, active map[uint64]time.Time) time.Duration {
	var age time.Duration
	for _, started := range active {
		age = max(age, now.Sub(started))
	}
	return age
}
