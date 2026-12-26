#!/usr/bin/env bash
# Drive a production Pulse binary with real network clients in a new Linux
# network namespace. There is deliberately no host-network fallback.
set -euo pipefail
umask 077

if [[ $(uname -s) != Linux || $# -lt 2 ]]; then
  echo 'Usage on Linux: run.sh PULSE_BINARY NEW_EVIDENCE_DIRECTORY [CASE ...]' >&2
  exit 2
fi

here=$(cd "$(dirname "$0")" && pwd -P)
binary=$(realpath -e "$1")
out=$(realpath -m "$2")
shift 2
node_binary=$(realpath -e "$(command -v node)")
browsers=${PLAYWRIGHT_BROWSERS_PATH:-"$HOME/.cache/ms-playwright"}
if [[ ! -f $binary || ! -x $binary || ! -d $here/../node_modules/playwright || ! -d $browsers ]]; then
  echo 'Build Pulse and install the integration tests and Playwright Chromium first.' >&2
  exit 2
fi
command -v bwrap > /dev/null
mkdir "$out"
sha256sum "$binary" > "$out/server.sha256"
git -C "$here" rev-parse HEAD > "$out/checkout"
printf '127.0.0.1 localhost\n::1 localhost\n127.0.0.1 receiver.test\n' > "$out/hosts"
printf 'nameserver 127.0.0.1\noptions attempts:1 timeout:1\n' > "$out/resolv.conf"

# With no resolver listening on loopback, removing the private hosts entry
# makes a fresh lookup fail. No host DNS server or privileged port is needed.
exec bwrap --unshare-all --die-with-parent --new-session \
  --clearenv --setenv HOME /tmp --setenv LANG C.UTF-8 --setenv PATH /tools:/usr/bin:/bin \
  --setenv PLAYWRIGHT_BROWSERS_PATH /browsers \
  --ro-bind /usr /usr --symlink usr/lib /lib --symlink usr/lib64 /lib64 --symlink usr/bin /bin \
  --ro-bind /etc/fonts /etc/fonts --ro-bind /etc/ssl/certs /etc/ssl/certs \
  --ro-bind /etc/ssl/openssl.cnf /etc/ssl/openssl.cnf --ro-bind /etc/ld.so.cache /etc/ld.so.cache \
  --ro-bind /etc/passwd /etc/passwd --ro-bind /etc/group /etc/group \
  --dev /dev --proc /proc --tmpfs /tmp --tmpfs /dev/shm \
  --ro-bind "$node_binary" /tools/node --ro-bind "$browsers" /browsers \
  --ro-bind "$here/../node_modules" /node_modules --ro-bind "$here" /test \
  --ro-bind "$binary" /pulse --bind "$out" /evidence \
  --ro-bind "$out/hosts" /etc/hosts --ro-bind "$out/resolv.conf" /etc/resolv.conf \
  --chdir /tmp /usr/bin/python3 -Bu /test/matrix.py "$@"
