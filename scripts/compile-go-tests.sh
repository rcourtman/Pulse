#!/usr/bin/env bash
# Compile the same Linux race-test binaries as CI, without running package
# initialisers, TestMain, tests or examples. This is not a test verdict.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
selection="$(python3 "$ROOT_DIR/scripts/select-go-test-compile-packages.py" \
    --base "${PULSE_GO_COMPILE_BASE:-}" --head "${PULSE_GO_COMPILE_HEAD:-}")"
# An unavailable Git diff selects ./...; a broken selector must not turn the
# gate into a successful no-op. Paths are literal package arguments, not flags.
if [[ -z "$selection" ]]; then
    echo 'Go precompilation returned no package selection.' >&2
    exit 1
fi
mapfile -t packages <<< "$selection"
for package in "${packages[@]}"; do
    if [[ "$package" != . && "$package" != ./... && ! "$package" =~ ^\./[A-Za-z0-9][A-Za-z0-9_.-]*(/[A-Za-z0-9][A-Za-z0-9_.-]*)*$ ]]; then
        echo 'Go precompilation returned an invalid package selection.' >&2
        exit 1
    fi
done
# -exec replaces execution of each successfully linked binary. In contrast,
# -run '^$' alone still runs init and TestMain. Vet and real test execution
# remain in the existing required backend shards. Disable result caching so
# the output cannot be mistaken for a previously executed test result.
# Own actual compilation as well: an inherited GOFLAGS=-n otherwise reports
# success without checking even a broken package. Preserve the caller's module,
# compiler, tag and worker settings rather than replacing GOFLAGS wholesale.
if [[ "$selection" == ./... ]]; then
    # GitHub Actions restores the previous commit's GOCACHE with current
    # mtimes, defeating Go's 5-day trim sweep and causing backend-race-objects
    # to grow unboundedly across commits (~3 GB). On a full ./... compile in
    # CI, backdate existing shard entries before compiling so Go refreshes the
    # mtime of every -a/-d entry read or written for this commit, then prune
    # only untouched stale entries after all precompilations succeed. Never
    # touch a local developer's GOCACHE or narrow test-only compiles.
    prune_gocache=""
    prune_backdate_ts=""
    if [[ "${GITHUB_ACTIONS:-}" == "true" || "${PULSE_GO_COMPILE_PRUNE_CACHE:-}" == "1" ]]; then
        candidate_gocache="$(go env GOCACHE 2>/dev/null || true)"
        if [[ -n "$candidate_gocache" && "$candidate_gocache" != "off" && -d "$candidate_gocache" ]]; then
            prune_gocache="$candidate_gocache"
            prune_backdate_ts="$(python3 - "$prune_gocache" <<'PY'
import os, sys, time
root = sys.argv[1]
# Backdate by 48 hours: older than Go's 1-hour cache-hit mtime refresh
# threshold (so every entry read during precompilation is refreshed to now),
# yet well inside Go's 5-day TrimLimit (so go test's cache.Trim() on a >24h
# restored trim.txt cannot wipe cached non-race fixture objects before the
# later go build steps run).
old_ts = int(time.time()) - 48 * 3600
hex_chars = frozenset("0123456789abcdef")
with os.scandir(root) as dirs:
    for d in dirs:
        if len(d.name) == 2 and all(c in hex_chars for c in d.name) and d.is_dir(follow_symlinks=False):
            with os.scandir(d.path) as files:
                for f in files:
                    if f.is_file(follow_symlinks=False):
                        try:
                            os.utime(f.path, (old_ts, old_ts))
                        except FileNotFoundError:
                            pass
print(old_ts)
PY
)"
        fi
    fi
    echo 'Compiling all Go race-test binaries; no test binary will execute.'
    go test -race -vet=off -count=1 -exec /bin/true -n=false ./...
    # Warm the plain (non-race) build objects that scripts/installtests compiles
    # inside every backend rest-* shard via lifecycle_binary_fixture_test.go.
    # Only runs when the current module contains both entrypoints, keeping
    # synthetic test modules unaffected and never executing any compiled binary.
    if [[ -f ./cmd/pulse-agent/main.go && -f ./cmd/pulse-agent-runner/main.go ]]; then
        echo 'Precompiling lifecycle fixture binaries into the Go build cache (no execution).'
        fixture_out="$(mktemp -d)"
        trap 'rm -rf "$fixture_out"' EXIT
        go build -n=false -tags=pulse_lifecycle_fixture -o "$fixture_out/pulse-agent" ./cmd/pulse-agent
        go build -n=false -o "$fixture_out/pulse-agent-runner" ./cmd/pulse-agent-runner
        # Warm the CGO_ENABLED=0 -trimpath build objects that
        # cmd/pulse-agent/release_identity_test.go compiles inside backend rest-1.
        CGO_ENABLED=0 go build -n=false -trimpath -buildvcs=false -o "$fixture_out/pulse-agent-trimpath" ./cmd/pulse-agent
        rm -rf "$fixture_out"
        trap - EXIT
    fi
    # Warm the non-race test build objects that
    # internal/monitoring/pmg_polling_reads_test.go compiles inside backend rest-2.
    if [[ -f ./internal/monitoring/pmg_polling_reads_test.go ]]; then
        echo 'Precompiling non-race internal/monitoring test binary into the Go build cache (no execution).'
        go test -race=false -vet=off -count=1 -exec /bin/true -n=false ./internal/monitoring
    fi
    if [[ -n "$prune_gocache" && -n "$prune_backdate_ts" ]]; then
        python3 - "$prune_gocache" "$prune_backdate_ts" <<'PY'
import os, sys
root = sys.argv[1]
cutoff = int(sys.argv[2]) + 3600
hex_chars = frozenset("0123456789abcdef")
pruned = pruned_bytes = kept = kept_bytes = 0
with os.scandir(root) as dirs:
    for d in dirs:
        if len(d.name) == 2 and all(c in hex_chars for c in d.name) and d.is_dir(follow_symlinks=False):
            with os.scandir(d.path) as files:
                for f in files:
                    if not f.is_file(follow_symlinks=False):
                        continue
                    try:
                        st = f.stat(follow_symlinks=False)
                    except FileNotFoundError:
                        continue
                    if st.st_mtime <= cutoff:
                        try:
                            os.unlink(f.path)
                            pruned += 1
                            pruned_bytes += st.st_size
                        except FileNotFoundError:
                            pass
                    else:
                        kept += 1
                        kept_bytes += st.st_size
print(
    f"Pruned {pruned} stale Go build cache files ({pruned_bytes / (1024 * 1024):.1f} MiB); "
    f"retained {kept} active files ({kept_bytes / (1024 * 1024):.1f} MiB)."
)
PY
    fi
else
    printf 'Compiling %s changed-test package(s) and their imports; no test binary will execute.\n' "${#packages[@]}"
    printf '  %s\n' "${packages[@]}"
    go test -race -vet=off -count=1 -exec /bin/true -n=false "${packages[@]}"
fi
echo 'Selected Go race-test binaries compiled; runtime tests remain required.'
