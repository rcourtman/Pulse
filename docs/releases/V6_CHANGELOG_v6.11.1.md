# Pulse v6.11.1

This changelog describes stable `v6.11.1`, a patch release built from `v6.11.0`. It records the changes since stable `v6.11.0`.

## Changes since stable v6.11.0

- Keep the configured sign-in for remote browsers and on reload (#7523, #7531).
- The stable cut itself changes only release metadata: version pins, Helm chart metadata, release notes and upgrade pointers.

## Release Metadata

- Version: `v6.11.1`
- Promoted prerelease: none
- Previous stable: `v6.11.0`
- Rollback target: `v6.11.0`
- Rollback command: `sudo /bin/update --version v6.11.0`
- Promotion path: emergency stable patch from `release/v6.11.1`, built from `v6.11.0` as recorded in `docs/releases/PATCH_v6.11.1.json`
- Release candidate exception: the release owner approved publishing without a release candidate or preview soak on 26 December 2026. The sign-in fixes are already public in the source code, so waiting would leave `v6.11.0` users without an update. No case of customer harm is known
- Windows signing decision: stable Windows Unified Agent binaries are Authenticode-signed through SignPath Foundation alongside published checksums and detached signatures
- Mobile decision: `no-mobile-impact`. The Relay change affects only browser remote access. No governed mobile route, payload, pairing, approval, push or onboarding contract changed from `v6.11.0`, so no companion mobile build or store rollout is required
