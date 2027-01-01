package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
	internalsecurity "github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

func connectTestApp(t *testing.T, h *watchHarness, app PatrolApp, address, username, secret string) error {
	t.Helper()
	if h.patrol.GetAppStore() == nil {
		h.patrol.SetAppStore(NewInMemoryPatrolAppStore())
		h.patrol.appRuntime.synchronous = true
	}
	return h.patrol.ConnectApp(context.Background(), PatrolAppInput{
		ResourceID: h.resource.ID, App: app, URL: address, Username: username, Secret: &secret,
	}, h.now)
}

type fakeArr struct {
	health string
	queue  string
}

func (f *fakeArr) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Api-Key") != "key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/radarr/api/v3/health":
		_, _ = io.WriteString(w, f.health)
	case "/radarr/api/v3/queue":
		_, _ = fmt.Fprintf(w, `{"totalRecords":1,"records":[%s]}`, f.queue)
	default:
		http.NotFound(w, r)
	}
}

func TestPatrolWatchesRadarrDownloads(t *testing.T) {
	fake := &fakeArr{health: `[]`, queue: `{"id":1,"downloadId":"a","status":"downloading","trackedDownloadState":"downloading","sizeleft":100}`}
	server := httptest.NewServer(fake)
	defer server.Close()
	h := newWatchHarness(t)
	objective := h.watch("Tell me if downloads stop for 6 hours")

	if reading := h.check(objective); reading.State != PatrolWatchUnknown || !strings.Contains(reading.Summary, "Connect Radarr or Sonarr") {
		t.Fatalf("not connected: %+v", reading)
	}
	var appErr *PatrolAppError
	if err := connectTestApp(t, h, PatrolAppRadarr, server.URL+"/radarr/", "", "wrong"); !errors.As(err, &appErr) || appErr.Code != PatrolAppRejected {
		t.Fatalf("wrong key: %v", err)
	}
	if _, saved := h.patrol.GetAppStore().Get(h.resource.ID); saved {
		t.Fatal("a connection that failed was saved")
	}
	if err := connectTestApp(t, h, PatrolAppRadarr, server.URL+"/radarr/", "", "key"); err != nil {
		t.Fatal(err)
	}
	if reading := h.check(objective); reading.State != PatrolWatchOK || reading.Summary != "1 download in progress." {
		t.Fatalf("downloading: %+v", reading)
	}

	// Progress restarts the clock, a new arrival does not.
	h.now = h.now.Add(5 * time.Hour)
	fake.queue = strings.Replace(fake.queue, "100", "90", 1)
	h.check(objective)
	h.now = h.now.Add(5 * time.Hour)
	fake.queue += `,{"id":2,"downloadId":"b","status":"queued","trackedDownloadState":"downloading","sizeleft":50}`
	if reading := h.check(objective); reading.State != PatrolWatchOK {
		t.Fatalf("moved 5 hours ago: %+v", reading)
	}
	h.now = h.now.Add(time.Hour)
	h.check(objective)
	reading := h.check(objective)
	if reading.State != PatrolWatchTripped || !strings.Contains(reading.Summary, "2 downloads are waiting and nothing has moved for 6 hours") {
		t.Fatalf("stuck: %+v", reading)
	}
	if len(h.notified) != 1 || !strings.HasPrefix(h.notified[0].Message, "Radarr downloads have stopped.") {
		t.Fatalf("notified: %+v", h.notified)
	}
	fake.queue = ""
	if reading := h.check(objective); reading.State != PatrolWatchOK || len(h.openAlerts()) != 0 {
		t.Fatalf("finished: %+v", reading)
	}

	fake.health = `[{"source":"IndexerStatusCheck","type":"warning","message":"x"}]`
	if reading := h.check(objective); reading.State != PatrolWatchOK {
		t.Fatalf("a warning is not a stop: %+v", reading)
	}
	fake.health = `[{"source":"DownloadClientCheck","type":"error","message":"secret detail"}]`
	h.check(objective)
	if reading := h.check(objective); reading.State != PatrolWatchTripped || reading.Summary != "Radarr can't use its download client." {
		t.Fatalf("download client: %+v", reading)
	}
}

func TestPatrolWatchReportsAnAppThatGoesQuiet(t *testing.T) {
	server := httptest.NewServer(&fakeArr{health: `[]`})
	h := newWatchHarness(t)
	if err := connectTestApp(t, h, PatrolAppRadarr, server.URL+"/radarr", "", "key"); err != nil {
		t.Fatal(err)
	}
	objective := h.watch("Tell me if downloads stop for 6 hours")
	h.check(objective)
	server.Close()
	if reading := h.check(objective); reading.State != PatrolWatchChecking {
		t.Fatalf("one miss: %+v", reading)
	}
	h.check(objective)
	if reading := h.check(objective); reading.State != PatrolWatchTripped || len(h.notified) != 1 || !strings.HasPrefix(h.notified[0].Message, "Radarr is not answering.") {
		t.Fatalf("silent: %+v %+v", reading, h.notified)
	}
}

func TestPatrolWatchesQBittorrentSeeding(t *testing.T) {
	torrents, logins, connection := `[{"state":"stalledUP","progress":1},{"state":"downloading","progress":0.4}]`, 0, "connected"
	accept := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/auth/login" {
			logins++
			if r.Header.Get("Referer") == "" || r.FormValue("username") != "admin" || r.FormValue("password") != "p&ss" || !accept {
				_, _ = io.WriteString(w, "Fails.")
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_8080", Value: "s", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if cookie, err := r.Cookie("QBT_SID_8080"); err != nil || cookie.Value != "s" || !accept {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Path == "/api/v2/transfer/info" {
			_, _ = fmt.Fprintf(w, `{"connection_status":%q}`, connection)
			return
		}
		_, _ = io.WriteString(w, torrents)
	}))
	defer server.Close()
	h := newWatchHarness(t)
	if err := connectTestApp(t, h, PatrolAppQBittorrent, server.URL, "admin", "p&ss"); err != nil {
		t.Fatal(err)
	}
	objective := h.watch("Tell me if torrents stop seeding")
	for range 3 {
		if reading := h.check(objective); reading.State != PatrolWatchOK || reading.Summary != "1 of 1 finished torrents are seeding." {
			t.Fatalf("seeding: %+v", reading)
		}
	}
	if logins != 1 {
		t.Fatalf("signed in %d times, want one session", logins)
	}
	for _, tc := range []struct{ torrents, connection, want string }{
		{`[{"state":"stoppedUP","progress":1}]`, "connected", "None of the finished torrents are seeding."},
		{`[{"state":"uploading","progress":1},{"state":"missingFiles","progress":1}]`, "connected", "1 torrent has an error or is missing its files."},
		{`[{"state":"uploading","progress":1}]`, "disconnected", "qBittorrent has no network connection."},
	} {
		torrents, connection = tc.torrents, tc.connection
		h.check(objective)
		if reading := h.check(objective); reading.State != PatrolWatchTripped || reading.Summary != tc.want {
			t.Fatalf("%s: %+v", tc.want, reading)
		}
	}

	// qBittorrent bans an address that keeps signing in with a bad password.
	accept, logins = false, 0
	for range 5 {
		if reading := h.check(objective); reading.State != PatrolWatchUnknown {
			t.Fatalf("rejected: %+v", reading)
		}
	}
	if logins != 1 {
		t.Fatalf("tried a refused password %d times", logins)
	}
}

func TestPatrolWatchesPiholeBlocking(t *testing.T) {
	previous := patrolAppDNSPort
	patrolAppDNSPort = "1" // Nothing answers DNS here.
	defer func() { patrolAppDNSPort = previous }()
	answer, logins, logouts := `{"blocking":"enabled","timer":null}`, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/auth" && r.Method == http.MethodPost:
			logins++
			body, _ := io.ReadAll(r.Body)
			if string(body) != `{"password":"app"}` {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"session":{"valid":true,"sid":"sid="}}`)
		case r.URL.Path == "/api/auth" && r.Method == http.MethodDelete:
			logouts++
			w.WriteHeader(http.StatusNoContent)
		case r.Header.Get("X-FTL-SID") != "sid=":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = io.WriteString(w, answer)
		}
	}))
	defer server.Close()
	h := newWatchHarness(t)
	if err := connectTestApp(t, h, PatrolAppPihole, server.URL, "", "app"); err != nil {
		t.Fatal(err)
	}
	objective := h.watch("Tell me if ad blocking stops working")
	if reading := h.check(objective); reading.State != PatrolWatchOK || !strings.HasPrefix(reading.Summary, "Blocking is on.") {
		t.Fatalf("on: %+v", reading)
	}
	if logins != 1 {
		t.Fatalf("signed in %d times, want one session", logins)
	}
	answer = `{"blocking":"disabled","timer":300}`
	if reading := h.check(objective); reading.State != PatrolWatchOK || !strings.Contains(reading.Summary, "comes back in about 5 minutes") {
		t.Fatalf("paused: %+v", reading)
	}
	answer = `{"blocking":"disabled","timer":null}`
	h.check(objective)
	if reading := h.check(objective); reading.State != PatrolWatchTripped || !strings.HasPrefix(h.notified[0].Message, "Ad blocking is turned off.") {
		t.Fatalf("off: %+v", reading)
	}
}

func TestPatrolNoticesWhenPiholeStopsAnsweringDNS(t *testing.T) {
	dns, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer dns.Close()
	go func() {
		question := make([]byte, 512)
		for {
			n, from, err := dns.ReadFrom(question)
			if err != nil {
				return
			}
			question[2], question[3] = 0x81, 0x83 // An answer: no such name.
			_, _ = dns.WriteTo(question[:n], from)
		}
	}()
	previous := patrolAppDNSPort
	_, patrolAppDNSPort, _ = net.SplitHostPort(dns.LocalAddr().String())
	defer func() { patrolAppDNSPort = previous }()
	blocking := `{"blocking":"enabled","timer":null}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, blocking)
	}))
	defer server.Close()

	h := newWatchHarness(t)
	if err := connectTestApp(t, h, PatrolAppPihole, server.URL, "", ""); err != nil {
		t.Fatal(err)
	}
	objective := h.watch("Tell me if ad blocking stops working")
	if reading := h.check(objective); reading.State != PatrolWatchOK || reading.Summary != "DNS is answering. Blocking is on." {
		t.Fatalf("answering: %+v", reading)
	}
	_ = dns.Close()
	h.check(objective)
	if reading := h.check(objective); reading.State != PatrolWatchTripped || reading.Summary != "Pi-hole has stopped answering DNS questions." {
		t.Fatalf("silent: %+v", reading)
	}
	blocking = `{"blocking":"disabled","timer":null}`
	if reading := h.check(objective); reading.Summary != "Pi-hole has stopped answering DNS questions." {
		t.Fatalf("silent is worse than not blocking: %+v", reading)
	}
}

func TestPatrolAppKeepsTheSecretWhereItBelongs(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { leaked = true }))
	defer other.Close()
	redirect := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer redirect.Close()
	good := httptest.NewServer(&fakeArr{health: `[]`})
	defer good.Close()

	h := newWatchHarness(t)
	var appErr *PatrolAppError
	if err := connectTestApp(t, h, PatrolAppRadarr, redirect.URL, "", "key"); !errors.As(err, &appErr) || appErr.Code != PatrolAppUnexpected {
		t.Fatalf("redirect: %v", err)
	}
	if err := connectTestApp(t, h, PatrolAppRadarr, good.URL+"/radarr", "", "key"); err != nil {
		t.Fatal(err)
	}
	// A new address needs the secret again.
	err := h.patrol.ConnectApp(context.Background(), PatrolAppInput{ResourceID: h.resource.ID, App: PatrolAppRadarr, URL: other.URL}, h.now)
	if !errors.As(err, &appErr) || appErr.Code != PatrolAppInvalid {
		t.Fatalf("changed address: %v", err)
	}
	if leaked {
		t.Fatal("the secret was offered to another server")
	}
	if err := h.patrol.ConnectApp(context.Background(), PatrolAppInput{ResourceID: h.resource.ID, App: PatrolAppRadarr, URL: good.URL + "/radarr"}, h.now); err != nil {
		t.Fatalf("same address keeps the secret: %v", err)
	}
	for _, address := range []string{"", "ftp://x", "http://user:pass@x", "http://x:99999", "http://"} {
		if _, err := normalizePatrolAppURL(address); err == nil {
			t.Errorf("accepted %q", address)
		}
	}
	if err := connectTestApp(t, h, PatrolAppRadarr, "http://169.254.169.254", "", "key"); !errors.As(err, &appErr) || appErr.Code != PatrolAppUnreachable {
		t.Fatalf("link-local: %v", err)
	}
}

// An organization's administrator doesn't run the machine Pulse is on, so its
// own addresses are not theirs to reach, now or when Patrol checks later.
func TestPatrolAppStaysWhereItsOwnerMayConnect(t *testing.T) {
	reached := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		_, _ = io.WriteString(w, `[]`)
	}))
	defer server.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	h := newWatchHarness(t)
	h.patrol.SetAppStore(NewInMemoryPatrolAppStore())
	secret := "key"
	for _, private := range []bool{true, false} {
		ctx := internalsecurity.WithTenantOutboundPolicy(context.Background(), internalsecurity.TenantOutboundPolicy{AllowPrivateNetworks: private})
		for _, address := range []string{server.URL, "http://localhost:" + port} {
			var appErr *PatrolAppError
			err := h.patrol.ConnectApp(ctx, PatrolAppInput{ResourceID: h.resource.ID, App: PatrolAppRadarr, URL: address, Secret: &secret}, h.now)
			if !errors.As(err, &appErr) || appErr.Code != PatrolAppUnreachable || !strings.Contains(appErr.Message, "may not connect") {
				t.Errorf("private=%v %s: %v", private, address, err)
			}
		}
	}
	for _, policy := range []internalsecurity.ConnectionOutboundPolicy{
		internalsecurity.ConnectionOutboundTenantLAN, internalsecurity.ConnectionOutboundTenantPublic, "from-a-newer-version",
	} {
		client := newPatrolAppClient(PatrolAppConnection{App: PatrolAppRadarr, URL: server.URL, OutboundPolicy: policy})
		if _, err := client.read(context.Background()); err == nil {
			t.Errorf("%s: a saved connection reached this machine", policy)
		}
		if _, err := client.http.Get(server.URL); err == nil {
			t.Errorf("%s: the connection itself is not guarded", policy)
		}
		client.close()
	}
	if reached {
		t.Fatal("a refused address was contacted")
	}
	for policy, lan := range map[internalsecurity.ConnectionOutboundPolicy]bool{
		"": true, internalsecurity.ConnectionOutboundTenantLAN: true, internalsecurity.ConnectionOutboundTenantPublic: false,
	} {
		if _, err := internalsecurity.ValidateOutboundFetchURL(context.Background(), "http://192.168.1.5:7878", patrolAppOutbound(policy)); (err == nil) != lan {
			t.Errorf("%q on a home network: %v", policy, err)
		}
	}
}

func TestPatrolAppAsksBeforeTrustingACertificate(t *testing.T) {
	server := httptest.NewTLSServer(&fakeArr{health: `[]`})
	defer server.Close()
	h := newWatchHarness(t)
	var appErr *PatrolAppError
	if err := connectTestApp(t, h, PatrolAppRadarr, server.URL+"/radarr", "", "key"); !errors.As(err, &appErr) || appErr.Code != PatrolAppCertificate || appErr.Fingerprint == "" {
		t.Fatalf("self-signed: %+v", err)
	}
	secret := "key"
	if err := h.patrol.ConnectApp(context.Background(), PatrolAppInput{
		ResourceID: h.resource.ID, App: PatrolAppRadarr, URL: server.URL + "/radarr", Secret: &secret, Fingerprint: appErr.Fingerprint,
	}, h.now); err != nil {
		t.Fatalf("pinned: %v", err)
	}
}

func TestPatrolAppStoreIsEncryptedAndSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	store, err := NewPatrolAppStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := PatrolAppConnection{ResourceID: "pihole", App: PatrolAppPihole, URL: "http://10.0.0.2", Secret: "very-secret", AnswersDNS: true, UpdatedAt: time.Now().UTC().Round(0)}
	if err := store.Save(want); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "ai_patrol_apps.enc"))
	if err != nil || strings.Contains(string(raw), "very-secret") || strings.Contains(string(raw), "10.0.0.2") {
		t.Fatalf("stored in the clear: %v", err)
	}
	reopened, err := NewPatrolAppStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, found := reopened.Get("pihole"); !found || got != want {
		t.Fatalf("got %+v", got)
	}
	if err := reopened.Delete("pihole"); err != nil {
		t.Fatal(err)
	}
	if _, found := reopened.Get("pihole"); found {
		t.Fatal("still there after removal")
	}
}

func TestPatrolAppViewNeverShowsTheSecret(t *testing.T) {
	server := httptest.NewServer(&fakeArr{health: `[]`})
	defer server.Close()
	h := newWatchHarness(t)
	h.resource.Identity.IPAddresses = []string{"127.0.0.1", "fe80::1", "192.168.1.9"}
	if err := connectTestApp(t, h, PatrolAppRadarr, server.URL+"/radarr", "", "key"); err != nil {
		t.Fatal(err)
	}
	view, found := h.patrol.AppView(h.resource.ID)
	if !found || view.SuggestedApp != PatrolAppPihole || view.SuggestedURL != "http://192.168.1.9" {
		t.Fatalf("suggestion: %+v", view)
	}
	if view.Connection == nil || !view.Connection.HasSecret || view.Connection.App != PatrolAppRadarr {
		t.Fatalf("connection: %+v", view.Connection)
	}
	if parsed, err := url.Parse(view.Connection.URL); err != nil || parsed.User != nil {
		t.Fatalf("url: %v", view.Connection.URL)
	}
}

func TestPatrolRefusesEndlessAppLists(t *testing.T) {
	many := func(item string, count int) string {
		return strings.TrimSuffix(strings.Repeat(item+",", count), ",")
	}
	for name, fake := range map[string]*fakeArr{
		"health":        {health: "[" + many(`{}`, patrolAppMaxListItems+1) + "]"},
		"queue":         {health: `[]`, queue: many(`{}`, patrolAppMaxListItems+1)},
		"bytes":         {health: `["` + strings.Repeat("a", patrolAppMaxListBytes) + `"]`},
		"entry":         {health: `[]`, queue: `{"title":"` + strings.Repeat("a", patrolAppMaxListBytes) + `"}`},
		"kept":          {health: `[]`, queue: many(`{"downloadId":"`+strings.Repeat("a", patrolAppMaxListBytes/100)+`"}`, 101)},
		"buffered kept": {health: `[]`, queue: many(`{"downloadId":"`+strings.Repeat("a", 3<<20)+`"}`, 3)},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(fake)
			defer server.Close()
			var appErr *PatrolAppError
			if err := connectTestApp(t, newWatchHarness(t), PatrolAppRadarr, server.URL+"/radarr", "", "key"); !errors.As(err, &appErr) || appErr.Code != PatrolAppUnexpected {
				t.Fatalf("got %v, want a refusal", err)
			}
		})
	}
	var torrents patrolTorrentCount
	list := "[" + many(`{"state":"stalledUP","progress":1}`, 20_000) + `,{"state":"error"},{"state":"pausedUP","progress":1}]`
	if err := json.Unmarshal([]byte(list), &torrents); err != nil || torrents != (patrolTorrentCount{finished: 20_001, seeding: 20_000, broken: 1}) {
		t.Fatalf("a large library: %+v, %v", torrents, err)
	}
	if err := json.Unmarshal([]byte("["+many(`{}`, patrolAppMaxTorrents+1)+"]"), &torrents); err == nil {
		t.Fatal("an endless torrent list was read")
	}
}

// A reverse proxy keeps answering when the app behind it is gone.
func TestPatrolWatchReportsAnAppThatIsGoneBehindAProxy(t *testing.T) {
	fake := &fakeArr{health: `[]`}
	var status atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := status.Load(); code != 0 {
			w.WriteHeader(int(code))
			return
		}
		fake.ServeHTTP(w, r)
	}))
	defer server.Close()
	for _, gone := range []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
		status.Store(0)
		h := newWatchHarness(t)
		if err := connectTestApp(t, h, PatrolAppRadarr, server.URL+"/radarr", "", "key"); err != nil {
			t.Fatal(err)
		}
		objective := h.watch("Tell me if downloads stop for 6 hours")
		status.Store(int32(gone))
		if reading := h.check(objective); reading.State != PatrolWatchChecking {
			t.Fatalf("%d, one miss: %+v", gone, reading)
		}
		h.check(objective)
		if reading := h.check(objective); reading.State != PatrolWatchTripped || len(h.notified) != 1 || !strings.HasPrefix(h.notified[0].Message, "Radarr is not answering.") {
			t.Fatalf("%d, gone: %+v %+v", gone, reading, h.notified)
		}
	}
}

// Nothing can move while the app is off, so that time says nothing about its
// downloads.
func TestPatrolWatchLeavesTimeTheAppWasOffOutOfStuckDownloads(t *testing.T) {
	fake := &fakeArr{health: `[]`, queue: `{"id":1,"downloadId":"a","status":"downloading","sizeleft":100}`}
	var off atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if off.Load() {
			panic(http.ErrAbortHandler)
		}
		fake.ServeHTTP(w, r)
	}))
	defer server.Close()
	h := newWatchHarness(t)
	if err := connectTestApp(t, h, PatrolAppRadarr, server.URL+"/radarr", "", "key"); err != nil {
		t.Fatal(err)
	}
	objective := h.watch("Tell me if downloads stop for 6 hours")
	h.check(objective)
	off.Store(true)
	h.check(objective)
	h.now = h.now.Add(8 * time.Hour)
	h.check(objective)
	off.Store(false)
	for range 3 {
		if reading := h.check(objective); reading.State != PatrolWatchOK {
			t.Fatalf("just back: %+v", reading)
		}
	}
	h.now = h.now.Add(6 * time.Hour)
	h.check(objective)
	if reading := h.check(objective); reading.State != PatrolWatchTripped {
		t.Fatalf("stuck since: %+v", reading)
	}
}

func TestPatrolCountsTorrentsQBittorrentIsBusyWithAsSeeding(t *testing.T) {
	for list, want := range map[string]patrolTorrentCount{
		`[{"state":"moving","progress":1}]`:               {finished: 1, seeding: 1},
		`[{"state":"checkingResumeData","progress":1}]`:   {finished: 1, seeding: 1},
		`[{"state":"moving","progress":0.5}]`:             {},
		`[{"state":"checkingResumeData","progress":0.5}]`: {},
		`[{"state":"stoppedUP","progress":1}]`:            {finished: 1},
	} {
		var torrents patrolTorrentCount
		if err := json.Unmarshal([]byte(list), &torrents); err != nil || torrents != want {
			t.Errorf("%s: got %+v, %v, want %+v", list, torrents, err, want)
		}
	}
}

func TestPatrolSaysWhenQBittorrentBannedIt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		if r.URL.Path == "/api/v2/auth/login" {
			_, _ = io.WriteString(w, "Your IP address has been banned after too many failed authentication attempts.")
		}
	}))
	defer server.Close()
	var appErr *PatrolAppError
	if err := connectTestApp(t, newWatchHarness(t), PatrolAppQBittorrent, server.URL, "admin", "right"); !errors.As(err, &appErr) || appErr.Code != PatrolAppRejected || !strings.Contains(appErr.Message, "too many failed sign-ins") {
		t.Fatalf("banned: %v", err)
	}
}

// People open Pi-hole at /admin, and its API is not under that.
func TestPatrolConnectsPiholeAtTheAddressPeopleOpen(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/dns/blocking" && r.URL.Path != "/pi/api/dns/blocking" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"blocking":"enabled","timer":null}`)
	}))
	defer server.Close()
	for _, opened := range []string{"", "/", "/admin", "/admin/", "/admin/login", "/admin/settings/api", "/pi/admin/"} {
		h := newWatchHarness(t)
		if err := connectTestApp(t, h, PatrolAppPihole, server.URL+opened, "", ""); err != nil {
			t.Errorf("%q: %v", opened, err)
		}
	}
}

// Pi-hole refuses a client that asks too much. It is still answering.
func TestPatrolTakesAnyDNSAnswerFromPihole(t *testing.T) {
	packets, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var code atomic.Int32
	server := &dns.Server{PacketConn: packets, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, question *dns.Msg) {
		_ = w.WriteMsg(new(dns.Msg).SetRcode(question, int(code.Load())))
	})}
	go func() { _ = server.ActivateAndServe() }()
	defer func() { _ = server.Shutdown() }()
	previous := patrolAppDNSPort
	_, patrolAppDNSPort, _ = net.SplitHostPort(packets.LocalAddr().String())
	defer func() { patrolAppDNSPort = previous }()
	client := newPatrolAppClient(PatrolAppConnection{App: PatrolAppPihole, URL: "http://127.0.0.1"})
	defer client.close()
	for _, answer := range []int{dns.RcodeSuccess, dns.RcodeNameError, dns.RcodeRefused, dns.RcodeServerFailure} {
		code.Store(int32(answer))
		if !client.answersDNS(context.Background()) {
			t.Errorf("%s is an answer", dns.RcodeToString[answer])
		}
	}
	client.connection.OutboundPolicy = internalsecurity.ConnectionOutboundTenantLAN
	if client.answersDNS(context.Background()) {
		t.Error("asked an address the owner may not reach")
	}
}

// Every episode of a season pack can repeat the messages about all of its files.
func TestPatrolReadsAShortQueueWithLongMessages(t *testing.T) {
	messages := strings.TrimSuffix(strings.Repeat(`{"title":"Show.S01E01.mkv","messages":["`+strings.Repeat("x", 300)+`"]},`, 200), ",")
	entries := make([]string, patrolAppQueuePage)
	for i := range entries {
		entries[i] = fmt.Sprintf(`{"id":%d,"downloadId":"pack","status":"completed","trackedDownloadState":"importPending","sizeleft":0,"statusMessages":[%s]}`, i, messages)
	}
	entries[len(entries)-1] = `{"id":999,"downloadId":"last","status":"downloading","sizeleft":7}`
	fake := &fakeArr{health: `[]`, queue: strings.Join(entries, ",")}
	if len(fake.queue) <= patrolAppMaxListBytes {
		t.Fatalf("the queue is only %d bytes", len(fake.queue))
	}
	server := httptest.NewServer(fake)
	defer server.Close()
	h := newWatchHarness(t)
	if err := connectTestApp(t, h, PatrolAppSonarr, server.URL+"/radarr", "", "key"); err != nil {
		t.Fatal(err)
	}
	if reading := h.check(h.watch("Tell me if downloads stop for 6 hours")); reading.State != PatrolWatchOK || reading.Summary != "2 downloads in progress." {
		t.Fatalf("got %+v", reading)
	}
}

func TestPatrolTellsACutOffQueueFromAStrangeOne(t *testing.T) {
	for name, tc := range map[string]struct {
		queue string
		cut   bool
		want  PatrolAppErrorCode
	}{
		"any order":               {queue: `{"records":[{"id":1}],"page":1,"totalRecords":1}`},
		"no records":              {queue: `{"totalRecords":0,"records":null}`},
		"no total":                {queue: `{"records":[]}`, want: PatrolAppUnexpected},
		"a list":                  {queue: `[]`, want: PatrolAppUnexpected},
		"list shaped like fields": {queue: `["totalRecords",1]`, want: PatrolAppUnexpected},
		"a page":                  {queue: `<html></html>`, want: PatrolAppUnexpected},
		"repeated":                {queue: `{"totalRecords":1` + strings.Repeat(`,"records":[{},{}]`, patrolAppMaxListItems) + `}`, want: PatrolAppUnexpected},
		"half":                    {queue: `{"totalRecords":1,"records":[{"id":1}`, want: PatrolAppUnexpected},
		"cut off":                 {queue: `{"totalRecords":1,"records":[{"id":1}`, cut: true, want: PatrolAppUnreachable},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v3/health" {
					_, _ = io.WriteString(w, `[]`)
					return
				}
				if tc.cut {
					w.Header().Set("Content-Length", "1000")
				}
				_, _ = io.WriteString(w, tc.queue)
			}))
			defer server.Close()
			var appErr *PatrolAppError
			err := connectTestApp(t, newWatchHarness(t), PatrolAppSonarr, server.URL, "", "key")
			if tc.want == "" && err != nil || tc.want != "" && (!errors.As(err, &appErr) || appErr.Code != tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}
