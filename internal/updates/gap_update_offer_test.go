package updates

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// A release can be published with GitHub's prerelease box unticked, or ticked
// on a plain version tag. Either mark must keep it away from stable installs,
// and a draft must never be offered to anyone.
func TestUpdateOfferIgnoresMislabelledPreviewsAndDrafts(t *testing.T) {
	draft := makeRelease("v6.9.0", false)
	draft.Draft = true
	draftPreview := makeRelease("v6.9.1-rc.1", true)
	draftPreview.Draft = true
	releases := []ReleaseInfo{
		draftPreview,
		draft,
		makeRelease("v6.8.0", true),         // plain tag, marked as a prerelease
		makeRelease("v6.7.0-beta.1", false), // preview tag, not marked
		makeRelease("v6.6.1", false),
		makeRelease("v6.6.0", false),
	}

	for _, tc := range []struct {
		channel        string
		wantVersion    string
		wantPrerelease bool
	}{
		{channel: "stable", wantVersion: "6.6.1"},
		{channel: "rc", wantVersion: "6.8.0", wantPrerelease: true},
	} {
		t.Run(tc.channel, func(t *testing.T) {
			withBuildVersion(t, "6.6.0")
			server := newReleaseServer(t, releases, nil)
			defer server.Close()
			t.Setenv("PULSE_UPDATE_SERVER", server.URL)

			info, err := NewManager(&config.Config{UpdateChannel: tc.channel}).CheckForUpdates(context.Background())
			if err != nil {
				t.Fatalf("CheckForUpdates: %v", err)
			}
			if !info.Available || info.LatestVersion != tc.wantVersion || info.IsPrerelease != tc.wantPrerelease {
				t.Fatalf("offer = %+v, want %s (prerelease %v)", info, tc.wantVersion, tc.wantPrerelease)
			}
			if !strings.Contains(info.DownloadURL, "v"+tc.wantVersion+"/") {
				t.Fatalf("DownloadURL = %q, want the %s archive", info.DownloadURL, tc.wantVersion)
			}
		})
	}
}

// An install that already runs something newer than its channel's latest
// release (for example a preview build switched back to stable, or a release
// that was withdrawn) must not be told an update is available: accepting it
// would be a downgrade.
func TestUpdateCheckNeverOffersADowngrade(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current string
		channel string
	}{
		{name: "preview build moved to the stable channel", current: "6.5.0-rc.2", channel: "stable"},
		{name: "stable build whose release was withdrawn", current: "6.4.2", channel: "stable"},
		{name: "preview build newer than every published release", current: "6.5.0-rc.2", channel: "rc"},
		{name: "same version", current: "6.4.1", channel: "stable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withBuildVersion(t, tc.current)
			server := newReleaseServer(t, []ReleaseInfo{
				makeRelease("v6.4.1", false),
				makeRelease("v6.4.1-rc.3", true),
			}, nil)
			defer server.Close()
			t.Setenv("PULSE_UPDATE_SERVER", server.URL)

			info, err := NewManager(&config.Config{UpdateChannel: tc.channel}).CheckForUpdates(context.Background())
			if err != nil {
				t.Fatalf("CheckForUpdates: %v", err)
			}
			if info.Available || info.Availability != UpdateUpToDate || info.Warning != "" {
				t.Fatalf("running %s was offered %s: %+v", tc.current, info.LatestVersion, info)
			}
		})
	}
}

// Leaving the preview channel must take effect on the next check. The preview
// offer found a moment earlier is still in the cache and must not be shown to
// what is now a stable install, nor reported as that install's last result.
func TestLeavingPreviewChannelDropsTheCachedPreviewOffer(t *testing.T) {
	withBuildVersion(t, "6.4.1")
	server := newReleaseServer(t, []ReleaseInfo{
		makeRelease("v6.5.0-rc.1", true),
		makeRelease("v6.4.1", false),
	}, nil)
	defer server.Close()
	t.Setenv("PULSE_UPDATE_SERVER", server.URL)

	cfg := &config.Config{UpdateChannel: "rc"}
	manager := NewManager(cfg)
	preview, err := manager.CheckForUpdates(context.Background())
	if err != nil || !preview.Available || preview.LatestVersion != "6.5.0-rc.1" {
		t.Fatalf("preview channel check = %+v, %v; want the 6.5.0-rc.1 offer", preview, err)
	}

	config.Mu.Lock()
	cfg.UpdateChannel = "stable"
	config.Mu.Unlock()

	if last := manager.LastUpdateCheck(); last.Available || last.Channel != "stable" || last.Outcome != UpdateCheckOutcomeNotChecked {
		t.Fatalf("last check after switching to stable = %+v, want stable and not checked", last)
	}
	info, err := manager.CheckForUpdates(context.Background())
	if err != nil {
		t.Fatalf("stable check: %v", err)
	}
	if info.Available || info.LatestVersion != "6.4.1" {
		t.Fatalf("stable install was still offered %s: %+v", info.LatestVersion, info)
	}
}

// Being rate limited says nothing about whether an update exists. The answer
// must say so, and it must not be remembered: the next check after the limit
// lifts has to find the update.
func TestRateLimitedUpdateCheckIsUnknownAndNotRemembered(t *testing.T) {
	setRetrySettingsForTest(t, 1, time.Millisecond, time.Millisecond)
	withBuildVersion(t, "6.4.0")
	server := newReleaseServer(t, []ReleaseInfo{makeRelease("v6.4.1", false)}, nil)
	defer server.Close()
	t.Setenv("PULSE_UPDATE_SERVER", "")

	original := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		status := http.StatusNotFound
		if req.URL.Host == "api.github.com" {
			status = http.StatusForbidden
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("no")), Request: req}, nil
	})
	defer func() { http.DefaultTransport = original }()

	manager := NewManager(&config.Config{UpdateChannel: "stable"})
	info, err := manager.CheckForUpdates(context.Background())
	if err != nil {
		t.Fatalf("rate-limited check: %v", err)
	}
	if info.Available || info.Availability != UpdateUnavailable || info.Warning == "" {
		t.Fatalf("rate-limited check = %+v, want an unavailable answer with an explanation", info)
	}
	if last := manager.LastUpdateCheck(); last.Outcome != UpdateCheckOutcomeRateLimited {
		t.Fatalf("last outcome = %q, want %q", last.Outcome, UpdateCheckOutcomeRateLimited)
	}

	http.DefaultTransport = original
	t.Setenv("PULSE_UPDATE_SERVER", server.URL)
	info, err = manager.CheckForUpdates(context.Background())
	if err != nil || !info.Available || info.LatestVersion != "6.4.1" {
		t.Fatalf("check after the limit lifted = %+v, %v; want the 6.4.1 offer", info, err)
	}
}

// After an update the UI asks for the new version's notes. A temporary GitHub
// refusal must not be cached as "no notes exist", which would hide the
// "What's New" card for an hour, and notes cached for the previous version
// must not be shown for the new one.
func TestReleaseNotesRecoverFromRateLimitAndFollowTheVersion(t *testing.T) {
	setRetrySettingsForTest(t, 1, time.Millisecond, time.Millisecond)
	var limited atomic.Bool
	limited.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limited.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		tag := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		_, _ = io.WriteString(w, `{"tag_name":"`+tag+`","body":"notes for `+tag+`"}`)
	}))
	defer server.Close()
	t.Setenv("PULSE_UPDATE_SERVER", server.URL)

	manager := NewManager(&config.Config{})
	if _, err := manager.GetReleaseNotes(context.Background(), "6.4.0"); err == nil || errors.Is(err, ErrReleaseNotFound) {
		t.Fatalf("rate-limited notes error = %v, want a temporary failure", err)
	}
	limited.Store(false)
	for _, version := range []string{"6.4.0", "6.4.1"} {
		notes, err := manager.GetReleaseNotes(context.Background(), version)
		if err != nil {
			t.Fatalf("notes for %s: %v", version, err)
		}
		if notes.Version != version || notes.ReleaseNotes != "notes for v"+version {
			t.Fatalf("notes for %s = %+v", version, notes)
		}
	}
}
