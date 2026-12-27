package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
	"github.com/rcourtman/pulse-go-rewrite/internal/updates"
	"github.com/rcourtman/pulse-go-rewrite/internal/updatesignature"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rs/zerolog/log"
)

const (
	canonicalUnifiedAgentReportPath = "/api/agents/agent/report"
	legacyUnifiedAgentReportPath    = "/api/agents/host/report"
	defaultInstallScriptReleaseRepo = "rcourtman/Pulse"
	checksumHeaderName              = "X-Checksum-Sha256"
	signatureHeaderName             = "X-Signature-Ed25519"
	sshSignatureHeaderName          = "X-Signature-SSHSIG"
)

func installScriptReleaseRepo() string {
	repo := strings.TrimSpace(os.Getenv("PULSE_GITHUB_REPO"))
	if repo == "" {
		return defaultInstallScriptReleaseRepo
	}
	return repo
}

func githubReleaseAssetURL(tag, assetName string) string {
	return fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", installScriptReleaseRepo(), strings.TrimSpace(tag), assetName)
}

// Agent downloads belong to the installation that supplied the running
// server. Only source builds and container layouts need additional roots.
func (r *Router) agentBinaryPaths(filename string) []string {
	root, managed := utils.ResolveInstallDir()
	bin := strings.TrimSpace(os.Getenv("PULSE_BIN_DIR"))
	if bin == "" {
		bin = filepath.Join(root, "bin")
	}
	paths := []string{filepath.Join(bin, filename), filepath.Join(root, filename)}
	if !managed {
		paths = append(paths, filepath.Join("/app", filename), filepath.Join(r.projectRoot, "bin", filename))
	}
	return paths
}

func (r *Router) serveAgentInstaller(w http.ResponseWriter, req *http.Request, script, contentType string) {
	root, managed := utils.ResolveInstallDir()
	var fallback string
	if !managed {
		fallback = filepath.Join(r.projectRoot, "scripts", script)
	}
	handleDownloadInstallScriptCommon(w, req, r.serverVersion, filepath.Join(root, "scripts", script), fallback, script, contentType)
}

func (r *Router) handleDownloadUnifiedInstallScript(w http.ResponseWriter, req *http.Request) {
	r.serveAgentInstaller(w, req, "install.sh", "text/x-shellscript")
}

func (r *Router) handleDownloadUnifiedInstallScriptPS(w http.ResponseWriter, req *http.Request) {
	r.serveAgentInstaller(w, req, "install.ps1", "text/plain")
}

// handleDownloadInstallScriptCommon serves the locally bundled AGENT installer
// (install.sh / install.ps1). It deliberately has no GitHub fallback: the agent
// installer is a per-build artifact bundled into every release tarball and Docker
// image, NOT a release asset. The top-level GitHub install.sh asset is the SERVER
// installer, so proxying it here would hand the agent wizard a script that rejects
// --url/--token-file (issue #1470). If the local script is genuinely missing the
// install is broken; fail closed rather than serving a wrong-identity script.
func handleDownloadInstallScriptCommon(w http.ResponseWriter, req *http.Request, serverVersion, prodPath, fallbackPath, scriptName, contentType string) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")

	scriptPath := prodPath
	if _, err := os.Stat(scriptPath); os.IsNotExist(err) {
		scriptPath = fallbackPath
		if _, err := os.Stat(scriptPath); os.IsNotExist(err) {
			log.Error().Str("script", scriptName).Msg("Bundled install script not found; the Pulse install is incomplete")
			http.Error(w, "Install script unavailable: the bundled agent installer is missing from this Pulse install", http.StatusServiceUnavailable)
			return
		}
	}

	signature, sigErr := readReleaseAssetSignature(scriptPath)
	sshSignature, sshSigErr := readReleaseAssetSSHSignature(scriptPath)
	if sigErr == nil && !updatesignature.FileMatchesSidecar(scriptPath) {
		// The in-app updater in v6.11.0 and earlier replaced the script but left
		// the previous release's signatures beside it. An agent installer that
		// receives one refuses to finish, so send none.
		sigErr = fmt.Errorf("signature beside %s belongs to another version", scriptPath)
		signature, sshSignature = "", ""
	}
	if (sigErr != nil || sshSigErr != nil) && isPublishedReleaseAssetVersion(serverVersion) {
		// The local agent installer is present but its detached signatures are not
		// (e.g. an install from before the installer deployed the sidecars). Serve
		// the local AGENT installer anyway; do NOT proxy the GitHub install.sh
		// release asset, which is the SERVER installer (rejects the wizard's
		// --url/--token-file). The served /install.sh endpoint must only ever hand
		// out the agent installer. Nothing on the agent install path verifies these
		// headers (the wizard is `curl ... | bash`), so omitting them is safe; new
		// installs ship the sidecars and are served signed. See issue #1470.
		log.Warn().Err(errors.Join(sigErr, sshSigErr)).Str("path", scriptPath).Msg("Serving local install script without release signatures; sidecars not deployed")
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", "inline; filename=\""+scriptName+"\"")
	if signature != "" {
		w.Header().Set(signatureHeaderName, signature)
	}
	if sshSignature != "" {
		w.Header().Set(sshSignatureHeaderName, sshSignature)
	}
	http.ServeFile(w, req, scriptPath)
}

// normalizeUnifiedAgentArch normalizes architecture strings for the unified agent.
func normalizeUnifiedAgentArch(arch string) string {
	arch = strings.ToLower(strings.TrimSpace(arch))
	switch arch {
	case "linux-amd64", "amd64", "x86_64":
		return "linux-amd64"
	case "linux-arm64", "arm64", "aarch64":
		return "linux-arm64"
	case "linux-armv7", "armv7", "armv7l", "armhf":
		return "linux-armv7"
	case "linux-armv6", "armv6":
		return "linux-armv6"
	case "linux-386", "386", "i386", "i686":
		return "linux-386"
	case "darwin-amd64", "macos-amd64":
		return "darwin-amd64"
	case "darwin-arm64", "macos-arm64":
		return "darwin-arm64"
	case "freebsd-amd64":
		return "freebsd-amd64"
	case "freebsd-arm64":
		return "freebsd-arm64"
	case "windows-amd64":
		return "windows-amd64"
	case "windows-arm64":
		return "windows-arm64"
	case "windows-386":
		return "windows-386"
	default:
		return ""
	}
}

func unifiedAgentLocalBuildCommand(normalized string) string {
	goos, goarch, ok := strings.Cut(strings.TrimSpace(normalized), "-")
	if !ok || goos == "" || goarch == "" {
		goos = "linux"
		goarch = "amd64"
		normalized = "linux-amd64"
	}

	env := []string{"CGO_ENABLED=0", "GOOS=" + goos}
	switch goarch {
	case "armv7":
		env = append(env, "GOARCH=arm", "GOARM=7")
	case "armv6":
		env = append(env, "GOARCH=arm", "GOARM=6")
	default:
		env = append(env, "GOARCH="+goarch)
	}

	return fmt.Sprintf("%s go build -ldflags=\"$(./scripts/release_ldflags.sh agent --version \"$(cat VERSION)\")\" -trimpath -o bin/%s ./cmd/pulse-agent", strings.Join(env, " "), unifiedAgentLocalFilename(normalized))
}

func unifiedAgentLocalFilename(normalized string) string {
	filename := "pulse-agent-" + normalized
	if strings.HasPrefix(normalized, "windows-") {
		return filename + ".exe"
	}
	return filename
}

func normalizeAgentHelperArch(arch string) string {
	normalized := normalizeUnifiedAgentArch(arch)
	if !strings.HasPrefix(normalized, "linux-") {
		return ""
	}
	return normalized
}

func agentHelperLocalBuildCommand(normalized string) string {
	goos, goarch, ok := strings.Cut(strings.TrimSpace(normalized), "-")
	if !ok || goos != "linux" || goarch == "" {
		goos = "linux"
		goarch = "amd64"
		normalized = "linux-amd64"
	}
	env := []string{"CGO_ENABLED=0", "GOOS=" + goos}
	switch goarch {
	case "armv7":
		env = append(env, "GOARCH=arm", "GOARM=7")
	case "armv6":
		env = append(env, "GOARCH=arm", "GOARM=6")
	default:
		env = append(env, "GOARCH="+goarch)
	}
	return fmt.Sprintf("%s go build -o bin/pulse-agent-helper-%s ./cmd/pulse-agent-helper", strings.Join(env, " "), normalized)
}

func agentRunnerLocalBuildCommand(normalized string) string {
	goos, goarch, ok := strings.Cut(strings.TrimSpace(normalized), "-")
	if !ok || goos != "linux" || goarch == "" {
		goos = "linux"
		goarch = "amd64"
		normalized = "linux-amd64"
	}
	env := []string{"CGO_ENABLED=0", "GOOS=" + goos}
	switch goarch {
	case "armv7":
		env = append(env, "GOARCH=arm", "GOARM=7")
	case "armv6":
		env = append(env, "GOARCH=arm", "GOARM=6")
	default:
		env = append(env, "GOARCH="+goarch)
	}
	return fmt.Sprintf("%s go build -o bin/pulse-agent-runner-%s ./cmd/pulse-agent-runner", strings.Join(env, " "), normalized)
}

// handleDownloadUnifiedAgent serves the pulse-agent binary
func (r *Router) handleDownloadUnifiedAgent(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Prevent caching - always serve the latest version
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")

	archParam := strings.TrimSpace(req.URL.Query().Get("arch"))

	// Validate architecture if provided
	if archParam != "" && normalizeUnifiedAgentArch(archParam) == "" {
		http.Error(w, "Invalid architecture specified", http.StatusBadRequest)
		return
	}

	// A request for an architecture must never use a generic binary.
	normalized := normalizeUnifiedAgentArch(archParam)
	filename := "pulse-agent"
	if normalized != "" {
		filename = unifiedAgentLocalFilename(normalized)
	}
	searchPaths := r.agentBinaryPaths(filename)

	expectedAgentVersion := expectedAgentBinaryVersion(r.resolveAgentBinaryVersionSource())
	invalidCandidates := make([]string, 0, len(searchPaths))

	for _, candidate := range searchPaths {
		if candidate == "" {
			continue
		}

		file, info, checksum, err := r.openValidatedUnifiedAgent(candidate, expectedAgentVersion, normalized)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			log.Warn().Err(err).Str("path", candidate).Msg("Skipping incompatible local unified agent binary")
			invalidCandidates = append(invalidCandidates, fmt.Sprintf("%s (%v)", candidate, err))
			continue
		}

		signature, sigErr := readReleaseAssetSignature(candidate)
		sshSignature, sshSigErr := readReleaseAssetSSHSignature(candidate)
		if (sigErr != nil || sshSigErr != nil) && isPublishedReleaseAssetVersion(r.serverVersion) {
			log.Warn().Err(errors.Join(sigErr, sshSigErr)).Str("path", candidate).Msg("Skipping unsigned local unified agent binary")
			invalidCandidates = append(invalidCandidates, fmt.Sprintf("%s (%v)", candidate, errors.Join(sigErr, sshSigErr)))
			_ = file.Close()
			continue
		}

		defer func() { _ = file.Close() }()
		w.Header().Set(checksumHeaderName, checksum)
		if signature != "" {
			w.Header().Set(signatureHeaderName, signature)
		}
		if sshSignature != "" {
			w.Header().Set(sshSignatureHeaderName, sshSignature)
		}
		http.ServeContent(w, req, filepath.Base(candidate), info.ModTime(), file)
		return
	}

	if len(invalidCandidates) > 0 {
		log.Warn().Strs("paths", invalidCandidates).Msg("Ignoring stale local unified agent binaries")
	}

	// Fallback: proxy from GitHub releases for the binary
	// This handles LXC/barebone installations that don't have agent binaries locally.
	// We proxy instead of redirecting because agents require the X-Checksum-Sha256 header,
	// which GitHub doesn't provide.
	if normalized != "" {
		// Outside published release builds, never fall through to GitHub releases —
		// that would silently fetch the wrong channel. Return a clear 404 with build
		// instructions instead.
		if !isPublishedReleaseAssetVersion(r.serverVersion) {
			reason := fmt.Sprintf("Agent binary not found for %q in dev mode.", normalized)
			if len(invalidCandidates) > 0 {
				reason = fmt.Sprintf("Local agent binary for %q is stale or incompatible in dev mode:\n  %s",
					normalized,
					strings.Join(invalidCandidates, "\n  "),
				)
			}
			http.Error(w, reason+"\nBuild with:\n  "+unifiedAgentLocalBuildCommand(normalized), http.StatusNotFound)
			return
		}
		r.proxyAgentBinaryFromGitHub(w, req, normalized)
		return
	}

	// No architecture specified and no local binary - can't redirect without knowing arch
	if len(invalidCandidates) > 0 {
		http.Error(w, "Local agent binary is stale or incompatible. Specify ?arch=linux-amd64 (or your architecture) after rebuilding the local agent artifact.", http.StatusNotFound)
		return
	}
	http.Error(w, "Agent binary not found. Specify ?arch=linux-amd64 (or your architecture)", http.StatusNotFound)
}

// handleDownloadAgentHelper serves the separately signed Linux privilege
// helper. The helper is never substituted with the networked collector binary
// and unsupported operating systems fail closed.
func (r *Router) handleDownloadAgentHelper(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")

	archParam := strings.TrimSpace(req.URL.Query().Get("arch"))
	normalized := normalizeAgentHelperArch(archParam)
	if normalized == "" {
		http.Error(w, "A supported Linux architecture is required", http.StatusBadRequest)
		return
	}

	binaryName := "pulse-agent-helper-" + normalized
	searchPaths := r.agentBinaryPaths(binaryName)
	for _, candidate := range searchPaths {
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		checksum, err := r.cachedSHA256(candidate, info)
		if err != nil {
			continue
		}
		signature, sigErr := readReleaseAssetSignature(candidate)
		sshSignature, sshSigErr := readReleaseAssetSSHSignature(candidate)
		if (sigErr != nil || sshSigErr != nil) && isPublishedReleaseAssetVersion(r.serverVersion) {
			continue
		}
		if r.agentCompanionIsStale(candidate, normalized) {
			log.Warn().Str("path", candidate).Msg("Skipping local agent companion left by another release")
			continue
		}
		file, err := os.Open(candidate)
		if err != nil {
			continue
		}
		defer file.Close()
		w.Header().Set(checksumHeaderName, checksum)
		if signature != "" {
			w.Header().Set(signatureHeaderName, signature)
		}
		if sshSignature != "" {
			w.Header().Set(sshSignatureHeaderName, sshSignature)
		}
		http.ServeContent(w, req, binaryName, info.ModTime(), file)
		return
	}

	if !isPublishedReleaseAssetVersion(r.serverVersion) {
		http.Error(w, "Agent helper binary not found for "+normalized+" in dev mode.\nBuild with:\n  "+agentHelperLocalBuildCommand(normalized), http.StatusNotFound)
		return
	}
	r.proxyAgentHelperFromGitHub(w, req, normalized)
}

// agentCompanionIsStale reports whether a helper or action runner was left
// behind by another release. Server updates replace only the files their
// archive carries, so companions for other platforms stay on disk with valid
// signatures. They embed no release identity, but always arrive with the agent
// for the same platform, so that agent's version decides.
func (r *Router) agentCompanionIsStale(companionPath, target string) bool {
	if !isPublishedReleaseAssetVersion(r.serverVersion) {
		return false
	}
	agentPath := filepath.Join(filepath.Dir(companionPath), unifiedAgentLocalFilename(target))
	expectedVersion := expectedAgentBinaryVersion(r.resolveAgentBinaryVersionSource())
	file, _, _, err := r.openValidatedUnifiedAgent(agentPath, expectedVersion, target)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	_ = file.Close()
	return false
}

func (r *Router) proxyAgentHelperFromGitHub(w http.ResponseWriter, req *http.Request, normalized string) {
	assetName := "pulse-agent-helper-" + normalized
	assetURL, err := r.releaseAssetURL(assetName)
	if err != nil {
		http.Error(w, "Agent helper binary unavailable for current server build", http.StatusServiceUnavailable)
		return
	}
	client := r.installScriptClient
	if client == nil {
		client = &http.Client{Timeout: releaseAssetFetchTimeout}
	}
	if req.Method == http.MethodHead && r.serveReleaseAssetMetadata(w, req, client, assetURL) {
		return
	}
	fetchCtx, cancelFetch := context.WithTimeout(req.Context(), proxiedReleaseAssetSlotWait+releaseAssetFetchTimeout)
	defer cancelFetch()
	asset, release, err := r.proxiedReleaseAssets.acquire(req.Context(), assetURL, func() ([]byte, string, string, error) {
		response, err := client.Get(assetURL)
		if err != nil {
			return nil, "", "", &proxiedReleaseAssetError{http.StatusServiceUnavailable, "Failed to fetch agent helper binary"}
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, "", "", &proxiedReleaseAssetError{http.StatusNotFound, "Agent helper binary not found on GitHub"}
		}
		content, checksum, err := readBinaryWithChecksum(response.Body)
		if err != nil {
			return nil, "", "", &proxiedReleaseAssetError{http.StatusInternalServerError, "Failed to read agent helper binary"}
		}
		return content, checksum, "github-proxy", nil
	})
	if err != nil {
		r.writeProxiedReleaseAssetError(w, assetURL, err)
		return
	}
	defer release()
	signature, err := fetchReleaseAssetContent(fetchCtx, client, assetURL+".sig", 16*1024)
	if err != nil {
		r.writeReleaseAssetUnavailable(w, assetURL, http.StatusServiceUnavailable, "Failed to fetch agent helper binary signature")
		return
	}
	sshSignature, err := fetchReleaseAssetContent(fetchCtx, client, assetURL+".sshsig", 64*1024)
	if err != nil {
		r.writeReleaseAssetUnavailable(w, assetURL, http.StatusServiceUnavailable, "Failed to fetch agent helper binary SSH signature")
		return
	}
	serveProxiedAgentBinaryWithSignatures(
		w,
		asset.reader(),
		asset.checksum,
		strings.TrimSpace(string(signature)),
		encodeSSHSignatureForHeader(sshSignature),
		asset.servedFrom,
	)
}

// handleDownloadAgentRunner serves the separately signed Linux action runner.
// It is a distinct asset from both the monitoring collector and the local
// privilege helper so installer profiles cannot substitute one authority for
// another.
func (r *Router) handleDownloadAgentRunner(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")

	normalized := normalizeAgentHelperArch(strings.TrimSpace(req.URL.Query().Get("arch")))
	if normalized == "" {
		http.Error(w, "A supported Linux architecture is required", http.StatusBadRequest)
		return
	}
	binaryName := "pulse-agent-runner-" + normalized
	searchPaths := r.agentBinaryPaths(binaryName)
	for _, candidate := range searchPaths {
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		checksum, err := r.cachedSHA256(candidate, info)
		if err != nil {
			continue
		}
		signature, sigErr := readReleaseAssetSignature(candidate)
		sshSignature, sshSigErr := readReleaseAssetSSHSignature(candidate)
		if (sigErr != nil || sshSigErr != nil) && isPublishedReleaseAssetVersion(r.serverVersion) {
			continue
		}
		if r.agentCompanionIsStale(candidate, normalized) {
			log.Warn().Str("path", candidate).Msg("Skipping local agent companion left by another release")
			continue
		}
		file, err := os.Open(candidate)
		if err != nil {
			continue
		}
		defer file.Close()
		w.Header().Set(checksumHeaderName, checksum)
		if signature != "" {
			w.Header().Set(signatureHeaderName, signature)
		}
		if sshSignature != "" {
			w.Header().Set(sshSignatureHeaderName, sshSignature)
		}
		http.ServeContent(w, req, binaryName, info.ModTime(), file)
		return
	}
	if !isPublishedReleaseAssetVersion(r.serverVersion) {
		http.Error(w, "Agent runner binary not found for "+normalized+" in dev mode.\nBuild with:\n  "+agentRunnerLocalBuildCommand(normalized), http.StatusNotFound)
		return
	}
	r.proxyAgentRunnerFromGitHub(w, req, normalized)
}

func (r *Router) proxyAgentRunnerFromGitHub(w http.ResponseWriter, req *http.Request, normalized string) {
	assetName := "pulse-agent-runner-" + normalized
	assetURL, err := r.releaseAssetURL(assetName)
	if err != nil {
		http.Error(w, "Agent runner binary unavailable for current server build", http.StatusServiceUnavailable)
		return
	}
	client := r.installScriptClient
	if client == nil {
		client = &http.Client{Timeout: releaseAssetFetchTimeout}
	}
	if req.Method == http.MethodHead && r.serveReleaseAssetMetadata(w, req, client, assetURL) {
		return
	}
	fetchCtx, cancelFetch := context.WithTimeout(req.Context(), proxiedReleaseAssetSlotWait+releaseAssetFetchTimeout)
	defer cancelFetch()
	asset, release, err := r.proxiedReleaseAssets.acquire(req.Context(), assetURL, func() ([]byte, string, string, error) {
		response, err := client.Get(assetURL)
		if err != nil {
			return nil, "", "", &proxiedReleaseAssetError{http.StatusServiceUnavailable, "Failed to fetch agent runner binary"}
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, "", "", &proxiedReleaseAssetError{http.StatusNotFound, "Agent runner binary not found on GitHub"}
		}
		content, checksum, err := readBinaryWithChecksum(response.Body)
		if err != nil {
			return nil, "", "", &proxiedReleaseAssetError{http.StatusInternalServerError, "Failed to read agent runner binary"}
		}
		return content, checksum, "github-proxy", nil
	})
	if err != nil {
		r.writeProxiedReleaseAssetError(w, assetURL, err)
		return
	}
	defer release()
	signature, err := fetchReleaseAssetContent(fetchCtx, client, assetURL+".sig", 16*1024)
	if err != nil {
		r.writeReleaseAssetUnavailable(w, assetURL, http.StatusServiceUnavailable, "Failed to fetch agent runner binary signature")
		return
	}
	sshSignature, err := fetchReleaseAssetContent(fetchCtx, client, assetURL+".sshsig", 64*1024)
	if err != nil {
		r.writeReleaseAssetUnavailable(w, assetURL, http.StatusServiceUnavailable, "Failed to fetch agent runner binary SSH signature")
		return
	}
	serveProxiedAgentBinaryWithSignatures(w, asset.reader(), asset.checksum, strings.TrimSpace(string(signature)), encodeSSHSignatureForHeader(sshSignature), asset.servedFrom)
}

// validateUnifiedAgentBinary rejects a local agent binary that this server must
// not hand out. The endpoint checks catch a binary built against a superseded
// report contract; the version check catches one that is merely old.
//
// Staleness is not cosmetic. The installer generates its wrapper from this
// server's current template, so a binary predating a flag that template now
// passes fails to start and crash-loops under the watchdog. `bin/` is a
// gitignored build output that nothing refreshes on its own, so it goes stale
// silently. Refusing here turns that into a loud failure at the point of
// download: a dev server answers 404 with the build command, and a published
// release falls through to the GitHub proxy and fetches the correct version.
func validateUnifiedAgentBinary(path, expectedVersion, target string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	_, err = inspectUnifiedAgentBinary(file, info.Size(), expectedVersion, target)
	return err
}

// resolveAgentBinaryVersionSource picks the version this server should expect
// its agent binaries to carry.
//
// It deliberately prefers updates.GetCurrentVersion over the compiled-in
// serverVersion. A development server is exactly where agent binaries go stale,
// and there the compiled-in value is a placeholder ("dev", "dev-pro") that no
// version parser accepts, which would silently disable the freshness check on
// the only builds that need it. GetCurrentVersion resolves the VERSION file,
// the same source `make build-agents` stamps into the agent, so dev and release
// builds compare against one identity. IsDevelopment is intentionally not
// consulted: a dev build still knows which agent it expects.
func (r *Router) resolveAgentBinaryVersionSource() string {
	if versionInfo, err := updates.GetCurrentVersion(); err == nil && versionInfo != nil {
		if resolved := strings.TrimSpace(versionInfo.Version); resolved != "" {
			return resolved
		}
	}
	return r.serverVersion
}

// expectedAgentBinaryVersion uses the shared release identity normalizer.
// Unknown server versions omit version equality only; package, supported target
// and explicit release stamp checks still apply. Use make build-agents for dev.
func expectedAgentBinaryVersion(rawVersion string) string {
	version, err := agentidentity.Version(rawVersion)
	if err != nil {
		return ""
	}
	return version
}

func scanUnifiedAgentBinaryContract(r io.Reader) (hasCanonical bool, hasLegacy bool, err error) {
	canonical := []byte(canonicalUnifiedAgentReportPath)
	legacy := []byte(legacyUnifiedAgentReportPath)
	overlap := max(len(canonical), len(legacy)) - 1
	buf := make([]byte, 64*1024)
	var tail []byte
	for {
		n, readErr := r.Read(buf)
		window := append(tail, buf[:n]...)
		hasCanonical = hasCanonical || bytes.Contains(window, canonical)
		hasLegacy = hasLegacy || bytes.Contains(window, legacy)
		if len(window) > overlap {
			tail = append(tail[:0], window[len(window)-overlap:]...)
		} else {
			tail = window
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return false, false, readErr
		}
	}
	return hasCanonical, hasLegacy, nil
}

// proxyAgentBinaryFromGitHub downloads an agent binary from GitHub releases and serves
// it to the requesting agent with the X-Checksum-Sha256 header. This is used when the
// binary isn't available locally (e.g., LXC/bare-metal installations updated via web UI).
// We must proxy instead of redirecting because the agent requires the checksum header
// for security verification, and GitHub doesn't provide it.
func (r *Router) proxyAgentBinaryFromGitHub(w http.ResponseWriter, req *http.Request, normalized string) {
	expectedVersion := expectedAgentBinaryVersion(r.serverVersion)
	if expectedVersion == "" {
		http.Error(w, "Agent binary unavailable for invalid server release version", http.StatusServiceUnavailable)
		return
	}
	githubURL, err := r.agentBinaryReleaseAssetURL(normalized)
	if err != nil {
		log.Error().Err(err).Str("server_version", strings.TrimSpace(r.serverVersion)).Str("arch", normalized).Msg("Agent binary fallback unavailable for current server build")
		http.Error(w, "Agent binary unavailable for current server build", http.StatusServiceUnavailable)
		return
	}
	signatureURL := githubURL + ".sig"
	sshSignatureURL := githubURL + ".sshsig"

	log.Info().Str("arch", normalized).Str("url", githubURL).Msg("Local agent binary not found, proxying from GitHub releases")

	client := r.installScriptClient
	if client == nil {
		client = &http.Client{Timeout: releaseAssetFetchTimeout}
	}

	if req.Method == http.MethodHead && r.serveReleaseAssetMetadata(w, req, client, githubURL) {
		return
	}
	fetchCtx, cancelFetch := context.WithTimeout(req.Context(), proxiedReleaseAssetSlotWait+releaseAssetFetchTimeout)
	defer cancelFetch()
	asset, release, err := r.proxiedReleaseAssets.acquire(req.Context(), githubURL, func() ([]byte, string, string, error) {
		return r.fetchAgentBinaryFromGitHub(client, githubURL, normalized)
	})
	if err != nil {
		r.writeProxiedReleaseAssetError(w, githubURL, err)
		return
	}
	defer release()

	signature, sigErr := fetchReleaseAssetContent(fetchCtx, client, signatureURL, 16*1024)
	if sigErr != nil {
		log.Error().Err(sigErr).Str("url", signatureURL).Msg("Failed to fetch agent binary signature from GitHub")
		r.writeReleaseAssetUnavailable(w, githubURL, http.StatusServiceUnavailable, "Failed to fetch agent binary signature")
		return
	}
	sshSignature, sshSigErr := fetchReleaseAssetContent(fetchCtx, client, sshSignatureURL, 64*1024)
	if sshSigErr != nil {
		log.Error().Err(sshSigErr).Str("url", sshSignatureURL).Msg("Failed to fetch agent binary SSH signature from GitHub")
		r.writeReleaseAssetUnavailable(w, githubURL, http.StatusServiceUnavailable, "Failed to fetch agent binary SSH signature")
		return
	}
	if err := agentidentity.ValidateReader(asset.reader(), expectedVersion, normalized); err != nil {
		log.Error().Err(err).Str("asset_url", githubURL).Str("arch", normalized).Msg("Release agent executable identity mismatch")
		http.Error(w, "Release agent executable identity mismatch", http.StatusConflict)
		return
	}
	serveProxiedAgentBinaryWithSignatures(w, asset.reader(), asset.checksum, strings.TrimSpace(string(signature)), encodeSSHSignatureForHeader(sshSignature), asset.servedFrom)
}

// serveReleaseAssetMetadata answers a HEAD request for a release asset from its
// published checksum and signatures. Installers allow 10 to 30 seconds for this
// check, which is not enough to fetch the whole binary first on a slow link.
// It reports false when the release does not publish the asset that way, so the
// caller fetches the binary instead. A download still hashes the bytes it sends.
func (r *Router) serveReleaseAssetMetadata(w http.ResponseWriter, req *http.Request, client *http.Client, assetURL string) bool {
	// A firewall that drops packets keeps the connection waiting longer than the
	// installers do, and they would never learn why.
	ctx, cancel := context.WithTimeout(req.Context(), releaseAssetMetadataTimeout)
	defer cancel()
	var metadata [3][]byte
	for i, sidecar := range []struct {
		suffix string
		limit  int64
	}{{".sha256", 1024}, {".sig", 16 * 1024}, {".sshsig", 64 * 1024}} {
		content, err := fetchReleaseAssetContent(ctx, client, assetURL+sidecar.suffix, sidecar.limit)
		if err != nil {
			var connectionErr *url.Error
			if !errors.As(err, &connectionErr) && !errors.Is(err, context.DeadlineExceeded) {
				return false
			}
			log.Error().Err(err).Str("url", assetURL).Msg("Failed to reach release asset on GitHub")
			r.writeReleaseAssetUnavailable(w, assetURL, http.StatusServiceUnavailable, "Failed to fetch release asset")
			return true
		}
		metadata[i] = content
	}
	checksumLine, signature, sshSignature := metadata[0], metadata[1], metadata[2]
	fields := strings.Fields(string(checksumLine))
	if len(fields) != 2 || fields[1] != assetURL[strings.LastIndex(assetURL, "/")+1:] {
		return false
	}
	if digest, err := hex.DecodeString(fields[0]); err != nil || len(digest) != sha256.Size {
		return false
	}
	serveProxiedAgentBinaryWithSignatures(w, nil, strings.ToLower(fields[0]), string(signature), encodeSSHSignatureForHeader(sshSignature), "github-proxy")
	return true
}

// fetchAgentBinaryFromGitHub fetches the standalone agent release asset, or
// extracts it from the release archive when the standalone asset is absent.
func (r *Router) fetchAgentBinaryFromGitHub(client *http.Client, githubURL, normalized string) ([]byte, string, string, error) {
	resp, err := client.Get(githubURL)
	if err != nil {
		log.Error().Err(err).Str("url", githubURL).Msg("Failed to fetch agent binary from GitHub")
		return nil, "", "", &proxiedReleaseAssetError{http.StatusServiceUnavailable, "Failed to fetch agent binary"}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		content, checksum, readErr := readBinaryWithChecksum(resp.Body)
		if readErr != nil {
			log.Error().Err(readErr).Msg("Failed to read agent binary from GitHub")
			return nil, "", "", &proxiedReleaseAssetError{http.StatusInternalServerError, "Failed to read agent binary"}
		}
		return content, checksum, "github-proxy", nil
	}

	if resp.StatusCode != http.StatusNotFound {
		log.Error().Int("status", resp.StatusCode).Str("url", githubURL).Msg("GitHub returned non-200 status for agent binary")
		return nil, "", "", &proxiedReleaseAssetError{http.StatusNotFound, "Agent binary not found on GitHub"}
	}

	archiveContent, checksum, archiveErr := r.fetchAgentBinaryFromReleaseArchive(client, normalized)
	if archiveErr != nil {
		log.Error().Err(archiveErr).Str("arch", normalized).Msg("Failed archive fallback for agent binary")
		return nil, "", "", &proxiedReleaseAssetError{http.StatusNotFound, "Agent binary not found on GitHub"}
	}
	return archiveContent, checksum, "github-proxy-archive", nil
}

const (
	maxAgentBinarySize = 100 * 1024 * 1024

	// maxProxiedReleaseAssets is how many different release binaries the GitHub
	// proxy fallback holds in memory at once. Every request for the same asset
	// shares one copy, so this bounds the fallback's memory no matter how many
	// downloads are in flight. A fetched binary moves to a temporary file, so
	// clients that read slowly cannot keep other downloads waiting.
	maxProxiedReleaseAssets = 2

	// maxSpooledReleaseAssets is how many of them can be in temporary files at
	// once. Later ones are served from memory, and hold their place there.
	maxSpooledReleaseAssets = 6

	proxiedReleaseAssetRetryAfterSeconds = 30
)

var (
	// proxiedReleaseAssetSlotWait is how long a request for another asset waits
	// for one of those copies to leave memory before it is told to retry.
	proxiedReleaseAssetSlotWait = 30 * time.Second
	// proxiedReleaseAssetWriteTimeout matches the agent updater's download
	// timeout. The server runs without a write timeout for its streams, so
	// without a deadline of its own a client that never reads would keep the
	// shared copy indefinitely.
	proxiedReleaseAssetWriteTimeout = 5 * time.Minute
	// releaseAssetMetadataTimeout is how long GitHub may take to answer the
	// requests behind a HEAD. It stays below the 10 seconds install.ps1 waits.
	releaseAssetMetadataTimeout = 7 * time.Second
	// releaseAssetFetchTimeout is how long GitHub may take to send one binary.
	// Together with the wait for a slot it also limits the signatures fetched
	// afterwards. The sum stays below the 5 minutes installers allow, so they hear
	// that GitHub was the problem instead of giving up on Pulse.
	releaseAssetFetchTimeout = 4 * time.Minute
)

var errProxiedReleaseAssetsBusy = errors.New("too many release assets are being proxied")

// proxiedReleaseAssetError is a failed upstream fetch together with the
// response that every request sharing the fetch receives.
type proxiedReleaseAssetError struct {
	status  int
	message string
}

func (e *proxiedReleaseAssetError) Error() string { return e.message }

// agentUnavailableHeader tells installers and agents why a download failed.
// They check with HEAD first, which has no body, and turn the code into their
// own wording. scripts/install.sh, scripts/install.ps1 and internal/agentupdate
// read it.
const (
	agentUnavailableHeader      = "X-Pulse-Agent-Unavailable"
	agentUnavailableFetchFailed = "release-fetch-failed"
)

// writeReleaseAssetUnavailable reports that this server has no usable copy of a release
// binary and could not get it from GitHub, and how to add it by hand. That is a
// normal state for a server without access to GitHub: its own archive carries
// the agent for one platform only.
func (r *Router) writeReleaseAssetUnavailable(w http.ResponseWriter, assetURL string, status int, reason string) {
	assetName := assetURL[strings.LastIndex(assetURL, "/")+1:]
	archive := "the complete release archive"
	if tag, err := r.releaseAssetTag(); err == nil {
		archive = "pulse-" + tag + ".tar.gz"
	}
	log.Error().Str("asset", assetName).Str("reason", reason).
		Msg("This server has no usable copy of an agent file and could not get it from GitHub. Let the server reach github.com and release-assets.githubusercontent.com, or add the agents for every platform from " + archive + ". The steps are in UNIFIED_AGENT.md")
	w.Header().Set(agentUnavailableHeader, agentUnavailableFetchFailed)
	http.Error(w, reason+"\n"+
		"This Pulse server has no usable copy of "+assetName+" and could not get it from GitHub.\n"+
		"Let the server reach github.com and release-assets.githubusercontent.com, or add the agents for every platform from "+archive+".\n"+
		"Steps: "+shippedOtherPlatformAgentsDocPath+" on this Pulse server.", status)
}

func (r *Router) writeProxiedReleaseAssetError(w http.ResponseWriter, assetURL string, err error) {
	var assetErr *proxiedReleaseAssetError
	switch {
	case errors.As(err, &assetErr):
		r.writeReleaseAssetUnavailable(w, assetURL, assetErr.status, assetErr.message)
	case errors.Is(err, errProxiedReleaseAssetsBusy):
		w.Header().Set("Retry-After", strconv.Itoa(proxiedReleaseAssetRetryAfterSeconds))
		http.Error(w, "Release asset downloads are busy, retry shortly", http.StatusServiceUnavailable)
	default:
		http.Error(w, "Release asset download was interrupted", http.StatusServiceUnavailable)
	}
}

// proxiedReleaseAsset is one release binary fetched from GitHub and shared by
// the responses that are serving it.
type proxiedReleaseAsset struct {
	content    io.ReaderAt // the bytes in memory, or file
	size       int64
	file       *os.File
	checksum   string
	servedFrom string
	err        error

	ready    chan struct{} // closed once the fields above are set
	refs     int           // guarded by proxiedReleaseAssets.mu
	inMemory bool          // guarded by proxiedReleaseAssets.mu
}

func (a *proxiedReleaseAsset) reader() *io.SectionReader {
	return io.NewSectionReader(a.content, 0, a.size)
}

// proxiedReleaseAssets holds the release binaries currently being proxied from
// GitHub. A published release asset is immutable, so concurrent requests for
// one URL share a single fetch and a single copy, which is dropped when the
// last response using it ends. The zero value is ready to use.
type proxiedReleaseAssets struct {
	mu       sync.Mutex
	assets   map[string]*proxiedReleaseAsset
	inMemory int
	spooled  int
	freed    chan struct{} // closed when an asset leaves memory
	// spoolDir holds the temporary files. Empty means the system's own folder.
	spoolDir string
}

// acquire returns the shared copy of the asset at assetURL, calling fetch when
// no request is holding one. The caller must call release once its response
// has been written.
func (p *proxiedReleaseAssets) acquire(ctx context.Context, assetURL string, fetch func() (content []byte, checksum, servedFrom string, err error)) (*proxiedReleaseAsset, func(), error) {
	asset, shared, err := p.reserve(ctx, assetURL)
	if err != nil {
		return nil, nil, err
	}
	release := func() { p.release(assetURL, asset) }
	acquired := false
	defer func() {
		if !acquired {
			release()
		}
	}()

	if !shared {
		func() {
			defer close(asset.ready)
			asset.err = errors.New("release asset fetch did not complete")
			var content []byte
			content, asset.checksum, asset.servedFrom, asset.err = fetch()
			if asset.err != nil {
				return
			}
			asset.size = int64(len(content))
			if asset.file, err = p.spool(content); err != nil {
				log.Warn().Err(err).Str("url", assetURL).Msg("Could not store a release asset in a temporary file; serving it from memory")
				asset.content = bytes.NewReader(content)
				return
			}
			asset.content = asset.file
			p.leaveMemory(asset)
		}()
	}
	select {
	case <-asset.ready:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	if asset.err != nil {
		return nil, nil, asset.err
	}
	acquired = true
	return asset, release, nil
}

// reserve takes a reference to the asset at assetURL, adding it when fewer
// than maxProxiedReleaseAssets are in memory and otherwise waiting for room.
// shared reports whether another request is already responsible for fetching it.
func (p *proxiedReleaseAssets) reserve(ctx context.Context, assetURL string) (asset *proxiedReleaseAsset, shared bool, err error) {
	timeout := time.NewTimer(proxiedReleaseAssetSlotWait)
	defer timeout.Stop()
	for {
		p.mu.Lock()
		asset, shared = p.assets[assetURL]
		if !shared && p.inMemory < maxProxiedReleaseAssets {
			if p.assets == nil {
				p.assets = make(map[string]*proxiedReleaseAsset)
			}
			asset = &proxiedReleaseAsset{ready: make(chan struct{}), inMemory: true}
			p.assets[assetURL] = asset
			p.inMemory++
		}
		if asset != nil {
			asset.refs++
			p.mu.Unlock()
			return asset, shared, nil
		}
		if p.freed == nil {
			p.freed = make(chan struct{})
		}
		freed := p.freed
		p.mu.Unlock()

		select {
		case <-freed:
		case <-timeout.C:
			return nil, false, errProxiedReleaseAssetsBusy
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
}

func (p *proxiedReleaseAssets) release(assetURL string, asset *proxiedReleaseAsset) {
	p.mu.Lock()
	defer p.mu.Unlock()
	asset.refs--
	if asset.refs > 0 {
		return
	}
	delete(p.assets, assetURL)
	p.leaveMemoryLocked(asset)
	if asset.file != nil {
		closeSpooledReleaseAsset(asset.file)
		p.spooled--
	}
}

// spool moves content to a temporary file when there is room for one more.
func (p *proxiedReleaseAssets) spool(content []byte) (*os.File, error) {
	p.mu.Lock()
	full := p.spooled >= maxSpooledReleaseAssets
	if !full {
		p.spooled++
	}
	p.mu.Unlock()
	if full {
		return nil, errors.New("too many release assets are being downloaded")
	}
	file, err := spoolReleaseAsset(p.spoolDir, content)
	if err != nil {
		p.mu.Lock()
		p.spooled--
		p.mu.Unlock()
	}
	return file, err
}

func (p *proxiedReleaseAssets) leaveMemory(asset *proxiedReleaseAsset) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.leaveMemoryLocked(asset)
}

func (p *proxiedReleaseAssets) leaveMemoryLocked(asset *proxiedReleaseAsset) {
	if !asset.inMemory {
		return
	}
	asset.inMemory = false
	p.inMemory--
	if p.freed != nil {
		close(p.freed)
		p.freed = nil
	}
}

// spoolReleaseAsset stores content in a private file that has no name where the
// system allows that, so nothing is left behind if Pulse stops.
func spoolReleaseAsset(dir string, content []byte) (*os.File, error) {
	file, err := os.CreateTemp(dir, ".pulse-release-asset-*")
	if err != nil {
		return nil, err
	}
	_ = os.Remove(file.Name())
	if _, err := file.Write(content); err != nil {
		closeSpooledReleaseAsset(file)
		return nil, err
	}
	return file, nil
}

func closeSpooledReleaseAsset(file *os.File) {
	_ = file.Close()
	if runtime.GOOS == "windows" {
		// An open file keeps its name there.
		_ = os.Remove(file.Name())
	}
}

func readBinaryWithChecksum(body io.Reader) ([]byte, string, error) {
	limitedReader := io.LimitReader(body, maxAgentBinarySize+1)
	hasher := sha256.New()
	content, err := io.ReadAll(io.TeeReader(limitedReader, hasher))
	if err != nil {
		return nil, "", err
	}
	if int64(len(content)) > maxAgentBinarySize {
		return nil, "", fmt.Errorf("binary exceeds size limit")
	}
	return content, hex.EncodeToString(hasher.Sum(nil)), nil
}

// serveProxiedAgentBinaryWithSignatures sends content, or only the headers when
// it is nil.
func serveProxiedAgentBinaryWithSignatures(w http.ResponseWriter, content *io.SectionReader, checksum, signature, sshSignature, servedFrom string) {
	w.Header().Set(checksumHeaderName, checksum)
	if strings.TrimSpace(signature) != "" {
		w.Header().Set(signatureHeaderName, strings.TrimSpace(signature))
	}
	if strings.TrimSpace(sshSignature) != "" {
		w.Header().Set(sshSignatureHeaderName, strings.TrimSpace(sshSignature))
	}
	w.Header().Set("X-Served-From", servedFrom)
	w.Header().Set("Content-Type", "application/octet-stream")
	if content == nil {
		return
	}
	// A failed read must not look like a complete download.
	w.Header().Set("Content-Length", strconv.FormatInt(content.Size(), 10))
	// content is shared with every other response for this asset; bound how
	// long a slow or stalled client can keep it alive.
	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Now().Add(proxiedReleaseAssetWriteTimeout)); err == nil {
		defer func() { _ = controller.SetWriteDeadline(time.Time{}) }()
	}
	if _, err := io.Copy(w, content); err != nil {
		log.Debug().Err(err).Msg("Release asset download ended early")
	}
}

func (r *Router) fetchAgentBinaryFromReleaseArchive(client *http.Client, normalized string) ([]byte, string, error) {
	tag, err := r.releaseAssetTag()
	if err != nil {
		return nil, "", err
	}
	version := strings.TrimPrefix(tag, "v")

	archiveName := fmt.Sprintf("pulse-agent-v%s-%s.tar.gz", version, normalized)
	entryName := "pulse-agent-" + normalized
	isWindows := strings.HasPrefix(normalized, "windows-")
	if isWindows {
		archiveName = fmt.Sprintf("pulse-agent-v%s-%s.zip", version, normalized)
		entryName += ".exe"
	}

	archiveURL := githubReleaseAssetURL(tag, archiveName)
	resp, err := client.Get(archiveURL)
	if err != nil {
		return nil, "", fmt.Errorf("failed to fetch release archive: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("release archive returned status %d", resp.StatusCode)
	}

	archiveReader := io.LimitReader(resp.Body, maxAgentBinarySize+1)
	archiveBytes, err := io.ReadAll(archiveReader)
	if err != nil {
		return nil, "", fmt.Errorf("failed reading release archive: %w", err)
	}
	if int64(len(archiveBytes)) > maxAgentBinarySize {
		return nil, "", fmt.Errorf("release archive exceeded size limit")
	}

	var binary []byte
	if isWindows {
		binary, err = extractFromZip(archiveBytes, entryName)
	} else {
		binary, err = extractFromTarGz(archiveBytes, entryName)
	}
	if err != nil {
		return nil, "", err
	}
	if int64(len(binary)) > maxAgentBinarySize {
		return nil, "", fmt.Errorf("extracted binary exceeded size limit")
	}
	sum := sha256.Sum256(binary)
	return binary, hex.EncodeToString(sum[:]), nil
}

func isPublishedReleaseAssetVersion(rawVersion string) bool {
	rawVersion = strings.TrimSpace(rawVersion)
	if rawVersion == "" || strings.EqualFold(rawVersion, "dev") {
		return false
	}
	version, err := updates.ParseVersion(rawVersion)
	if err != nil {
		return false
	}
	return version.IsPublishedReleaseAssetVersion()
}

func readReleaseAssetSignature(path string) (string, error) {
	signaturePath := path + ".sig"
	data, err := os.ReadFile(signaturePath)
	if err != nil {
		return "", fmt.Errorf("read release signature %s: %w", signaturePath, err)
	}
	signature := strings.TrimSpace(string(data))
	if signature == "" {
		return "", fmt.Errorf("release signature %s is empty", signaturePath)
	}
	return signature, nil
}

func readReleaseAssetSSHSignature(path string) (string, error) {
	signaturePath := path + ".sshsig"
	data, err := os.ReadFile(signaturePath)
	if err != nil {
		return "", fmt.Errorf("read release ssh signature %s: %w", signaturePath, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "", fmt.Errorf("release ssh signature %s is empty", signaturePath)
	}
	return encodeSSHSignatureForHeader(data), nil
}

func encodeSSHSignatureForHeader(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

func fetchReleaseAssetContent(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("create release asset request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("release asset returned status %d", resp.StatusCode)
	}
	content, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > limit {
		return nil, fmt.Errorf("release asset exceeded size limit")
	}
	return content, nil
}

func extractFromTarGz(archive []byte, entryName string) ([]byte, error) {
	gzReader, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("failed to open tar.gz: %w", err)
	}
	defer gzReader.Close()

	tr := tar.NewReader(gzReader)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("failed reading tar entry: %w", err)
		}
		if filepath.Base(header.Name) != entryName {
			continue
		}
		content, err := io.ReadAll(io.LimitReader(tr, maxAgentBinarySize+1))
		if err != nil {
			return nil, fmt.Errorf("failed reading binary from tar.gz: %w", err)
		}
		if int64(len(content)) > maxAgentBinarySize {
			return nil, fmt.Errorf("binary from tar.gz exceeded size limit")
		}
		return content, nil
	}
	return nil, fmt.Errorf("binary %q not found in tar.gz", entryName)
}

func extractFromZip(archive []byte, entryName string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("failed to open zip: %w", err)
	}
	for _, file := range zr.File {
		if filepath.Base(file.Name) != entryName {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("failed opening binary in zip: %w", err)
		}
		content, readErr := io.ReadAll(io.LimitReader(rc, maxAgentBinarySize+1))
		rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("failed reading binary from zip: %w", readErr)
		}
		if int64(len(content)) > maxAgentBinarySize {
			return nil, fmt.Errorf("binary from zip exceeded size limit")
		}
		return content, nil
	}
	return nil, fmt.Errorf("binary %q not found in zip", entryName)
}

func (r *Router) releaseAssetTag() (string, error) {
	rawVersion := strings.TrimSpace(r.serverVersion)
	if rawVersion == "" {
		return "", fmt.Errorf("server version is unavailable")
	}
	if strings.EqualFold(rawVersion, "dev") {
		return "", fmt.Errorf("development builds must serve local assets")
	}

	version, err := updates.ParseVersion(rawVersion)
	if err != nil {
		return "", fmt.Errorf("server version %q is not a published release version", rawVersion)
	}
	if !version.IsPublishedReleaseAssetVersion() {
		return "", fmt.Errorf("server version %q is not a published release asset version", rawVersion)
	}

	return "v" + version.String(), nil
}

func (r *Router) releaseAssetURL(assetName string) (string, error) {
	tag, err := r.releaseAssetTag()
	if err != nil {
		return "", err
	}
	return githubReleaseAssetURL(tag, assetName), nil
}

func (r *Router) agentBinaryReleaseAssetURL(normalized string) (string, error) {
	binaryName := "pulse-agent-" + normalized
	if strings.HasPrefix(normalized, "windows-") {
		binaryName += ".exe"
	}
	return r.releaseAssetURL(binaryName)
}
