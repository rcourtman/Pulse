# Pulse v6.11.0

This changelog describes stable `v6.11.0`, which promotes `v6.11.0-rc.4`. It records the changes since stable `v6.10.0`.

## Changes since stable v6.10.0

- Stable `v6.11.0` ships the `v6.11.0-rc.4` release candidate. That candidate's changelog, `docs/releases/V6_CHANGELOG_v6.11.0-rc.4.md`, and those of the earlier `v6.11.0` candidates record the changes since stable `v6.10.0`.
- The stable cut itself changes only release metadata: version pins, Helm chart metadata, release notes and upgrade pointers.

## Release Metadata

- Version: `v6.11.0`
- Promoted prerelease: `v6.11.0-rc.4`
- Previous stable: `v6.10.0`
- Rollback target: `v6.10.0`
- Rollback command: `sudo /bin/update --version v6.10.0`
- Promotion path: exact-SHA single-build release candidate from `main`
- Windows signing decision: stable Windows Unified Agent binaries are Authenticode-signed through SignPath Foundation alongside published checksums and detached signatures
- Mobile decision: `no-mobile-impact`. No governed mobile route, payload, Relay, pairing, approval, push or onboarding contract changed from `v6.10.0`, so no companion mobile build or store rollout is required
