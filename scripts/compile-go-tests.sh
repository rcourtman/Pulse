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
else
    printf 'Compiling %s changed-test package(s) and their imports; no test binary will execute.\n' "${#packages[@]}"
    printf '  %s\n' "${packages[@]}"
    go test -race -vet=off -count=1 -exec /bin/true -n=false "${packages[@]}"
fi
echo 'Selected Go race-test binaries compiled; runtime tests remain required.'
