# Windows Authenticode Restored Owner Approval

- Decision date: `2026-12-09`
- Effective from: stable `v6.11.0` onward
- Supersedes: `docs/release-control/v6/internal/records/windows-authenticode-unavailable-owner-policy-2026-08-25.md`
- Restoration owner: release owner

## Verified External SignPath State

On 2026-12-09, live inspection of the SignPath `Pulse [OSS]` organization (`1ecb3261-e389-49c2-a071-e03ff177cc5d`) confirmed that SignPath Foundation completed certificate issuance and installed the production certificate into the HSM:

- Certificate: `Release certificate 2026` (`3334b8a8-c8e0-4399-9cc9-07076bfd57b5`)
- Status: `VALID` (uploaded by SignPath Support on `2026-12-08 11:53:55 UTC`)
- Subject: `CN=SIGNPATH FOUNDATION, O=SIGNPATH FOUNDATION, L=Lewes, S=Delaware, C=US`
- Issuer: `CN=GlobalSign GCC R45 CodeSigning CA 2020, O=GlobalSign nv-sa, C=BE`
- Validity: `2026-12-08 08:13:40 UTC` to `2027-12-03 11:59:19 UTC` (RSA 4096)
- Serial number: `1DC82D66B50C7F0A3417A2E1`
- SHA-1 thumbprint: `A89857A8A1A3FB5EBD7367BA47AC96A16D931718`
- Project `Pulse`: `VALID`
- Trusted build system (`GitHub.com`): `ACTIVE`
- Signing policy `release-signing` (`e6ba5bd9-7b27-4907-b150-dce980eff845`): `VALID`, bound to `Release certificate 2026`, submitter `CI builds`, 1 required approval from Richard Courtman, repository `https://github.com/rcourtman/Pulse.git`, allowed branches `main` and `release-dispatch/*`, and allowed build definitions `.github/workflows/build-release-candidate.yml`, `.github/workflows/create-release.yml`, and `.github/workflows/release-dry-run.yml`.

Repository variable `SIGNPATH_EXPECTED_CERTIFICATE_SUBJECT` on `rcourtman/Pulse` was updated to match the issued certificate subject (`CN=SIGNPATH FOUNDATION, O=SIGNPATH FOUNDATION, L=Lewes, S=Delaware, C=US`).

## Owner Decision

On 2026-12-09, the release owner directed restoration of mandatory Windows Authenticode signing through SignPath Foundation for stable releases from `v6.11.0` onward:

1. `WINDOWS_AUTHENTICODE_AVAILABLE` is set to `True` in `scripts/release_control/resolve_release_promotion.py`.
2. `.github/workflows/release-dry-run.yml` restores `require_windows_signing` for stable versions while keeping prereleases unsigned.
3. Stable releases from `v6.11.0` onward require SignPath Authenticode verification (`signtool verify /pa /v` and exact signer subject match) and `windows-signing-evidence.json` before candidate assembly and publication.
4. Prereleases (`alpha`, `beta`, and `rc`) continue to ship without Windows Authenticode signing and remain protected by exact-SHA immutable manifests, SHA-256 checksums, and detached `.sig` / `.sshsig` signatures.
5. Manual approval in the SignPath UI by an authorized approver remains mandatory for every production signing request. The decoupled `collect-windows-signing` job waits up to 115 minutes and can be re-run without rebuilding or resubmitting if approval occurs after the polling window.
6. The historical `v6.1.0` through `v6.3.2` explicit unsigned-Windows exceptions and the `2026-08-25` unavailable policy covering `v6.3.2` through `v6.10.0` remain archived historical records. Any future unsigned stable release requires a new explicit, version-bound owner decision.
