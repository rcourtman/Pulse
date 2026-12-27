#!/bin/sh
set -e

# Default UID/GID if not provided
PUID=${PUID:-1000}
PGID=${PGID:-1000}
PULSE_IMMUTABLE_OWNERSHIP_PATHS=${PULSE_IMMUTABLE_OWNERSHIP_PATHS:-}

is_immutable_ownership_path() {
    target="$1"
    [ -n "$target" ] || return 1

    case ":$PULSE_IMMUTABLE_OWNERSHIP_PATHS:" in
        *:"$target":*)
            return 0
            ;;
    esac

    return 1
}

path_owner() {
    stat -c '%u:%g' "$1" 2>/dev/null || stat -f '%u:%g' "$1" 2>/dev/null || echo ""
}

chown_tree_skipping_immutable_paths() {
    owner="$1"
    root="$2"

    if [ ! -e "$root" ]; then
        return 0
    fi

    if [ -z "$PULSE_IMMUTABLE_OWNERSHIP_PATHS" ]; then
        chown -R "$owner" "$root"
        return 0
    fi

    find "$root" -mindepth 1 | while IFS= read -r path; do
        if is_immutable_ownership_path "$path"; then
            echo "Skipping immutable ownership path: $path"
            continue
        fi
        chown "$owner" "$path"
    done

    chown "$owner" "$root"
}

chown_tree_if_owner_mismatch() {
    owner="$1"
    uid="$2"
    gid="$3"
    root="$4"

    if [ ! -e "$root" ]; then
        return 0
    fi

    current_owner=$(path_owner "$root")
    if [ "$current_owner" = "$uid:$gid" ]; then
        return 0
    fi

    chown -R "$owner" "$root"
}

# A nested volume overrides its parent, including when one of the two
# uses memory. Match the nearest ancestor just as the update checks do.
data_mount_storage() {
    target="$1"
    mountinfo_path="$2"
    storage=layer
    longest=0
    while IFS=' ' read -r _ _ _ _ mount_point tail; do
        case "$mount_point" in
            ''|/) continue ;;
            *\\*) mount_point=$(printf '%b' "$mount_point") ;;
        esac
        case "$target/" in
            "$mount_point/"*) ;;
            *) continue ;;
        esac
        [ "${#mount_point}" -ge "$longest" ] || continue
        longest=${#mount_point}
        case "${tail#* - }" in
            tmpfs\ *|ramfs\ *) storage=memory ;;
            *) storage=mounted ;;
        esac
    done < "$mountinfo_path"
    printf '%s\n' "$storage"
}

path_device_id() {
    stat -c '%d' "$1" 2>/dev/null || stat -f '%d' "$1" 2>/dev/null || echo ""
}

warn_if_ephemeral_data_dir() {
    target="${1:-/data}"
    mountinfo_path="${2:-/proc/self/mountinfo}"

    case "${PULSE_SUPPRESS_EPHEMERAL_DATA_WARNING:-}" in
        1|true|TRUE|yes|YES)
            return 0
            ;;
    esac

    if [ ! -e "$target" ]; then
        return 0
    fi

    if [ -r "$mountinfo_path" ]; then
        case "$(data_mount_storage "$target" "$mountinfo_path")" in
            mounted) return 0 ;;
            memory)
                echo "WARNING: Leave this container running. $target is in memory. Stopping or restarting the container can erase your data. Save and verify a consistent copy on persistent storage before upgrading." >&2
                return 0
                ;;
        esac
    else
        target_dev=$(path_device_id "$target")
        root_dev=$(path_device_id "/")
        if [ -z "$target_dev" ] || [ -z "$root_dev" ] || [ "$target_dev" != "$root_dev" ]; then
            return 0
        fi
    fi

    echo "WARNING: Replacing this container will erase Pulse data in $target. If Docker removes it on exit, leave it running until you have a verified snapshot. Copy the entire $target directory to persistent storage with Pulse safely stopped. Verify the copy on the same Pulse version before upgrading." >&2
}

# Pulse cannot start without a writable data folder, and its own error names an
# internal key file rather than the mount. Print the way to fix it, but do not
# refuse: one-off commands (version, reading a :ro volume) work without writing.
explain_unwritable_data_dir() {
    target="${1:-/data}"
    probe="$target/.pulse-write-test.$$"

    [ -d "$target" ] || return 0
    if probe_error=$( (: > "$probe") 2>&1); then
        rm -f "$probe"
        return 0
    fi

    case "$probe_error" in
        *"ead-only file system"*)
            echo "ERROR: $target is mounted read-only, and Pulse must be able to write there. Remove ':ro' (or 'read_only') from the $target volume and recreate the container." >&2
            ;;
        *)
            # Root can be refused on a network share that the pulse user can
            # write to, and the ownership fix below has not run yet.
            [ "$(id -u)" != "0" ] || return 0
            echo "ERROR: Pulse runs as user $(id -u):$(id -g) and cannot write to $target. On the Docker host, run: sudo chown -R $(id -u):$(id -g) <the folder you mounted at $target>" >&2
            ;;
    esac
    return 0
}

# Only adjust permissions if running as root
warn_if_ephemeral_data_dir "${PULSE_DATA_DIR:-/data}"
explain_unwritable_data_dir "${PULSE_DATA_DIR:-/data}"

if [ "$(id -u)" = "0" ]; then
    echo "Starting with UID: $PUID, GID: $PGID"
    
    # If PUID is 0 (root), don't create a new user, just run as root
    if [ "$PUID" = "0" ]; then
        echo "Running as root user"
        chown_tree_if_owner_mismatch root:root 0 0 /data
        chown_tree_skipping_immutable_paths root:root /etc/pulse
        exec "$@"
    fi
    
    # Check if we need to modify the user/group
    current_uid=$(id -u pulse 2>/dev/null || echo "")
    current_gid=$(getent group pulse 2>/dev/null | cut -d: -f3 || echo "")
    
    # If user/group don't match, recreate them
    if [ "$current_uid" != "$PUID" ] || [ "$current_gid" != "$PGID" ]; then
        # Remove existing user and group
        deluser pulse 2>/dev/null || true
        delgroup pulse 2>/dev/null || true
        
        # Create new group and user with desired IDs
        addgroup -g "$PGID" pulse
        adduser -D -u "$PUID" -G pulse pulse
    fi
    
    # Only mutable data paths are recursively fixed at startup. Immutable image
    # paths such as /app and /opt/pulse are owned during the image build; chowning
    # them here causes overlayfs copy-up for every tenant container.
    chown_tree_if_owner_mismatch pulse:pulse "$PUID" "$PGID" /data
    chown_tree_skipping_immutable_paths pulse:pulse /etc/pulse
    
    # Switch to pulse user
    exec su-exec pulse "$@"
else
    # Not running as root, just exec the command
    exec "$@"
fi
