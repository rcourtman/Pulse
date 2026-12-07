#!/usr/bin/env bash
# Lint the Go packages a change touches and report only the issues that change
# introduced.
#
# This is the CI enforcement of the golangci-lint block in .husky/pre-commit.
# That block is a heavy check: it only runs where golangci-lint is installed,
# and `git config pulse.heavyHooks defer` skips it. The required `governance`
# job (Canonical Governance workflow) runs this script on every pull request,
# so a change cannot land with a new lint finding whichever way it was
# committed. Keep the two in step: same .golangci.yml, same package selection,
# same changed-lines rule (--new-from-rev).
#
# Usage:
#   scripts/lint-changed-go.sh --list <base-rev>   print what would be linted
#   scripts/lint-changed-go.sh <base-rev>          lint it
#
# <base-rev> is the revision the change is measured against. The working tree
# is compared with it, so in CI pass the first parent of the merge checkout.
#
# --list prints one line per Go module: the module root, a tab, then the
# package directories (relative to the repository root). It prints nothing
# when the change touches no Go package, and needs neither Go nor the linter.
#
# Exit status: 0 clean or nothing to lint, 1 lint findings, 2 usage or setup
# error, or a linter run that failed for any other reason.
set -euo pipefail

usage() {
    echo "Usage: scripts/lint-changed-go.sh [--list] <base-rev>" >&2
    exit 2
}

LIST_ONLY=false
if [ "${1:-}" = "--list" ]; then
    LIST_ONLY=true
    shift
fi
[ "$#" -eq 1 ] && [ -n "$1" ] || usage
BASE_REV="$1"

ROOT_DIR="$(git rev-parse --show-toplevel)"
cd "$ROOT_DIR"

if ! git rev-parse --verify --quiet "${BASE_REV}^{commit}" >/dev/null; then
    echo "lint-changed-go: base revision '${BASE_REV}' is not available in this checkout." >&2
    exit 2
fi

# Directories holding a Go file the change added or modified. Deleted files
# are left out: a removed package has nothing to lint, and a removal that
# breaks another package fails compilation, which CI checks separately.
# Go ignores testdata and directories starting with "_" or ".", and
# .golangci.yml excludes the gitignored tmp/ scratch tree, so skip those too.
changed_go_dirs() {
    local changed_file
    git diff --name-only --diff-filter=d "$BASE_REV" -- '*.go' |
        while IFS= read -r changed_file; do
            case "/${changed_file}" in
                */testdata/*|*/_*/*|*/.*/*|/tmp/*) continue ;;
            esac
            [ -f "$changed_file" ] || continue
            dirname "$changed_file"
        done | sort -u
}
CHANGED_GO_DIRS="$(changed_go_dirs)"

# A package in a nested Go module (its own go.mod, such as
# tests/integration/mock-github-server) must be linted from that module's root
# or the typecheck fails with "main module does not contain package". Group
# the changed directories by their nearest enclosing go.mod.
ROOT_PKGS=""
NESTED_MODULES=""
while IFS= read -r changed_dir; do
    [ -n "$changed_dir" ] || continue
    module_root="$changed_dir"
    while [ "$module_root" != "." ] && [ ! -f "$module_root/go.mod" ]; do
        module_root="$(dirname "$module_root")"
    done
    if [ "$module_root" = "." ]; then
        ROOT_PKGS="${ROOT_PKGS} ./${changed_dir}"
    else
        NESTED_MODULES="$(printf '%s\n%s' "$NESTED_MODULES" "$module_root")"
    fi
done <<EOF
$CHANGED_GO_DIRS
EOF
ROOT_PKGS="${ROOT_PKGS# }"
NESTED_MODULES="$(printf '%s\n' "$NESTED_MODULES" | sed '/^$/d' | sort -u)"

if [ "$LIST_ONLY" = true ]; then
    if [ -n "$ROOT_PKGS" ]; then
        printf '.\t%s\n' "$ROOT_PKGS"
    fi
    for nested_module in $NESTED_MODULES; do
        printf '%s\t./...\n' "$nested_module"
    done
    exit 0
fi

if [ -z "$ROOT_PKGS" ] && [ -z "$NESTED_MODULES" ]; then
    echo "lint-changed-go: no Go package changed since ${BASE_REV}; nothing to lint."
    exit 0
fi

if ! command -v golangci-lint >/dev/null 2>&1; then
    echo "lint-changed-go: golangci-lint is not on PATH." >&2
    exit 2
fi

# golangci-lint's typecheck reads export data written by the go command, and
# GOTOOLCHAIN=auto never downgrades. Pin the toolchain go.mod declares, the
# one release builds use, exactly as the commit hook does. Override with
# GOLANGCI_LINT_GOTOOLCHAIN.
LINT_GOTOOLCHAIN="${GOLANGCI_LINT_GOTOOLCHAIN:-$(awk '$1 == "toolchain" { tc = $2 } $1 == "go" && go == "" { go = "go" $2 } END { if (tc != "") print tc; else if (go != "") print go; else print "auto" }' go.mod)}"

LINT_ARGS=(run --timeout "${GOLANGCI_LINT_TIMEOUT:-12m}" "--new-from-rev=${BASE_REV}")
if [ -n "${GOLANGCI_LINT_CONCURRENCY:-}" ]; then
    LINT_ARGS+=(--concurrency "$GOLANGCI_LINT_CONCURRENCY")
fi

status=0
if [ -n "$ROOT_PKGS" ]; then
    echo "lint-changed-go: linting lines changed since ${BASE_REV} in: ${ROOT_PKGS}"
    # shellcheck disable=SC2086 # ROOT_PKGS is a deliberate word list.
    GOTOOLCHAIN="$LINT_GOTOOLCHAIN" golangci-lint "${LINT_ARGS[@]}" $ROOT_PKGS || status=$?
fi
for nested_module in $NESTED_MODULES; do
    echo "lint-changed-go: linting lines changed since ${BASE_REV} in nested module ${nested_module}"
    (cd "$nested_module" && GOTOOLCHAIN="$LINT_GOTOOLCHAIN" golangci-lint "${LINT_ARGS[@]}" ./...) || status=$?
done

if [ "$status" -ne 0 ]; then
    echo "lint-changed-go: golangci-lint reported findings or failed (exit ${status})." >&2
    echo "Reproduce with: scripts/lint-changed-go.sh <base-rev> (golangci-lint v1 built with the go.mod toolchain)." >&2
    # Findings are exit 1. Anything else (a timeout, a typecheck crash) is
    # still a failure the change has to answer for, so never report success.
    [ "$status" -eq 1 ] && exit 1
    exit 2
fi
echo "lint-changed-go: no new findings."
