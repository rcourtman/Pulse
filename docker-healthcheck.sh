#!/bin/sh
# Docker health check script for Pulse
# Automatically uses HTTPS when HTTPS_ENABLED is true, in any spelling that the
# server accepts

case "$HTTPS_ENABLED" in
    1|t|T|true|True|TRUE)
        # Use HTTPS with --no-check-certificate to handle self-signed certs
        wget --no-verbose --tries=1 --spider --no-check-certificate https://localhost:7655/api/health || exit 1
        ;;
    *)
        wget --no-verbose --tries=1 --spider http://localhost:7655/api/health || exit 1
        ;;
esac
