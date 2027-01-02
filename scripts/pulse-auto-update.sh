#!/bin/bash

# Pulse Automatic Update Script
# This script checks for and installs stable or opted-in Preview Pulse updates
# It is designed to be run by systemd timer

set -euo pipefail

# Configuration
GITHUB_REPO="${GITHUB_REPO:-rcourtman/Pulse}"
SERVICE_NAME="${PULSE_SERVICE_NAME:-pulse}"
INSTALL_DIR="${PULSE_INSTALL_DIR:-/opt/pulse}"
CONFIG_DIR="${PULSE_CONFIG_DIR:-/etc/pulse}"
UPDATE_TIMER_UNIT="${PULSE_UPDATE_TIMER_UNIT:-${SERVICE_NAME}-update.timer}"
LOG_TAG="${PULSE_AUTO_UPDATE_LOG_TAG:-${SERVICE_NAME}-auto-update}"
MAX_LOG_SIZE=10485760  # 10MB
# Pulse gives open pages and running work 30 seconds to finish when it stops.
# Outwait systemd's own default stop deadline (90 seconds).
SERVICE_STOP_WAIT_SECONDS=100
# How long an updated Pulse must run without restarting to count as started.
SERVICE_STAYS_UP_SECONDS=30
INSTALL_SIGNATURE_IDENTITY="pulse-installer"
INSTALL_SIGNATURE_NAMESPACE="pulse-install"
PINNED_RELEASE_SSH_PUBLIC_KEY="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMZd/DaH+BldzOkq1A8KVTcFk73nAyrE8aJOyf7i00jm pulse-installer"
# Release asset identity. Every asset of every release is signed with the same
# key, identity and namespace, so a signature alone does not say which asset
# the signed bytes are. verify_release_signature requires this exact line
# inside the signed bytes before a downloaded copy of this script is run.
PULSE_RELEASE_ASSET="pulse-auto-update.sh"
PULSE_AUTO_UPDATE_CHANNELS="stable rc"
AUTO_UPDATE_CHANNEL="stable"

log_stdout() {
    local level=$1 timestamp=""
    shift
    # Installer output can contain many lines. Format the same local timestamp
    # without a subshell and date process for each one. Older Bash versions
    # without the time conversion keep the existing date path and semantics.
    if ! printf -v timestamp '%(%Y-%m-%d %H:%M:%S)T' -1 2>/dev/null; then
        timestamp=$(date '+%Y-%m-%d %H:%M:%S') || :
    fi
    echo "[$timestamp] [$level] $@"
}

log() {
    local level=$1
    shift
    local logger_status=0 output_status=0
    # Conditional callers disable errexit here. Try both sinks, but never let
    # one hide the other's failure. Bound the external journal writer with a
    # TERM deadline and KILL backstop.
    timeout -k 1 5 logger -t "$LOG_TAG" -p "user.$level" "$@" || logger_status=$?
    log_stdout "$level" "$@" || output_status=$?
    if [[ "$logger_status" != 0 ]]; then
        return "$logger_status"
    fi
    return "$output_status"
}

release_signature_key_available() {
    [[ -n "${PINNED_RELEASE_SSH_PUBLIC_KEY:-}" ]]
}

require_release_signature_verifier() {
    if ! release_signature_key_available; then
        log error "Pinned release signature key is not configured"
        return 1
    fi
    if ! command -v ssh-keygen >/dev/null 2>&1; then
        log error "ssh-keygen is required to verify signed Pulse release assets"
        return 1
    fi
}

verify_release_signature() {
    local target_path="$1"
    local signature_path="$2"
    local context="${3:-downloaded file}"
    local expected_asset="${4:-}"
    local allowed_signers=""

    if ! require_release_signature_verifier; then
        return 1
    fi

    allowed_signers=$(mktemp /tmp/pulse-release-signers.XXXXXX)
    printf '%s %s\n' "$INSTALL_SIGNATURE_IDENTITY" "$PINNED_RELEASE_SSH_PUBLIC_KEY" > "$allowed_signers"

    if ! ssh-keygen -Y verify \
        -f "$allowed_signers" \
        -I "$INSTALL_SIGNATURE_IDENTITY" \
        -n "$INSTALL_SIGNATURE_NAMESPACE" \
        -s "$signature_path" < "$target_path" >/dev/null 2>&1; then
        rm -f "$allowed_signers"
        log error "Cryptographic signature verification failed for ${context}"
        return 1
    fi

    rm -f "$allowed_signers"

    # The signature proves that Pulse published these bytes once, not which
    # asset or release they are. A script that is about to be run must also
    # name itself inside the signed bytes. A missing or mismatched declaration
    # is a refusal because auto-updates only advance to newer releases.
    if [[ -n "$expected_asset" ]]; then
        local declared_assets=""
        declared_assets=$(grep -E '^PULSE_RELEASE_ASSET=' "$target_path" 2>/dev/null || true)
        if [[ "$declared_assets" != "PULSE_RELEASE_ASSET=\"${expected_asset}\"" ]]; then
            log error "Signed ${context} does not declare itself as the ${expected_asset} release asset. Refusing it."
            return 1
        fi
    fi
    return 0
}

# Whether a PULSE_DISABLE_AUTO_UPDATE value turns updates off. Pulse reads it the
# same way.
disables_auto_updates() {
    [[ "$1" =~ ^[[:space:]]*([Tt][Rr][Uu][Ee]|1|[Yy][Ee][Ss])[[:space:]]*$ ]]
}

# Whether the Pulse server was told not to update. This updater is a service of
# its own, so it doesn't inherit the server's environment: read what the running
# server was started with, then the .env files the server loads. Pulse looks for
# this function by name to tell whether an installed copy of this script obeys
# the variable.
# 0 = updates are off, 1 = not turned off here, 2 = could not find out.
server_disables_auto_updates() {
    local pid="" entry="" file="" line="" value=""
    pid=$(LC_ALL=C timeout -k 1 5 systemctl show --property=MainPID --value -- "$SERVICE_NAME" 2>/dev/null) || return 2
    [[ "$pid" =~ ^[0-9]+$ ]] || return 2
    if [[ "$pid" != 0 ]]; then
        [[ -r "/proc/$pid/environ" ]] || return 2
        while IFS= read -r -d '' entry; do
            if [[ "$entry" == PULSE_DISABLE_AUTO_UPDATE=* ]]; then
                disables_auto_updates "${entry#*=}"
                return
            fi
        done < "/proc/$pid/environ" || return 2
    fi
    # The first file that sets it wins, and its last line does within a file.
    for file in "$CONFIG_DIR/.env" "$INSTALL_DIR/.env"; do
        [[ -f "$file" ]] || continue
        [[ -r "$file" ]] || return 2
        entry=""
        while IFS= read -r line || [[ -n "$line" ]]; do
            if [[ "$line" =~ ^[[:space:]]*(export[[:space:]]+)?PULSE_DISABLE_AUTO_UPDATE[[:space:]]*[=:][[:space:]]*(.*)$ ]]; then
                entry="set"
                value="${BASH_REMATCH[2]}"
            fi
        done < "$file"
        if [[ -n "$entry" ]]; then
            case "$value" in
                \"*) value="${value#\"}"; value="${value%%\"*}" ;;
                \'*) value="${value#\'}"; value="${value%%\'*}" ;;
                *) value="${value%%#*}" ;;
            esac
            disables_auto_updates "$value"
            return
        fi
    done
    return 1
}

# Check if auto-updates are enabled and resolve the admitted channel
check_auto_updates_enabled() {
    AUTO_UPDATE_CHANNEL="stable"
    local server_status=0
    if ! disables_auto_updates "${PULSE_DISABLE_AUTO_UPDATE:-}"; then
        server_disables_auto_updates || server_status=$?
    fi
    case "$server_status" in
        0)
            log info "Auto-updates disabled by PULSE_DISABLE_AUTO_UPDATE environment variable"
            exit 0
            ;;
        1) ;;
        *)
            log error "Cannot read the environment of $SERVICE_NAME to check PULSE_DISABLE_AUTO_UPDATE; no unattended update attempted"
            exit 1
            ;;
    esac
    # Consent must come from one complete object, not matching text in a
    # truncated file, nested setting or quoted string. jq is already an
    # installer dependency; without it, leave manual updates available but
    # refuse to guess whether an unattended update was authorised.
    if [[ -e "$CONFIG_DIR/system.json" || -L "$CONFIG_DIR/system.json" ]]; then
        local settings="" enabled="" channel="" preview_consent=""
        if [[ ! -f "$CONFIG_DIR/system.json" ]] || ! command -v jq >/dev/null 2>&1; then
            log error "Cannot verify auto-update configuration; a regular system.json and jq are required"
            exit 1
        fi
        if ! settings=$(jq -er -s '
            if length != 1 or (.[0] | type) != "object" then
                error("expected one configuration object")
            else .[0] end
            | (.updateChannel | if . == null then "" else . end) as $channel
            | (.autoUpdatePreviewConsent | if . == null then false else . end) as $preview_consent
            | if ((.autoUpdateEnabled // false) | type) != "boolean"
                 or ($channel | type) != "string"
                 or ($preview_consent | type) != "boolean" then
                error("invalid update settings")
              else
                (($channel | gsub("^\\s+|\\s+$"; "") | ascii_downcase) | if . == "" then "stable" else . end) as $norm_channel
                | [(.autoUpdateEnabled // false), $norm_channel, $preview_consent]
                | @tsv
              end
        ' "$CONFIG_DIR/system.json" 2>/dev/null); then
            log error "Cannot parse auto-update configuration; no unattended update attempted"
            exit 1
        fi
        IFS=$'\t' read -r enabled channel preview_consent <<< "$settings"
        if [[ "$enabled" != "true" ]]; then
            log info "Auto-updates disabled in configuration"
            exit 0
        fi
        if [[ -z "$channel" || "$channel" == "stable" ]]; then
            AUTO_UPDATE_CHANNEL="stable"
        elif [[ "$channel" == "rc" ]]; then
            if [[ "$preview_consent" != "true" ]]; then
                log info "Preview channel detected without explicit preview auto-update consent; no unattended update attempted"
                exit 0
            fi
            AUTO_UPDATE_CHANNEL="rc"
        else
            log info "Unsupported update channel detected; no unattended update attempted"
            exit 0
        fi
    fi
    
    # A failed manager read is not evidence that the operator disabled updates.
    # Preserve is-enabled's successful states, but require both the state and
    # its documented exit. Bound the read; partial output before a timeout is
    # not admission, and raw manager diagnostics must not enter the journal.
    local timer_state="" timer_status=0
    timer_state=$(LC_ALL=C timeout -k 1 5 systemctl is-enabled -- "$UPDATE_TIMER_UNIT" 2>/dev/null) || timer_status=$?
    case "$timer_status:$timer_state" in
        0:enabled|0:enabled-runtime|0:linked|0:linked-runtime|0:alias|0:static|0:indirect|0:generated|0:transient)
            ;;
        1:disabled|1:masked|1:masked-runtime|1:linked|1:linked-runtime)
            log info "Auto-update timer is disabled"
            exit 0
            ;;
        1:not-found|4:not-found)
            log info "Auto-update timer is not installed; no unattended update attempted"
            exit 0
            ;;
        *)
            log error "Cannot verify auto-update timer enablement ($UPDATE_TIMER_UNIT, read exit $timer_status); no unattended update attempted. Inspect with systemctl is-enabled and systemctl status."
            exit 1
            ;;
    esac
}

# Run a command as the service account, for at most the given number of seconds.
# That account can replace the Pulse binary, so root must not run it with root's
# rights. The new session keeps it away from this terminal.
run_as_pulse() {
    local limit="$1" uid="" gid=""
    local -a as_service=()
    shift
    if [[ "$(id -u)" -eq 0 ]] && uid=$(id -u pulse 2>/dev/null) && gid=$(id -g pulse 2>/dev/null) &&
       command -v setpriv >/dev/null 2>&1 && command -v setsid >/dev/null 2>&1; then
        as_service=(setsid -w setpriv --reuid "$uid" --regid "$gid" --clear-groups --no-new-privs --)
    fi
    timeout -k 1 "$limit" ${as_service[@]+"${as_service[@]}"} "$@"
}

# Ask a Pulse binary for its version.
probe_pulse_version() {
    run_as_pulse 5 "$1" --version 2>/dev/null
}

# Read version identity from the executable, never installation metadata. This
# runs both before discovery and after installer success: a VERSION sidecar can
# survive a failed replacement and cannot prove the new binary is usable.
get_current_version() {
    local binary="" version_output="" first_line=""
    if [[ -e "$INSTALL_DIR/bin/pulse" || -L "$INSTALL_DIR/bin/pulse" ]]; then
        binary="$INSTALL_DIR/bin/pulse"
    elif [[ -e "$INSTALL_DIR/pulse" || -L "$INSTALL_DIR/pulse" ]]; then
        binary="$INSTALL_DIR/pulse"
    fi
    if [[ -z "$binary" || ! -f "$binary" || ! -x "$binary" ]] ||
       ! version_output=$(probe_pulse_version "$binary"); then
        echo unknown
        return 0
    fi
    first_line=${version_output%%$'\n'*}
    if [[ "$first_line" =~ ^Pulse\ v?([0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.]+)?)$ ]]; then
        printf 'v%s\n' "${BASH_REMATCH[1]}"
    else
        echo unknown
    fi
}

# The unattended updater installs public community builds. The separately
# compiled Pulse Pro binary (--version reports "Pulse Pro vX.Y.Z") must never
# be replaced by one: that silently strips Audit, RBAC, Reporting, and SSO.
# Pro installs update in-app through the license server download broker, or
# manually via https://pulserelay.pro/download.html + install.sh --archive.
installed_binary_is_pulse_pro() {
    local binary="" version_output="" first_line=""
    # 0 = Pro (leave it alone), 1 = verified community, 2 = unknown (stop).
    # A VERSION file cannot identify the edition, and a broken primary binary
    # must not fall back to an unrelated legacy executable.
    if [[ -e "$INSTALL_DIR/bin/pulse" || -L "$INSTALL_DIR/bin/pulse" ]]; then
        binary="$INSTALL_DIR/bin/pulse"
    elif [[ -e "$INSTALL_DIR/pulse" || -L "$INSTALL_DIR/pulse" ]]; then
        binary="$INSTALL_DIR/pulse"
    else
        return 2
    fi
    if [[ ! -f "$binary" || ! -x "$binary" ]] ||
       ! version_output=$(probe_pulse_version "$binary"); then
        return 2
    fi
    first_line=${version_output%%$'\n'*}
    if [[ "$first_line" == 'Pulse Pro '* ]]; then
        return 0
    fi
    if [[ "$first_line" =~ ^Pulse\ v?[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.]+)?$ ]]; then
        return 1
    fi
    return 2
}

# Determine whether a tag is a semver pre-release.
#
# Per semver 2.0.0, any identifier after the patch version introduced by a
# hyphen (e.g. `v6.0.0-rc.2`, `v5.1.28-beta.1`, `v5.1.28-nightly`) is a
# pre-release identifier. The unattended updater must refuse these on the
# stable channel regardless of what GitHub's `/releases/latest` endpoint
# returns, because that endpoint has, in the wild, briefly surfaced tags
# that were later corrected to prerelease=true (see the 2026-04-16 incident
# that bumped demo.pulserelay.pro from 5.1.27 to 6.0.0-rc.2).
#
# Returns 0 if the tag looks like a prerelease, 1 otherwise. Empty or
# obviously-malformed input is treated as prerelease (fail-closed).
is_prerelease_tag() {
    local tag="${1:-}"
    if [[ -z "$tag" ]]; then
        return 0
    fi
    # Must look like semver: v?MAJOR.MINOR.PATCH with optional suffix.
    if [[ ! "$tag" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+(-.*)?$ ]]; then
        return 0
    fi
    # Any hyphen after the patch component is a prerelease identifier.
    if [[ "$tag" == *-* ]]; then
        return 0
    fi
    return 1
}

# Select the highest stable version among a list of tags fed on stdin,
# one per line. Tags are filtered through is_prerelease_tag (fail-closed),
# which also drops non-semver tags like helm-chart-*.
pick_highest_stable_tag() {
    local best=""
    local tag=""
    while IFS= read -r tag; do
        [[ -z "$tag" ]] && continue
        if is_prerelease_tag "$tag"; then
            continue
        fi
        if [[ -z "$best" ]] || version_greater_than "$tag" "$best"; then
            best="$tag"
        fi
    done
    echo "$best"
}

# Determine whether a tag matches Pulse's published preview release contract:
# v?MAJOR.MINOR.PATCH-(alpha|beta|rc).N where N is a positive decimal without
# leading zeros. Build metadata and arbitrary suffixes are rejected.
is_published_preview_tag() {
    local tag="${1:-}"
    if [[ "$tag" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+-(alpha|beta|rc)\.[1-9][0-9]*$ ]]; then
        return 0
    fi
    return 1
}

# Eligible Preview-channel tags include both published preview releases and
# newer stable releases so Preview hosts advance smoothly onto stable GA.
is_eligible_preview_tag() {
    local tag="${1:-}"
    if ! is_prerelease_tag "$tag"; then
        return 0
    fi
    if is_published_preview_tag "$tag"; then
        return 0
    fi
    return 1
}

# Select the highest eligible Preview-channel version (published preview or
# stable) among tags fed on stdin, one per line.
pick_highest_preview_tag() {
    local best=""
    local tag=""
    while IFS= read -r tag; do
        [[ -z "$tag" ]] && continue
        if ! is_eligible_preview_tag "$tag"; then
            continue
        fi
        if [[ -z "$best" ]] || version_greater_than "$tag" "$best"; then
            best="$tag"
        fi
    done
    echo "$best"
}

# Get latest stable release from GitHub. Maturity and tag must come from the
# same complete release object, independent of JSON whitespace or field order.
get_latest_stable_version() {
    local endpoint="" release_json="" stable_tags="" latest_version=""
    if ! command -v jq >/dev/null 2>&1; then
        log error "jq is required to verify release metadata; no unattended update attempted"
        echo ""
        return 0
    fi

    # First-option -q ignores curlrc even before the curl 7.50 --disable alias.
    # Prefer the highest stable in the list, not GitHub's creation ordering.
    # If that read is unusable, /latest is a separate metadata-confirmed path.
    # A redirect alone cannot prove draft/prerelease status and is not used.
    for endpoint in 'releases?per_page=30' 'releases/latest'; do
        if ! release_json=$(curl -q --fail --silent --show-error \
            --connect-timeout 5 --max-time 20 --proto '=https' \
            "https://api.github.com/repos/$GITHUB_REPO/$endpoint"); then
            continue
        fi
        # Slurp before selecting: truncated or concatenated JSON must not
        # leak a previously parsed tag. Ignore only ineligible release objects;
        # do not borrow missing flags from siblings, nested data or body text.
        if ! stable_tags=$(jq -er -s --arg endpoint "$endpoint" '
            if length != 1 then error("expected one release document") else .[0] end
            | if $endpoint == "releases/latest" then
                if type == "object" then [.] else error("expected a release object") end
              else
                if type == "array" then . else error("expected a release list") end
              end
            | if all(.[]; type == "object") then . else error("invalid release entry") end
            | .[]
            | select(.draft == false and .prerelease == false)
            | select((.tag_name | type) == "string")
            | .tag_name
            | select(test("\\Av?[0-9]+\\.[0-9]+\\.[0-9]+\\z"))
        ' <<< "$release_json" 2>/dev/null); then
            continue
        fi
        latest_version=$(printf '%s\n' "$stable_tags" | pick_highest_stable_tag)
        if [[ -n "$latest_version" ]]; then
            echo "$latest_version"
            return 0
        fi
    done
    echo ""
}

# Get latest eligible Preview-channel release from GitHub (highest published
# alpha/beta/rc or newer stable release). Tag shape and prerelease flag must
# agree on the same complete release object; /releases/latest is never used.
get_latest_preview_version() {
    local release_json="" preview_tags="" latest_version=""
    if ! command -v jq >/dev/null 2>&1; then
        log error "jq is required to verify release metadata; no unattended update attempted"
        echo ""
        return 0
    fi

    if ! release_json=$(curl -q --fail --silent --show-error \
        --connect-timeout 5 --max-time 20 --proto '=https' \
        "https://api.github.com/repos/$GITHUB_REPO/releases?per_page=100"); then
        echo ""
        return 0
    fi

    if ! preview_tags=$(jq -er -s '
        if length != 1 then error("expected one release document") else .[0] end
        | if type == "array" then . else error("expected a release list") end
        | if all(.[]; type == "object") then . else error("invalid release entry") end
        | .[]
        | select(.draft == false)
        | select((.prerelease | type) == "boolean" and (.tag_name | type) == "string")
        | select(
            (.prerelease == false and (.tag_name | test("\\Av?[0-9]+\\.[0-9]+\\.[0-9]+\\z")))
            or
            (.prerelease == true and (.tag_name | test("\\Av?[0-9]+\\.[0-9]+\\.[0-9]+-(alpha|beta|rc)\\.[1-9][0-9]*\\z")))
          )
        | .tag_name
    ' <<< "$release_json" 2>/dev/null); then
        echo ""
        return 0
    fi

    latest_version=$(printf '%s\n' "$preview_tags" | pick_highest_preview_tag)
    echo "$latest_version"
}

get_latest_version_for_channel() {
    local channel="${1:-stable}"
    if [[ "$channel" == "rc" ]]; then
        get_latest_preview_version
    else
        get_latest_stable_version
    fi
}

# Compare versions using SemVer 2.0.0 precedence (returns 0 if v1 > v2, 1 if v1 <= v2)
version_greater_than() {
    local v1="${1#v}"  # Remove 'v' prefix
    local v2="${2#v}"
    v1="${v1%%+*}"     # Ignore build metadata per SemVer 2.0.0
    v2="${v2%%+*}"

    # Don't update if current version is unknown or either input is malformed
    if [[ "$2" == "unknown" || "$1" == "unknown" ]]; then
        return 1
    fi
    if [[ ! "${v1%%-*}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || [[ ! "${v2%%-*}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
        return 1
    fi

    # Split core versions into major.minor.patch
    local -a V1_PARTS=() V2_PARTS=()
    IFS='.' read -ra V1_PARTS <<< "${v1%%-*}"
    IFS='.' read -ra V2_PARTS <<< "${v2%%-*}"

    # Compare major.minor.patch numerically in base 10
    local i p1 p2
    for i in 0 1 2; do
        p1=$((10#${V1_PARTS[$i]:-0}))
        p2=$((10#${V2_PARTS[$i]:-0}))
        if (( p1 > p2 )); then
            return 0
        elif (( p1 < p2 )); then
            return 1
        fi
    done

    # Core versions are equal; compare pre-release identifiers per SemVer 2.0.0
    local has_suffix1=false
    local has_suffix2=false
    [[ "$v1" == *-* ]] && has_suffix1=true
    [[ "$v2" == *-* ]] && has_suffix2=true

    # Stable (no suffix) > pre-release (has suffix)
    if [[ "$has_suffix1" == "false" ]] && [[ "$has_suffix2" == "true" ]]; then
        return 0
    elif [[ "$has_suffix1" == "true" ]] && [[ "$has_suffix2" == "false" ]]; then
        return 1
    elif [[ "$has_suffix1" == "true" ]] && [[ "$has_suffix2" == "true" ]]; then
        local -a S1_PARTS=() S2_PARTS=()
        IFS='.' read -ra S1_PARTS <<< "${v1#*-}"
        IFS='.' read -ra S2_PARTS <<< "${v2#*-}"
        local len1=${#S1_PARTS[@]} len2=${#S2_PARTS[@]}
        local limit=$len1
        if (( len2 < limit )); then
            limit=$len2
        fi
        local id1 id2 is_num1 is_num2 n1 n2
        for (( i = 0; i < limit; i++ )); do
            id1="${S1_PARTS[$i]}"
            id2="${S2_PARTS[$i]}"
            if [[ "$id1" == "$id2" ]]; then
                continue
            fi
            is_num1=false
            is_num2=false
            [[ "$id1" =~ ^[0-9]+$ ]] && is_num1=true
            [[ "$id2" =~ ^[0-9]+$ ]] && is_num2=true
            if [[ "$is_num1" == "true" && "$is_num2" == "true" ]]; then
                n1=$((10#$id1))
                n2=$((10#$id2))
                if (( n1 > n2 )); then
                    return 0
                elif (( n1 < n2 )); then
                    return 1
                fi
            elif [[ "$is_num1" == "true" && "$is_num2" == "false" ]]; then
                # SemVer 2.0.0 section 11.4.3: numeric < non-numeric
                return 1
            elif [[ "$is_num1" == "false" && "$is_num2" == "true" ]]; then
                return 0
            else
                if [[ "$id1" > "$id2" ]]; then
                    return 0
                fi
                return 1
            fi
        done
        if (( len1 > len2 )); then
            return 0
        fi
    fi

    return 1  # v1 <= v2
}

# Read the unit-file inventory for exact unit names. systemd exits 1 and prints
# nothing at all, on stdout or stderr, when none of the named unit files exist.
# That is an empty inventory. A timeout, a signal, another failed status, or
# exit 1 with output or a message remains a failure. Capture both streams in
# the same read: a later silent sample must
# never discard an earlier diagnostic.
unit_file_inventory() {
    local out="" rc=0
    # Keep trailing newlines: an emitted blank line is not a silent exit 1.
    out=$(LC_ALL=C timeout -k 1 5 systemctl list-unit-files --no-legend --no-pager --full -- "$@" 2>&1; rc=$?; printf '.'; exit "$rc") || rc=$?
    out="${out%.}"
    if (( rc == 1 )) && [[ -z "$out" ]]; then
        rc=0
    fi
    printf '%s' "$out"
    return "$rc"
}

# Detect service name (could be pulse or pulse-backend)
detect_service_name() {
    if [[ -n "${PULSE_SERVICE_NAME:-}" ]]; then
        echo "$SERVICE_NAME"
        return
    fi
    if ! command -v systemctl >/dev/null 2>&1; then
        echo "pulse"
        return
    fi

    local unit_files="" unit="" state="" preset="" extra=""
    local seen_backend=false seen_pulse=false
    # Keep the standalone helper aligned with the server installer's bounded
    # discovery. Its explicit installer handoff must not carry a short-read
    # default past the installer's own discovery gate.
    if ! unit_files=$(unit_file_inventory pulse-backend.service pulse.service); then
        log error "Cannot identify the Pulse systemd service: unit inventory failed. Reconcile service state before retrying." >&2
        return 1
    fi
    while read -r unit state preset extra; do
        [[ -n "$unit" ]] || continue
        if [[ "$unit" == pulse-backend.service && "$seen_backend" == false ]]; then
            seen_backend=true
        elif [[ "$unit" == pulse.service && "$seen_pulse" == false ]]; then
            seen_pulse=true
        else
            log error "Cannot identify the Pulse systemd service: unexpected unit inventory. No default service was selected." >&2
            return 1
        fi
        case "$state" in
            enabled|enabled-runtime|disabled|static|indirect|linked|linked-runtime|alias|generated|transient|masked|masked-runtime) ;;
            *)
                log error "Cannot identify the Pulse systemd service: unknown unit state. No default service was selected." >&2
                return 1 ;;
        esac
        if [[ -n "$extra" ]]; then
            log error "Cannot identify the Pulse systemd service: malformed unit inventory. No default service was selected." >&2
            return 1
        fi
    done <<< "$unit_files"
    if [[ "$seen_backend" == true ]]; then
        echo "pulse-backend"
    else
        echo "pulse"  # Only a successful absent inventory permits the default.
    fi
}

resolve_install_script_url() {
    local target_version=$1
    printf 'https://github.com/%s/releases/download/%s/install.sh\n' "$GITHUB_REPO" "$target_version"
}

# Small signed installer assets must not consume the systemd transaction's
# entire start timeout before installation/recovery can even start. Ignore
# ambient curl configuration with legacy-compatible first-option -q and
# refuse a redirect that downgrades HTTPS.
# Also bound the bytes written to disk, including chunked/unknown-length
# responses on older curl versions. These are bootstrap text/signature files,
# not release archives; 2 MiB leaves ample room for the signed installer.
# Signature verification remains mandatory after both complete transfers.
download_update_asset() {
    local max_bytes=2097152 downloaded_bytes=""
    local -a download_status=()
    # Keep one extra detection byte. Do not drain/discard an oversized body
    # until the time limit, or rely on Content-Length to enforce this bound.
    # Test both statuses explicitly: conditional callers disable errexit, and
    # sourcing callers need not enable pipefail. A successful head must never
    # hide a failed/partial curl, nor may curl hide a failed destination write.
    if curl -q -fsSL --connect-timeout 5 --max-time 60 \
        --proto '=https' --proto-redir '=https' "$1" -o - |
        head -c "$((max_bytes + 1))" > "$2"; then
        download_status=("${PIPESTATUS[@]}")
    else
        download_status=("${PIPESTATUS[@]}")
    fi
    [[ "${download_status[0]}" == 0 ]] || return "${download_status[0]}"
    [[ "${download_status[1]}" == 0 ]] || return "${download_status[1]}"
    downloaded_bytes=$(wc -c < "$2") || return 1
    [[ "$downloaded_bytes" -le "$max_bytes" ]]
}

# Read a complete, bounded manager observation. An is-active failure conflates
# an inactive unit with an unavailable manager; neither missing text nor a
# plausible partial result grants an update, restart or rollback.
read_update_service_state() {
    local service_name=$1 observation="" line="" load="" state=""
    local probe_seconds="${2-5}"
    local seen_load=false seen_state=false read_completed=false
    # Polling can lend only its remaining budget, never extend the normal
    # five-second manager bound. Invalid limits grant no service observation.
    [[ "$probe_seconds" =~ ^[1-5]$ ]] || return 1
    # Keep diagnostics in the same observation and preserve trailing blank
    # records. Command substitution otherwise discards them, turning an
    # incomplete manager reply into consent for update/restart/rollback.
    # The completion marker also requires the last property to end normally.
    if ! observation=$(LC_ALL=C timeout -k 1 "$probe_seconds" systemctl show "$service_name" --no-pager --property=LoadState --property=ActiveState 2>&1 &&
        printf '%s' '__pulse_state_read_completed__'); then
        log error "Cannot read Pulse service state ($service_name); reconcile service state before retrying" >&2
        return 1
    fi
    while IFS= read -r line; do
        [[ "$read_completed" == false ]] || return 1
        case "$line" in
            LoadState=*)
                [[ "$seen_load" == false ]] || { log error "Duplicate Pulse service load state ($service_name)" >&2; return 1; }
                seen_load=true; load=${line#LoadState=} ;;
            ActiveState=*)
                [[ "$seen_state" == false ]] || { log error "Duplicate Pulse service active state ($service_name)" >&2; return 1; }
                seen_state=true; state=${line#ActiveState=} ;;
            __pulse_state_read_completed__) read_completed=true ;;
            *)
                log error "Incomplete Pulse service observation ($service_name); no service action is safe" >&2
                return 1 ;;
        esac
    done <<< "$observation"
    if [[ "$seen_load" != true || "$seen_state" != true || "$read_completed" != true ||
          ( "$load" != loaded && "$load" != masked ) ]]; then
        log error "Pulse service is unavailable ($service_name); no service action is safe" >&2
        return 1
    fi
    case "$state" in
        active|inactive|failed|activating|deactivating|reloading|refreshing|maintenance) printf '%s\n' "$state" ;;
        *) log error "Unknown Pulse service state ($service_name); no service action is safe" >&2; return 1 ;;
    esac
}

# Active alone can describe an old executable left running after replacement.
# Read one complete tuple so a missing/recycled process is not update evidence.
read_update_service_main_pid() {
    local service_name=$1 observation="" line="" load="" state="" pid=""
    local seen_load=false seen_state=false seen_pid=false read_completed=false
    # Both sides of the executable comparison require a complete read, just
    # like update admission. Never hide a diagnostic behind a plausible PID.
    if ! observation=$(LC_ALL=C timeout -k 1 5 systemctl show "$service_name" --no-pager --property=LoadState --property=ActiveState --property=MainPID 2>&1 &&
        printf '%s' '__pulse_state_read_completed__'); then
        log error "Cannot read running Pulse identity ($service_name); reconcile service state before recovery" >&2
        return 1
    fi
    while IFS= read -r line; do
        [[ "$read_completed" == false ]] || return 1
        case "$line" in
            LoadState=*)
                [[ "$seen_load" == false ]] || return 1
                seen_load=true; load=${line#LoadState=} ;;
            ActiveState=*)
                [[ "$seen_state" == false ]] || return 1
                seen_state=true; state=${line#ActiveState=} ;;
            MainPID=*)
                [[ "$seen_pid" == false ]] || return 1
                seen_pid=true; pid=${line#MainPID=} ;;
            __pulse_state_read_completed__) read_completed=true ;;
            *) return 1 ;;
        esac
    done <<< "$observation"
    if [[ "$seen_load" != true || "$seen_state" != true || "$seen_pid" != true || "$read_completed" != true ||
          ( "$load" != loaded && "$load" != masked ) || "$state" != active ||
          ! "$pid" =~ ^[1-9][0-9]*$ ]]; then
        log error "Incomplete running Pulse identity ($service_name); reconcile service state before recovery" >&2
        return 1
    fi
    printf '%s\n' "$pid"
}

# Never restart/roll back merely because process readback is unavailable or
# differs. Keep the backup and current service for explicit reconciliation.
# Byte comparison admits an equivalent executable at a custom/symlinked path,
# but not a VERSION sidecar or an old process whose on-disk path was replaced.
verify_update_running_executable() {
    local service_name=$1 binary="" before_pid="" after_pid=""
    if [[ -e "$INSTALL_DIR/bin/pulse" || -L "$INSTALL_DIR/bin/pulse" ]]; then
        binary="$INSTALL_DIR/bin/pulse"
    else
        binary="$INSTALL_DIR/pulse"
    fi
    before_pid=$(read_update_service_main_pid "$service_name") || return 2
    if [[ ! -f "$binary" || ! -x "$binary" ]] ||
       ! timeout -k 1 5 cmp -s -- "$binary" "/proc/$before_pid/exe"; then
        log error "Cannot confirm running Pulse matches the installed executable ($service_name)" >&2
        return 2
    fi
    after_pid=$(read_update_service_main_pid "$service_name") || return 2
    if [[ "$before_pid" != "$after_pid" ]]; then
        log error "Running Pulse identity changed during verification ($service_name)" >&2
        return 2
    fi
    # The final manager read does not keep the installation path stable. A
    # concurrent replacement/removal can leave the same process active while
    # the next start would use different or unusable bytes. Recheck the same
    # selected path after that read; uncertainty still grants no recovery.
    if [[ ! -f "$binary" || ! -x "$binary" ]] ||
       ! timeout -k 1 5 cmp -s -- "$binary" "/proc/$after_pid/exe"; then
        log error "Installed Pulse executable changed during verification ($service_name)" >&2
        return 2
    fi
    return 0
}

# Only a fresh, settled observation permits an explicit start. Return 2 for
# uncertainty so callers do not turn an unavailable read into rollback consent.
start_update_service_if_stopped() {
    local service_name=$1 state=""
    state=$(read_update_service_state "$service_name") || return 2
    case "$state" in
        active) return 0 ;;
        inactive|failed) timeout -k 1 5 systemctl start "$service_name" 2>/dev/null ;;
        *) log error "Pulse service state is not settled ($service_name); refusing start"; return 2 ;;
    esac
}

# systemd reports a service that keeps exiting as "activating" while it waits
# to start it again. No process is running then, so stopping it is safe.
update_service_is_crash_looping() {
    local substate=""
    substate=$(LC_ALL=C timeout -k 1 5 systemctl show "$1" --property=SubState --value 2>/dev/null) || return 1
    [[ "$substate" == auto-restart || "$substate" == auto-restart-queued ]]
}

# systemd calls a service active the moment its process exists, so a release
# that exits straight away and is restarted looks started. Watch it across a
# restart. A second look lets a service that failed once and recovered pass.
# A manager that cannot answer is not evidence of a failure.
update_service_stays_up() {
    local service_name=$1 before="" after="" attempt
    local -a show=(timeout -k 1 5 systemctl show "$service_name" --property=NRestarts --property=MainPID)
    for attempt in 1 2; do
        before=$(LC_ALL=C "${show[@]}" 2>/dev/null) || return 0
        sleep "$SERVICE_STAYS_UP_SECONDS"
        after=$(LC_ALL=C "${show[@]}" 2>/dev/null) || return 0
        [[ "$before" != "$after" || $'\n'"$after"$'\n' == *$'\nMainPID=0\n'* ]] || return 0
    done
    return 1
}

stop_update_service_for_rollback() {
    local service_name=$1 state="" main_pid=""
    state=$(read_update_service_state "$service_name") || return 1
    if [[ "$state" == activating ]] && update_service_is_crash_looping "$service_name"; then
        state=failed
    fi
    case "$state" in
        inactive) return 0 ;;
        active|failed) ;;
        *) log error "Pulse service state is not settled ($service_name); refusing rollback"; return 1 ;;
    esac
    if ! timeout -k 1 "$SERVICE_STOP_WAIT_SECONDS" systemctl stop "$service_name" 2>/dev/null; then
        return 1
    fi
    state=$(read_update_service_state "$service_name") || return 1
    if [[ "$state" == failed ]]; then
        # A failed unit stays "failed" after a complete stop. No main process
        # means it stopped.
        main_pid=$(timeout -k 1 5 systemctl show "$service_name" --property=MainPID --value 2>/dev/null) || return 1
        [[ "$main_pid" == 0 ]]
        return
    fi
    [[ "$state" == inactive ]]
}

wait_for_service_active() {
    local service_name=$1
    local timeout_seconds="${2-20}"
    [[ "$timeout_seconds" =~ ^[1-9][0-9]*$ ]] || return 2
    local started_at=$SECONDS elapsed=0 probe_seconds state=""

    while (( elapsed < timeout_seconds )); do
        # Include manager reads and sleeps in one elapsed-time allowance.
        # Twenty slow observations are not a twenty-second recovery wait.
        probe_seconds=$((timeout_seconds - elapsed))
        (( probe_seconds <= 5 )) || probe_seconds=5
        state=$(read_update_service_state "$service_name" "$probe_seconds") || return 2
        elapsed=$((SECONDS - started_at))
        # Even a complete active reply is not timely evidence after expiry.
        # Preserve uncertainty so the caller retains backup without rollback.
        (( elapsed < timeout_seconds )) || return 2
        if [[ "$state" == active ]]; then
            return 0
        fi
        sleep 1
        elapsed=$((SECONDS - started_at))
    done

    return 1
}

# Guarantee the Pulse service is left running after an update attempt if (and
# only if) it was running beforehand. Invoked from perform_update's RETURN trap
# after pre-install failures or a verified update/recovery (#1630:
# the install-failed rollback branch restored the backup but never restarted
# the service). This matters doubly because the generated pulse-update.service
# uses ExecCondition=systemctl is-active pulse.service: once Pulse is down,
# every subsequent timer run is skipped and the install stays down until
# someone intervenes. Incomplete recovery deliberately suppresses this backstop:
# activating a partial restore would be unsafe. Always returns 0 in the trap.
ensure_service_restarted() {
    local service_name=$1
    local service_was_active=$2

    if [[ "$service_was_active" != "true" ]]; then
        return 0
    fi
    if start_update_service_if_stopped "$service_name" && wait_for_service_active "$service_name" 20; then
        log info "Pulse service is running again"
    else
        log error "Pulse service restart not confirmed ($service_name); reconcile service state before manual recovery"
    fi
    return 0
}

# A retained rollback copy lives in /tmp. The installed update unit runs with
# PrivateTmp=yes, and systemd deletes that private /tmp when the oneshot exits,
# so the "backup retained" path in the preceding error does not outlive this
# run. Say so, and name the release to reinstall, instead of leaving the
# operator to look for a directory that is already gone.
note_retained_backup_lifetime() {
    local backup_dir=$1 previous_version=$2
    if [[ -n "${INVOCATION_ID:-}" ]]; then
        log warn "Retained backup $backup_dir is in this systemd unit's /tmp; with PrivateTmp=yes (installer default) it is deleted when the unit exits. Recover by verifying the installed and running release, or reinstalling Pulse ${previous_version} from its signed release archive."
    else
        log warn "Retained backup $backup_dir is in /tmp and may be removed by tmp cleanup or reboot; copy it elsewhere before recovery. Previous release: Pulse ${previous_version}."
    fi
}

perform_update() {
    local new_version=$1
    local update_channel="${2:-${AUTO_UPDATE_CHANNEL:-stable}}"
    local service_name=""
    # A local declaration hides command-substitution failure. Refuse before
    # prior-active observation, backup, installer download or restart traps.
    service_name=$(detect_service_name) || return 1
    if [[ "$update_channel" == "rc" ]]; then
        if is_prerelease_tag "$new_version" && [[ ! "$new_version" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+-(alpha|beta|rc)\.[1-9][0-9]*$ ]]; then
            log error "Refusing to install ineligible preview version $new_version via unattended updater"
            return 1
        fi
    else
        # Never cross the stable channel even if the caller selected a preview.
        if is_prerelease_tag "$new_version"; then
            log error "Refusing to install prerelease version $new_version via unattended updater"
            return 1
        fi
    fi

    # systemd serializes one unit, not direct invocations or differently named
    # timers using the same installation. Hold its directory inode through
    # backup, replacement and recovery. This also covers symlink aliases,
    # creates no stale lock file and never waits behind another transaction.
    local update_lock_fd=""
    if ! command -v flock >/dev/null 2>&1; then
        log error "flock is required for the auto-update lock; no update attempted"
        return 1
    fi
    if [[ ! -d "$INSTALL_DIR" ]] || ! { exec {update_lock_fd}< "$INSTALL_DIR"; } 2>/dev/null; then
        log error "Cannot open the installed Pulse directory for locking; no update attempted"
        return 1
    fi
    if ! flock --exclusive --nonblock "$update_lock_fd"; then
        exec {update_lock_fd}<&-
        log error "Auto-update directory lock is busy or unavailable; no update attempted"
        return 1
    fi
    # Early service-state refusals must release the descriptor too. The full
    # transaction trap below takes over only after that observation succeeds.
    trap 'trap - RETURN; exec {update_lock_fd}<&-' RETURN

    # main's edition/version checks precede remote release discovery. Another
    # transaction can finish in that interval and release this same lock before
    # we acquire it. Revalidate the real community executable under the lock:
    # stale discovery must not downgrade it or replace a newly installed Pro
    # binary. Unknown identity grants no backup, installer or recovery action.
    local locked_version=""
    # The parent retains ownership; a version-probe child must not inherit the
    # transaction descriptor and keep the installation locked after we return.
    locked_version=$(get_current_version {update_lock_fd}<&-) || locked_version=unknown
    if [[ -z "$locked_version" || "$locked_version" == unknown ]]; then
        log error "Cannot verify installed community version after acquiring update lock; no update attempted"
        return 1
    fi
    if ! version_greater_than "$new_version" "$locked_version"; then
        log info "Update no longer needed: installed $locked_version is not older than $new_version; no installer run"
        return 3  # Distinct no-change result; main must not claim installation.
    fi

    # Re-verify persisted consent and channel under the lock so disabling
    # auto-updates or switching channels during discovery cancels installation.
    if [[ "${AUTO_UPDATE_RECHECK_CONSENT:-false}" == "true" ]] && [[ -e "$CONFIG_DIR/system.json" || -L "$CONFIG_DIR/system.json" ]]; then
        local locked_settings="" locked_enabled="" locked_channel="" locked_preview_consent=""
        if [[ ! -f "$CONFIG_DIR/system.json" ]] || ! command -v jq >/dev/null 2>&1; then
            log error "Cannot re-verify auto-update configuration under lock; no installer run"
            return 1
        fi
        if ! locked_settings=$(jq -er -s '
            if length != 1 or (.[0] | type) != "object" then
                error("expected one configuration object")
            else .[0] end
            | (.updateChannel | if . == null then "" else . end) as $channel
            | (.autoUpdatePreviewConsent | if . == null then false else . end) as $preview_consent
            | if ((.autoUpdateEnabled // false) | type) != "boolean"
                 or ($channel | type) != "string"
                 or ($preview_consent | type) != "boolean" then
                error("invalid update settings")
              else
                (($channel | gsub("^\\s+|\\s+$"; "") | ascii_downcase) | if . == "" then "stable" else . end) as $norm_channel
                | [(.autoUpdateEnabled // false), $norm_channel, $preview_consent]
                | @tsv
              end
        ' "$CONFIG_DIR/system.json" 2>/dev/null {update_lock_fd}<&-); then
            log error "Cannot parse auto-update configuration under lock; no installer run"
            return 1
        fi
        IFS=$'\t' read -r locked_enabled locked_channel locked_preview_consent <<< "$locked_settings"
        [[ -z "$locked_channel" ]] && locked_channel="stable"
        if [[ "$locked_enabled" != "true" || "$locked_channel" != "$update_channel" ]] || [[ "$update_channel" == "rc" && "$locked_preview_consent" != "true" ]]; then
            log info "Auto-update consent or channel changed before installation; no installer run"
            return 3
        fi
    fi

    local installer_tmp=""
    local signature_tmp=""
    local backup_dir=""
    local retain_backup="false"
    local restart_allowed="true"
    local -a file_paths=("$INSTALL_DIR/bin/pulse" "$INSTALL_DIR/pulse" "$INSTALL_DIR/VERSION")
    local -a backup_names=(pulse-bin pulse-legacy VERSION)
    local -a file_present=(false false false)
    local -a restore_files=("" "" "")
    local i

    # Capture whether Pulse was running before the update so we can guarantee it
    # comes back up afterwards (#1323: auto-update could leave it stopped on
    # unprivileged LXC where the installer's restart silently fails).
    local service_was_active="false" service_state="" service_result=0
    service_state=$(read_update_service_state "$service_name") || return 1
    case "$service_state" in
        active) service_was_active="true" ;;
        inactive|failed) ;;
        *) log error "Pulse service state is not settled ($service_name); refusing update"; return 1 ;;
    esac

    # Keep the prior-active restart backstop (#1630), except when incomplete
    # recovery requires manual intervention. The trap disarms itself on the
    # first RETURN: a RETURN
    # trap is not scoped to the function that set it, so leaving it installed
    # makes it re-run when any later function returns — with these locals gone
    # that aborted the updater under set -u after a successful update (#2128).
    trap 'trap - RETURN; rm -f -- "${installer_tmp:-}" "${signature_tmp:-}" "${restore_files[@]}"; if [[ -n "$backup_dir" && "$retain_backup" == "false" ]]; then rm -rf -- "$backup_dir"; elif [[ -n "$backup_dir" ]]; then note_retained_backup_lifetime "$backup_dir" "$locked_version" || true; fi; if [[ "$restart_allowed" == "true" ]]; then ensure_service_restarted "$service_name" "$service_was_active"; fi; exec {update_lock_fd}<&-' RETURN

    log info "Starting update to $new_version"
    
    # main calls this function in an if condition, which disables errexit
    # throughout it. Check every prerequisite explicitly before the installer
    # can mutate anything. A private, unique directory also avoids collisions
    # with another attempt or a pre-created path in the shared /tmp directory.
    if [[ ! -f "${file_paths[0]}" && ! -f "${file_paths[1]}" ]]; then
        log error "No installed Pulse binary to back up; refusing update"
        return 1
    fi
    if ! backup_dir=$(mktemp -d /tmp/pulse-backup.XXXXXX); then
        log error "Could not create rollback backup; refusing update"
        return 1
    fi
    log info "Creating backup in $backup_dir"
    for i in "${!file_paths[@]}"; do
        if [[ -e "${file_paths[i]}" || -L "${file_paths[i]}" ]]; then
            if [[ ! -f "${file_paths[i]}" || -L "${file_paths[i]}" ]]; then
                log error "Unsupported rollback source ${file_paths[i]}; refusing update"
                return 1
            fi
            if ! cp -a -- "${file_paths[i]}" "$backup_dir/${backup_names[i]}" ||
               ! cmp -s -- "${file_paths[i]}" "$backup_dir/${backup_names[i]}"; then
                log error "Could not verify rollback backup for ${file_paths[i]}; refusing update"
                return 1
            fi
            file_present[i]=true
        fi
    done
    
    # Download update using install script (safest method)
    log info "Downloading and installing update"
    local install_script_url
    install_script_url=$(resolve_install_script_url "$new_version")
    local install_signature_url="${install_script_url}.sshsig"
    
    # Run install script with specific version
    local marker_file="$INSTALL_DIR/BUILD_FROM_SOURCE"
    local -a installer_args=(--version "$new_version")
    if [[ -f "$marker_file" ]]; then
        local branch
        branch=$(tr -d '\r\n' <"$marker_file" 2>/dev/null || true)
        if [[ -n "$branch" ]]; then
            installer_args=(--source "$branch" "${installer_args[@]}")
        fi
    fi

    if ! installer_tmp=$(mktemp /tmp/pulse-update-installer.XXXXXX) ||
       ! signature_tmp=$(mktemp /tmp/pulse-update-installer.sig.XXXXXX); then
        log error "Could not create installer verification files; refusing update"
        return 1
    fi

    if ! download_update_asset "$install_script_url" "$installer_tmp"; then
        log error "Failed to download installer from $install_script_url"
        return 1
    fi
    if ! download_update_asset "$install_signature_url" "$signature_tmp"; then
        log error "Failed to download installer signature from $install_signature_url"
        return 1
    fi
    if ! verify_release_signature "$installer_tmp" "$signature_tmp" "downloaded Pulse installer" "install.sh"; then
        return 1
    fi
    log info "Installer signature verified"

    local update_accepted="false"
    local -a installer_pipeline_status=()
    if env \
           "PULSE_SERVICE_NAME=$service_name" \
           "PULSE_INSTALL_DIR=$INSTALL_DIR" \
           "PULSE_CONFIG_DIR=$CONFIG_DIR" \
           bash "$installer_tmp" "${installer_args[@]}" {update_lock_fd}<&- 2>&1 | (
           collector_status=0
           journal_stalled=false
           line=""
           # Drain even after a failed log write: closing this pipe early can
           # interrupt an installer that is still replacing files. Retain the
           # first failure, not just the last successful write, and include a
           # final line without a newline in the completion evidence.
           while IFS= read -r line || [[ -n "$line" ]]; do
               if [[ "$journal_stalled" == true ]]; then
                   log_stdout info "installer: $line" || :
                   continue
               fi
               if log info "installer: $line"; then
                   :
               else
                   log_status=$?
                   if [[ "$collector_status" == 0 ]]; then
                       collector_status=$log_status
                   fi
                   # timeout reports 124 on expiry, or 137 on the KILL path.
                   # Do not spend that deadline again for every remaining
                   # line. Keep stdout, the observed failure and the existing
                   # recovery decision; only this installer's stream changes.
                   case "$log_status" in
                       124|137)
                           journal_stalled=true
                           log_stdout warn "Installer journal write stopped (exit $log_status); remaining installer output goes to stdout only" || :
                           ;;
                   esac
               fi
           done
           exit "$collector_status"
       ); then
        # Capture both observed exits before any command overwrites PIPESTATUS.
        # Completion of this pipeline still requires binary/service verification.
        installer_pipeline_status=("${PIPESTATUS[@]}")
        log info "Installer completed; verifying update (installer exit: ${installer_pipeline_status[0]}; log collector exit: ${installer_pipeline_status[1]})"
        
        # Verify new version
        local installed_version
        installed_version=$(get_current_version)
        if [[ "$installed_version" != "unknown" && "${installed_version#v}" == "${new_version#v}" ]]; then
            log info "Version verified: $installed_version"

            # If Pulse was running before the update, make sure it is running
            # again. On unprivileged LXC the installer's restart can silently
            # fail, leaving Pulse stopped (#1323).
            if [[ "$service_was_active" == "true" ]]; then
                service_result=0
                wait_for_service_active "$service_name" 20 || service_result=$?
                if [[ "$service_result" == 1 ]]; then
                    log warn "Pulse service is not active after update, attempting one explicit start"
                    start_update_service_if_stopped "$service_name" || service_result=$?
                fi
                if [[ "$service_result" != 2 ]]; then
                    service_result=0
                    wait_for_service_active "$service_name" 20 || service_result=$?
                fi
                if [[ "$service_result" == 2 ]]; then
                    retain_backup="true"
                    restart_allowed="false"
                    log error "Update service state is uncertain; backup retained at $backup_dir; reconcile service state before recovery"
                    return 1
                elif [[ "$service_result" != 0 ]]; then
                    log error "Pulse service did not come back up after update"
                elif ! update_service_stays_up "$service_name"; then
                    log error "Pulse $new_version keeps stopping right after it starts"
                else
                    if ! verify_update_running_executable "$service_name"; then
                        retain_backup="true"
                        restart_allowed="false"
                        log error "Running Pulse executable is unverified; backup retained at $backup_dir; reconcile service state before recovery"
                        return 1
                    fi
                    update_accepted="true"
                fi
            else
                # Inactive/failed prior state removes the restart obligation,
                # not the obligation to observe the installed unit safely.
                service_state=$(read_update_service_state "$service_name") || service_state="unknown"
                case "$service_state" in
                    active)
                        if ! verify_update_running_executable "$service_name"; then
                            retain_backup="true"
                            restart_allowed="false"
                            log error "Running Pulse executable is unverified; backup retained at $backup_dir; reconcile service state before recovery"
                            return 1
                        fi
                        update_accepted="true" ;;
                    inactive|failed) update_accepted="true" ;;
                    *)
                        retain_backup="true"
                        restart_allowed="false"
                        log error "Update service state is uncertain; backup retained at $backup_dir; reconcile service state before recovery"
                        return 1 ;;
                esac
            fi
        else
            log error "Version mismatch after update. Expected: $new_version, Got: $installed_version"
        fi
    else
        installer_pipeline_status=("${PIPESTATUS[@]}")
        # A collector failure is not evidence that the installer itself failed.
        # These are exit observations, not a diagnosis of a host interruption.
        log error "Installer pipeline failed (installer exit: ${installer_pipeline_status[0]}; log collector exit: ${installer_pipeline_status[1]})"
    fi

    if [[ "$update_accepted" == "true" ]]; then
        log info "Update successfully installed and verified"
        return 0
    fi

    # One rollback path for installer, version and liveness failures. Keep the
    # backup and suppress the RETURN-trap restart until every file is restored;
    # starting a partially restored executable would hide the recovery failure.
    retain_backup="true"
    restart_allowed="false"
    log info "Restoring from backup"
    if ! stop_update_service_for_rollback "$service_name"; then
        log error "Could not confirm Pulse stopped for rollback; backup retained at $backup_dir; manual recovery required"
        return 1
    fi

    # Stage and compare all saved files before replacing any destination. Each
    # replacement is a same-directory rename, not a truncating copy into a
    # running executable or a symlink created by the failed installer.
    for i in "${!file_paths[@]}"; do
        if [[ "${file_present[i]}" == "true" ]]; then
            if ! restore_files[i]=$(mktemp "${file_paths[i]}.rollback.XXXXXX") ||
               ! cp -a -- "$backup_dir/${backup_names[i]}" "${restore_files[i]}" ||
               ! cmp -s -- "$backup_dir/${backup_names[i]}" "${restore_files[i]}"; then
                log error "Could not stage rollback for ${file_paths[i]}; backup retained at $backup_dir; manual recovery required"
                return 1
            fi
        fi
    done
    for i in "${!file_paths[@]}"; do
        if [[ "${file_present[i]}" == "true" ]]; then
            if [[ -d "${file_paths[i]}" ]] ||
               ! mv -f -- "${restore_files[i]}" "${file_paths[i]}" ||
               [[ ! -f "${file_paths[i]}" || -L "${file_paths[i]}" ]] ||
               ! cmp -s -- "$backup_dir/${backup_names[i]}" "${file_paths[i]}"; then
                log error "Could not restore ${file_paths[i]}; backup retained at $backup_dir; manual recovery required"
                return 1
            fi
        elif ! rm -f -- "${file_paths[i]}"; then
            log error "Could not restore absence of ${file_paths[i]}; backup retained at $backup_dir; manual recovery required"
            return 1
        fi
    done

    if [[ "$service_was_active" == "true" ]]; then
        if ! start_update_service_if_stopped "$service_name" || ! wait_for_service_active "$service_name" 20; then
            log error "Restored Pulse could not be started; backup retained at $backup_dir; manual recovery required"
            return 1
        fi
        if ! verify_update_running_executable "$service_name"; then
            log error "Restored running Pulse executable is unverified; backup retained at $backup_dir; manual recovery required"
            return 1
        fi
    fi
    retain_backup="false"
    log info "Restored Pulse server $locked_version. Agent downloads may still be from $new_version. Check them against the signed $locked_version checksums before use."
    return 1
}

# Main update check
main() {
    log info "Starting Pulse auto-update check"
    
    # Check if auto-updates are enabled
    check_auto_updates_enabled
    
    # Check if we're in Docker (updates not supported)
    if [[ -f /.dockerenv ]] || grep -q docker /proc/1/cgroup 2>/dev/null; then
        log info "Docker environment detected, skipping auto-update"
        exit 0
    fi

    # Never replace a Pro or unidentified binary with a public community build.
    if installed_binary_is_pulse_pro; then
        log info "Pulse Pro binary detected; unattended community updates are disabled. Pro installs update in-app (license server download broker) or via https://pulserelay.pro/download.html"
        exit 0
    else
        local edition_status=$?
        if [[ "$edition_status" != 1 ]]; then
            log error "Cannot verify installed Pulse edition; no unattended update attempted. Use the matching signed archive for manual recovery."
            exit 1
        fi
    fi

    # Get current version
    local current_version=$(get_current_version)
    log info "Current version: $current_version"
    
    if [[ "$current_version" == "unknown" ]]; then
        log error "Could not determine current version, skipping update"
        exit 1
    fi
    
    # Get latest version for the admitted channel
    local latest_version=$(get_latest_version_for_channel "$AUTO_UPDATE_CHANNEL")
    
    if [[ -z "$latest_version" ]]; then
        log error "Could not determine latest version from GitHub"
        exit 1
    fi
    
    log info "Latest ${AUTO_UPDATE_CHANNEL} version: $latest_version"
    
    # Compare versions
    if version_greater_than "$latest_version" "$current_version"; then
        log info "New version available: $latest_version (current: $current_version)"
        
        # Perform update
        if AUTO_UPDATE_RECHECK_CONSENT="true" perform_update "$latest_version"; then
            log info "Update completed successfully to $latest_version"
            # Completion is recorded in the journal. Pulse has no internal
            # notification endpoint; a best-effort loopback POST cannot prove
            # delivery and must not hold this successful oneshot open.
        else
            local update_status=$?
            if [[ "$update_status" == 3 ]]; then
                log info "No update needed after locked installed-version check"
            else
                log error "Update failed"
                exit 1
            fi
        fi
    else
        log info "Already running latest version"
    fi
    
    log info "Auto-update check completed"
}

# Run main function (skipped when the script is sourced, e.g. by tests).
if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
    main "$@"
fi
