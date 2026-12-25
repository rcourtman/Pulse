#!/usr/bin/env bash

# Shared helpers for Pulse release asset assembly and integrity metadata.

: "${PULSE_SCRIPTS_DIR:=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)}"
: "${PULSE_REPO_ROOT:=$(cd "${PULSE_SCRIPTS_DIR}/.." && pwd)}"

pulse_release_go_run_update_key() {
    go -C "${PULSE_REPO_ROOT}" run ./scripts/release_update_key.go "$@"
}

pulse_release_prepare_signing_state() {
    local signer_identity="${1:-pulse-installer}"
    local signer_namespace="${2:-pulse-install}"
    local actual_fingerprint=""
    local expected_public_key=""
    local expected_fingerprint=""

    PULSE_RELEASE_SIGNER_IDENTITY="${signer_identity}"
    PULSE_RELEASE_SIGNER_NAMESPACE="${signer_namespace}"
    PULSE_RELEASE_UPDATE_PUBLIC_KEY=""
    PULSE_RELEASE_UPDATE_PUBLIC_KEY_FINGERPRINT=""
    PULSE_RELEASE_UPDATE_SSH_PUBLIC_KEY=""
    PULSE_RELEASE_UPDATE_SSH_PRIVATE_KEY_FILE=""

    if [[ -z "${PULSE_UPDATE_SIGNING_KEY:-}" ]]; then
        if [[ "${PULSE_ALLOW_MISSING_UPDATE_SIGNING_KEY:-false}" == "true" ]]; then
            echo "Warning: PULSE_UPDATE_SIGNING_KEY not set; continuing because PULSE_ALLOW_MISSING_UPDATE_SIGNING_KEY=true."
            return 0
        fi
        echo "Error: PULSE_UPDATE_SIGNING_KEY is required for release builds." >&2
        echo "Set PULSE_ALLOW_MISSING_UPDATE_SIGNING_KEY=true only for local non-release debugging." >&2
        exit 1
    fi

    PULSE_RELEASE_UPDATE_PUBLIC_KEY="$(pulse_release_go_run_update_key public-key --private-key "${PULSE_UPDATE_SIGNING_KEY}")"
    if [[ -z "${PULSE_RELEASE_UPDATE_PUBLIC_KEY}" ]]; then
        echo "Error: failed to derive update signing public key." >&2
        exit 1
    fi

    PULSE_RELEASE_UPDATE_PUBLIC_KEY_FINGERPRINT="$(pulse_release_go_run_update_key fingerprint --public-key "${PULSE_RELEASE_UPDATE_PUBLIC_KEY}")"
    if [[ -z "${PULSE_RELEASE_UPDATE_PUBLIC_KEY_FINGERPRINT}" ]]; then
        echo "Error: failed to derive update signing public key fingerprint." >&2
        exit 1
    fi

    expected_public_key="$(printf '%s' "${PULSE_UPDATE_SIGNING_PUBLIC_KEY:-}" | tr -d '\r\n[:space:]')"
    if [[ -n "${expected_public_key}" && "${PULSE_RELEASE_UPDATE_PUBLIC_KEY}" != "${expected_public_key}" ]]; then
        echo "Error: PULSE_UPDATE_SIGNING_KEY does not match PULSE_UPDATE_SIGNING_PUBLIC_KEY." >&2
        echo "Expected public key: ${expected_public_key}" >&2
        echo "Actual public key:   ${PULSE_RELEASE_UPDATE_PUBLIC_KEY}" >&2
        exit 1
    fi

    expected_fingerprint="$(printf '%s' "${PULSE_UPDATE_SIGNING_PUBLIC_KEY_FINGERPRINT:-}" | tr -d '\r\n[:space:]')"
    if [[ -n "${expected_fingerprint}" ]]; then
        expected_fingerprint="${expected_fingerprint#SHA256:}"
        actual_fingerprint="${PULSE_RELEASE_UPDATE_PUBLIC_KEY_FINGERPRINT#SHA256:}"
        if [[ "${actual_fingerprint}" != "${expected_fingerprint}" ]]; then
            echo "Error: PULSE_UPDATE_SIGNING_KEY fingerprint mismatch." >&2
            echo "Expected: SHA256:${expected_fingerprint}" >&2
            echo "Actual:   ${PULSE_RELEASE_UPDATE_PUBLIC_KEY_FINGERPRINT}" >&2
            exit 1
        fi
    fi

    if [[ -n "${expected_public_key}" || -n "${expected_fingerprint}" ]]; then
        echo "Verified update signing public key fingerprint: ${PULSE_RELEASE_UPDATE_PUBLIC_KEY_FINGERPRINT}"
    fi

    if ! command -v ssh-keygen >/dev/null 2>&1; then
        echo "Error: ssh-keygen is required to sign installer release assets." >&2
        exit 1
    fi

    PULSE_RELEASE_UPDATE_SSH_PUBLIC_KEY="$(pulse_release_go_run_update_key public-key-ssh --private-key "${PULSE_UPDATE_SIGNING_KEY}" --comment "${PULSE_RELEASE_SIGNER_IDENTITY}")"
    if [[ -z "${PULSE_RELEASE_UPDATE_SSH_PUBLIC_KEY}" ]]; then
        echo "Error: failed to derive installer SSH signing public key." >&2
        exit 1
    fi

    PULSE_RELEASE_UPDATE_SSH_PRIVATE_KEY_FILE="$(mktemp)"
    pulse_release_go_run_update_key openssh-private-key --private-key "${PULSE_UPDATE_SIGNING_KEY}" --comment "${PULSE_RELEASE_SIGNER_IDENTITY}" > "${PULSE_RELEASE_UPDATE_SSH_PRIVATE_KEY_FILE}"
    chmod 600 "${PULSE_RELEASE_UPDATE_SSH_PRIVATE_KEY_FILE}"
}

pulse_release_cleanup_signing_state() {
    if [[ -n "${PULSE_RELEASE_UPDATE_SSH_PRIVATE_KEY_FILE:-}" && -f "${PULSE_RELEASE_UPDATE_SSH_PRIVATE_KEY_FILE}" ]]; then
        rm -f "${PULSE_RELEASE_UPDATE_SSH_PRIVATE_KEY_FILE}"
    fi
}

pulse_release_sign_file() {
    local file="$1"
    local absolute_file="${file}"

    if [[ -z "${PULSE_UPDATE_SIGNING_KEY:-}" ]]; then
        return 0
    fi

    if [[ "${absolute_file}" != /* ]]; then
        absolute_file="$(pwd)/${file}"
    fi

    rm -f "${absolute_file}.sig" "${absolute_file}.sshsig"
    ssh-keygen -q -Y sign \
        -f "${PULSE_RELEASE_UPDATE_SSH_PRIVATE_KEY_FILE}" \
        -n "${PULSE_RELEASE_SIGNER_NAMESPACE}" \
        "${absolute_file}" >/dev/null
    mv "${absolute_file}.sig" "${absolute_file}.sshsig"
    pulse_release_go_run_update_key sign --private-key "${PULSE_UPDATE_SIGNING_KEY}" --file "${absolute_file}" > "${absolute_file}.sig"
}

pulse_release_sign_directory_assets() {
    local dir="$1"

    if [[ -z "${PULSE_UPDATE_SIGNING_KEY:-}" ]]; then
        return 0
    fi

    while IFS= read -r -d '' file; do
        pulse_release_sign_file "${file}"
    done < <(find "${dir}" -maxdepth 1 -type f ! -name '*.sig' ! -name '*.sshsig' -print0)
}

pulse_release_link_windows_agent_aliases() {
    local dir="$1"
    local target=""
    local suffix=""

    for target in windows-amd64 windows-arm64 windows-386; do
        [[ -f "${dir}/pulse-agent-${target}.exe" ]] || continue
        for suffix in "" .sig .sshsig; do
            ln -sf \
                "pulse-agent-${target}.exe${suffix}" \
                "${dir}/pulse-agent-${target}${suffix}"
        done
    done
}

# Print the one agent target a public server archive carries, or nothing when the
# archive carries every target.
#
# In-app updaters up to v6.11 download the whole archive within five minutes and
# unpack it into whichever folder has the most room, often a RAM-backed /tmp. An
# archive with every agent is about 300 MB and unpacks to about 800 MB, which
# exhausts a 1 GB container. The server fetches agents for other targets from
# the same release on demand, and pulse-v<version>.tar.gz holds all of them for
# offline use. The Pro image is built from the Pro archives alone unless the Pro
# build also hands it a complete archive, so they stay complete until that build
# sets PULSE_RELEASE_PLATFORM_ONLY_PRO_ARCHIVES=true.
pulse_release_server_archive_agent_target() {
    local archive_name=""
    archive_name="$(basename "$1")"

    if [[ "${archive_name}" =~ ^pulse-v.+-(linux-(amd64|arm64|armv7|armv6|386))\.tar\.gz$ ]]; then
        printf '%s\n' "${BASH_REMATCH[1]}"
    elif [[ "${PULSE_RELEASE_PLATFORM_ONLY_PRO_ARCHIVES:-false}" == "true" &&
        "${archive_name}" =~ ^pulse-pro-v.+-(linux-(amd64|arm64|armv7|armv6|386))\.tar\.gz$ ]]; then
        printf '%s\n' "${BASH_REMATCH[1]}"
    fi
}

pulse_release_stage_server_archive() {
    local archive_path="$1"
    local staging_dir="$2"
    local server_binary="$3"
    local version="$4"
    local agent_binary_dir="$5"
    local rendered_installers_dir="$6"
    local only_target=""
    local target=""
    local src=""
    local dest=""

    only_target="$(pulse_release_server_archive_agent_target "${archive_path}")"

    if [[ ${#PULSE_RELEASE_AGENT_TARGETS[@]} -eq 0 ]]; then
        echo "Error: PULSE_RELEASE_AGENT_TARGETS is empty." >&2
        return 1
    fi
    if [[ ${#PULSE_RELEASE_AGENT_HELPER_TARGETS[@]} -eq 0 ]]; then
        echo "Error: PULSE_RELEASE_AGENT_HELPER_TARGETS is empty." >&2
        return 1
    fi
    if [[ ${#PULSE_RELEASE_AGENT_RUNNER_TARGETS[@]} -eq 0 ]]; then
        echo "Error: PULSE_RELEASE_AGENT_RUNNER_TARGETS is empty." >&2
        return 1
    fi

    rm -rf "${staging_dir}"
    mkdir -p "${staging_dir}/bin" "${staging_dir}/scripts"
    install -m 0755 "${server_binary}" "${staging_dir}/bin/pulse"

    for target in "${PULSE_RELEASE_AGENT_TARGETS[@]}"; do
        [[ -z "${only_target}" || "${target}" == "${only_target}" ]] || continue
        src="${agent_binary_dir}/pulse-agent-${target}"
        dest="${staging_dir}/bin/pulse-agent-${target}"
        if [[ "${target}" == windows-* ]]; then
            src="${src}.exe"
            dest="${dest}.exe"
        fi
        install -m 0755 "${src}" "${dest}"
    done
    for target in "${PULSE_RELEASE_AGENT_HELPER_TARGETS[@]}"; do
        [[ -z "${only_target}" || "${target}" == "${only_target}" ]] || continue
        src="${agent_binary_dir}/pulse-agent-helper-${target}"
        dest="${staging_dir}/bin/pulse-agent-helper-${target}"
        install -m 0755 "${src}" "${dest}"
    done
    for target in "${PULSE_RELEASE_AGENT_RUNNER_TARGETS[@]}"; do
        [[ -z "${only_target}" || "${target}" == "${only_target}" ]] || continue
        src="${agent_binary_dir}/pulse-agent-runner-${target}"
        dest="${staging_dir}/bin/pulse-agent-runner-${target}"
        install -m 0755 "${src}" "${dest}"
    done
    install -m 0755 "${PULSE_SCRIPTS_DIR}/install-container-agent.sh" "${staging_dir}/scripts/install-container-agent.sh"
    install -m 0755 "${PULSE_SCRIPTS_DIR}/install-docker.sh" "${staging_dir}/scripts/install-docker.sh"
    install -m 0755 "${rendered_installers_dir}/install.sh" "${staging_dir}/scripts/install.sh"
    if [[ -f "${rendered_installers_dir}/install.ps1" ]]; then
        install -m 0755 "${rendered_installers_dir}/install.ps1" "${staging_dir}/scripts/install.ps1"
    fi
    printf '%s\n' "${version}" > "${staging_dir}/VERSION"

    pulse_release_sign_directory_assets "${staging_dir}/bin"
    pulse_release_sign_directory_assets "${staging_dir}/scripts"
    pulse_release_sign_file "${staging_dir}/VERSION"
    pulse_release_link_windows_agent_aliases "${staging_dir}/bin"

    mkdir -p "$(dirname "${archive_path}")"
    (
        cd "${staging_dir}"
        tar -czf "${archive_path}" .
    )
}

pulse_release_generate_packet_sbom() {
    local release_dir="$1"
    local output_name="$2"
    local sbom_tool="${PULSE_RELEASE_SBOM_TOOL:-syft}"
    local tmp_base="${BUILD_DIR:-${release_dir}}"
    local resolved_tool=""
    local tmp_sbom=""

    if [[ "${sbom_tool}" == */* ]]; then
        resolved_tool="${sbom_tool}"
    else
        resolved_tool="$(command -v "${sbom_tool}" || true)"
    fi

    if [[ -z "${resolved_tool}" || ! -x "${resolved_tool}" ]]; then
        if [[ "${PULSE_ALLOW_MISSING_RELEASE_SBOM_TOOL:-false}" == "true" ]]; then
            echo "Warning: syft not installed; skipping release-packet SBOM because PULSE_ALLOW_MISSING_RELEASE_SBOM_TOOL=true."
            return 0
        fi
        echo "Error: syft is required to generate the release-packet SBOM." >&2
        echo "Install syft or set PULSE_ALLOW_MISSING_RELEASE_SBOM_TOOL=true only for local non-release debugging." >&2
        exit 1
    fi

    mkdir -p "${tmp_base}"
    tmp_sbom="$(mktemp "${tmp_base}/release-packet-sbom.XXXXXX")"
    echo "Generating release-packet SBOM ${output_name}..."
    "${resolved_tool}" "dir:${release_dir}" -o "spdx-json=${tmp_sbom}"
    mv "${tmp_sbom}" "${release_dir}/${output_name}"
}

pulse_release_collect_checksum_files() {
    local release_dir="$1"

    (
        cd "${release_dir}"
        shopt -s nullglob extglob
        local -a checksum_files=()

        if compgen -G "pulse-*.tar.gz" > /dev/null; then
            checksum_files+=( pulse-*.tar.gz )
        fi
        if compgen -G "pulse-*.tgz" > /dev/null; then
            checksum_files+=( pulse-*.tgz )
        fi
        if compgen -G "pulse-*.zip" > /dev/null; then
            checksum_files+=( pulse-*.zip )
        fi
        if compgen -G "pulse-*.sbom.spdx.json" > /dev/null; then
            checksum_files+=( pulse-*.sbom.spdx.json )
        fi
        if compgen -G "pulse-agent-linux-*" > /dev/null; then
            checksum_files+=( pulse-agent-linux-* )
        fi
        if compgen -G "pulse-agent-helper-linux-*" > /dev/null; then
            checksum_files+=( pulse-agent-helper-linux-* )
        fi
        if compgen -G "pulse-agent-runner-linux-*" > /dev/null; then
            checksum_files+=( pulse-agent-runner-linux-* )
        fi
        if compgen -G "pulse-secure-runtime-collector-v*-linux-*" > /dev/null; then
            checksum_files+=( pulse-secure-runtime-collector-v*-linux-* )
        fi
        if [[ -f "secure-runtime-build-contract-v1.json" ]]; then
            checksum_files+=( secure-runtime-build-contract-v1.json )
        fi
        if [[ -f "secure-runtime-compiler-provenance.sigstore.json" ]]; then
            checksum_files+=( secure-runtime-compiler-provenance.sigstore.json )
        fi
        if compgen -G "pulse-agent-darwin-*" > /dev/null; then
            checksum_files+=( pulse-agent-darwin-* )
        fi
        if compgen -G "pulse-agent-freebsd-*" > /dev/null; then
            checksum_files+=( pulse-agent-freebsd-* )
        fi
        if compgen -G "pulse-mcp-linux-*" > /dev/null; then
            checksum_files+=( pulse-mcp-linux-* )
        fi
        if compgen -G "pulse-mcp-darwin-*" > /dev/null; then
            checksum_files+=( pulse-mcp-darwin-* )
        fi
        if compgen -G "pulse-mcp-freebsd-*" > /dev/null; then
            checksum_files+=( pulse-mcp-freebsd-* )
        fi
        if compgen -G "pulse-*.exe" > /dev/null; then
            checksum_files+=( pulse-*.exe )
        fi
        if [[ -f "install.sh" ]]; then
            checksum_files+=( install.sh )
        fi
        if [[ -f "install-docker.sh" ]]; then
            checksum_files+=( install-docker.sh )
        fi
        if [[ -f "install-mcp.sh" ]]; then
            checksum_files+=( install-mcp.sh )
        fi
        if [[ -f "pulse-auto-update.sh" ]]; then
            checksum_files+=( pulse-auto-update.sh )
        fi
        if compgen -G "install*.ps1" > /dev/null; then
            checksum_files+=( install*.ps1 )
        fi

        if [[ ${#checksum_files[@]} -gt 0 ]]; then
            printf '%s\n' "${checksum_files[@]}" | sort -u
        fi
    )
}

pulse_release_write_checksums_and_signatures() {
    local release_dir="$1"
    shift
    local -a checksum_files=("$@")

    (
        cd "${release_dir}"

        rm -f checksums.txt checksums.txt.sig checksums.txt.sshsig
        find . -maxdepth 1 -type f -name '*.sha256' -delete
        find . -maxdepth 1 -type f \( -name '*.sig' -o -name '*.sshsig' \) -delete

        if [[ ${#checksum_files[@]} -eq 0 ]]; then
            echo "Warning: no release artifacts found to checksum."
            exit 0
        fi

        local checksum_output=""
        checksum_output="$(sha256sum "${checksum_files[@]}" | sort -k 2)"
        printf '%s\n' "${checksum_output}" > checksums.txt

        while read -r checksum filename; do
            [[ -n "${checksum:-}" && -n "${filename:-}" ]] || continue
            printf '%s  %s\n' "${checksum}" "${filename}" > "${filename}.sha256"
        done <<< "${checksum_output}"

        local artifact=""
        for artifact in "${checksum_files[@]}" checksums.txt; do
            pulse_release_sign_file "${artifact}"
        done

        if [[ -n "${SIGNING_KEY_ID:-}" ]]; then
            if command -v gpg >/dev/null 2>&1; then
                echo "Signing checksums with GPG key ${SIGNING_KEY_ID}..."
                gpg --batch --yes --detach-sign --armor \
                    --local-user "${SIGNING_KEY_ID}" \
                    --output checksums.txt.asc \
                    checksums.txt
            else
                echo "SIGNING_KEY_ID is set but gpg is not installed; skipping signature."
            fi
        fi
    )
}
