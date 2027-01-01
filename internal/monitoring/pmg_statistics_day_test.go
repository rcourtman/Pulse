package monitoring

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
)

// pmgStatisticsGateway answers the statistics reads the way pmg-api does
// (src/PMG/API2/Statistics.pm, src/PMG/Statistic.pm): mail and rejects are
// stored per local wall-clock hour, domains per local day, and every requested
// range is rounded to whole local days or hours with today's UTC offset.
type pmgStatisticsGateway struct {
	loc *time.Location
	now time.Time
	// refuseTime answers /nodes/localhost/time like PMG does for a role that
	// may read statistics but not the node.
	refuseTime bool
	// junkPerHour replaces the hourly spam figure of an hour.
	junkPerHour func(time.Time) int64
}

// Each stored hour carries its own figure, so a wrong range cannot match.
type pmgStatisticsHour struct {
	unix                int64
	mail, spam, rejects int64
}

func (g pmgStatisticsGateway) hours() []pmgStatisticsHour {
	var hours []pmgStatisticsHour
	first := g.now.Truncate(time.Hour).Add(-96 * time.Hour)
	for i := int64(0); ; i++ {
		at := first.Add(time.Duration(i) * time.Hour)
		if at.After(g.now) {
			return hours
		}
		hours = append(hours, pmgStatisticsHour{unix: at.Unix(), mail: 1000 + i, spam: 10 + i, rejects: 1 + i%7})
	}
}

func (g pmgStatisticsGateway) offset(unix int64) int64 {
	_, offset := time.Unix(unix, 0).In(g.loc).Zone()
	return int64(offset)
}

// today is what the gateway's own calendar says happened since midnight.
func (g pmgStatisticsGateway) today() (mail, spam, rejects int64) {
	for _, h := range g.hours() {
		if time.Unix(h.unix, 0).In(g.loc).Format(time.DateOnly) == g.now.In(g.loc).Format(time.DateOnly) {
			mail, spam, rejects = mail+h.mail, spam+h.spam, rejects+h.rejects
		}
	}
	return mail, spam, rejects
}

func (g pmgStatisticsGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	query := func(key string, fallback int64) int64 {
		if v, err := strconv.ParseInt(r.URL.Query().Get(key), 10, 64); err == nil {
			return v
		}
		return fallback
	}
	now := g.now.Unix()
	start := query("starttime", now-86400) // $extract_start_end
	end := query("endtime", start+86400)
	span := func(width int64) (from, to int64) { // localdayspan, localhourspan
		from = (start + g.offset(now)) / width * width
		to = (end + g.offset(now)) / width * width
		if from == to {
			to += width
		}
		return from, to
	}
	dayFrom, dayTo := span(86400)
	hourFrom, hourTo := span(3600)
	var mail, spam, rejects, rawSpam int64
	for _, h := range g.hours() {
		local := (h.unix + g.offset(h.unix)) / 3600 * 3600
		if local >= dayFrom && local < dayTo {
			mail, spam = mail+h.mail, spam+h.spam
		}
		if local >= hourFrom && local < hourTo {
			rejects += h.rejects
		}
		if h.unix >= start && h.unix < end { // total_spam_stat does not round
			rawSpam += h.spam
		}
	}

	switch r.URL.Path {
	case "/api2/json/version":
		fmt.Fprint(w, `{"data":{"version":"9.0","release":"1"}}`)
	case "/api2/json/nodes/localhost/time":
		if g.refuseTime {
			http.Error(w, `{"data":null}`, http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, `{"data":{"timezone":"%s","time":%d,"localtime":%d}}`, g.loc, now, now+g.offset(now))
	case "/api2/json/statistics/mail":
		fmt.Fprintf(w, `{"data":{"count":%d,"count_in":%d,"count_out":0,"spamcount_in":"%d","junk_in":%d,"rbl_rejects":%d,"avptime":0.5}}`,
			mail+rejects, mail+rejects, spam, spam+rejects, rejects)
	case "/api2/json/statistics/mailcount": // traffic_stat_graph
		buckets := make([]int64, (hourTo-hourFrom)/3600+1)
		for _, h := range g.hours() {
			spam := h.spam
			if g.junkPerHour != nil {
				spam = g.junkPerHour(time.Unix(h.unix, 0))
			}
			if local := (h.unix + g.offset(h.unix)) / 3600 * 3600; local >= hourFrom && local < hourTo {
				buckets[(local-hourFrom)/3600] += spam
			}
		}
		rows := make([]string, len(buckets))
		for i, spam := range buckets {
			rows[i] = fmt.Sprintf(`{"index":%d,"time":%d,"count":%d,"count_in":"%d","spamcount_in":%d}`,
				i, hourFrom+int64(i)*3600-g.offset(now), spam, spam, spam)
		}
		fmt.Fprintf(w, `{"data":[%s]}`, strings.Join(rows, ","))
	case "/api2/json/statistics/spamscores":
		fmt.Fprintf(w, `{"data":[{"level":0,"count":%d,"ratio":0.5},{"level":5,"count":%d,"ratio":0.5}]}`, max(0, mail-rawSpam), rawSpam)
	case "/api2/json/statistics/domains":
		if mail == 0 {
			fmt.Fprint(w, `{"data":[]}`)
			return
		}
		fmt.Fprintf(w, `{"data":[{"domain":"example.com","count_in":"%d","count_out":"0","spamcount_in":"%d"}]}`, mail, spam)
	default:
		fmt.Fprint(w, `{"data":[]}`)
	}
}

func pollPMGStatisticsGateway(t *testing.T, g pmgStatisticsGateway) *Monitor {
	t.Helper()
	m, poll := newPMGStatisticsPoller(t, &g)
	poll()
	return m
}

func newPMGStatisticsPoller(t *testing.T, g *pmgStatisticsGateway) (*Monitor, func()) {
	t.Helper()
	server := httptest.NewServer(g)
	t.Cleanup(server.Close)
	client, err := pmg.NewClient(pmg.ClientConfig{Host: server.URL, User: "a@pmg", TokenName: "t", TokenValue: "s"})
	if err != nil {
		t.Fatal(err)
	}
	m := pmgScopeMonitor(config.PMGInstance{MonitoringConfigured: true, MonitorMailStats: true, MonitorDomainStats: true})
	return m, func() { m.pollPMGInstance(pmgPollingReadContext(), "gateway", client) }
}

func TestPMGPollReadsMailStatisticsForToday(t *testing.T) {
	t.Parallel()
	zone := func(name string) *time.Location {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		return loc
	}
	vienna := zone("Europe/Vienna")
	for _, tc := range []struct {
		name     string
		loc      *time.Location
		now      time.Time
		dstToday bool
	}{
		{"this minute, UTC", time.UTC, time.Now().UTC(), false},
		{"UTC afternoon", time.UTC, time.Date(2026, 6, 10, 15, 20, 7, 0, time.UTC), false},
		{"ahead of UTC, already tomorrow", zone("Asia/Tokyo"), time.Date(2026, 6, 10, 20, 20, 7, 0, time.UTC), false},
		{"behind UTC, still yesterday", zone("America/Los_Angeles"), time.Date(2026, 6, 10, 3, 20, 7, 0, time.UTC), false},
		{"half-hour zone", zone("Asia/Kolkata"), time.Date(2026, 6, 10, 20, 20, 7, 0, time.UTC), false},
		{"just after midnight", vienna, time.Date(2026, 6, 10, 0, 0, 30, 0, vienna), false},
		{"just before midnight", vienna, time.Date(2026, 6, 10, 23, 59, 30, 0, vienna), false},
		{"clocks went forward today", vienna, time.Date(2026, 3, 29, 15, 20, 7, 0, vienna), true},
		{"clocks went back today", vienna, time.Date(2026, 10, 25, 15, 20, 7, 0, vienna), true},
		{"day after clocks went back", vienna, time.Date(2026, 10, 26, 0, 20, 7, 0, vienna), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := pmgStatisticsGateway{loc: tc.loc, now: tc.now}
			m := pollPMGStatisticsGateway(t, g)
			got := m.state.GetSnapshot().PMGInstances[0]
			mail, spam, rejects := g.today()
			if got.MailStats == nil {
				t.Fatal("no mail statistics published")
			}
			if s := got.MailStats; s.CountIn != float64(mail+rejects) || s.SpamIn != float64(spam) || s.RBLRejects != float64(rejects) {
				t.Errorf("mail in %v, spam %v, rejects %v; want today's %d, %d, %d",
					s.CountIn, s.SpamIn, s.RBLRejects, mail+rejects, spam, rejects)
			}
			if len(got.DomainStats) != 1 || got.DomainStats[0].MailCount != float64(mail) {
				t.Errorf("domain statistics = %+v, want today's %d mails", got.DomainStats, mail)
			}
			// PMG counts scores from unrounded times with the offset in force
			// now, so on the day the clocks change they are one hour off.
			if !tc.dstToday && (len(got.SpamDistribution) != 2 || got.SpamDistribution[1].Count != float64(spam)) {
				t.Errorf("spam scores = %+v, want today's %d", got.SpamDistribution, spam)
			}
			if status := m.pollStatusMap["pmg::gateway"]; status.LastErrorMessage != "" {
				t.Errorf("complete poll recorded %q", status.LastErrorMessage)
			}
		})
	}
}

// Without the gateway's clock its today is unknown, and the default range is
// yesterday. Say the read failed instead of showing the wrong day.
func TestPMGPollWithholdsDayStatisticsWithoutGatewayTime(t *testing.T) {
	t.Parallel()
	m := pollPMGStatisticsGateway(t, pmgStatisticsGateway{loc: time.UTC, now: time.Now(), refuseTime: true})
	got := m.state.GetSnapshot().PMGInstances[0]
	if got.Status != "online" || got.MailStats != nil || len(got.SpamDistribution) != 0 || len(got.DomainStats) != 0 {
		t.Fatalf("published day statistics without knowing the gateway's day: %+v", got)
	}
	if status := m.pollStatusMap["pmg::gateway"]; !strings.Contains(status.LastErrorMessage, "pmg_time") {
		t.Fatalf("failed time read not reported: %+v", status)
	}
}

// Surge alerts judge each closed hour once. Midnight, the hour in progress and
// a clock change must not look like a surge, and a real one must still alert.
func TestPMGPollSurgeAlertsFollowClosedHours(t *testing.T) {
	vienna, err := time.LoadLocation("Europe/Vienna")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		start, end time.Time
	}{
		{"clocks go back", time.Date(2026, 10, 24, 8, 0, 30, 0, vienna), time.Date(2026, 10, 26, 8, 0, 0, 0, vienna)},
		{"clocks go forward", time.Date(2026, 3, 28, 8, 0, 30, 0, vienna), time.Date(2026, 3, 30, 8, 0, 0, 0, vienna)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PULSE_DATA_DIR", t.TempDir())
			surge := tc.end.Add(-3 * time.Hour).Truncate(time.Hour)
			g := &pmgStatisticsGateway{loc: vienna, junkPerHour: func(hour time.Time) int64 {
				if !hour.Before(surge) {
					return 2000
				}
				return 200
			}}
			m, poll := newPMGStatisticsPoller(t, g)
			m.alertManager = alerts.NewManager()
			t.Cleanup(m.alertManager.Stop)
			cfg := m.alertManager.GetConfig()
			cfg.Enabled, cfg.ActivationState = true, alerts.ActivationActive
			m.alertManager.UpdateConfig(cfg)

			var firstAlert time.Time
			for g.now = tc.start; g.now.Before(tc.end); g.now = g.now.Add(20 * time.Minute) {
				poll()
				for _, alert := range m.alertManager.GetActiveAlerts() {
					if firstAlert.IsZero() && strings.HasPrefix(alert.Type, "anomaly-") {
						firstAlert = g.now
					}
				}
			}
			// Two surging hours have closed two hours after the surge began.
			if want := surge.Add(2 * time.Hour); firstAlert.Before(want) || firstAlert.After(want.Add(20*time.Minute)) {
				t.Fatalf("surge alert at %s, want just after %s", firstAlert, want.In(vienna))
			}
		})
	}
}
