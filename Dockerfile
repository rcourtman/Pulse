# syntax=docker/dockerfile:1.7-labs
ARG BUILD_AGENT=1
ARG APPRISE_VERSION=1.12.0

# Build stage for frontend (must be built first for embedding)
# Force amd64 platform to avoid slow QEMU emulation during multi-arch builds
FROM --platform=linux/amd64 node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS frontend-builder

WORKDIR /app/frontend-modern

# Copy package files
COPY frontend-modern/package*.json ./
RUN --mount=type=cache,id=pulse-npm-cache,target=/root/.npm \
    npm ci

# Copy frontend source
COPY frontend-modern/ ./
COPY scripts/exclusive-lock.mjs /app/scripts/exclusive-lock.mjs
COPY docs/ /app/docs/
COPY SECURITY.md TERMS.md /app/
COPY ARCHITECTURE.md CONTRIBUTING.md /app/

# Build frontend
RUN --mount=type=cache,id=pulse-npm-cache,target=/root/.npm \
    npm run build

# Build stage for Go backend
# Force amd64 platform - Go cross-compiles for all targets anyway,
# and this avoids slow QEMU emulation during multi-arch builds
FROM --platform=linux/amd64 golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS backend-builder

ARG BUILD_AGENT
ARG VERSION
ARG PULSE_LICENSE_PUBLIC_KEY_SHA256
ARG PULSE_UPDATE_SIGNING_PUBLIC_KEY
# Go build tags for the server binary. Shipped images use "release", which
# fail-closes mock fixtures, admin bypass, and licensing env overrides. The
# E2E test image builds with GO_BUILD_TAGS="" so the suite can drive mock
# fixtures the same way the local dev harness does.
ARG GO_BUILD_TAGS=release
WORKDIR /app

# Install build dependencies
RUN apk add --no-cache git openssh-client

# Copy go mod files for better layer caching
COPY go.mod go.sum ./
COPY scripts/go-mod-download.sh /usr/local/bin/pulse-go-mod-download
RUN --mount=type=cache,id=pulse-go-mod,target=/go/pkg/mod \
    --mount=type=cache,id=pulse-go-build,target=/root/.cache/go-build \
    sh /usr/local/bin/pulse-go-mod-download

# Copy only necessary source code
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY pkg/ ./pkg/
COPY frontend-modern/src/utils/registry.go ./frontend-modern/src/utils/
COPY frontend-modern/src/utils/featureReleases.json ./frontend-modern/src/utils/
COPY scripts/release_ldflags.sh ./scripts/release_ldflags.sh
COPY scripts/release_update_key.go ./scripts/release_update_key.go
COPY scripts/render_installers.go ./scripts/render_installers.go
COPY scripts/install.sh ./scripts/install.sh
COPY scripts/install.ps1 ./scripts/install.ps1
COPY VERSION ./

# Pre-warm the Go build cache for all dependencies of cmd/pulse, pkg/server,
# and internal/api that do not transitively depend on internal/api's embedded
# frontend dist while frontend-builder runs npm ci and npm run build in parallel.
ARG TARGETARCH
RUN --mount=type=cache,id=pulse-go-mod,target=/go/pkg/mod \
    --mount=type=cache,id=pulse-go-build,target=/root/.cache/go-build \
    set -eu && \
    candidates="$(CGO_ENABLED=0 GOOS=linux GOARCH="${TARGETARCH:-amd64}" \
      go list -e -tags "${GO_BUILD_TAGS}" -f '{{range .Imports}}{{.}}{{"\n"}}{{end}}' ./cmd/pulse ./pkg/server ./internal/api \
      | grep -Ev '^(C|unsafe)$' \
      | sort -u)" && \
    pkgs="$(CGO_ENABLED=0 GOOS=linux GOARCH="${TARGETARCH:-amd64}" \
      go list -e -tags "${GO_BUILD_TAGS}" -f '{{if and (not .Error) (not .DepsErrors) (ne .Name "main")}}{{.ImportPath}}{{end}}' ${candidates})" && \
    [ -n "${pkgs}" ] && \
    CGO_ENABLED=0 GOOS=linux GOARCH="${TARGETARCH:-amd64}" go build \
      -tags "${GO_BUILD_TAGS}" \
      -buildvcs=false \
      -trimpath \
      ${pkgs}

# Copy the synced embed artifact from the frontend builder stage.
COPY --from=frontend-builder /app/internal/api/frontend-modern/dist ./internal/api/frontend-modern/dist

# Both server targets use the same embedded inputs and linker/signing rules.
COPY <<'PULSE_BUILD_SERVER' /usr/local/bin/pulse-build-server
#!/bin/sh
set -e

    VERSION="${VERSION:-v$(cat VERSION | tr -d '\n')}" && \
    BUILD_TIME=$(date -u +"%Y-%m-%dT%H:%M:%SZ") && \
    GIT_COMMIT=$(git rev-parse --short HEAD 2>/dev/null || echo "unknown") && \
    LICENSE_PUBLIC_KEY="" && \
    EXPECTED_LICENSE_PUBLIC_KEY_SHA256="${PULSE_LICENSE_PUBLIC_KEY_SHA256#SHA256:}" && \
    UPDATE_SIGNING_KEY="" && \
    UPDATE_PUBLIC_KEYS="" && \
    if [ -f /run/secrets/pulse_license_public_key ]; then LICENSE_PUBLIC_KEY="$(tr -d '\r\n' < /run/secrets/pulse_license_public_key)"; fi && \
    if [ -n "${LICENSE_PUBLIC_KEY}" ]; then \
      LICENSE_PUBLIC_KEY_BYTES="$(printf '%s' "${LICENSE_PUBLIC_KEY}" | base64 -d | wc -c | tr -d ' ')" && \
      if [ "${LICENSE_PUBLIC_KEY_BYTES}" != "32" ]; then echo "Error: mounted license public key must decode to 32 bytes." >&2; exit 1; fi; \
    fi && \
    if [ -n "${EXPECTED_LICENSE_PUBLIC_KEY_SHA256}" ]; then \
      if [ -z "${LICENSE_PUBLIC_KEY}" ]; then echo "Error: PULSE_LICENSE_PUBLIC_KEY_SHA256 was provided but no license public key was mounted." >&2; exit 1; fi && \
      ACTUAL_LICENSE_PUBLIC_KEY_SHA256="$(printf '%s' "${LICENSE_PUBLIC_KEY}" | base64 -d | sha256sum | awk '{print $1}')" && \
      if [ "${ACTUAL_LICENSE_PUBLIC_KEY_SHA256}" != "${EXPECTED_LICENSE_PUBLIC_KEY_SHA256}" ]; then echo "Error: mounted license public key does not match PULSE_LICENSE_PUBLIC_KEY_SHA256." >&2; exit 1; fi; \
    fi && \
    if [ -f /run/secrets/pulse_update_signing_key ]; then UPDATE_SIGNING_KEY="$(tr -d '\r\n' < /run/secrets/pulse_update_signing_key)"; fi && \
    if [ -n "${UPDATE_SIGNING_KEY}" ]; then UPDATE_PUBLIC_KEYS="$(go run ./scripts/release_update_key.go public-key --private-key "${UPDATE_SIGNING_KEY}")"; fi && \
    if [ -n "${PULSE_UPDATE_SIGNING_PUBLIC_KEY:-}" ] && [ -z "${UPDATE_PUBLIC_KEYS}" ]; then echo "Error: PULSE_UPDATE_SIGNING_PUBLIC_KEY was provided but no update signing key was mounted." >&2; exit 1; fi && \
    if [ -n "${PULSE_UPDATE_SIGNING_PUBLIC_KEY:-}" ] && [ "${UPDATE_PUBLIC_KEYS}" != "${PULSE_UPDATE_SIGNING_PUBLIC_KEY}" ]; then echo "Error: mounted update signing key does not match PULSE_UPDATE_SIGNING_PUBLIC_KEY." >&2; echo "Expected public key: ${PULSE_UPDATE_SIGNING_PUBLIC_KEY}" >&2; echo "Actual public key:   ${UPDATE_PUBLIC_KEYS}" >&2; exit 1; fi && \
    SERVER_LDFLAGS="$(./scripts/release_ldflags.sh server --version "${VERSION}" --build-time "${BUILD_TIME}" --git-commit "${GIT_COMMIT}" $(if [ -n "${LICENSE_PUBLIC_KEY}" ]; then printf '%s %s' --license-public-key "${LICENSE_PUBLIC_KEY}"; fi) $(if [ -n "${UPDATE_PUBLIC_KEYS}" ]; then printf '%s %s' --update-public-keys "${UPDATE_PUBLIC_KEYS}"; fi))" && \
    for arch in "$@"; do
      case "$arch" in
        amd64|arm64) ;;
        *) echo "Unsupported Pulse server build architecture: $arch" >&2; exit 1 ;;
      esac
      CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build \
        -tags "${GO_BUILD_TAGS}" \
        -ldflags="${SERVER_LDFLAGS}" \
        -buildvcs=false \
        -trimpath \
        -o "pulse-linux-$arch" ./cmd/pulse || exit $?
    done
PULSE_BUILD_SERVER

# The full runtime carries both server downloads, even in a single-platform
# image. Keep the paired build for the regular source-built server paths.
FROM backend-builder AS backend-server-pair
RUN --mount=type=cache,id=pulse-go-mod,target=/go/pkg/mod \
    --mount=type=cache,id=pulse-go-build,target=/root/.cache/go-build \
    --mount=type=secret,id=pulse_license_public_key,required=false \
    --mount=type=secret,id=pulse_update_signing_key,required=false \
    sh /usr/local/bin/pulse-build-server amd64 arm64

# The disposable E2E image never contains the cross-architecture downloads.
FROM backend-builder AS backend-e2e-server
ARG TARGETARCH
RUN --mount=type=cache,id=pulse-go-mod,target=/go/pkg/mod \
    --mount=type=cache,id=pulse-go-build,target=/root/.cache/go-build \
    --mount=type=secret,id=pulse_license_public_key,required=false \
    --mount=type=secret,id=pulse_update_signing_key,required=false \
    sh /usr/local/bin/pulse-build-server "${TARGETARCH:-amd64}"


FROM backend-builder AS release-assets-builder

# Bind the installer/agent assembly to the same version and completed
# paired-server build as before. This dependency is not on the E2E path.
COPY --from=backend-server-pair /app/VERSION ./VERSION

# Build unified agent binaries for all platforms (for download endpoint)
RUN --mount=type=cache,id=pulse-go-mod,target=/go/pkg/mod \
    --mount=type=cache,id=pulse-go-build,target=/root/.cache/go-build \
    --mount=type=secret,id=pulse_update_signing_key,required=false \
    VERSION="${VERSION:-v$(cat VERSION | tr -d '\n')}" && \
    UPDATE_SIGNING_KEY="" && \
    UPDATE_PUBLIC_KEYS="" && \
    if [ -f /run/secrets/pulse_update_signing_key ]; then UPDATE_SIGNING_KEY="$(tr -d '\r\n' < /run/secrets/pulse_update_signing_key)"; fi && \
    if [ -n "${UPDATE_SIGNING_KEY}" ]; then UPDATE_PUBLIC_KEYS="$(go run ./scripts/release_update_key.go public-key --private-key "${UPDATE_SIGNING_KEY}")"; fi && \
    if [ -n "${PULSE_UPDATE_SIGNING_PUBLIC_KEY:-}" ] && [ -z "${UPDATE_PUBLIC_KEYS}" ]; then echo "Error: PULSE_UPDATE_SIGNING_PUBLIC_KEY was provided but no update signing key was mounted." >&2; exit 1; fi && \
    if [ -n "${PULSE_UPDATE_SIGNING_PUBLIC_KEY:-}" ] && [ "${UPDATE_PUBLIC_KEYS}" != "${PULSE_UPDATE_SIGNING_PUBLIC_KEY}" ]; then echo "Error: mounted update signing key does not match PULSE_UPDATE_SIGNING_PUBLIC_KEY." >&2; echo "Expected public key: ${PULSE_UPDATE_SIGNING_PUBLIC_KEY}" >&2; echo "Actual public key:   ${UPDATE_PUBLIC_KEYS}" >&2; exit 1; fi && \
    AGENT_LDFLAGS="$(./scripts/release_ldflags.sh agent --version "${VERSION}" $(if [ -n "${UPDATE_PUBLIC_KEYS}" ]; then printf '%s %s' --update-public-keys "${UPDATE_PUBLIC_KEYS}"; fi))" && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-linux-amd64 ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-linux-arm64 ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-linux-armv7 ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-linux-armv6 ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=linux GOARCH=386 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-linux-386 ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-darwin-amd64 ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-darwin-arm64 ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-windows-amd64.exe ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-windows-arm64.exe ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=windows GOARCH=386 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-windows-386.exe ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=freebsd GOARCH=amd64 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-freebsd-amd64 ./cmd/pulse-agent && \
    CGO_ENABLED=0 GOOS=freebsd GOARCH=arm64 go build \
      -ldflags="${AGENT_LDFLAGS}" \
      -buildvcs=false \
      -trimpath \
      -o pulse-agent-freebsd-arm64 ./cmd/pulse-agent

RUN --mount=type=cache,id=pulse-go-mod,target=/go/pkg/mod \
    --mount=type=cache,id=pulse-go-build,target=/root/.cache/go-build \
    --mount=type=secret,id=pulse_update_signing_key,required=false \
    mkdir -p /app/rendered-installers && \
    UPDATE_SIGNING_KEY="" && \
    INSTALLER_SSH_PUBLIC_KEY="" && \
    UPDATE_PUBLIC_KEYS="" && \
    if [ -f /run/secrets/pulse_update_signing_key ]; then UPDATE_SIGNING_KEY="$(tr -d '\r\n' < /run/secrets/pulse_update_signing_key)"; fi && \
    if [ -n "${UPDATE_SIGNING_KEY}" ]; then UPDATE_PUBLIC_KEYS="$(go run ./scripts/release_update_key.go public-key --private-key "${UPDATE_SIGNING_KEY}")"; fi && \
    if [ -n "${PULSE_UPDATE_SIGNING_PUBLIC_KEY:-}" ] && [ -z "${UPDATE_PUBLIC_KEYS}" ]; then echo "Error: PULSE_UPDATE_SIGNING_PUBLIC_KEY was provided but no update signing key was mounted." >&2; exit 1; fi && \
    if [ -n "${PULSE_UPDATE_SIGNING_PUBLIC_KEY:-}" ] && [ "${UPDATE_PUBLIC_KEYS}" != "${PULSE_UPDATE_SIGNING_PUBLIC_KEY}" ]; then echo "Error: mounted update signing key does not match PULSE_UPDATE_SIGNING_PUBLIC_KEY." >&2; echo "Expected public key: ${PULSE_UPDATE_SIGNING_PUBLIC_KEY}" >&2; echo "Actual public key:   ${UPDATE_PUBLIC_KEYS}" >&2; exit 1; fi && \
    if [ -n "${UPDATE_SIGNING_KEY}" ]; then INSTALLER_SSH_PUBLIC_KEY="$(go run ./scripts/release_update_key.go public-key-ssh --private-key "${UPDATE_SIGNING_KEY}" --comment pulse-installer)"; fi && \
    if [ -n "${INSTALLER_SSH_PUBLIC_KEY}" ]; then \
      go run ./scripts/render_installers.go --source-dir ./scripts --output-dir /app/rendered-installers --installer-ssh-public-key "${INSTALLER_SSH_PUBLIC_KEY}"; \
    else \
      go run ./scripts/render_installers.go --source-dir ./scripts --output-dir /app/rendered-installers --installer-ssh-public-key "" --allow-empty-installer-ssh-public-key; \
    fi && \
    if [ -n "${UPDATE_SIGNING_KEY}" ]; then \
      OPENSSH_SIGNING_KEY=/tmp/pulse-update-signing-key && \
      go run ./scripts/release_update_key.go openssh-private-key --private-key "${UPDATE_SIGNING_KEY}" --comment pulse-installer > "${OPENSSH_SIGNING_KEY}" && \
      chmod 600 "${OPENSSH_SIGNING_KEY}" && \
      for file in /app/pulse-agent-* /app/rendered-installers/install.sh /app/rendered-installers/install.ps1; do \
        ssh-keygen -q -Y sign -f "${OPENSSH_SIGNING_KEY}" -n pulse-install "${file}" >/dev/null && \
        mv "${file}.sig" "${file}.sshsig" && \
        go run ./scripts/release_update_key.go sign --private-key "${UPDATE_SIGNING_KEY}" --file "${file}" > "${file}.sig"; \
      done && \
      rm -f "${OPENSSH_SIGNING_KEY}"; \
    else \
      for file in /app/pulse-agent-* /app/rendered-installers/install.sh /app/rendered-installers/install.ps1; do \
        : > "${file}.sig" && : > "${file}.sshsig"; \
      done; \
    fi


# Runtime image for the Docker agent (offered via --target agent_runtime)
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS agent_runtime

# Use TARGETARCH to select the correct binary for the build platform
ARG TARGETARCH
ARG TARGETVARIANT

RUN apk --no-cache add ca-certificates tzdata && \
    mkdir -p /var/lib/pulse-agent

WORKDIR /app

# Copy all unified agent binaries first
COPY --from=release-assets-builder /app/pulse-agent-linux-* /tmp/

# Select the appropriate architecture binary
# Docker buildx automatically sets TARGETARCH (amd64, arm64, arm) and TARGETVARIANT (v7)
RUN if [ "$TARGETARCH" = "arm64" ]; then \
        cp /tmp/pulse-agent-linux-arm64 /usr/local/bin/pulse-agent; \
    elif [ "$TARGETARCH" = "arm" ]; then \
        cp /tmp/pulse-agent-linux-armv7 /usr/local/bin/pulse-agent; \
    else \
        cp /tmp/pulse-agent-linux-amd64 /usr/local/bin/pulse-agent; \
    fi && \
    chmod +x /usr/local/bin/pulse-agent && \
    rm -rf /tmp/pulse-agent-*

COPY --from=release-assets-builder /app/VERSION /VERSION

ENV PULSE_NO_AUTO_UPDATE=true \
    PULSE_DISABLE_AUTO_UPDATE=true \
    PULSE_ENABLE_HOST=true \
    PULSE_ENABLE_DOCKER=true \
    PULSE_AGENT_ID_FILE=/var/lib/pulse-agent/agent-id \
    PULSE_STATE_DIR=/var/lib/pulse-agent

VOLUME ["/var/lib/pulse-agent"]

ENTRYPOINT ["/usr/local/bin/pulse-agent"]

# Build the pinned Apprise CLI separately so release runtimes only retain the
# Python interpreter and installed notification dependencies, not pip.
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS apprise-builder

ARG APPRISE_VERSION

RUN apk --no-cache add python3 py3-pip && \
    python3 -m venv /opt/apprise && \
    /opt/apprise/bin/pip install --no-cache-dir "apprise==${APPRISE_VERSION}" && \
    /opt/apprise/bin/apprise --version | grep -F "Apprise v${APPRISE_VERSION}"

# Base operating-system surface shared by source-built and candidate-assembled
# Pulse server images.
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS pulse-runtime-foundation
# Read by the provider MSP control plane: this runtime accepts a private address
# for entitlement lease renewal, so Traefik can answer the portal's name on the
# client's own network. Older runtimes lack it and keep renewing over the host.
LABEL pulse.runtime.private-lease-renewal="true"

ARG APPRISE_VERSION

RUN apk --no-cache add ca-certificates tzdata su-exec openssh-client python3

COPY --from=apprise-builder /opt/apprise /opt/apprise
RUN ln -s /opt/apprise/bin/apprise /usr/local/bin/apprise && \
    apprise --version | grep -F "Apprise v${APPRISE_VERSION}"

WORKDIR /app

# The Helm chart starts as a non-root user. The interpreter must be able
# to read both scripts even when the builder checked them out under umask 077.
COPY --chmod=0755 docker-entrypoint.sh /docker-entrypoint.sh

# Create config directory
RUN mkdir -p /etc/pulse /data

# Expose port
EXPOSE 7655

# Set environment variables
# Only PULSE_DATA_DIR is used - all node config is done via web UI
ENV PULSE_DATA_DIR=/data
ENV PULSE_DOCKER=true
ENV PULSE_DEPLOYMENT_METHOD=container_other

# Create default user (will be adjusted by entrypoint if PUID/PGID are set)
RUN adduser -D -u 1000 -g 1000 pulse && \
    chown -R pulse:pulse /app /etc/pulse /data

# Health check script (handles both HTTP and HTTPS)
COPY --chmod=0755 docker-healthcheck.sh /docker-healthcheck.sh

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD /docker-healthcheck.sh

# Use entrypoint script to handle UID/GID
ENTRYPOINT ["/docker-entrypoint.sh"]

# Run the binary
CMD ["./pulse"]

# Canonical source-built runtime base.
FROM pulse-runtime-foundation AS pulse-runtime-base

ARG TARGETARCH

# Assign metadata while copying: a later chown/chmod layer carries the large
# binary again even though its contents have not changed.
COPY --from=backend-server-pair --chown=pulse:pulse --chmod=0755 /app/pulse-linux-${TARGETARCH:-amd64} ./pulse
COPY --from=backend-server-pair --chown=pulse:pulse /app/VERSION .

# Exact-candidate runtime base. release_payload is a named BuildKit context
# produced from the verified linux-amd64 and linux-arm64 release archives.
FROM pulse-runtime-foundation AS prebuilt-runtime-base

ARG TARGETARCH

COPY --from=release_payload --chown=pulse:pulse --chmod=0755 /${TARGETARCH:-amd64}/bin/pulse ./pulse
COPY --from=release_payload --chown=pulse:pulse /${TARGETARCH:-amd64}/VERSION .

# Hosted tenant runtime excludes embedded release installer and agent artifacts.
# Those endpoints can still proxy canonical release assets instead of requiring
# production tenant hotfix builds to carry installer-signing material.
FROM pulse-runtime-base AS hosted_runtime

# Core browser integration tests exercise the running Pulse application and
# mock remote update downloads. They do not serve production installer or agent
# artifacts, so use the same runtime foundation with just the target server.
FROM pulse-runtime-foundation AS e2e_runtime

ARG TARGETARCH

COPY --from=backend-e2e-server --chown=pulse:pulse --chmod=0755 /app/pulse-linux-${TARGETARCH:-amd64} ./pulse
COPY --from=backend-e2e-server --chown=pulse:pulse /app/VERSION .

# Final stage (Pulse server runtime)
FROM pulse-runtime-base AS runtime

# Provide installer scripts for HTTP download endpoints
RUN mkdir -p /opt/pulse/scripts /opt/pulse/bin && \
    chown pulse:pulse /opt/pulse /opt/pulse/scripts /opt/pulse/bin
COPY --chown=pulse:pulse --chmod=0755 scripts/install-container-agent.sh /opt/pulse/scripts/install-container-agent.sh
COPY --chown=pulse:pulse --chmod=0755 scripts/install-docker.sh /opt/pulse/scripts/install-docker.sh
COPY --chown=pulse:pulse --chmod=0755 --from=release-assets-builder /app/rendered-installers/install.sh /opt/pulse/scripts/install.sh
COPY --chown=pulse:pulse --from=release-assets-builder /app/rendered-installers/install.sh.sig /opt/pulse/scripts/install.sh.sig
COPY --chown=pulse:pulse --from=release-assets-builder /app/rendered-installers/install.sh.sshsig /opt/pulse/scripts/install.sh.sshsig
COPY --chown=pulse:pulse --chmod=0755 --from=release-assets-builder /app/rendered-installers/install.ps1 /opt/pulse/scripts/install.ps1
COPY --chown=pulse:pulse --from=release-assets-builder /app/rendered-installers/install.ps1.sig /opt/pulse/scripts/install.ps1.sig
COPY --chown=pulse:pulse --from=release-assets-builder /app/rendered-installers/install.ps1.sshsig /opt/pulse/scripts/install.ps1.sshsig

# Copy all binaries for download endpoint

# Main pulse server binary (for validation) - copy both architectures
COPY --chown=pulse:pulse --from=backend-server-pair /app/pulse-linux-amd64 /opt/pulse/bin/pulse-linux-amd64
COPY --chown=pulse:pulse --from=backend-server-pair /app/pulse-linux-arm64 /opt/pulse/bin/pulse-linux-arm64
RUN if [ "$TARGETARCH" = "arm64" ]; then \
        ln -s pulse-linux-arm64 /opt/pulse/bin/pulse; \
    else \
        ln -s pulse-linux-amd64 /opt/pulse/bin/pulse; \
    fi

# Unified agent binaries (all platforms and architectures) plus detached signatures
COPY --chown=pulse:pulse --from=release-assets-builder /app/pulse-agent-* /opt/pulse/bin/
# Create complete binary/signature aliases for Windows without .exe extension.
# The download handler resolves this name and reads detached sidecars beside it.
RUN ln -s pulse-agent-windows-amd64.exe /opt/pulse/bin/pulse-agent-windows-amd64 && \
    ln -s pulse-agent-windows-amd64.exe.sig /opt/pulse/bin/pulse-agent-windows-amd64.sig && \
    ln -s pulse-agent-windows-amd64.exe.sshsig /opt/pulse/bin/pulse-agent-windows-amd64.sshsig && \
    ln -s pulse-agent-windows-arm64.exe /opt/pulse/bin/pulse-agent-windows-arm64 && \
    ln -s pulse-agent-windows-arm64.exe.sig /opt/pulse/bin/pulse-agent-windows-arm64.sig && \
    ln -s pulse-agent-windows-arm64.exe.sshsig /opt/pulse/bin/pulse-agent-windows-arm64.sshsig && \
    ln -s pulse-agent-windows-386.exe /opt/pulse/bin/pulse-agent-windows-386 && \
    ln -s pulse-agent-windows-386.exe.sig /opt/pulse/bin/pulse-agent-windows-386.sig && \
    ln -s pulse-agent-windows-386.exe.sshsig /opt/pulse/bin/pulse-agent-windows-386.sshsig && \
    find /opt/pulse/bin -maxdepth 1 -type l -exec chown -h pulse:pulse {} +

# Arch-resolved /usr/local/bin/pulse-agent so the helm chart's agent workload
# and `docker run rcourtman/pulse --entrypoint /usr/local/bin/pulse-agent`
# can invoke the right unified-agent binary without juggling arch suffixes.
# The chart's agent.enabled=true previously defaulted to a separate
# ghcr.io/rcourtman/pulse-agent image that is no longer published; pointing it
# at this image plus this symlink restores agent.enabled to a working state.
RUN if [ "$TARGETARCH" = "arm64" ]; then \
        ln -s /opt/pulse/bin/pulse-agent-linux-arm64 /usr/local/bin/pulse-agent; \
    elif [ "$TARGETARCH" = "arm" ]; then \
        ln -s /opt/pulse/bin/pulse-agent-linux-armv7 /usr/local/bin/pulse-agent; \
    else \
        ln -s /opt/pulse/bin/pulse-agent-linux-amd64 /usr/local/bin/pulse-agent; \
    fi

# Normalise executable metadata outside the runtime's retained layers. The
# agent glob includes detached sidecars: COPY --chmod on that glob would make
# signatures executable too. Keep every candidate byte and sidecar unchanged.
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS prebuilt-downloads

COPY --from=release_payload /amd64/scripts/ /payload/scripts/
COPY --from=release_payload /amd64/bin/pulse-agent-* /payload/bin/
COPY --from=release_payload /amd64/bin/pulse /payload/bin/pulse-linux-amd64
COPY --from=release_payload /arm64/bin/pulse /payload/bin/pulse-linux-arm64
RUN chmod 755 /payload/scripts/*.sh /payload/scripts/*.ps1 && \
    find /payload/bin -maxdepth 1 -type f -name 'pulse-agent-*' \
        ! -name '*.sig' ! -name '*.sshsig' -exec chmod 755 {} +

# Release qualification and publication target assembled from the immutable
# candidate rather than recompiling source inside Docker. A single final copy
# sets ownership without another layer containing the complete download set.
FROM prebuilt-runtime-base AS runtime_prebuilt

ARG TARGETARCH

COPY --from=prebuilt-downloads --chown=pulse:pulse /payload/ /opt/pulse/
RUN if [ "$TARGETARCH" = "arm64" ]; then \
        ln -sf pulse-linux-arm64 /opt/pulse/bin/pulse; \
        ln -sf /opt/pulse/bin/pulse-agent-linux-arm64 /usr/local/bin/pulse-agent; \
    else \
        ln -sf pulse-linux-amd64 /opt/pulse/bin/pulse; \
        ln -sf /opt/pulse/bin/pulse-agent-linux-amd64 /usr/local/bin/pulse-agent; \
    fi && \
    ln -sf pulse-agent-windows-amd64.exe /opt/pulse/bin/pulse-agent-windows-amd64 && \
    ln -sf pulse-agent-windows-amd64.exe.sig /opt/pulse/bin/pulse-agent-windows-amd64.sig && \
    ln -sf pulse-agent-windows-amd64.exe.sshsig /opt/pulse/bin/pulse-agent-windows-amd64.sshsig && \
    ln -sf pulse-agent-windows-arm64.exe /opt/pulse/bin/pulse-agent-windows-arm64 && \
    ln -sf pulse-agent-windows-arm64.exe.sig /opt/pulse/bin/pulse-agent-windows-arm64.sig && \
    ln -sf pulse-agent-windows-arm64.exe.sshsig /opt/pulse/bin/pulse-agent-windows-arm64.sshsig && \
    ln -sf pulse-agent-windows-386.exe /opt/pulse/bin/pulse-agent-windows-386 && \
    ln -sf pulse-agent-windows-386.exe.sig /opt/pulse/bin/pulse-agent-windows-386.sig && \
    ln -sf pulse-agent-windows-386.exe.sshsig /opt/pulse/bin/pulse-agent-windows-386.sshsig && \
    find /opt/pulse/bin -maxdepth 1 -type l -exec chown -h pulse:pulse {} +

# Unified Agent image assembled from the same immutable candidate payload.
FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf AS agent_runtime_prebuilt

ARG TARGETARCH
ARG TARGETVARIANT

RUN apk --no-cache add ca-certificates tzdata && mkdir -p /var/lib/pulse-agent
WORKDIR /app
COPY --from=release_payload /amd64/bin/pulse-agent-linux-* /tmp/
RUN if [ "$TARGETARCH" = "arm64" ]; then \
        cp /tmp/pulse-agent-linux-arm64 /usr/local/bin/pulse-agent; \
    elif [ "$TARGETARCH" = "arm" ]; then \
        cp /tmp/pulse-agent-linux-armv7 /usr/local/bin/pulse-agent; \
    else \
        cp /tmp/pulse-agent-linux-amd64 /usr/local/bin/pulse-agent; \
    fi && \
    chmod +x /usr/local/bin/pulse-agent && \
    rm -rf /tmp/pulse-agent-*
COPY --from=release_payload /amd64/VERSION /VERSION
ENV PULSE_NO_AUTO_UPDATE=true \
    PULSE_DISABLE_AUTO_UPDATE=true \
    PULSE_ENABLE_HOST=true \
    PULSE_ENABLE_DOCKER=true \
    PULSE_AGENT_ID_FILE=/var/lib/pulse-agent/agent-id \
    PULSE_STATE_DIR=/var/lib/pulse-agent
VOLUME ["/var/lib/pulse-agent"]
ENTRYPOINT ["/usr/local/bin/pulse-agent"]
