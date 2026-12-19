#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
node --test \
  "${root}/tests/integration/scripts/run-playwright.test.mjs" \
  "${root}/tests/integration/scripts/e2e-stable-shards.test.mjs" \
  "${root}/tests/integration/scripts/e2e-probation-shards.test.mjs"
