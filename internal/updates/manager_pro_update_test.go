package updates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/edition"
)

// proBrokerFixture stands in for the license server download broker plus the
// signed R2 URLs it hands out: /v1/downloads/pulse-pro returns the manifest,
// and the artifact/.sshsig endpoints simulate the presigned object URLs.
type proBrokerFixture struct {
	t                 *testing.T
	server            *httptest.Server
	version           string
	prerelease        bool
	tarball           []byte
	sha256Hex         string         // manifest hash; may deliberately mismatch the tarball
	omitSSHSig        bool           // drop the sshsig_url from the manifest
	dockerBlock       map[string]any // broker docker block; nil for the default digest-pinned one
	publishedReleases []ReleaseInfo
	publishedStatus   int
	publishedCalls    int

	brokerCalls    int
	tarballCalls   int
	sshsigCalls    int
	channelQueries []string
}

func newProBrokerFixture(t *testing.T, version string, prerelease bool) *proBrokerFixture {
	t.Helper()

	f := &proBrokerFixture{t: t, version: version, prerelease: prerelease}
	f.tarball = buildDummyTarball(t)
	digest := sha256.Sum256(f.tarball)
	f.sha256Hex = hex.EncodeToString(digest[:])

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/rcourtman/Pulse/releases", func(w http.ResponseWriter, r *http.Request) {
		f.publishedCalls++
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Pulse-Instance-Fingerprint") != "" {
			t.Error("private update credentials reached public release discovery")
		}
		if f.publishedStatus != 0 && f.publishedStatus != http.StatusOK {
			w.WriteHeader(f.publishedStatus)
			return
		}
		releases := f.publishedReleases
		if releases == nil {
			releases = []ReleaseInfo{{TagName: "v" + f.version, Prerelease: f.prerelease}}
		}
		if err := json.NewEncoder(w).Encode(releases); err != nil {
			t.Errorf("encode published releases: %v", err)
		}
	})
	mux.HandleFunc("/v1/downloads/pulse-pro", func(w http.ResponseWriter, r *http.Request) {
		f.brokerCalls++
		if got := r.Header.Get("Authorization"); got != "Bearer pit_live_test" {
			t.Errorf("broker got Authorization %q, want installation token bearer", got)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if got := r.Header.Get("X-Pulse-Instance-Fingerprint"); got != "fp-test" {
			t.Errorf("broker got fingerprint %q, want fp-test", got)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if got := r.URL.Query().Get("target"); got != proUpdateTarget() {
			t.Errorf("broker got target %q, want %q", got, proUpdateTarget())
		}
		f.channelQueries = append(f.channelQueries, r.URL.Query().Get("channel"))

		artifact := map[string]any{
			"target":       proUpdateTarget(),
			"filename":     fmt.Sprintf("pulse-pro-v%s-%s.tar.gz", f.version, proUpdateTarget()),
			"sha256":       f.sha256Hex,
			"download_url": f.server.URL + "/r2/pulse-pro.tar.gz?X-Amz-Signature=signed",
		}
		if !f.omitSSHSig {
			artifact["sshsig_url"] = f.server.URL + "/r2/pulse-pro.tar.gz.sshsig?X-Amz-Signature=signed"
		}
		dockerBlock := f.dockerBlock
		if dockerBlock == nil {
			dockerBlock = defaultBrokerDockerBlock(f.version)
		}
		resp := map[string]any{
			"release": map[string]any{
				"version":    f.version,
				"prerelease": f.prerelease,
			},
			"artifacts": []any{artifact},
			"docker":    dockerBlock,
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			t.Errorf("encode broker response: %v", err)
		}
	})
	mux.HandleFunc("/r2/pulse-pro.tar.gz", func(w http.ResponseWriter, r *http.Request) {
		f.tarballCalls++
		if r.URL.Query().Get("X-Amz-Signature") == "" {
			t.Error("artifact download must use the presigned URL from the broker manifest")
		}
		if _, err := w.Write(f.tarball); err != nil {
			t.Errorf("write tarball: %v", err)
		}
	})
	mux.HandleFunc("/r2/pulse-pro.tar.gz.sshsig", func(w http.ResponseWriter, r *http.Request) {
		f.sshsigCalls++
		if r.URL.Query().Get("X-Amz-Signature") == "" {
			t.Error("signature download must use the presigned URL from the broker manifest")
		}
		if f.tarballCalls > 0 {
			// The signed URL expired while the archive was downloading.
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if _, err := w.Write([]byte("dummy-sshsig")); err != nil {
			t.Errorf("write sshsig: %v", err)
		}
	})

	f.server = httptest.NewServer(mux)
	t.Setenv("PULSE_UPDATE_SERVER", f.server.URL)
	t.Cleanup(f.server.Close)
	return f
}

// defaultBrokerDockerBlock mirrors the license server's docker block: a
// digest-pinned private image ref inside ready-to-run compose commands (the
// broker never emits mutable-tag commands; see pro_downloads_test.go in
// pulse-pro).
func defaultBrokerDockerBlock(version string) map[string]any {
	digest := "sha256:" + strings.Repeat("ab", 32)
	pinnedRef := "registry.pulserelay.pro/pulse/pulse-pro@" + digest
	return map[string]any{
		"registry": "registry.pulserelay.pro",
		// The live broker sends the image already pinned to the digest (the
		// download page prints it as the compose `image:` line), and the
		// digest again on its own in image_digest.
		"image":                pinnedRef,
		"tag":                  "v" + strings.TrimPrefix(version, "v"),
		"image_digest":         digest,
		"login_command":        "printf '%s' '<activation-key>' | docker login registry.pulserelay.pro -u 'lic_test' --password-stdin",
		"compose_pull_command": "PULSE_IMAGE='" + pinnedRef + "' docker compose pull",
		"compose_up_command":   "PULSE_IMAGE='" + pinnedRef + "' docker compose up -d",
	}
}

func (f *proBrokerFixture) credentialSource() func() (ProUpdateCredentials, bool) {
	return func() (ProUpdateCredentials, bool) {
		return ProUpdateCredentials{
			LicenseServerURL:    f.server.URL,
			InstallationToken:   "pit_live_test",
			InstanceFingerprint: "fp-test",
		}, true
	}
}

func setupProUpdateTest(t *testing.T, currentVersion string) {
	t.Helper()
	t.Setenv("PULSE_ALLOW_DOCKER_UPDATES", "true")
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	t.Setenv("PULSE_INSTALL_DIR", t.TempDir())

	oldBuildVersion := BuildVersion
	BuildVersion = currentVersion
	t.Cleanup(func() { BuildVersion = oldBuildVersion })

	edition.SetEdition(edition.Pro)
	t.Cleanup(func() { edition.SetEdition(edition.Community) })
}

// TestCheckForUpdatesProUsesBroker proves the Pro binary's update check reads
// the license server download broker for offers: the offered version is the
// broker's pinned private release and the download URL is the broker intent
// URL, not a public release asset.
func TestCheckForUpdatesProUsesBroker(t *testing.T) {
	setupProUpdateTest(t, "6.0.0")

	t.Run("offers the broker-pinned release", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.0.5", false)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		info, err := manager.CheckForUpdatesWithChannel(context.Background(), "stable")
		if err != nil {
			t.Fatalf("CheckForUpdatesWithChannel: %v", err)
		}
		if fixture.brokerCalls == 0 {
			t.Fatal("expected the update check to query the download broker")
		}
		if !info.Available {
			t.Fatalf("expected update 6.0.0 → 6.0.5 to be available, got %+v", info)
		}
		if info.LatestVersion != "6.0.5" {
			t.Fatalf("LatestVersion = %q, want 6.0.5", info.LatestVersion)
		}
		if !strings.Contains(info.DownloadURL, proDownloadBrokerPath) {
			t.Fatalf("DownloadURL %q must be the broker intent URL", info.DownloadURL)
		}
		if !strings.Contains(info.DownloadURL, "version=v6.0.5") {
			t.Fatalf("DownloadURL %q must carry the target version for the apply channel guard", info.DownloadURL)
		}
		// The API handler runs the shared channel guard on this URL before
		// readiness checks; it must be able to infer the version from it.
		target, err := ValidateApplyTargetVersion("stable", info.DownloadURL)
		if err != nil {
			t.Fatalf("ValidateApplyTargetVersion on the broker intent URL: %v", err)
		}
		if target != "v6.0.5" {
			t.Fatalf("inferred target version = %q, want v6.0.5", target)
		}
	})

	t.Run("stable channel leaves the broker channel parameter unset", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.0.5", false)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		if _, err := manager.CheckForUpdatesWithChannel(context.Background(), "stable"); err != nil {
			t.Fatalf("CheckForUpdatesWithChannel: %v", err)
		}
		if len(fixture.channelQueries) == 0 {
			t.Fatal("expected the update check to query the download broker")
		}
		// The stable default stays implicit so the request is byte-identical
		// for brokers that predate the dual-channel parameter.
		if got := fixture.channelQueries[len(fixture.channelQueries)-1]; got != "" {
			t.Fatalf("stable check sent channel=%q, want no channel parameter", got)
		}
	})

	t.Run("rc channel requests the broker rc slot", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.1.0-rc.1", true)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		if _, err := manager.CheckForUpdatesWithChannel(context.Background(), "rc"); err != nil {
			t.Fatalf("CheckForUpdatesWithChannel: %v", err)
		}
		if len(fixture.channelQueries) == 0 {
			t.Fatal("expected the update check to query the download broker")
		}
		if got := fixture.channelQueries[len(fixture.channelQueries)-1]; got != "rc" {
			t.Fatalf("rc check sent channel=%q, want rc", got)
		}
	})

	t.Run("stable channel skips a prerelease broker pin", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.1.0-rc.1", true)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		info, err := manager.CheckForUpdatesWithChannel(context.Background(), "stable")
		if err != nil {
			t.Fatalf("CheckForUpdatesWithChannel: %v", err)
		}
		if info.Available {
			t.Fatalf("stable channel must not offer prerelease %q, got %+v", "6.1.0-rc.1", info)
		}
		if !strings.Contains(info.Warning, "prerelease") {
			t.Fatalf("expected a prerelease-pin warning, got %q", info.Warning)
		}
	})

	t.Run("rc channel offers a prerelease broker pin", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.1.0-rc.1", true)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		info, err := manager.CheckForUpdatesWithChannel(context.Background(), "rc")
		if err != nil {
			t.Fatalf("CheckForUpdatesWithChannel: %v", err)
		}
		if !info.Available || !info.IsPrerelease {
			t.Fatalf("rc channel should offer prerelease 6.1.0-rc.1, got %+v", info)
		}
	})

	t.Run("without activation reports unavailable with guidance", func(t *testing.T) {
		manager := NewManager(&config.Config{DataPath: t.TempDir()})

		info, err := manager.CheckForUpdatesWithChannel(context.Background(), "stable")
		if err != nil {
			t.Fatalf("CheckForUpdatesWithChannel: %v", err)
		}
		if info.Available {
			t.Fatalf("unactivated Pro must not offer updates, got %+v", info)
		}
		if !strings.Contains(info.Warning, "activated license") {
			t.Fatalf("expected activation guidance in warning, got %q", info.Warning)
		}
	})
}

func TestProUpdatePreparation(t *testing.T) {
	for _, tc := range []struct {
		name, channel, current, ready string
		releases                      []ReleaseInfo
		publicStatus                  int
		want                          UpdateAvailability
		preparing                     string
		available                     bool
	}{
		{"preview delivery behind publication", "rc", "6.8.0-rc.1", "6.8.0-rc.1", []ReleaseInfo{{TagName: "v6.8.0-rc.2", Prerelease: true}}, 0, UpdatePreparing, "6.8.0-rc.2", false},
		{"stable ignores published preview", "stable", "6.7.0", "6.7.0", []ReleaseInfo{{TagName: "v6.8.0-rc.2", Prerelease: true}, {TagName: "v6.7.0"}}, 0, UpdateUpToDate, "", false},
		{"stable delivery behind publication", "stable", "6.7.0", "6.7.0", []ReleaseInfo{{TagName: "v6.8.0"}}, 0, UpdatePreparing, "6.8.0", false},
		{"delivery caught up", "rc", "6.8.0-rc.1", "6.8.0-rc.2", []ReleaseInfo{{TagName: "v6.8.0-rc.2", Prerelease: true}}, 0, UpdateAvailable, "", true},
		{"installed release is current", "rc", "6.8.0-rc.2", "6.8.0-rc.2", []ReleaseInfo{{TagName: "v6.8.0-rc.2", Prerelease: true}}, 0, UpdateUpToDate, "", false},
		{"retain an older installable offer", "rc", "6.8.0-beta.1", "6.8.0-rc.1", []ReleaseInfo{{TagName: "v6.8.0-rc.2", Prerelease: true}}, 0, UpdateAvailable, "6.8.0-rc.2", true},
		{"unreadable publication is not current", "rc", "6.8.0-rc.1", "6.8.0-rc.1", nil, http.StatusServiceUnavailable, UpdateUnavailable, "", false},
		{"private offer survives publication outage", "rc", "6.8.0-rc.1", "6.8.0-rc.2", nil, http.StatusServiceUnavailable, UpdateAvailable, "", true},
		{"major upgrade survives publication outage", "rc", "6.8.0-rc.1", "7.0.0-rc.1", nil, http.StatusServiceUnavailable, UpdateAvailable, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupProUpdateTest(t, tc.current)
			readyVer, err := ParseVersion(tc.ready)
			if err != nil {
				t.Fatal(err)
			}
			fixture := newProBrokerFixture(t, tc.ready, readyVer.IsPrerelease())
			fixture.publishedReleases = tc.releases
			fixture.publishedStatus = tc.publicStatus
			manager := NewManager(&config.Config{DataPath: t.TempDir(), UpdateChannel: tc.channel})
			manager.SetProUpdateCredentialSource(fixture.credentialSource())
			info, err := manager.CheckForUpdatesWithOptions(context.Background(), UpdateCheckOptions{Force: true})
			if err != nil {
				t.Fatal(err)
			}
			if info.Availability != tc.want || info.PreparingVersion != tc.preparing || info.Available != tc.available {
				t.Fatalf("update result = %+v, want %s preparing=%q available=%v", info, tc.want, tc.preparing, tc.available)
			}
			encoded, err := json.Marshal(info)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal(encoded, &wire); err != nil {
				t.Fatal(err)
			}
			if wire["availability"] != string(tc.want) {
				t.Fatalf("availability wire value = %v", wire["availability"])
			}
			if tc.preparing != "" && wire["preparingVersion"] != tc.preparing {
				t.Fatalf("preparingVersion wire value = %v", wire["preparingVersion"])
			}
			if fixture.publishedCalls == 0 || fixture.brokerCalls == 0 {
				t.Fatal("both release publication and private delivery must be checked")
			}
			if !tc.available && tc.preparing != "" && (info.DownloadURL != "" || info.DockerUpdate != nil) {
				t.Fatal("preparing release exposed an install action")
			}
			if tc.available && (!strings.Contains(info.DownloadURL, proDownloadBrokerPath) || !strings.Contains(info.DownloadURL, "version=v"+tc.ready)) {
				t.Fatalf("offer escaped the private broker: %s", info.DownloadURL)
			}
			if tc.publicStatus != 0 && tc.available {
				if !strings.Contains(info.Warning, "pre-release build") || !strings.Contains(info.Warning, "Could not confirm") {
					t.Fatalf("publication outage replaced the upgrade caution: %s", info.Warning)
				}
				if tc.ready == "7.0.0-rc.1" && !strings.Contains(info.Warning, "major version upgrade") {
					t.Fatalf("publication outage replaced the major upgrade caution: %s", info.Warning)
				}
			}
			if fixture.tarballCalls != 0 || fixture.sshsigCalls != 0 {
				t.Fatal("a check downloaded an artifact")
			}
			if tc.want == UpdatePreparing && manager.LastUpdateCheck().Outcome == UpdateCheckOutcomeUpToDate {
				t.Fatal("preparing delivery was recorded as up to date")
			}
		})
	}
}

// TestProDockerUpdateCommandsImageForms pins what the broker's image field may
// look like. The live broker sends it already digest-pinned; reading that as a
// bare image built "image@digest@digest", matched neither compose command, and
// dropped the commands, so Docker installs were told the download service
// could not be reached.
func TestProDockerUpdateCommandsImageForms(t *testing.T) {
	digest := "sha256:" + strings.Repeat("5e", 32)
	otherDigest := "sha256:" + strings.Repeat("ab", 32)
	base := "license.pulserelay.pro/pulse-pro"
	pinnedRef := base + "@" + digest
	manifest := func(image string) *proBrokerResponse {
		m := &proBrokerResponse{Docker: &proBrokerDocker{
			Registry:           "license.pulserelay.pro",
			Image:              image,
			Tag:                "6.10.0",
			ImageDigest:        digest,
			LoginCommand:       "docker login 'license.pulserelay.pro' --username 'pulse-pro'",
			ComposePullCommand: "PULSE_IMAGE='" + pinnedRef + "' docker compose pull",
			ComposeUpCommand:   "PULSE_IMAGE='" + pinnedRef + "' docker compose up -d",
		}}
		m.Release.Version = "6.10.0"
		return m
	}

	for _, tc := range []struct {
		name  string
		image string
	}{
		{"digest-pinned image, as the live broker sends it", pinnedRef},
		{"digest-pinned image with an upper-case digest", base + "@" + strings.ToUpper(digest[:7]) + digest[7:]},
		{"bare image", base},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmds := proDockerUpdateCommands(manifest(tc.image))
			if cmds == nil {
				t.Fatalf("expected Docker commands for image %q", tc.image)
			}
			if cmds.Image != base || cmds.ImageDigest != digest {
				t.Fatalf("got image=%q digest=%q, want the bare image %q and digest %q", cmds.Image, cmds.ImageDigest, base, digest)
			}
			if got := cmds.Image + "@" + cmds.ImageDigest; !strings.Contains(cmds.ComposePullCommand, got) || !strings.Contains(cmds.ComposeUpCommand, got) {
				t.Fatalf("compose commands must reference %q, got pull=%q up=%q", got, cmds.ComposePullCommand, cmds.ComposeUpCommand)
			}
		})
	}

	for _, tc := range []struct {
		name  string
		image string
	}{
		{"image pinned to a different digest", base + "@" + otherDigest},
		{"image pinned twice", pinnedRef + "@" + digest},
		{"digest with no image in front", "@" + digest},
	} {
		t.Run(tc.name+" is refused", func(t *testing.T) {
			if cmds := proDockerUpdateCommands(manifest(tc.image)); cmds != nil {
				t.Fatalf("expected no Docker commands for image %q, got %+v", tc.image, cmds)
			}
		})
	}
}

// TestCheckProUpdatesDockerCommands proves a Docker deployment of the Pro
// binary gets the broker's digest-pinned image commands on the update check
// (its only sane update path: the self-updater refuses to run in a container,
// and the community `docker pull rcourtman/pulse` guidance would silently
// downgrade the install to the community build).
func TestCheckProUpdatesDockerCommands(t *testing.T) {
	setupProUpdateTest(t, "6.0.0")

	dockerVersionInfo := func(version string) *VersionInfo {
		return &VersionInfo{Version: version, Build: "release", Runtime: "go", IsDocker: true, DeploymentType: "docker"}
	}

	t.Run("unsafe data mount withholds replacement even without a plan request", func(t *testing.T) {
		for _, version := range []string{"6.0.0", "6.0.5"} {
			t.Run(version, func(t *testing.T) {
				fixture := newProBrokerFixture(t, version, false)
				manager := NewManager(&config.Config{DataPath: t.TempDir()})
				manager.SetProUpdateCredentialSource(fixture.credentialSource())
				manager.ephemeralDataWarningFn = func() string { return "Move the data before replacing this container." }

				currentVer, err := ParseVersion("6.0.0")
				if err != nil {
					t.Fatal(err)
				}
				info, err := manager.checkProUpdates(context.Background(), "stable", dockerVersionInfo("6.0.0"), currentVer)
				if err != nil {
					t.Fatal(err)
				}
				if info.DockerUpdate != nil {
					t.Fatal("update check exposed Docker commands for a container holding the only data copy")
				}
				if info.Available != (version != "6.0.0") || info.LatestVersion != version {
					t.Fatal("the storage check changed release availability")
				}
				if info.Available && !strings.Contains(info.Warning, "Move the data") {
					t.Fatalf("missing storage warning: %q", info.Warning)
				}
			})
		}
	})

	t.Run("docker deployment gets digest-pinned commands", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.0.5", false)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		currentVer, err := ParseVersion("6.0.0")
		if err != nil {
			t.Fatalf("ParseVersion: %v", err)
		}
		info, err := manager.checkProUpdates(context.Background(), "stable", dockerVersionInfo("6.0.0"), currentVer)
		if err != nil {
			t.Fatalf("checkProUpdates: %v", err)
		}
		if !info.Available {
			t.Fatalf("expected update to be available, got %+v", info)
		}
		cmds := info.DockerUpdate
		if cmds == nil {
			t.Fatal("expected DockerUpdate commands for a Pro docker deployment")
		}
		if cmds.Version != "v6.0.5" {
			t.Fatalf("DockerUpdate.Version = %q, want v6.0.5", cmds.Version)
		}
		pinnedRef := cmds.Image + "@" + cmds.ImageDigest
		if !strings.Contains(cmds.ComposePullCommand, pinnedRef) || !strings.Contains(cmds.ComposeUpCommand, pinnedRef) {
			t.Fatalf("compose commands must reference the digest-pinned image %q, got pull=%q up=%q", pinnedRef, cmds.ComposePullCommand, cmds.ComposeUpCommand)
		}
		if strings.Contains(cmds.ComposePullCommand, "rcourtman/pulse") {
			t.Fatalf("Pro docker commands must never reference the community image, got %q", cmds.ComposePullCommand)
		}
		// The frontend consumes this via /api/updates/check; pin the wire key.
		encoded, err := json.Marshal(info)
		if err != nil {
			t.Fatalf("marshal UpdateInfo: %v", err)
		}
		if !strings.Contains(string(encoded), `"dockerUpdate"`) {
			t.Fatalf("UpdateInfo JSON must carry dockerUpdate, got %s", encoded)
		}
	})

	t.Run("commands attach even when already up to date", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.0.0", false)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		currentVer, err := ParseVersion("6.0.0")
		if err != nil {
			t.Fatalf("ParseVersion: %v", err)
		}
		info, err := manager.checkProUpdates(context.Background(), "stable", dockerVersionInfo("6.0.0"), currentVer)
		if err != nil {
			t.Fatalf("checkProUpdates: %v", err)
		}
		if info.Available {
			t.Fatalf("expected no update at the same version, got %+v", info)
		}
		if info.DockerUpdate == nil {
			t.Fatal("expected DockerUpdate commands to ride along even when up to date")
		}
	})

	t.Run("non-docker deployment gets no docker commands", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.0.5", false)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		info, err := manager.CheckForUpdatesWithChannel(context.Background(), "stable")
		if err != nil {
			t.Fatalf("CheckForUpdatesWithChannel: %v", err)
		}
		if !info.Available {
			t.Fatalf("expected update to be available, got %+v", info)
		}
		if info.DockerUpdate != nil {
			t.Fatalf("non-docker deployments must not carry docker commands, got %+v", info.DockerUpdate)
		}
	})

	t.Run("stable channel prerelease pin withholds commands with the version", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.1.0-rc.1", true)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		currentVer, err := ParseVersion("6.0.0")
		if err != nil {
			t.Fatalf("ParseVersion: %v", err)
		}
		info, err := manager.checkProUpdates(context.Background(), "stable", dockerVersionInfo("6.0.0"), currentVer)
		if err != nil {
			t.Fatalf("checkProUpdates: %v", err)
		}
		if info.Available || info.DockerUpdate != nil {
			t.Fatalf("stable channel must withhold prerelease docker commands, got %+v", info)
		}
	})

	t.Run("fails closed on a mutable-tag broker block", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.0.5", false)
		fixture.dockerBlock = map[string]any{
			"registry":             "registry.pulserelay.pro",
			"image":                "registry.pulserelay.pro/pulse/pulse-pro",
			"tag":                  "v6.0.5",
			"compose_pull_command": "PULSE_IMAGE='registry.pulserelay.pro/pulse/pulse-pro:v6.0.5' docker compose pull",
			"compose_up_command":   "PULSE_IMAGE='registry.pulserelay.pro/pulse/pulse-pro:v6.0.5' docker compose up -d",
		}
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		currentVer, err := ParseVersion("6.0.0")
		if err != nil {
			t.Fatalf("ParseVersion: %v", err)
		}
		info, err := manager.checkProUpdates(context.Background(), "stable", dockerVersionInfo("6.0.0"), currentVer)
		if err != nil {
			t.Fatalf("checkProUpdates: %v", err)
		}
		if info.DockerUpdate != nil {
			t.Fatalf("a broker block without a digest-pinned ref must be dropped, got %+v", info.DockerUpdate)
		}
	})
}

// TestApplyUpdateProDownloadsFromBroker proves the Pro apply path resolves
// fresh signed URLs from the broker, downloads the private archive, verifies
// its .sshsig against the pinned key path and its sha256 against the manifest,
// and never fetches a public community asset. The dummy tarball deliberately
// contains no pulse binary, so a "pulse binary not found" failure at the apply
// stage is the proof that every Pro-specific stage before it succeeded.
func TestApplyUpdateProDownloadsFromBroker(t *testing.T) {
	setupProUpdateTest(t, "6.0.0")

	origVerify := verifyReleaseSignatureFunc
	verifyReleaseSignatureFunc = func(ctx context.Context, targetPath, signaturePath string) error {
		return nil
	}
	t.Cleanup(func() { verifyReleaseSignatureFunc = origVerify })

	t.Run("full flow through verification and extraction", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.0.5", false)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		applyURL, err := proUpdateApplyURL(fixture.server.URL, "6.0.5")
		if err != nil {
			t.Fatalf("proUpdateApplyURL: %v", err)
		}

		err = manager.ApplyUpdate(context.Background(), ApplyUpdateRequest{DownloadURL: applyURL, Channel: "stable"})
		if err == nil {
			t.Fatal("expected apply to fail at the pre-install validation stage (dummy tarball has no pulse binary)")
		}
		if !strings.Contains(err.Error(), "pulse binary not found") {
			t.Fatalf("expected failure at the validation stage after all Pro verification stages passed, got: %v", err)
		}
		if fixture.brokerCalls == 0 {
			t.Fatal("apply must re-resolve signed URLs from the broker")
		}
		if fixture.tarballCalls != 1 {
			t.Fatalf("expected exactly one artifact download, got %d", fixture.tarballCalls)
		}
		if fixture.sshsigCalls != 1 {
			t.Fatalf("expected exactly one signature download, got %d", fixture.sshsigCalls)
		}
	})

	t.Run("corrupt pulse binary fails the pre-install self-test", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.0.5", false)
		fixture.tarball = buildTarballWithPulseBinary(t, []byte{0x00, 0x01, 0x02, 0x03})
		digest := sha256.Sum256(fixture.tarball)
		fixture.sha256Hex = hex.EncodeToString(digest[:])
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		applyURL, err := proUpdateApplyURL(fixture.server.URL, "6.0.5")
		if err != nil {
			t.Fatalf("proUpdateApplyURL: %v", err)
		}

		err = manager.ApplyUpdate(context.Background(), ApplyUpdateRequest{DownloadURL: applyURL, Channel: "stable"})
		if err == nil || !strings.Contains(err.Error(), "self-test") {
			t.Fatalf("expected the pre-install self-test to reject the corrupt binary, got: %v", err)
		}
	})

	t.Run("manifest hash mismatch fails closed", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.0.5", false)
		fixture.sha256Hex = strings.Repeat("0", 64)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		applyURL, err := proUpdateApplyURL(fixture.server.URL, "6.0.5")
		if err != nil {
			t.Fatalf("proUpdateApplyURL: %v", err)
		}

		err = manager.ApplyUpdate(context.Background(), ApplyUpdateRequest{DownloadURL: applyURL, Channel: "stable"})
		if err == nil || !strings.Contains(err.Error(), "checksum verification failed") {
			t.Fatalf("expected checksum failure, got: %v", err)
		}
	})

	t.Run("missing signature URL fails closed", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.0.5", false)
		fixture.omitSSHSig = true
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		applyURL, err := proUpdateApplyURL(fixture.server.URL, "6.0.5")
		if err != nil {
			t.Fatalf("proUpdateApplyURL: %v", err)
		}

		err = manager.ApplyUpdate(context.Background(), ApplyUpdateRequest{DownloadURL: applyURL, Channel: "stable"})
		if err == nil || !strings.Contains(err.Error(), ".sshsig") {
			t.Fatalf("expected missing-signature refusal, got: %v", err)
		}
	})

	t.Run("stable channel refuses a prerelease broker pin at apply time", func(t *testing.T) {
		fixture := newProBrokerFixture(t, "6.1.0-rc.1", true)
		manager := NewManager(&config.Config{DataPath: t.TempDir()})
		manager.SetProUpdateCredentialSource(fixture.credentialSource())

		applyURL, err := proUpdateApplyURL(fixture.server.URL, "6.1.0-rc.1")
		if err != nil {
			t.Fatalf("proUpdateApplyURL: %v", err)
		}

		err = manager.ApplyUpdate(context.Background(), ApplyUpdateRequest{DownloadURL: applyURL, Channel: "stable"})
		if err == nil || !strings.Contains(err.Error(), "stable channel cannot install prerelease builds") {
			t.Fatalf("expected the stable-channel guard, got: %v", err)
		}
	})
}

// Every failed attempt used to leave a backup of the unchanged version, so a
// few nights of them deleted the backups of earlier versions.
func TestApplyUpdateThatCannotInstallKeepsEarlierBackups(t *testing.T) {
	setupProUpdateTest(t, "6.0.0")
	origVerify := verifyReleaseSignatureFunc
	verifyReleaseSignatureFunc = func(context.Context, string, string) error { return nil }
	t.Cleanup(func() { verifyReleaseSignatureFunc = origVerify })

	fixture := newProBrokerFixture(t, "6.0.5", false)
	fixture.tarball = buildTarballWithPulseBinary(t, []byte("#!/bin/sh\necho 'Pulse Pro v6.0.5'\n"), agentScripts[:2]...)
	digest := sha256.Sum256(fixture.tarball)
	fixture.sha256Hex = hex.EncodeToString(digest[:])
	applyURL, err := proUpdateApplyURL(fixture.server.URL, "6.0.5")
	if err != nil {
		t.Fatal(err)
	}

	// The first script is replaced. A directory in place of the second one's
	// staged copy then fails the update.
	server := filepath.Join(t.TempDir(), "pulse")
	writeTestFile(t, server, "installed server")
	scripts := filepath.Join(os.Getenv("PULSE_INSTALL_DIR"), "scripts")
	writeTestFile(t, filepath.Join(scripts, agentScripts[0]), "installed script")
	writeTestFile(t, filepath.Join(scripts, agentScripts[0]+".sshsig"), "installed signature")
	writeTestFile(t, filepath.Join(scripts, agentScripts[1]+updateStagedFileSuffix, "keep"), "x")

	dataDir := os.Getenv("PULSE_DATA_DIR")
	var earlier []string
	for i := 0; i < maxRetainedUpdateBackups; i++ {
		backup := filepath.Join(dataDir, fmt.Sprintf("backup-2026010%d-030000", i+1))
		writeTestFile(t, filepath.Join(backup, "pulse"), "earlier server")
		stamp := time.Now().Add(time.Duration(i-10) * time.Hour)
		if err := os.Chtimes(backup, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		earlier = append(earlier, backup)
	}

	history, err := NewUpdateHistory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := NewManager(&config.Config{DataPath: t.TempDir()})
	t.Cleanup(manager.Close)
	manager.SetHistory(history)
	manager.SetProUpdateCredentialSource(fixture.credentialSource())
	manager.serverBinaryPathFn = func() (string, error) { return server, nil }

	err = manager.ApplyUpdate(context.Background(), ApplyUpdateRequest{DownloadURL: applyURL, Channel: "stable"})
	if err == nil || !strings.Contains(err.Error(), "failed to apply update") {
		t.Fatalf("expected the update to fail while installing, got: %v", err)
	}

	for file, want := range map[string]string{"": "installed script", ".sshsig": "installed signature"} {
		if got := readTestFile(t, filepath.Join(scripts, agentScripts[0]+file)); got != want {
			t.Errorf("script%s after the failed update = %q, want %q", file, got, want)
		}
	}
	for _, backup := range earlier {
		if _, err := os.Stat(backup); err != nil {
			t.Errorf("backup of an earlier version is gone: %v", err)
		}
	}
	if backups, err := manager.collectManagedUpdateBackups(); err != nil {
		t.Fatal(err)
	} else {
		for _, backup := range backups {
			if filepath.Dir(backup.Path) == dataDir && !slices.Contains(earlier, backup.Path) {
				t.Errorf("failed update left its backup %s", backup.Path)
			}
		}
	}
	entries := history.ListEntries(HistoryFilter{})
	if len(entries) != 1 || entries[0].Status != StatusFailed || entries[0].BackupPath != "" {
		t.Errorf("history = %+v, want one failed update without a backup", entries)
	}
}
