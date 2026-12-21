#!/usr/bin/env bash

# Resolve every exact-version public container tag to one digest per image and
# verify the GitHub build-provenance attestation for that digest. The two
# machine-readable output lines are intentionally stable so release workflows
# can carry the verified identities across the activation boundary.

set -euo pipefail

if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
    echo "Usage: $0 <tag> <source-sha> [owner/repo]" >&2
    exit 2
fi

TAG="$1"
SOURCE_SHA="$2"
REPOSITORY="${3:-${GITHUB_REPOSITORY:-rcourtman/Pulse}}"
OWNER="${REPOSITORY%%/*}"
VERSION="${TAG#v}"
SIGNER_WORKFLOW="github.com/${REPOSITORY}/.github/workflows/publish-docker.yml"

if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-((rc|alpha|beta)\.[0-9]+))?$ ]]; then
    echo "Invalid release tag: ${TAG}" >&2
    exit 1
fi
if [[ ! "$SOURCE_SHA" =~ ^[0-9a-f]{40}$ ]]; then
    echo "Invalid release source SHA: ${SOURCE_SHA}" >&2
    exit 1
fi
if [[ ! "$REPOSITORY" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]; then
    echo "Invalid GitHub repository: ${REPOSITORY}" >&2
    exit 1
fi

for command in docker gh jq; do
    if ! command -v "$command" >/dev/null 2>&1; then
        echo "${command} is required to verify release container images." >&2
        exit 1
    fi
done

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
"${SCRIPT_DIR}/require-safe-gh-attestation.sh"

# Registry and attestation reads are idempotent and cross the public internet, where a
# Docker Hub or GHCR 5xx is routine: one 502 during a blob copy failed the first beta's
# release. Retry a bounded number of times. A moved tag or an invalid attestation
# still fails closed. Explicit access refusals are not transient faults and must
# never trigger another attempt.
# This script's stdout is the step output, so each attempt's stdout is captured and only
# the successful attempt's is emitted; a half-printed failed attempt cannot leak into it.
# Registry scope. `release` (the default) checks both images on Docker Hub and
# GHCR, as the authenticated release workflows publish them. `public` checks
# only what customers can pull without credentials: the server image on both
# registries and the control-plane image on GHCR, which is where the provider
# MSP installer pulls it. The Docker Hub control-plane repository refuses
# anonymous reads, so an unauthenticated audit can never verify it.
CONTAINER_REGISTRY_SCOPE="${CONTAINER_REGISTRY_SCOPE:-release}"
case "$CONTAINER_REGISTRY_SCOPE" in
    release|public) ;;
    *)
        echo "CONTAINER_REGISTRY_SCOPE must be release or public." >&2
        exit 2
        ;;
esac

REGISTRY_ATTEMPTS="${VERIFY_REGISTRY_ATTEMPTS:-4}"
REGISTRY_WAIT_SECONDS="${VERIFY_REGISTRY_WAIT_SECONDS:-10}"
if [[ ! "$REGISTRY_ATTEMPTS" =~ ^[1-9][0-9]?$ || ! "$REGISTRY_WAIT_SECONDS" =~ ^[0-9]{1,3}$ ]]; then
    echo "VERIFY_REGISTRY_ATTEMPTS and VERIFY_REGISTRY_WAIT_SECONDS must be small whole numbers." >&2
    exit 2
fi

# Optional fixed-vocabulary diagnostics for the continuity workflow. Keep
# the existing stdout proof and exit status independent of these observations.
record_image_result() {
    if [ -n "${VERIFY_CONTAINER_RESULT_FILE:-}" ]; then
        printf '%s=%s\n' "$1" "$2" >> "$VERIFY_CONTAINER_RESULT_FILE" ||
            echo "Could not record container verification diagnostic." >&2
    fi
}

with_registry_retry() (
    local result_key="$1" reference="$2" unavailable="$3"
    shift 3
    local attempt=1
    local wait_seconds="$REGISTRY_WAIT_SECONDS"
    local output status error_file
    error_file="$(mktemp)" || return
    trap 'rm -- "$error_file"' EXIT

    while true; do
        if output="$("$@" 2>"$error_file")"; then
            cat "$error_file" >&2
            printf '%s\n' "$output"
            return 0
        else
            status=$?
        fi
        cat "$error_file" >&2

        if LC_ALL=C grep -Eiq \
            'pull access denied|requested access to the resource is denied|insufficient_scope|authorization failed|authentication required|unauthorized|forbidden|unexpected status[^[:cntrl:]]*(401|403)' \
            "$error_file"; then
            echo "registry access refused for ${reference}; not retrying." >&2
            record_image_result "$result_key" access_refused
            return "$status"
        fi

        if [ "$attempt" -ge "$REGISTRY_ATTEMPTS" ]; then
            echo "registry read failed after ${REGISTRY_ATTEMPTS} attempts: ${reference}" >&2
            record_image_result "$result_key" "$unavailable"
            return "$status"
        fi

        echo "registry read failed on attempt ${attempt}/${REGISTRY_ATTEMPTS}; retrying in ${wait_seconds}s: ${reference}" >&2
        sleep "$wait_seconds"
        attempt=$((attempt + 1))
        wait_seconds=$((wait_seconds * 2))
    done
)

resolve_digest() {
    local result_key="$1" reference="$2"
    local manifest digest status
    manifest="$(with_registry_retry "$result_key" "$reference" manifest_read_failed docker buildx imagetools inspect "$reference" --format '{{json .Manifest}}')" || return "$?"
    if digest="$(jq -er '.digest | select(type == "string" and test("^sha256:[0-9a-f]{64}$"))' <<<"$manifest")"; then
        printf '%s\n' "$digest"
    else
        status=$?
        record_image_result "$result_key" invalid_manifest_digest
        return "$status"
    fi
}

verify_image() {
    local image="$1"
    local output_name="$2"
    local result_key="$3"
    local include_docker_hub="$4"
    local ghcr_name="ghcr.io/${OWNER}/${image}"
    local -a names=()
    local name reference digest expected_digest="" subject

    if [ "$include_docker_hub" = yes ]; then
        names+=("docker.io/rcourtman/${image}")
    fi
    names+=("$ghcr_name")

    local -a observations=()
    for name in "${names[@]}"; do
        for reference in "${name}:${TAG}" "${name}:${VERSION}"; do
            digest="$(resolve_digest "$result_key" "$reference")"
            observations+=("${reference} = ${digest}")
            if [ -z "$expected_digest" ]; then
                expected_digest="$digest"
            elif [ "$digest" != "$expected_digest" ]; then
                expected_digest=mismatch
            fi
        done
    done

    if [ "$expected_digest" = mismatch ]; then
        echo "Exact-version ${image} tags do not resolve to one digest:" >&2
        printf '  %s\n' "${observations[@]}" >&2
        record_image_result "$result_key" exact_tags_disagree
        return 1
    fi

    for subject in "${names[@]}"; do
        with_registry_retry "$result_key" "oci://${subject}@${expected_digest}" attestation_failed gh attestation verify "oci://${subject}@${expected_digest}" \
            --repo "$REPOSITORY" \
            --bundle-from-oci \
            --signer-workflow "$SIGNER_WORKFLOW" \
            --signer-digest "$SOURCE_SHA" \
            --source-digest "$SOURCE_SHA" \
            --deny-self-hosted-runners \
            --predicate-type https://slsa.dev/provenance/v1 \
            >/dev/null
    done

    record_image_result "$result_key" tags_and_provenance_verified
    printf '%s=%s\n' "$output_name" "$expected_digest"
    echo "[OK] ${image} exact-version tags and provenance resolve to ${expected_digest}." >&2
}

control_plane_docker_hub=yes
if [ "$CONTAINER_REGISTRY_SCOPE" = public ]; then
    control_plane_docker_hub=no
fi
verify_image pulse server_digest server_verification yes
verify_image pulse-control-plane control_plane_digest control_plane_verification "$control_plane_docker_hub"
