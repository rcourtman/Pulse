# Deployment Installability Contract


## Contract Metadata

```json
{
  "subsystem_id": "deployment-installability",
  "lane": "L1",
  "contract_file": "docs/release-control/v6/internal/subsystems/deployment-installability.md",
  "status_file": "docs/release-control/v6/internal/status.json",
  "registry_file": "docs/release-control/v6/internal/subsystems/registry.json",
  "dependency_subsystem_ids": []
}
```

## Purpose

### Signed agent updates under memory pressure

The Windows, Linux, FreeBSD and macOS builds use the pinned
`github.com/edsrzf/mmap-go` module to verify a private download through
a read-only view. The mapping has no execute permission and ends before
the agent starts its version probe. A failed map, signature check or
unmap leaves the running installation in place.

The release still signs the full executable. Neither the signed bytes
nor the set of trusted keys changes. `TestSignedUpdateDoesNotAllocateAnotherBinary`
checks both the service and quarantine paths. `TestStagedSignatureRejectsAChangedFile`
covers invalid size, signature failure and release of the file view.

### Agent admission on hosts with a noexec temporary directory

For the default Linux and FreeBSD service location, `scripts/install.sh`
stages the verified agent on the installation filesystem before checking
the Pulse address. It verifies directory ownership, permissions and the
staged digest first. The same executable checks the address and reports
its version before replacement. A denied address is final.
`TestTrueNASScaleInstallerChecksVerifiedCollectorOffDownloadScratch` covers
the ordinary and appliance paths. `TestInstallSHLegacyTeardownRequiresObservedQuiescence`
covers a FreeBSD kernel row, duplicate rows and incomplete process listings.

### Published releases awaiting runtime delivery

`UpdateInfo.availability` distinguishes `available`, `up_to_date`, `preparing`
and `unavailable`. `preparingVersion` identifies a published newer release
whose update for this installation is not ready. Community checks use the
canonical release selector and exact runtime archive. Pro checks read the
same public channel metadata without activation credentials, while offers,
commands and apply targets remain exclusively from the private broker.
Public metadata must never supply an install action for Pro. A valid older
private offer remains available alongside notice of a newer preparing release.
Unreadable publication metadata cannot establish that an installation is current.
Refresh failures append their explanation without replacing existing major-upgrade
or prerelease cautions on a retained ready offer.
Preparing checks record an existing no-offer outcome rather than `up_to_date`.

Settings and manual-check feedback consume this additive API contract. They
reserve latest-version success for an explicit confirmed result, retain the
preparing version through reload, refresh preparing cache after five minutes
and withdraw currency claims after failed checks. Publication failure must
not prevent an already valid private offer. Tests exercise channel filtering,
delivery catching up, missing community archives, outages and absence of
private credentials on public discovery requests. Installed recovery and
future release observations remain under the existing L1 follow-up.

### Release success includes customer delivery

The release pipeline has separate publication and delivery verdicts.
`release_commit_verdict` proves the irreversible public activation and exports
the convergence owner from the verified activation marker, including qualified
activation recovery. `release_delivery_verdict` keeps the parent workflow
pending until that exact owner's run and customer-promotion verdict pass.
An unrelated successful run, skipped verdict, failed promotion, cancelled run,
unavailable status, or watcher timeout cannot make the parent workflow green.
The existing convergence workflow owns retries and lease recovery. Publication
remains committed when delivery fails and must not be replayed or undone.

This enforces the 10 November 2026 direction prompted by public rc.2 being
available while the live Pro Preview feed still served rc.1. It makes delivery
failure visible in the originating release run. Cross-service propagation can
still occur, and this source change alone does not establish installed recovery
or eliminate the updater's misleading "up to date" wording during that gap.
Those customer-path outcomes remain under L1's existing
`maintenance-release-delivery-and-observation` follow-up. Executable cases in
`scripts/release_control/release_promotion_policy_test.py` exercise the delivery
watcher against failed and mismatched workflow evidence as well as success.

### Served development-agent artifacts

The explicit development deployment script uses the canonical release target
matrix, filenames and identity flags. ARMv6 and ARMv7 produce separate served
artifacts, and deployment rebuilds the current source rather than reusing an
age-based executable cache. The fake-compiler development case in
`scripts/installtests/build_agents_test.go` executes that producer through an
unreachable-host refusal before service or deployment effects, checking ARMv6
target and release stamp coherence. This is source recipe evidence only.

### Webhook receipt decoding in server builds

The server imports `sigs.k8s.io/json` directly to reject duplicate fields
in webhook confirmations. Keep the existing module version and checksums.
A build with `-mod=readonly` must resolve the decoder without relying on a
transitive dependency of the Kubernetes client. The notification test
`TestWebhookShortResponseNeedsACompleteServiceReceipt` checks that a
conflicting reply cannot stop a retry.

### Bounded public Go patch graph (3 November 2026)

The managed public graph advances go-jose to 4.1.7, Prometheus common to
0.73.1, gopsutil to 4.26.10 and the aligned Kubernetes API/apimachinery/client-go
trio to 0.37.2. Its explicit transitive changes are purego 0.11.2 and the new
Prometheus parser dependency go-abnf 0.5.3. Keep existing direct/indirect
classifications, the Go 1.26.10 compiler, x/net 0.62.0, all other explicit pins
and every modernc version unchanged. This is not the deferred storage-driver
update. Retain the existing checksum records and add the sixteen exact module
and go.mod records from the managed proposal; a tidy operation must not silently
widen this bounded refresh or erase the previous verified checksum inventory.

The managed graph controls in `scripts/tests/test-hot-dev-bg.sh` require all
selected floors, paired checksums and aligned Kubernetes versions. The runtime
security floor in `scripts/tests/test-hot-dev-runtime.sh` also requires JOSE
4.1.7 or later. Pulse retains the upstream 4096-bit RSA bound and its normal
OIDC discovery, remote-JWKS, algorithm and claim verification; no global library
limit or verifier bypass is introduced. The existing real OIDC consumer tests
must keep supported RSA, P256 and Ed25519 sign-ins working and reject invalid
signatures, algorithms and claims.

Structural controls and proposed checksums alone are not integrity or
compatibility proof. Acceptance requires official exact-graph acquisition, a
fresh matching worker, read-only module resolution and verification, actual
metrics wire/decompression and Kubernetes-agent tests, host-agent and OIDC
consumer tests, managed-runtime smokes, vet and real-embed server/agent builds.
No rendered field, unit conversion or frontend state is intentionally changed;
gopsutil's future Windows I/O-time opt-in is not enabled. No installed recovery,
native-platform acceptance, release availability or advisory clearance is
inferred from the graph edit or acquisition receipt.


### Compose preserves the image healthcheck verdict

The bundled Compose configuration and first-install generator select the
image's executable `/docker-healthcheck.sh` when available. Its exit status
and diagnostic are final: a failed HTTPS-aware or custom image probe must not
trigger an HTTP retry that can turn failure into success. The existing HTTP
probe remains a compatibility fallback only when that script is not executable.
Probe intervals, deadlines, retry counts, image pins, credentials, volumes and
existing-deployment admission remain unchanged. This is container-local health
reporting, not external TLS verification or installed/customer recovery.

`TestDockerComposeHealthcheckPreservesImageProbe` executes the actual commands
from both parsed Compose producers with the shipped probe and an inert `wget`.
It covers HTTP/HTTPS/`1`/unset selection, unsuccessful HTTPS alongside successful
HTTP, legacy absent/non-executable helpers, and a custom image's exit/diagnostic.
No live endpoint, Docker daemon, service restart or release qualification is
performed by these registered installer tests.

### Removal refusals distinguish retained files from running services

A missing saved URL with collector credentials refuses before stopping or
disabling services, and says so. So does a saved plain HTTP URL to another
machine, because the removal request is never sent there. Failure to confirm
server removal occurs after the applicable service stop/disable steps; its
error must say the agent was stopped, was not restarted, and kept its files and
token. Both print how to finish by hand: remove the machine in Pulse, move the
named token files aside, run the uninstall again.

The existing Unix state fixture checks both refusal stages without changing
its synthetic files. `TestAgentInstalledRemovalSavedTransport` exercises the
late error through the real collector CLI and TLS, preserving saved CA/pin,
exact identity, credential bytes/modes and confined files on every refusal.
Service/process observations remain doubles, not native or reporter recovery.
No restart, erasure, trust or lifecycle ordering policy changes with this error.

### Unix agent preflight does not require character-class-aware NAS utilities

Installer case-folding uses fixed ASCII alphabets, and whitespace handling uses
explicit characters rather than `tr` classes. Correctly copied HTTPS URLs must
survive scheme, fingerprint and OS normalisation even with a classless NAS `tr`.
The original endpoint is preserved. Mixed-case HTTPS with a pin selects the
same authority; malformed URLs/fingerprints, wrong pins and HTTP with a pin
remain rejected. Download metadata checks are still only preflight, not signed
artifact execution, native installation or original-host recovery.

The ordinary installer tests execute this preflight against real local TLS
with the system utility and a deliberately classless model, assert the actual
download architecture, and retain synthetic installed files unchanged. Separate
real-CLI removal controls bind saved CA/pin and exact server confirmation to
confined teardown; service/process doubles are not native acceptance.

### Agent installer refuses hosts that cannot run a service

`scripts/install.sh` checks for a usable service manager before it downloads or
replaces anything, and exits 14 with "Nothing was changed" when there is none.
systemd counts only when it is running, not when just its tools are installed.
Failed preflight checks are named in text output as well as in the JSON events,
and a failed download separates certificate problems from an unreachable
address. The monitoring summary is printed only by an install or update.

### Agent installer completion retains failed startup

The shared Unix agent completion path must return service-start failure exit
13 when startup verification fails, including the reinstall/upgrade path.
Its existing unhealthy JSON codes carry the same nonzero exitCode. The binary
and service files having been written do not establish successful installation.
Both paths retain saved state and display their platform's read-only log hint;
neither suggests uninstalling as diagnosis or falls through to completion.
Authentication rejection remains exit 18, and healthy/pending-registration
behaviour is unchanged. No automatic rollback, privilege expansion or service
mutation is added to the failure handler.

`TestAgentInstallerStartupCompletion` in the ordinary installer test inventory
checks the production verification/completion/JSON chain, caller exit, both
health-check modes, existing authentication refusal and synthetic state
preservation. Confined observation doubles are not native service acceptance
or proof of the cause of a reported offline host.

### Agent installer completion works for plain LAN HTTP servers

`scripts/install.sh` cannot use the authenticated registration lookup when the
Pulse URL is non-loopback HTTP or has an unverified certificate. It then takes
the result from the installed agent's local listener and log, so a delivered
report completes the install and a rejected token exits 18 (`auth_rejected`)
instead of reporting success. No token is sent for this check.

### Served agent installers publish as a complete script bundle

The archive and source server installers share one script-publication path.
Copying a supplied script or detached signature, setting its required mode or
ownership, reserving the old bundle and publishing the new one must propagate
failure explicitly, including through conditional callers that disable Bash
`errexit`. None can issue a script-deployed or whole-install completion message
over that failure. These checks do not replace release signature admission.

Prepare scripts and their supplied `.sig`/`.sshsig` files in a private enclosure
on the install filesystem before changing the served directory. Preserve other
local files and absent script families. An overwritten file's symlink must not
redirect the staged write. Newly supplied unsigned source/legacy scripts must
not inherit old release sidecars; this does not make them signed releases.
A symlinked or non-directory destination is left unchanged and needs manual
reconciliation, rather than an automatic restart with unknown served content.

Once the consumer has confirmed the server stopped, publish by same-filesystem
directory renames with non-overwrite and source-disappearance checks. A failed
or skipped publication restores the captured previous bundle when possible.
If reservation/restore becomes uncertain, retain the previous bundle under its
private stage, report its exact recovery location and do not restart Pulse.
Do not overwrite an unexpected destination to force restoration. This is not
a concurrent-writer or power-loss transaction guarantee: there is a short gap
between the two directory renames while the server is stopped.

The archive installer must flush the installed release to disk before it
reports success and starts Pulse. This covers the scripts, their signatures,
the version file and the programs, even when `bin` has its own filesystem.
Otherwise a power cut at first start can leave the server offering an empty
agent installer. If the flush fails or times out, tell the owner to check
the disk and rerun the installer. Only a previously running service can
use the recovery start. The installation still fails.

Ordinary preparation failures and successful bundle restoration can use only
the existing prior-active recovery-start path. The binary at the replacement
destination has already changed; starting the existing unit is not a binary
rollback or proof of its running executable's identity. Recovery messages
must not claim that the previous binary was restored;
messages report only the observed service liveness. Configuration, keys
and identity are not restored or deleted, and the install still returns failure.
Native recovery, sustained health, full-runtime rollback and historical stopped
updates remain separate.

`TestRootInstallAgentScriptPublicationPreservesPreviousBundle` registers the
ordinary private-file failure/success controls, both real archive/source
consumers and all five CLI completion paths. Ownership, service, signature,
transport and source-build inputs in these controls are confined doubles, not
published-artifact, native-service or customer-acceptance evidence.

### Completion requires confirmed server startup

All five server installer entry paths require successful `start_pulse` before
writing the completion marker or reporting installation success, including
conditional/OR-list callers that disable Bash `errexit`. A failed or timed-out
start, or unavailable/inactive readback, cannot be softened into a promise that
the service will start on the next container boot. Boot-time enablement remains
a separate observation: its failure warns without claiming a known cause.

The installer allows up to one minute for `safe_systemctl` reload and
enable operations. Enabling a unit also reloads the manager. The manager can
continue a slow reload after a client times out, so a short enable request
can expire before it creates a boot link even when the later start succeeds.
Start and status clients retain their five-second bounds. The confined
`test_slow_reload_does_not_leave_the_service_disabled_at_boot` models the
manager finishing a reload after the original client has exited.

Fresh and previously stopped installations wait for an active-state readback
within the existing bounded polling policy. Only updates that stopped a running
Pulse keep the existing single explicit recovery-start retry. A confirmed active
service can satisfy startup even when the start command returned an error; the
error remains visible. An unconfirmed result fails with service-specific status
and journal guidance, retaining installed files, configuration and recovery data.
It does not claim rollback, HTTP health, sustained liveness or native recovery.

`TestRootInstallStartupRequiresActiveReadback` registers confined controls for
command/query failures and timeouts, delayed activation, prior-active retry,
missing units, all five actual main consumers and preservation of synthetic
configuration/key/identity bytes. No real service or original stopped workload
is operated by those controls.

### Directory setup failure cannot become installation success

The server installer's five source, pinned, menu-update, reinstall and fresh
entry paths require successful directory setup before the next build/helper,
unit, timer, service-start or completion step. Creating either directory,
setting directory/configuration ownership, creating the default environment,
and protecting `.env` or `.encryption.key` must each propagate a failed command
explicitly. This also applies when a caller puts `main` or `setup_directories`
in an OR-list and Bash therefore disables `errexit` in its callees.

Failure reports incomplete directory setup and does not claim rollback or an
unchanged whole installation: an update may already have replaced its binary,
and earlier successful ownership/mode changes remain. Existing configuration,
keys and recovery snapshots are not deleted to repair admission. Successful
setup retains existing contents, configured paths and current ownership/mode
policy. The registered `TestRootInstallDirectorySetupStopsOnFailures` executes
all operations with private text files and inert ownership/lifecycle doubles,
including every failure boundary and all five callers. It is source-bound
failure/preservation proof, not native signed upgrade or original recovery.

### Configuration snapshot deletion requires ownership evidence

A directory name, even an exact timestamp-shaped snapshot name, is not deletion
ownership. Before rotation or pre-mutation discard can remove a completed copy,
a bounded regular non-symlink `.pulse-snapshot` sidecar must match the format
version, exact configured source pathname, exact snapshot pathname and current
directory device/inode. NUL-delimited fields preserve all pathname bytes. A
missing, malformed, oversized, foreign, symlinked or stale record never admits
deletion. This is accidental-deletion protection, not defence against a hostile
privileged writer or a power-loss/concurrent-filesystem transaction guarantee.

Publication prepares the mode-0600 sidecar in the private outer stage, without
altering or adding files inside the configuration payload. Both final renames
are non-overwriting and check that their source disappeared. Receipt-preparation
failure leaves no published copy and never rotates. If receipt publication fails
after the copy moved, the new unmarked private copy remains, the update fails
with its location and no rotation, and prior copies/foreign receipts stay intact.

Only recognised copies count toward default, positive and zero retention. Old
unmarked snapshots are deliberately preserved, not automatically adopted from
their names; one warning reports the skipped count. This changes the earlier
legacy-name eligibility choice to prevent deletion of a different live directory
sharing that prefix. Operators can still inspect/recover older copies privately;
the ownership record is not restore-readiness or application-consistency proof.
Successful pruning/discard removes that copy's sidecar too. A replaced directory
must survive even if its old receipt remains. Existing fallback, privacy, literal
pathname, clock reversal and explicit backup-failure admission remain in force.

`TestRootInstallScriptConfigBackupPublicationPreservesPriorSnapshots` registers
real-file controls for each receipt boundary, unknown/legacy preservation at
0/1/5 retention, repeated real publications, unchanged copied hidden files,
late receipt collisions and replaced-directory rotation/discard. The in-app
installer guide uses the real Markdown renderer and explains disk-space and
recovery limits without instructing operators to fabricate ownership records.

### Configuration snapshot rotation stays in its literal instance namespace

The installer's configuration snapshot rotation treats the configured basename
as literal pathname data. Only its final snapshot-suffix wildcard expands;
brackets, question marks, asterisks and embedded newlines in a custom name must
not select another instance's recovery copies or split into a different live
configuration path. Complete paths remain individual shell words, ordered in
the C locale. Only immediate real directories qualify: regular files, directory
symlinks, broken links and absent inventories are not removal candidates.

Default/fixed retention counts, explicit zero retention and preservation of the
current completed snapshot after a backwards clock step remain unchanged for
copies admitted by the ownership receipt above. Unrecognised copies stay put. The
existing registered `TestRootInstallScriptConfigBackupPublicationPreservesPriorSnapshots`
executes the real backup/rotation with literal-name, embedded-newline, foreign
state, file/link and empty-inventory controls. These private text-file fixtures
prove pathname selection and retention, not application-consistent backups,
original guest recovery or published/native update acceptance.

### macOS native contract Python prerequisite

The native Unix installer inventory invokes the registered frontend workflow
contract through `python3`. Both hosted macOS architectures must supply PyYAML
before that inventory: their standard Python does not include it, and the
unversioned ARM64 runtime could not obtain the pinned wheel. The workflow
selects Homebrew `python@3.13` by its explicit prefix, requires Python 3.13,
then installs the fixed `PyYAML==6.0.3` binary distribution in an owned temporary
virtual environment, checks its import/version and publishes only its bin path
to subsequent steps. It does not alter Homebrew's interpreter or skip a test.
Runtime installation, prefix lookup, executable/version, venv, wheel acquisition
or import failures stop before path publication, with no ambient-Python or
source-build fallback. Linux and
Windows keep their existing tools and all native checks/deadlines remain.
`TestNativeMacOSContractPythonPrerequisite` executes the actual shell with
bounded command doubles for success, an unusable ambient Python, a selected
prefix containing spaces and each prerequisite failure; native
macOS CI remains the real installation/execution proof.

### Duplicate-free Docker payload layers (29 October 2026)

The server runtime keeps its existing final binary bytes, cross-platform
agent/helper/runner downloads, detached sidecars, Windows aliases, native-agent
entrypoint, UID handling and health configuration. Large regular payload files
must occur in only one retained filesystem layer per path. Source-built copies
set ownership at COPY; the server sets executable mode there too. Prebuilt
agent/script modes are normalised in a discarded staging image, then copied
with final ownership. Signature sidecars remain non-executable. Final alias
ownership changes touch links only, never recursively copy up regular payload.
No download set is removed and no published tag is rewritten.

The ordinary `Container packaging` PR/main workflow uses fresh hosted runners,
read-only repository permission and identical digest-pinned immutable v6.6.0
fixture archives for base and candidate Dockerfiles on amd64 and arm64. It
compares final payload hashes, modes, owners and links, preserves runtime
configuration, rejects repeated payload paths across layers, and exercises the
real isolated server's health, default/custom UID, every bundled download's
body/signature headers and native agent entrypoint. It publishes nothing.

The shared image must start as the chart's UID and GID 1000, even
when a private checkout supplies owner-only files. Set both shell
scripts to mode 0755 on copy. The interpreter must be able to read the
entrypoint and health check before any user change. The packaging check
starts a container with `--user 1000:1000` and checks its health, data
ownership and bundled downloads alongside the two root-start cases.

Receipts distinguish Docker's uncompressed size, uncompressed layer tar bytes,
reencoded per-layer gzip bytes and fresh merged-rootfs regular-file bytes.
Reencoding is not the registry's original transfer size; mutable container data
and volumes are not image bytes. Source/mode/inventory unit controls and a green
workflow definition do not establish real image savings or reporter recovery.
Inspect both actual CI receipts, runtime results and owned cleanup before using
a measurement. The fixed older application payload tests packaging equivalence,
not the proposed application's runtime or next release's exact image size.
`TestContainerPackagingProofIsReadOnlyAndSamePayload` and the normally discovered
`test_container_packaging.py` preserve this boundary and its failure controls.

### OIDC JOSE security graph (28 October 2026)

The root graph advances only go-jose/v4 from 4.1.4 to 4.1.6 for the reachable
OIDC JWK/token parsing fixes, including GHSA-mgcc-cww5-fp2q. It becomes a direct
requirement because the new repository-owned JWK regression imports it. The
three unrelated direct/indirect reclassifications in the managed proposal are
not imported. Exact module and go.mod checksum pairs are added without pruning
old records. The compiler, go-oidc, SQLite/libc, all other versions and all
install/update/deployment interfaces remain unchanged.

`scripts/tests/test-hot-dev-runtime.sh` rejects a downgrade below 4.1.6; the
normal API suite owns the real consumer and bounded-key controls documented in
security-privacy. Exact committed-graph acquisition, a fresh matching worker,
read-only resolution/module verification and a genuine embedded server build
are still required. A manifest edit, static floor or acquisition receipt is not
runtime compatibility, installed login recovery or a shipped security fix.

### Mechanical stable patch source admission

Stable-regression patches are the sole main-only release exception. The release
train selects complete main pull-request merge results that GitHub records as
closing labelled issues, once per fix, in merge order. A disposable checkout
starts at the current stable tag, skips only genuine content conflicts and keeps
all `.github/workflows/` and `scripts/release_control/` bytes that shipped that
stable, even where a selected fix edited them. Those controls are tested against
the stable source, while main's assume main's source. Only `stable_patch.py` and
its test come from the fixed main cut. No unrelated source is added. The patch's
exact Enterprise pair stays at the one shipped by that stable.

`scripts/release_control/stable_patch.py` records and independently reconstructs
that selection. `create-release.yml` runs reconstruction before payload creation.
It rejects wrong tags, out-of-order or foreign merge results, changed controls
and every extra non-metadata source byte. Version-bound `release/vX.Y.Z` targets
are admitted by `control_plane.py` and `release_snapshot.py`; reviewed head,
canonical repository, merged target and ancestry checks remain mandatory. Only
rc.1 and its unchanged stable promotion use the new path. Minor releases and
historical line mappings retain their existing source rules.

The public guard proves source composition, not GitHub label collection, signing,
installation, publication or host activation. The train's independent patch state
owns selection, bounded retries, soak, abandonment, retirement and keeping the
weekly minor's clock and progress unchanged.

The independently required `governance` context must be produced for preparation
PRs targeting `release/v*` as well as `main`, including metadata-only promotions.
Canonical Governance runs on those PRs and branch pushes without path filters,
with its existing read-only permission and public checks. Private credentialed
governance remains post-merge only. A missing required context stays pending in
the train; branch admission does not remove or synthesise a required check.

Slow collection cannot reserve an obsolete base or consume fixes after the
48-hour cut boundary. The train rechecks the current stable's tag/source and
minor-anchored clock at reservation and before later RC preparation, merge and
dispatch mutations. A superseded/late reserved cut is abandoned without
changing the independent minor's state.

Both normal activation and activation-only recovery run the source-bound
`stable_patch.py activation-check` immediately before their publication PATCH.
It reads the exact candidate manifest, complete bounded published-release
inventory, base-tag commit and the minor's actual publication date. A newer
stable, changed base or unknown/failed evidence stops publication. Arrival at
the 48-hour boundary also stops a new rc.1 cut, never the unchanged promotion
of an already-cut, soaked patch: the cut rule is not an extra promotion hold.
A recent patch cannot reset the minor clock. This is a final
read-before-write fence, not an atomic cross-workflow provider transaction;
existing activation identities, quarantine and immutability checks remain.
Minor/beta and historical-line paths gain no new patch gate.

### Unraid boot replacement preserves operator work

Agent setup/upgrade replaces only complete exact generated top-level go entries.
Unknown/compound/foreign launches and launch-like data remain untouched and
require reconciliation. The writer checks the staged bytes for NUL before
normalising CRLF. It parses the input, each proposed launch boundary and
the result without execution. A here-document or trailing continuation
must not consume an inserted launch. The writer compares the original
before rename on the boot filesystem and checks the final bytes. Existing
modes and unrelated jobs survive.
Linked/incomplete/malformed content, pending recovery and failed writes or
readback cannot be reported as reboot persistence. An initial failed write
retains its staged candidate; no blind retry overwrites that evidence.

Boot media may be FAT: no chmod operation or executable go file is required;
rc.local consumes go through bash. Existing Unix modes are preserved where
supported, without inventing FAT permission semantics. The real registration
caller exits on failure before starting the watchdog or printing success.
Recovery files remain, but the earlier stop means a running agent is not
guaranteed. `TestInstallSHUnraidBootReplacementPreservesUnrelatedJobs`
checks a shell that gives no warning about a missing here-document delimiter
and checks that binary content never reaches a line reader. The fixtures
cover private boot files. Native flash updates and reboot recovery require
separate evidence.

### Manual bootstrap transport remains HTTPS-only

The generated manual update helper restricts curl's initial protocol and every
redirect to HTTPS for both the installer and its detached signature. The
existing disabled ambient curl configuration, connection/total deadlines,
private temporary files and pinned SSH signature verification remain required.
A download or protocol refusal stops before installer execution, removes owned
bootstrap inputs and cannot report a completed update. HTTPS asset redirects
remain supported; transport authentication does not replace signature checks.

`TestRootManualUpdateHTTPSOnly` executes the emitted helper with real curl,
locally authenticated TLS and a real fixture SSH signature. Its initial-HTTP
and installer/signature downgrade controls require zero plaintext requests,
while direct and redirected HTTPS deliver the signed installer and exact
arguments. Existing deadline, invalid-signature, allocation and cleanup controls
remain mandatory. The native systemd recipe's closed transport adapter admits
only the new exact envelope. Channel-preference tests use that same HTTPS-only
envelope and require the invalid-signature control to fetch both inputs and
reach the actual SSH verifier, rather than pass on an unrelated adapter error.
These offline transport controls are not signed
published-artifact, native systemd or original LXC recovery acceptance.

### Manual update helpers retain the running reader

`install.sh setup_update_command` stages the manual update helper beside its
configured destination, validates Bash syntax and sets mode `0755` before an
atomic no-directory-target replacement. The installer must not truncate the
helper inode: an older `/bin/update` may still be reading it while waiting for
the signed installer to finish. That reader, its remaining commands and its
cleanup trap keep the original bytes even when the replacement has a different
length. The new helper keeps the existing signature, channel, path and argument
contracts; no service, data, rollback or automatic-update consent changes.

Allocation, partial write, mode, syntax or replacement failure warns and returns
success for this optional setup, preserving the previous helper and removing
only this invocation's staging file. A directory occupying the helper path is
not a destination directory for the staged file. An unwritable destination
still cannot abort the surrounding installer after it has stopped the service
(the existing #1630 guarantee).

`TestManualUpdateHelperPublication` in
`scripts/installtests/root_install_sh_test.go` runs the actual renderer under a
private umask, replaces a script with a live Bash reader and unread commands,
checks its open file descriptor and cleanup, and injects each preparation or
replacement failure. Existing emitted-helper signature/channel/download and
read-only-path tests remain required. These ordinary-user filesystem controls
are not signed native install/upgrade/rollback or customer recovery acceptance;
the observed published-pair lifecycle failure retains its own result.

### Telemetry schema release disclosures follow receiver compatibility

`docs/releases/TELEMETRY_SCHEMA_V19.md` carries the extended-history telemetry notice for
inclusion in the first release containing schema v19. Source landing neither
deploys the compatible license-server receiver nor releases upgraded clients.
The reporter exposes missing receiver columns and pre-v19 clients as unknown
coverage, never as evidence of zero use. Existing telemetry opt-out, ID rotation
and retention are unchanged. Payload details belong to security-privacy.
`docs/releases/TELEMETRY_SCHEMA_V20.md` likewise carries the reporting outcome
and repeat-use notice for the first schema-v20 release. Schema and tally
availability gate measurement, including unknown old receivers and clients.
The telemetry privacy tests pin both notices. These disclosure files use the
telemetry release-disclosure proof route, rather than changing release promotion,
artifact dispatch, opt-out, pricing or customer entitlements.



### Issue metadata checks before publication (14 October 2026)

Build and Test runs the locked issue parser and silent-triage policy tests on
proposed source, not only after publication when an issue event obtains its
write credential. Parser/test/manifest changes, issue templates, triage guidance
and every workflow read by the policy tests admit the check. Missing bases admit
it too; complete receipt-only ranges and unrelated inputs do not. Guidance-only
changes still run it even when application runtime checks are inapplicable.
Mixed source or dependency ranges retain every existing runtime/audit check.

The bounded hosted job uses Node 24, read-only repository permission, checkout
without persisted credentials, no dependency cache and a locked install without
lifecycle scripts. Both install and test failures propagate; no App token,
issue mutation, tolerant exit or production operation belongs to this job.
The separate issue-event pre-token test remains mandatory and unchanged.

`TestCIIssueMetadataUsesSourceOnlyTriageChecks` executes the actual workflow's
classification and recipes through `test_ci_browser_proof_only.py`, including
real Git whole-range/lookalike controls and install/test failure exits. Actual
locked parser tests remain independently required. These source controls do not
establish a hosted pass, live issue classification or reporter resolution.

### Unraid/QNAP removal retires exact boot entries and confirms watchdog quiescence

The Unix uninstall caller selects these platforms from their vendor/installed
footprints, not from an ordinary recovered Linux state directory or QNAP state
finder alone. Existing exact state-removal authority must select the wrapper's
state directory. Regular root-owned files and parents are required; FAT boot
volumes cannot be assumed to implement Unix chmod semantics. Unknown wrapper
ownership and missing observation tools refuse before mutation.

One complete bounded boot-file parse admits only the exact generated Unraid
launch or canonical QNAP deferred block/legacy direct launch for that wrapper.
The QNAP set includes the three entries stable v5 installers wrote: the direct
launch of v5.1.15 to v5.1.28 and the deferred blocks of v5.1.29 to v5.1.31 and
v5.1.32 to v5.1.36. The deferred block of the v6.0.0 previews is still refused.
All duplicates retire; unrelated entries (including co-installed names and
legacy Telegraf) remain. Foreign/indirect targets, partial or changed blocks,
linked/non-regular files, binary/incomplete content and over-1-MiB files refuse
without evaluating or disclosing their text. The original remains in a private
`.pulse-removal.*` recovery directory outside the active boot namespace through
remote confirmation. A changed source during staging or a concurrently created
file, directory or symlink refuses without clobbering it; interrupted staging
retains the actual original and never restores automatic activation. New boot
content uses no-clobber file creation, compatible with FAT without hard links;
this is not an atomic whole-content swap or a lock against external root writers.

On QNAP, process evidence comes from `/proc` when `ps` identifies itself as
BusyBox, whose small builds have no `-o`. A live process that cannot be read
there refuses too.
Complete bounded kernel evidence returns only numeric IDs and roles. Only exact
selected watchdog/collector processes receive checked TERM, watchdog first,
with independent absence observations. Editor sessions, backup wrappers and
co-installed names are not targets. Relative/foreign same-name processes or
unattributable QNAP deferred autorun or live Unraid go shells refuse instead
of signalling another boot owner. A live go shell may already hold later boot
commands in memory; editing its file cannot establish quiescence. Unraid's
`rc.local` executes the `fromdos` copy `/var/tmp/go` (`/var/tmp/go.safemode`
in safe mode), so for a go file with a `#!` line the kernel names that shell
`go` or `go.safemode`, not `bash`. A process with either name, or a shell,
that has `/boot/config/go`, `/var/tmp/go` or their `.safemode` forms as a
whole argument is that owner. A `go` process naming none of them, such as a
Go toolchain, is not. A go file without a `#!` line runs in a forked copy of
`rc.local` and is not recognised. Hosts installed before the detached go
entry keep such a shell blocked on the old foreground wrapper line.
`TestInstallSHNASRemovalTreatsLiveUnraidGoShellAsUnknownOwner` pins those
roles on Unraid and QNAP. Failed/diagnostic/duplicate/empty reads and ignored/refused signals
retain identity, credentials, trust and recoverable files. QNAP mount and
unmount each have checked bounded results, including cleanup after partial mount.

Whole boot/process and applicable init-manager quiescence closes again before
same-instance server removal and before local erasure; late activation refuses,
even after remote removal succeeded. NAS paths do not subsequently run the
unchecked global pkill or delete arbitrary discovered QNAP state/whole legacy
Unraid directories. Successful/absent/repeated removal still requires complete
fresh observations. No automatic restart, credential churn or transport-policy
change follows a partial operation.

`TestInstallSHNASBootOwnersQuiesceBeforeRecoveryErasure` requires all eighteen
actual-function/full-uninstall caller controls in `agent_nas_teardown.py`. The
boot filesystem transformations are real private user operations; flash/kernel
faults are closed models. Two generated watchdog/child controls use real private
ordinary-user processes, not appliance mounts or root services. Native signed
Unraid/QNAP/Linux/PowerShell, TLS/identity/repetition/cleanup and containing
publication remain separate obligations; this source proof does not resolve
#1099 or claim installed restoration.

### Unraid boot entry starts its watchdog detached

Unraid's `rc.local` runs `/boot/config/go` to completion, and the generated
`start-pulse-agent.sh` wrapper is an endless watchdog loop. The installer's
`go` entry (`render_unraid_go_launch`) therefore backgrounds the wrapper with
its output redirected. A foreground launch never returns, so every line kept
after the Pulse entry, such as swap or a hosts entry the agent needs, never
runs and the host reports as down after a reboot. Installation replaces only
the `# Pulse Agent` marker and command lines that name a `start-pulse-agent.sh`
wrapper or this runtime binary outside a comment, which covers earlier
foreground, hand-edited and old-location entries; a comment is set aside only
when it is certain to be one. A launch reached only indirectly, such as a
relative path after `cd`, is not detected. Other lines that mention
pulse-agent, comments and co-installed agents stay. Line endings become LF, as
Unraid's `fromdos` makes them before running `go`, and a replacement that would
leave `go` unparseable is refused with a warning instead. Removal admits the
detached entry and the earlier foreground form for the selected wrapper.

`TestInstallSHUnraidGoEntryDoesNotBlockLaterBootLines` executes the generated
`go` with its output on a pipe and requires it to return, release the pipe, run
the next line and start the wrapper; a planted foreground entry must hang the
same harness. `TestInstallSHUnraidGoEntryReplacesOnlyPulseLaunches` pins the
replacement, the syntax refusal and the removal filter's admission of the
written entry, and the NAS teardown controls render their Unraid entry through
the same emitter. These are private bash fixtures, not native Unraid boot
acceptance.

### TrueNAS SCALE removal retires every owned middleware boot task before recovery erasure

The [agent lifecycle removal contract](agent-lifecycle.md#truenas-scale-removal-retires-every-owned-middleware-boot-task-before-recovery-erasure)
owns this manager's activation, quiescence, recovery-retention and erasure
requirements, including the registered source controls and native-qualification
boundary. The deployment entrypoint must preserve that contract.

### DSM Upstart removal retains recovery until automatic activation and the job are absent

The [agent lifecycle removal contract](agent-lifecycle.md#dsm-upstart-removal-retains-recovery-until-automatic-activation-and-the-job-are-absent)
owns this manager's activation, quiescence, recovery-retention and erasure
requirements, including the registered source controls and native-qualification
boundary. The deployment entrypoint must preserve that contract.

### FreeBSD rc.d and SysV removal retains recovery on unknown or live state

The [agent lifecycle removal contract](agent-lifecycle.md#freebsd-rcd-and-sysv-removal-retains-recovery-on-unknown-or-live-state)
owns this manager's activation, quiescence, recovery-retention and erasure
requirements, including the registered source controls and native-qualification
boundary. The deployment entrypoint must preserve that contract.

### OpenRC removal retains recovery on an unconfirmed manager result

The OpenRC agent-removal path must finish stop and all-runlevel disable with
independent status/inventory readback before server deregistration or local
mutation. A failed, partial, diagnostic-bearing or unknown observation cannot
be treated as absence or retried for a more favourable sample. Teardown rechecks
after the remote operation, before any recovery directory is deleted, so a late
manager refusal retains local recovery even if remote removal completed.
Known absent/repeated removal requires manager and process-absence evidence;
no unrelated init file, service or runlevel is removed. No failed partial stop
is restarted automatically and no credential or transport authority changes.

The registered `scripts/installtests/install_sh_test.go` artifact requires all
twelve `agent_openrc_teardown.py` production-function/caller controls, including
custom runlevels, stopped/refused/unknown states, post-remote refusal, exact
cleanup ordering, path exclusions, and real bounded timeout-child termination.
The manager and transport are closed models, with deletion confined to owned
private files. Required containing CI, native OpenRC compatibility, real saved
install/TLS, Windows and other-manager acceptance remain separate; this does
not establish published or installed Linux/PowerShell #1099 recovery.

### Linux agent removal native boundary

The existing Unified Agent Native Verification job now runs the unchanged Unix
removal functions against actual systemd on its fresh public hosted Linux x64
and ARM64 runners, before acquiring compiler/frontend dependencies. Its fixed
private fixtures cover refused stop/read/revocation, socket/batch activation,
observed quiescence, recovery-file retention, confirmed deletion and repeated
absence. The exact source, extracted-function digest, per-phase independent unit
and prior-process observations, file-retention verdicts and terminal cleanup are
retained in a seven-day bounded JSON artifact even when the native command fails.
No default-Pulse unit, existing installation, worker/self-hosted host, service
credential or production endpoint is admitted; root execution belongs to that
new hosted VM only. No missing or green-only receipt establishes acceptance.

`TestNativeAgentRemovalSystemdRecipeRuntime` requires discriminating portable
lab/recipe controls, including rejected worker admission, preserved pre-existing
units, missing/duplicate observations, successful commands without actual active
identity or quiescence, omitted final batch readback and failed cleanup. The
native result still requires the containing job's terminal artifact and logs.
Runner revocation is deliberately a closed fixture, not authenticated transport
proof; signed installed-agent/Windows/service-manager/customer recovery remain
separate. See the agent-lifecycle contract for the exact fixture boundaries.


### Agent systemd teardown refuses unobserved stops and activation sources

`scripts/install.sh` must not discard unit files, helper credentials or runner
recovery state merely because stop/disable was attempted. It uses a five-second
read/stop/disable deadline with a one-second kill bound, requires complete
diagnostic-free combined property reads, and independently confirms inactive,
non-enabled units. Genuine absent/inactive units require no stop or disable.
Known masks remain masks; unknown/transitional/refused or still-enabled state
blocks deletion. The completion sentinel preserves trailing blank diagnostics.

Full uninstall reconciles collector, runner and both helper activation units
before server removal or process mutation, then each shared teardown function
checks its own complete affected set before erasure. Runner revocation still
requires the exact saved credential and a successful durable server result.
Failure retains local recovery files and reports the service-state reconciliation
needed next, without claiming a partial stop was restored or automatically
starting anything. Missing-URL refusal, caller-owned token-file retention,
signature/TLS policy and non-systemd platforms are unchanged.

The registered `scripts/installtests/install_sh_test.go` removal-state artifact
executes `agent_systemd_teardown.py` production-function refusal/ordering controls
and `agent_uninstall_state.py` caller controls. A hanging private systemctl double
also exercises the actual timeout and verifies its child is gone. Native service
and installed/removal acceptance remain separate from these confined controls.

### Unix removal retains credentials when connection recovery is incomplete

The [agent lifecycle credential-removal contract](agent-lifecycle.md#unix-removal-retains-credentials-when-connection-recovery-is-incomplete)
owns credential detection, same-instance confirmation, caller-owned token files
and recovery retention. The deployment entrypoint must preserve those rules and
the distinction between confined source controls and installed acceptance.

### Docker server update plans preserve the saved deployment

The existing update-plan API and banner's copyable instructions must not guess
the container name or a replacement command without the operator's deployment
definition. The Community Docker plan provides only a shell-literal image pull;
it then requires a consistent private mounted-data backup, the previous image
and the original Compose, saved run or container-manager definition. Recreation
keeps mounts, ports, environment and restart policy, affects only Pulse and uses
the actual service/container name. A failed pull leaves the running container
unchanged; a second Pulse must not share its data. Installed image, version and
health need readback, and image rollback alone cannot undo data migrations.

Configured image repositories and the version remain one literal POSIX shell
argument, including quotes, substitutions, whitespace and newlines. No backend
shell execution, automatic Docker apply, schema change, guessed stop/remove/run
or Compose mutation is added. The Pro edition still withholds Community pulls
and uses its private digest-pinned broker/portal route.

`TestDockerUpdatePlanPreservesSavedDeployment`, the real-shell
`TestDockerUpdatePullInstructionIsLiteral` controls (a function replaces Docker,
never a daemon), and `TestHandleGetUpdatePlan_DockerSavedDeployment` verify plan
safety and the actual JSON handler path. These are source/recipe proofs, not a
native Docker upgrade, published availability or an installed recovery result.

### Server service discovery cannot short-read or default after an unknown inventory

The server installer consumes one bounded, complete `systemctl list-unit-files`
read for the exact historical `pulse-backend.service` and `pulse.service` names,
with paging and truncation disabled. It preserves legacy-backend precedence,
including masked units, and explicit custom-instance selection. Successful
absence (or a non-systemd installation) permits the default; failed, timed-out,
partial, malformed, duplicate, impostor or unknown-state inventory does not.
This avoids an early pipe close hiding an installed legacy service under
`pipefail`. Discovery itself never stops, enables or unmasks a unit.

Successful absence is what systemd reports on a fresh host: `systemctl
list-unit-files` exits 1 and prints nothing, on stdout or stderr, when none of
the named unit files exist. The installer, the unattended updater and the
auto-update mask check share one inventory read that accepts exactly that
silent exit 1 as an empty inventory from one complete combined stdout/stderr
read. A timeout, a signal, any other status, or an exit 1 that carries
output or a message remains a failed inventory. The fixture doubles must model
that status: a silent exit 1 is absence, an exit 1 with a message is failure,
and `systemctl --root` over an empty unit root exercises the real status. A
double that reports absence as exit 0 hides the defect that made every fresh
install refuse. A failed first observation must not be replaced by a later
silent read: both producers retain its message and refuse without querying
again. The registered installer and unattended-updater Go fixture hooks keep
the fresh-host, failed-first-read, other-silent-status and nonempty-blank-line
controls mandatory; command substitution must not trim a nonempty failed read
into apparent silence. Both readers retain the fixed five-second deadline and
one-second kill grace. No extra query or retry is introduced.
The installer hook still exercises the real empty systemctl fixture where
available. This does not establish native installation or an LXC stop cause.

The standalone unattended updater uses the same bounded name/state admission
before passing its explicit service identity to the installer. It checks the
command-substitution result separately from local variable declaration, and
refuses unknown inventory before observing prior-active state, creating backup
files, downloading/invoking the installer or installing a restart trap. An
installer-only repair cannot cover this earlier explicit-name handoff.

Existing-install detection distinguishes an unavailable inventory from no
installation. Main, archive/source replacement, unit creation, removal and
reset propagate the refusal even when a caller disables Bash errexit: no
default-based service operation, fresh-install fallback, live executable
replacement or destructive removal follows that refusal. Admitted executable
staging and existing stop/readback/recovery safeguards remain unchanged.

`TestRootInstallServiceDiscoveryFailsClosedWithoutShortReads` executes the
actual shell functions and callers with confined command doubles, a
deterministic pipe-buffer control, fake versioned archive/build inputs and an
optional real `systemctl --root` inventory. Only the unit-writer test relocates
its fixed output path. It proves selection and refusal propagation, not release
signature trust, real compilation, native systemd restart, an LXC stop cause or
installed update/recovery. Those remain separate operational evidence.
`TestAutoUpdateServiceDiscoveryAndInstallerHandoff` uses the same fixture to
execute the actual unattended helper's selection and
`perform_update` entry/handoff with a fake installer, including timeout and
failed/partial inventory before any service observation or installer call.

### Installer updates must leave Pulse running

- The installer and the unattended helper wait 100 seconds for `systemctl stop`,
  longer than the server's 30-second drain and systemd's default stop deadline.
  A unit left `failed` with no main process counts as stopped.
- A unit in systemd's `auto-restart` substate has no process and may be stopped
  and replaced. The unattended helper accepts a release only after it has run for
  30 seconds without restarting, and otherwise restores the previous binary.
- Helpers up to v6.11.1 restore it only once the unit is `inactive`, and one of
  them runs the first update to any later release. When the new release will not
  start, an installer run by the helper therefore stops the unit and clears its
  failed state before it exits with an error. An installer run by hand, or by the
  `update` command, leaves systemd's own retries in place.
  Proof: `test_failed_start_is_left_stopped_only_for_the_automatic_updater` and the
  `failed-start-*` phases of `auto_update_systemd.py`.
- An installer that ends between stopping and starting an active Pulse queues a
  start on exit. An automatic run that finds the selected version installed but
  stopped, or with an older `VERSION` file, installs it again. A disabled or
  masked Pulse and a source build are left as they are.
- The update unit allows an hour (`TimeoutStartSec=3600`), so a slow download of
  the 300 MB archive can finish.
- Reinstalling or updating from source rewrites the service unit with the port it
  already used.
- An update that fails before the binary is replaced removes the configuration
  snapshot it took.

### Unattended restoration requires observed service state

Before backup, download, installer invocation or restart-trap setup, the
standalone helper requires one complete successful observation of the exact
selected unit's LoadState and ActiveState. Loaded and masked units are admitted
only in settled active, inactive or failed states; missing, partial, duplicate,
failed, timed-out, unavailable or transitional observations refuse the update.
A failed is-active call is no longer treated as evidence of prior inactivity.
Discovery, explicit identities, masks, consent and stable/signature admission
retain their existing contracts.

After an attempted installation, rollback replacement requires an observed
inactive unit, or a bounded successful stop followed by a fresh inactive
readback. Successful stop submission alone does not permit file replacement.
Unknown/unsettled state retains the verified private backup, preserves the
current destination bytes, suppresses restart and reports manual reconciliation.
A post-install observation failure is not permission to start or roll back.
The prior-active backstop starts only a freshly observed stopped/failed unit;
it never starts a unit on a failed read. Restoration still stages and compares
all saved files, uses atomic destination replacement and restarts only when
prior activity was established. Incomplete restoration/start leaves the backup
and fails; no new automatic retry, unmasking or config/data rollback is added.

`TestAutoUpdateServiceStateFailsClosed` executes the production helper with
private versioned file fixtures and an external confined manager, including
real query/stop deadlines, successful/no-op/refused stops, failed readback,
prior-state restoration and late unknown state. The existing signed transaction
matrix and smoke controls retain their cryptographic, metadata and return-trap
coverage. These are source/fixture controls, not native systemd/LXC recovery,
published installer trust, #2785's stop cause or installed acceptance.

The helper records the installer and log collector's separate observed exit
statuses immediately after their pipeline, before logging or recovery can
overwrite them. The collector drains installer output even after a log-write
failure, retains the first failure across later successful writes, and includes
a final line without a newline. It must not close the installer pipe early or
admit an update because a later write hid missing diagnostic evidence.

The production `log()` primitive attempts both its system logger and stdout
sinks and returns the first failed sink's exit even under a conditional caller
that disables Bash errexit. A successful stdout write cannot conceal a failed
logger write, nor a successful logger conceal failed stdout. Confined controls
keep `log()` intact, substitute only the external logger and exercise closed
stdout; the connected collector control drains more than a pipe buffer through
an early, later or final unterminated-line logger failure, records both pipeline
exits and preserves the existing verified restoration/prior-active rules. These
controls do not establish a host journal's availability or #2785's stop cause.
A failed collector does not establish installer failure; zero exits establish
pipeline completion only, not version, service or update acceptance.
The existing signed transaction and confined service-state tests
cover installer-only, collector-only, simultaneous and successful exits,
early-write failures followed by success, complete pipe draining and
unterminated final evidence with unchanged prior-activity, mask, backup and
restoration safeguards. These facts
cannot reconstruct exits or signals from an earlier interrupted attempt, or
identify who stopped a host.

### Active service state cannot stand in for the running executable

After installed-version and active-state verification, the unattended updater
compares the selected executable with the actual Linux `/proc/MainPID/exe` bytes.
Two complete, bounded observations of the exact unit's LoadState, ActiveState
and positive MainPID must surround that comparison and retain the same active
PID. Successful recovery of a previously active unit has the same requirement
before releasing its rollback backup. After the second manager read, the same
selected installation path must still be a regular executable whose bytes match
that process. An unchanged PID cannot hide a replaced, removed, non-executable
or redirected destination during readback. This is a bounded readback fence,
not an atomic lock against all later external writes. Equivalent bytes at a
custom or symlinked path are admitted; replacing an old process's on-disk path is not proof that
that process uses the replacement. A broken primary executable never falls
back to an unrelated legacy file.

Missing, duplicated, extra, failed or timed-out observations, an unavailable or
different executable, a zero/malformed PID, or an identity/activity change leave
the backup retained and current service alone for manual reconciliation. They
cannot claim update/restoration success and grant no additional start, stop,
rollback, mask/permission change or retry. A previously inactive unit that
remains inactive still needs only installed-file verification; if it becomes
active, its actual running executable must be checked too.

`TestAutoUpdateServiceStateFailsClosed` requires the production-path success and
restore refusal controls. `TestAutoUpdateRunningExecutableIdentity` requires
Linux owned-process byte/readback/deadline controls: they run a private
executable, atomically replace its path and inspect its real `/proc` entry.
The final-read drift control changes primary, legacy and symlinked destinations
during the second manager observation and requires uncertainty, while equal-byte
atomic replacement remains accepted. It also checks that the selected mutation
actually occurred; a failed fixture write cannot substitute for drift refusal.
They do not use a native manager or install Pulse. Existing signed/manager-double
matrices keep that distinction explicit. The containing hosted systemd recipe
supplies real-Pulse/source/native evidence; this source repair alone establishes
neither that result nor #2785's stop cause, published historical upgrade, timer
sandbox or authenticated browser recovery.

### Current-source unattended transactions have a native CI check

After the same checkout's production frontend, backend build and vet, ordinary
Frontend CI links two real server executables with **synthetic** v0.0.1/v0.0.2
version ldflags (skipped only on classified `component_only` main pull requests
where `go_compile == false` and zero Go or installer/script files changed, while
real-embed `go build`/`go vet` still runs and `main`, release, backend, and mixed
runs keep both `auto_update_systemd.py` and `check_notification_runtime.py`
unconditional). On that fresh GitHub-hosted VM, `auto_update_systemd.py` uses
real installer archive staging, unit/helper writers, the unattended transaction
and generated manual recovery helper. It observes actual systemd load/activity,
mask/enablement, installed and running executable hashes, healthy served version,
persistent-file hashes, restoration mode, backup disposition and owned cleanup.
Seven phases cover forward/manual reverse, failed active/inactive/masked installs,
invalid signatures and an incomplete restore that retains its backup without start.

The independent active-runtime oracle brackets its process-byte read with two
matching systemd observations after API readiness, including load, activity,
positive decimal PID and mask/enablement. Both the running executable and the
final installed executable must match the authenticated fixture hash, not just
each other. A changed/failed observation, disappearing process or destination
drift refuses the phase without any service-control action. Portable
`test_runtime_readback_rejects_post_comparison_drift` controls reject each drift,
including equally wrong running/installed bytes; the Go harness requires its
completed verdict. These are acceptance-oracle controls, not a native systemd
result or evidence of the cause of a customer interruption.

The test uses signed local archives/installers and an ephemeral test signer.
The signer is newly generated in this attempt's private directory, must be an
executor-owned regular file and receives an explicit verified `0600` mode before
the first signature. Existing keys/symlinks, wrong ownership/type and failed mode
changes stop before account or service writes; production source pins and OpenSSH
permission checks are unchanged. Only fixed fixture download transport and
private temporary-file placement are adapted. No network fallback, manager/sleep
double, production credential, release publication or container-detection bypass
is admitted by the native runner. The real unit keeps ProtectHome, PrivateTmp and
ProtectSystem; its fixed owned `/opt/pulse-source-native` lab avoids hidden home
and private temporary paths. Existing units/scratch refuse before mutation, and
cleanup removes only objects created by this attempt. Compiler and root-command
failures stay gating under the existing job's deadline; a seven-day closed receipt
contains source/binary/output hashes, all phases and cleanup, never signer keys,
persistent contents or raw application/installer logs.

Failed commands and assertions name their fixed preparation or transaction
operation. The original transaction's `command_failure` is preserved before
cleanup runs, and a cleanup command failure is retained separately under
`cleanup.command_failure`. A successful cleanup must not label the earlier
transaction failure as its own; an assertion or cleanup-only failure must not
invent an executed transaction command. Timeout facts remain distinct from a
later numeric cleanup exit, with no stale output hash attached. Neither these
labels nor completed owned cleanup diagnose why an update failed or accept a
native phase. `test_primary_command_survives_successful_or_failed_cleanup`,
`test_primary_timeout_is_not_replaced_by_cleanup_exit`,
`test_assertion_and_cleanup_only_errors_do_not_invent_primary_command` and
`test_successful_receipt_retains_no_failure_record` drive the actual receipt
producer with real confined failing/timeout children and no native manager;
the registered Go harness requires every portable verdict. Raw command output,
private fixture contents, argv and paths remain outside these observations.

The private fixture disables telemetry and binds the existing service to loopback;
it exposes no test server on the hosted VM's external interface.
Before compiling the native pair, CI requires the exact checkout head and no
tracked-source delta, not merely a plausible commit label after frontend preparation.

`TestAutoUpdateNativeSystemdHarnessContracts` checks the exact recipe, admission,
closed transport, real local signatures and phase refusals, and runs the connected
source/archive/recovery orchestration with an explicitly confined manager/account/
unit-path double and tiny ELF fixtures on Linux. Both native Linux architectures
must pass that connected control. macOS agent jobs explicitly skip only Linux
server ELF execution rather than substitute Mach-O, fake architecture admission
or weaken version/signature/recovery checks. Portable signer, source admission,
recipe and recovery-oracle controls remain required there; the Go bridge rejects
an omitted control or unexpected skip. These controls are not native acceptance.
The first actually containing CI receipt/logs must establish the native result.
Even a complete native synthetic transaction does **not** establish a published
signed historical release pair, full installer main, timer-service sandbox,
authenticated browser journey, Proxmox LXC stop cause or reporter recovery.
The existing published-release routes and field owners retain those outcomes.

The native harness is owned canonical L1 runtime, even though it lives beside
installer tests. Its explicit registry route requires either the dedicated
Python harness regression file or its Go install-test bridge in the same
candidate commit; an unowned or unreachable route is not proof coverage.

### Ordinary CI compiles the backend with the same checkout's real frontend

The required `Frontend` check aggregates the complete build/audit job, the
backend/runtime job and the complete Vitest inventory on one unit-test runner. Missing,
failed, cancelled or skipped proof fails that check; only an explicit, consistent
non-runtime classification admits inapplicable checks. Each execution job retains
the 30-minute ceiling; the aggregate has a five-minute orchestration deadline.

Before installation, `frontend-build` executes the dependency-free Solid
serialization graph controls and checks the complete lock. Its pre-install
ordering and unchanged strict audit are bound to this producer, not the separate
runtime consumer. `frontend-build` installs the locked graph, performs the unchanged formatting,
lint and type checks, then builds and size-checks the production frontend. It
requires a nonempty index/assets tree and compares the complete generated
frontend and embed copy. Only that successful checkout-bound build is packed
and transferred as an immutable, one-day artifact named for this run's source
and producer attempt. The producer exports the upload's immutable artifact ID
and the packet's SHA256 separately; missing or malformed upload identity cannot
emit admission. Successful build/size/transfer phases emit the explicit admission
output for `frontend-checks`. The unit job needs source and locked dependencies
and starts alongside the build once CI classifies a code change. Both must pass
the aggregate. A failed build can still produce unit diagnostics, and a failed
audit always fails the aggregate.

The runtime job requires a single positive artifact ID and a valid producer
digest before downloading only that ID from the current run, with no alternate
run, repository or token selector. It consumes the successful producer's outputs,
never a name recomputed from its own attempt: a partial failed-jobs retry on
attempt two still consumes the untouched attempt-one producer, while a full
rerun consumes its new producer's ID and digest even when both artifacts exist.
Missing identity fails before download rather than selecting all artifacts.
It verifies the checkout and producer digest before opening the archive, rejects
entries outside the two fixed dist trees, traversal and non-file/non-directory entries,
and safely restores the complete built bytes. Missing, extra or changed embedded
files stop the phase; it never creates a placeholder or rebuilds a different
bundle. Go comes from `go.mod`; build and server/API vet retain the read-only
graph and two workers. The log records the checkout and binary digest; the
binary stays in the runner's temporary directory. Native updater and ordinary
notification/restart proof remain required with their unchanged commands and
bounded receipts. The unit job uses the existing Vitest configuration and source-bound
reporter for its full inventory. Type, build or size failures prevent native runtime
admission and fail the required frontend verdict.

`TestFrontendCIRequiresSameCheckoutRealEmbedBackend` executes the exact phase
with private assets and Git/compiler doubles, covering mismatch refusal,
declared command/ordering checks and terminal compiler/vet failures. Its transfer
controls also execute the actual pack/restore and identity-admission shells,
verify byte-for-byte round trips and reject source, digest, missing-packet and
unsafe-member controls. Confined artifact/output fixtures cover producer-one /
consumer-two retries, full attempt-two reruns and the old consumer-attempt name
selection failure; they do not reproduce hosted GitHub rerun/transport behaviour.
`TestFrontendCIBuildTransferIsSourceBound` runs those transfer controls explicitly
in the Go install-test suite, separately from compiler/asset admission. These
controls are not real compilation. `TestFrontendCIRequiresCompleteIsolatedUnitProof`
executes the workflow-order, complete-suite and actual fail-closed audit/verdict
controls in `scripts/tests/test_frontend_workflow_order.py`, including execution
of the actual pre-install Node test/check recipe so a stale workflow selector
cannot escape this registered proof route. `TestFrontendDependencySecurityAuditsAreRequired`
executes the portable workflow and audit-runner contract in
`scripts/tests/test_frontend_dependency_audit.py`. Change frontend audit and
unit-runner assertions there. Changes to installer test sources still admit
the native platform matrix. The required changed-area job runs the browser
admission tests on every pull request. Changing those tests alone does not
start Core E2E. Changing the selector or a browser runtime input still does.
Actual containing CI checkout/phase logs
remain necessary before using the result as real-embed source proof; unrelated
stub builds, workflow success, releases and installed recovery remain distinct.

### Core E2E images are built once and admitted in the same run

The secret-free Core E2E workflow builds its existing `e2e_runtime` server and
mock GitHub images once after tier validation. It also pulls the unchanged,
committed Alpine seed pin once. Only the producer step uses a fresh Docker
client directory outside the checkout and artifact. Both builds and the seed
pull use public images without inheriting the hosted runner's Docker Hub login.
An existing directory fails the step before Docker runs.
The stable browser shards and non-mock agent
registration job load the same short-retention, current-run artifact by its
producer's immutable artifact ID; they do not select another run, image cache,
registry, credential or rebuild fallback. Local compose keeps its pinned seed
image default. Each job retains its own containers, data and browser sessions.

Before Docker load, the helper verifies the producer job's manifest digest,
exact checkout and run, a run attempt no later than its own, committed seed pin,
three fixed image IDs, archive size and archive digest. Re-running only the
failed jobs keeps the producer job and its outputs from an earlier attempt, so
that attempt's bundle is admitted. After load it verifies Linux amd64, the producer's
image IDs and source revision labels on both built images. A missing, changed,
foreign or failed bundle stops the job. Failed production stops fan-out and
fails the final verdict. Every stable shard and agent registration must pass.
Browser acquisition and test deadlines, probation rules, registry
pins and production/release paths are unchanged. Provider refusals stay terminal:
there is no login, alternate registry or pull retry.

`scripts/tests/test_e2e_test_images.py` exercises real tar/gzip/hash/filesystem
production and admission with a Docker command double, exact command arguments,
source/run isolation, reuse in a later attempt, refusal of a later or malformed
attempt, changed/truncated/oversized/symlink bytes, wrong
platform/revision/image IDs, terminal failures without replay and fail-closed
workflow fan-out/verdict mutants. This is source and orchestration proof, not
real Docker execution, hosted artifact transfer or a completed user journey.
Containing hosted production, load/start and all journey verdicts remain the
operational acceptance result. These images are not release artifacts.

The native immutable-base check recognises both a literal full Alpine pin and
the exact `${PULSE_E2E_SEED_IMAGE:-<full-pin>}` compose default used by that
same-run bundle. Its pin-form controls reject arbitrary variables/operators,
missing, mutable or malformed defaults and partial digests. This reconciles
the native source check with the existing compose expression; it changes no
image, Docker admission, installer behaviour, deadline or required CI gate.

Every native Unix job executes these uncached source-only image checks after
Go setup and before Node setup, frontend dependency acquisition/build or native
runtime tests. A pin failure stops that job before those prerequisites; this
preflight needs no generated frontend assets. Passing source still builds the
real frontend and runs the unchanged exhaustive installer inventory, helper and
agent tests and native execution. `TestNativeAgentRejectsBrokenImagesBeforeFrontendPreparation`
guards ordering, all-Unix coverage, bounded actual selection, terminal failure
and retention of the real frontend build. Source proof is not hosted timing or
an installed result; containing native CI remains the operational check.

### Existing auto-update timers are discovered without changing consent

Server installer timer discovery is a bounded, exact-unit `systemctl` inventory.
It compares the first field of complete rows, including their state/preset
columns, without regex matching or truncating custom instance names. A failed
inventory's output is not proof of an installed timer.

All five existing/new-install refresh consumers can therefore replace stale
auto-update assets when a timer exists, without enabling/starting it or changing
`system.json`. A configured timer or updater masked by a `/dev/null` symlink is
an explicit operator stop. Before any asset staging, the shared writer also
reads the effective state of both exact units using a bounded successful
`systemctl` inventory. Persistent and runtime masks anywhere in systemd's unit
search path retain the mask and every existing helper/unit/configuration asset,
even when an `/etc` destination would shadow a `/run` mask or the caller's
configured paths differ from the effective mask location. Failed, unavailable,
malformed, duplicate or unknown inventory stops asset replacement; a successful
empty inventory remains valid for first-time setup. This guard applies to normal
refresh, explicit setup and the sandbox-repair asset writer, without changing
service state or suggesting that enabling updates repairs a mask.
Discovery is separate from enablement; version changes still require affirmative
consent to set up automatic updates.

`TestRootInstallTimerDiscoveryReachesConsentPreservingRefresh` runs actual
discovery, installer `main` and asset refresh together for version pins, source
builds, menu updates/reinstalls and leftover fresh-install timers. Its controls
cover enabled/disabled rows, exact-name impostors, long instance names, missing/
failed/hung inventory, byte-preserved preferences and both unit masks. Real
`systemctl --root` inventories with vendor units and effective `/run` or `/etc`
masks compare the exact before/after states and complete fixture asset hashes
through all five consumers, asset repair and setup. They also retain the normal
enabled/disabled refresh controls. Where available, this real inventory reads
only a temporary fixture filesystem.
Manager operations and server installation remain doubles: this is source/flow
proof, not native systemd activation, published installation or customer recovery.

### Private, authenticated server-installer inputs

Release archive downloads and their signature sidecars stay inside the same
owner-only `mktemp -d` directory, not an unreserved filename in shared `/tmp`.
The archive basename retains exact release inference for local/LXC handoff.
Normal completion, failed download/admission and failed readiness remove only
the owned archive and sidecar and an empty parent. A deliberate `--archive`
input and its sidecar are never treated as owned download scratch.

If wget reports a file I/O error while saving the archive or signature,
name the file that failed and ask the owner to check free space and write
access before retrying. Stop before extraction. A failed download must
never be accepted as a signed release.

The piped Proxmox bootstrap downloads its installer, signature and transport
diagnostic inside a separate owner-only directory. It resolves one exact
installer URL, requires the existing pinned-key verifier, and admits the
complete installer and its matching signature before any container copy or
execution. Missing tools, metadata, signature, failed transfer or failed
verification stop that path. A caller-supplied local installer remains the
existing deliberate local-source route, not a claimed signed download.

The bootstrap's EXIT cleanup retains both owned input directories across
copy failures and interruption; it neither deletes a caller's local files nor
recursively erases unexpected scratch content. Existing archive re-verification,
architecture/version admission, staging-before-stop, service-state recovery,
timer consent and removal quiescence remain unchanged.

`TestRootInstallTemporaryInputsRemainPrivateAndAuthenticated` runs actual
staging, prefetch, download and whole-bootstrap functions with no-network and
no-host-mutation doubles, real fixture SSH signatures, permissive/normal/private
umasks, bad/missing signatures, failed transfers, allocation/readiness/admission/
copy failures, interruption and caller-owned-file preservation. These are
ordinary-user source controls, not root, native PVE/LXC or installed acceptance;
complete exact-source CI and the existing safe native routes remain separate.

### Existing-installation menu actions require exact target and intent

The root server installer's existing-installation menu admits stable/preview
targets through the same complete, published server-only release selector as its
installer and archive downloads. Chart tags, drafts, malformed metadata and
failed transport output must not become offered versions. Explicit version pins
remain a separate deliberate route; signature and archive admission are unchanged.

Without interactive input (including Docker), only a newer release in the
requested/configured channel may select an update. Selection uses the actual
available row, never an assumed option number: absent or current versions can
otherwise move preview, reinstall or removal into that number. A current selected
version is an unchanged no-op; unavailable metadata or an automatic downgrade
returns nonzero before readiness, backup, auto-update consent or any mutation.
Preview following the newest stable preserves the preview channel preference.
Beta/RC revision ordering is numeric within the same stage, so `.10` upgrades
`.9` and the reverse remains an automatic rollback refusal.

Interactive update, removal and cancellation retain their displayed meanings.
Explicit reinstall pins the known current server version rather than discovering
and installing latest; an unknown current version requires a deliberate exact
pin and still has to satisfy the edition boundary below. Removal still
requires the independent all-unit quiescence checks.

`TestRootInstallExistingMenuRequiresExactAutomaticIntent` executes eighteen
ordinary-user controls against actual sourced installer `main`, with confined
release transport and stopped mutation boundaries. They cover disappearing rows,
both automatic entry paths, channel intent, chart/draft/metadata refusal, automatic
rollback refusal, exact reinstall and deliberate removal/cancel. The same controls
fail the prior menu; they do not establish native systemd, signed installation,
published availability or customer recovery.

### Manual server updates preserve the installed edition

An existing installation must report a recognised Community version on the
first line of a successful, bounded executable probe before the standalone
installer selects a public update, including an explicit public version or a
source build. The legacy executable is consulted only if the primary path is
absent; a dangling link, non-executable file, failed probe or unrecognised
reply does not establish Community. A recognised Community development
build can use deliberate recovery without becoming eligible for automatic
version ordering.

For Pro or an unknown installed edition, a pin by itself is not sufficient.
The operator must select a local signed Pro archive and an exact version,
either explicitly or by its canonical filename. After signature and
architecture admission and before service stop, the staged executable must
report `Pulse Pro` and the exact selected release tag on its first line.
Neither the filename nor a VERSION sidecar supplies edition evidence.
Fresh-install handling and the existing replacement and recovery gates
are unchanged.

`scripts/tests/test_server_update_menu.py` covers refusal before public
release discovery and deliberate Community development recovery.
`scripts/tests/test_server_installer_stop.py` exercises primary/legacy
precedence, real SSH signature verification with a fixture key, wrong
edition and version refusal before stop, and a matching signed Pro archive.
The service observations are fixture controls, not native systemd acceptance.

### Windows replacement and removal refuse uncertain service state

Before replacing an agent binary or changing its token/connection state, and
before uninstall deregistration or erasure, `scripts/install.ps1` must confirm
the existing PulseAgent service stopped and actually removed. Only explicit
SCM not-found establishes absence. Stop completion and post-delete absence
each have a 30-second bound; stop/read/delete failures retain the old binary
and agent state and return nonzero. Deletion success while SCM still lists a
service is not completion. Local uninstall erasure errors also return nonzero,
without a success message. No forced dependent-service stop, PID kill or trust
relaxation is introduced.

The registered Windows installer tests pin both mutation boundaries, their
refusal exits and mocked production-function controls. The existing native
Windows job runs those controls under PowerShell 5.1 and then the real
install/update/uninstall lifecycle. Linux source tests cannot establish native
SCM acceptance and retain a missing-runtime skip explicitly.

### Server removal requires every affected unit to be quiescent

Both the existing-installation menu and `--uninstall` must stop and disable the
instance's update timer, in-flight update service and server before deleting any
server executable, configuration, persistent data or unit file. Default-instance
removal also reconciles both historical server names; an explicit instance name
must not touch another server's units. An applicable local sensor-proxy footprint
is quiesced before server deletion, and checked again before its own removal.

Bounded systemd reads must establish known load state, explicit inactivity and
non-enabled unit-file state. A genuinely absent inactive unit is a no-op. Failed,
empty, transitional, still-active or still-enabled observations, ignored stop or
disable, and unknown load/enablement state block deletion. All targets are read
back again after the stop sequence. No uncertain or partially stopped sequence
is automatically restarted; diagnostics require service-state reconciliation.
Configuration-removal consent in the menu is unchanged. This does not redesign
`--reset`, grant host execution or establish installed recovery.

`TestRootInstallRemovalPreservesFilesOnUnconfirmedUnits`,
`TestRootInstallRemovalQuiescesUpdaterAndAliases` and
`TestRootInstallRemovalKeepsOtherInstanceUntouched` exercise both actual sourced
entrypoints with stateful, per-test systemd doubles and confined file removals.
These include timer reactivation/re-enablement, the in-flight updater, default
aliases, masked/failed/inactive/absent units and local legacy stop refusal.
A failed legacy-key rename also propagates when invoked conditionally, preserving
the original key file rather than reporting completion after an ignored error.
`TestRootInstallSensorProxyCleanupRejectsFailedKeyReplacement` executes that
boundary. Native systemd/removal acceptance remains separate from source fixtures.

Quiescence alone is not completed removal. Both entries explicitly check every
runtime-file deletion and the bounded systemd reload, without the update-time
best-effort reload exception. Runtime paths are checked as a complete set before
deletion: unresolved, root, equal or overlapping configuration paths (including
symlinked parents) stop rather than consume recovery state in the runtime phase.
The menu retains its separate data/account choices; `--uninstall` retains its
existing full-removal intent. `--uninstall` and `--reset` name what they delete
and ask for confirmation on a terminal before touching any unit or file; only an
explicit yes proceeds, and a cancelled run exits nonzero. With no terminal, or with input and output both
redirected, they proceed without asking so automation keeps working.
`TestRootInstallAsksBeforeDeletingData` covers both entries. Account-removal failure is incomplete, not an
ignored success. Configuration/credentials are deleted last, after applicable
runtime, local legacy, reload, account and log work succeeds. Any earlier failure
retains that configuration and stops; previously removed runtime files are not
claimed restored. Failure during data deletion may itself be partial and must
not claim intact data, successful removal or automatic restart/retry.

`TestRootInstallRemovalFilesystemFailures` runs the repository-discovered
`scripts/tests/test_server_removal_failures.py` against both actual sourced
entries, directly and in conditional callers. It exercises each runtime-file
failure, real ordinary-user permission denial, reload/account/legacy/log errors,
partial data deletion, separate successful default/custom-instance removal,
declined data/account deletion and unsafe layouts. It compares retained data
bytes/modes and other-instance files. These confined controls do not establish
native installed removal, signed forward/reverse recovery or incident recovery.

### Legacy installer identity recovery is a whole-file decision

An installer recovering a pre-descriptor-helper agent-ID file accepts exactly
one bounded ID and its optional final newline. It must not accept a plausible
first line from an oversized, multi-line or NUL-bearing file. Portable byte-size
inspection precedes the bounded shell read, and every file byte must be accounted
for. Existing root-boundary ownership/mode/parent checks and descriptor-first
selection remain in force; no signature, service, token or enrolment rule changes.

`TestInstallSHLegacyAgentIDRecoveryAccountsForEveryByte` verifies normal and
maximum-length compatibility alongside rejected valid-prefix corruptions. The
Unix real-agent controls keep their independent two-second watchdog, with
process-group cancellation and separate build/probe timings. These source
fixtures do not establish signed native installation, persistence or recovery.

### New Proxmox installations leave existing workloads alone

Creating a Pulse LXC is not estate-wide legacy maintenance. The root installer
must not invoke sensor-proxy cleanup, stop/start existing guests or remove their
mount configuration before asking for installation mode, on cancellation or as
an implicit prerequisite for creating the new container. The old v4 automatic
mount rewrite is removed, not moved to a later installation phase.

Legacy sensor-proxy removal stays in the separate explicitly invoked
`scripts/uninstall-sensor-proxy.sh` maintenance procedure, with its existing
state/trust preservation, failure reporting and documented workload-interruption
warning. The new-install change neither runs that helper nor claims existing
legacy mounts are repaired. Signed payload admission and scoped install/update
behaviour are unchanged; failed new-container recovery is specified below.

`TestRootInstallProxmoxLeavesLegacyCleanupExplicit` checks the root source has
no implicit legacy-cleanup implementation. The real `create_lxc_container`
entry is exercised through a controlling-terminal Cancel, Quick and Advanced
selection and a detached noninteractive Quick entry, with every Proxmox action
an inert fixture. The selected-ID lookup remains read-only. No implicit legacy
cleanup or guest lifecycle action may precede the first configuration prompt;
Cancel must complete without Proxmox actions. Normal read-only ID collision
checks are unchanged. The separate legacy cleanup safety suite continues to own
its explicit maintenance path.

### Failed new LXC installations retain recovery state

After acknowledged container creation, any failed stage, unexpected shell exit
or interruption must leave that container and its partial installation available
for inspection. Neither the failure nor signal handler stops or destroys it.
The EXIT handler removes only this invocation's owned temporary installer/archive
inputs, preserving an earlier failure if input cleanup also fails. Caller-owned
archives/signatures and files already copied into the container remain available.
Before successful creation, the installer does not claim it owns a container.
Owned-leaf removal errors propagate explicitly through both cleanup helpers,
including conditional callers; a later successful directory check cannot hide
them. Cleanup-only failure warns and returns nonzero without replacing an earlier
installation exit. Nonempty unexpected directories are still never erased.

The dependency shell fails at the first failed required package-index or package
installation command, retains its diagnostic and returns its nonzero status;
optional timezone/sysctl adjustments remain best-effort. A failed inner installer
returns its actual exit with or without the timeout wrapper. INT/TERM return
130/143, and timeout 124 is uncertainty about completion, not a network diagnosis.
Recovery guidance must remain visible even when a signal arrives during a create,
start or copy command. It directs operators to inspect state/logs and reconcile
any still-running command before recovering inside the retained container, not
rerun the host installer and silently create a second instance. Removal is an
explicit Proxmox operation, not an automatic consequence of a failed installation.

`TestRootInstallProxmoxFailurePreservesRecovery` runs the complete production
entry, EXIT and signal handlers with inert Proxmox boundaries and an actual
dependency shell whose `/etc` writes are confined to fixture paths. Required
package, start/network/copy, inner-install/timeout, late registration/readiness
and real INT/TERM controls require nonzero exits, no completion claim, preserved
fixture state/key bytes and mode, and no stop/destroy operation. Success, optional
settings failure, caller-owned inputs and owned-scratch cleanup are positive
controls. These are ordinary-user source proofs, not native guest experiments,
signed installed forward/reverse recovery or a diagnosis of existing incidents.
The existing authenticated-input controls require exact exit143 for interrupted
bootstrap transport and exit1 for failed signature/transport admission, retaining
their no-copy/no-execution and owned-scratch cleanup requirements in both cases.

### Legacy credential cleanup needs complete inventory and preserved keys

Cluster cleanup must read the complete successful `pvesh` JSON response, validate
all node identities and resolve every address before changing any SSH key file.
Python receives its program through `-c`, not the response's stdin. Missing tools,
empty/malformed inventory, failed reads or unresolved nodes return nonzero; they
must not silently select local-only cleanup. An explicit `--local-only` remains
available on each node without cluster discovery or SSH. Local keys are cleaned
once and duplicate remote addresses once, with strict SSH host verification intact.

Both the standalone helper and `install.sh`'s presence-gated local legacy cleanup
resolve existing key paths to regular targets before replacement; dangling
links, non-file targets and failed resolution are not confirmed clean. Shared
links and peer access to their target remain intact. Local key replacement uses
an adjacent temporary file and preserves the original on allocation, output-open,
read, comparison, metadata or rename failure. Opening the output descriptor is
a separate checked operation: shell redirection failure can return 1 but is not
grep's valid no-match result. Removing an all-managed file may legitimately
produce an empty file. Only the two existing Pulse comment suffixes are eligible;
unrelated keys and file metadata remain intact. Already-clean targets are not
replaced. Owned staging cleanup failure is nonzero, including after otherwise
successful work; diagnostic wording must not promise unchanged original bytes
in that case. Private subshell traps/descriptors must not replace the caller's.
Conditional helper invocation must propagate failure, not successful removal.
No cluster/API action is added to the root installer.

Remote cleanup resolves the fixed `authorized_keys` pathname before replacing
its target; it must never replace a cluster-shared symlink with a private copy.
A dangling link, non-file target or failed resolution is not confirmed absence.
Filtering uses a separately opened adjacent staging file, checks grep's no-match
versus error status and preserves target metadata before atomic replacement.
Read, staging, comparison, metadata and rename failures preserve the target and
return failure; an already-clean shared target is not replaced. Staging cleanup
failure is also nonzero, not a successful remote removal. Strict host trust and
the existing fixed remote pathname remain unchanged.

Opted-in API cleanup likewise requires a complete valid JSON token inventory.
It does not reinterpret a failed or malformed response as empty or fall back to
a guessed table. User deletion follows only successful removal of every listed
token; unavailable tools and token/user removal failures remain nonzero through
main, including when the caller disables shell errexit. Normal local service
reload still runs after file cleanup. No new access is acquired or trust enrolled.

`TestUninstallSensorProxyClusterInventoryUsesEveryValidatedNode`,
`TestUninstallSensorProxyIncompleteInventoryNeverStartsKeyCleanup`,
`TestUninstallSensorProxyMissingInventoryToolRequiresExplicitLocalOnly`,
`TestUninstallSensorProxyKeyReplacementPreservesOriginalOnEveryFailure`,
`TestUninstallSensorProxyLocalOnlyPropagatesKeyFailure`,
`TestUninstallSensorProxyAPICleanupRequiresCompleteInventoryAndRemovals` and
`TestUninstallSensorProxyMainCannotHideAPIRemovalFailure` execute closed shell
fixtures through the repository's Go suite. Existing SSH trust and container
state tests remain necessary. These are executable source/producer checks, not
native Proxmox cleanup, installed recovery or reporter acceptance.

`TestUninstallSensorProxyRemoteKeyPayloadPreservesSharedTarget` substitutes only
the fixed remote key pathname and executes the actual SSH payload in a separate
POSIX shell. Regular/shared-link paths, peer readback, already-clean targets,
all-managed/absent/broken/non-file inputs and injected operation failures check
key bytes, symlink/inode continuity, modes, staging cleanup and truthful status.
`TestUninstallSensorProxyRemotePayloadFailureReachesMain` exercises complete
inventory through the real cluster/remote helpers into main's incomplete result,
without live SSH, Proxmox or customer operations. These checks do not establish
native cluster-filesystem semantics or any original installed recovery.

`TestUninstallSensorProxyLocalKeyWritersPreserveRecovery` applies real private
filesystem controls to both shipped local entrypoints, including regular/shared
targets, peer readback, dangling/non-file paths, every writer failure and an
actual ordinary-user mode-0400 output-open denial. Root test invocations explicitly
skip only that permission-specific case, not the other controls.
`TestUninstallSensorProxyLocalKeyWriterKeepsCallerResources` proves the caller's
EXIT trap and descriptor survive. `TestUninstallSensorProxyLocalKeyFailureReachesMain`
and `TestRootInstallSensorProxyCleanupCannotHideKeyReadFailure` execute the actual
caller paths with closed service/file/API doubles and a partial failed key read;
they require preserved recovery keys, nonzero status and no completion claim.
These source checks do not establish native privileged filesystem semantics,
installed uninstall/recovery, credential revocation or reporter acceptance.

### Legacy sensor cleanup requires observed stopped targets

The legacy sensor uninstaller must confirm each existing unit has stopped and
was disabled before removing keys, mounts or files. Missing units are a no-op;
failed or unknown service observation/stop/disable blocks further cleanup.
Local container enumeration must succeed. Only current (pre-snapshot) legacy
mount entries are eligible: snapshots and unrelated mounts remain unchanged.
For each affected exact container, a successful status read must identify
running or stopped. Previously running targets require a successful bounded
stop and an explicit stopped readback; every subsequent configuration mutation
requires a fresh stopped readback. Unknown state or failed stop means no edits
or restart of that target. A failed `pct set` never falls back to direct edits.
Direct legacy-line removal preserves file ownership/mode and reports errors.

Only a previously running target may be restarted after cleanup or a confirmed
mutation failure, and its running state must be observed. Lost stopped state
prevents both further edits and automatic restoration. Failed enumeration,
container edits/restoration, service cleanup or reload returns nonzero and
cannot report whole cleanup complete. Incomplete container cleanup preserves
legacy files and API access for local recovery. This does not remove the need
for the guide's planned outage, backups and independent workload checks.

`TestUninstallSensorProxyMountSafety`, `TestUninstallSensorProxyServiceSafety`
and `TestUninstallSensorProxyMainReportsIncompleteLocalCleanup` execute isolated
shell fixtures for status/stop/set/edit/start failures, lost state, only-prior-
active restoration, snapshots, absent units and completion propagation. Only
the fixed config directory is substituted; lifecycle tools are mocks, not native
Proxmox or installed systemd acceptance. Remote SSH trust, purge consent and
API-user removal opt-in remain unchanged.

### Audit report cleanup belongs to the original invoking process

The npm audit wrapper retains a captured advisory until the parent classifies
it. An early-stopped watchdog can inherit the parent's zero subshell counter;
that counter alone cannot authorise report deletion. The EXIT hook instead
asks a direct `/bin/sh` child whether its actual parent PID is the invoking
script's PID. This keeps the report in an inherited trap while retaining parent
cleanup on Linux and native Bash 3.2. Strict findings still fail; unchanged-graph
findings still warn with their captured detail. No advisory policy, endpoint,
retry budget or severity threshold changes.

`TestNpmAuditReportCleanupRemainsParentOwned` executes the actual hook with
normal and pre-initialisation child counters, rejects the prior counter-only
and unconditional hooks, and checks parent cleanup. The existing native-scope
argument controls continue to require findings, exact argv and a single audit.

### Community auto-updates require a verified installed edition

Before release discovery or installation, the unattended updater requires a
regular executable in the primary or, only when absent, legacy binary path.
Its `--version` probe must exit successfully within five seconds, with a
one-second KILL backstop. A `Pulse Pro` first line leaves the paid runtime
untouched; only the public `Pulse vX.Y.Z` version format admits community
updates. Failed, missing, non-executable or unrecognised binaries stop with a
manual-recovery message. A VERSION file is not edition evidence, and a broken
primary executable cannot defer to a legacy community executable. Probe output
is not included in the error message. Signed assets, consent and rollback
requirements remain unchanged.

`scripts/installtests/pulse_auto_update_consent_test.go` also executes this
edition boundary: primary/legacy precedence, successful and failed version
output, a real TERM-resistant probe deadline, and the actual `main` flow's
release-discovery/installer boundary with a plausible VERSION fallback.
`TestAutoUpdateEditionGateStopsMainBeforeDownloads` proves that unknown and Pro
editions cause no release read or installer action, while a recognised community
binary still reaches both. These ordinary-user shell fixtures do not establish
installed systemd, paid customer or native update acceptance.

### Unattended update acceptance requires executable version evidence

After the signed installer returns success, the unattended updater requires the
selected primary (or, only when absent, legacy) executable to report a recognised
community version on its first line and exit successfully within five seconds,
with a one-second KILL backstop. Optional build details on later lines remain
valid. An optional `v` prefix is normalised for comparison with the exact target.
VERSION sidecars, failed or empty probes, other editions/brands and versions
embedded in later lines cannot establish successful replacement. Unknown version
identity or a mismatch enters the existing verified rollback transaction, never
success. The same bounded read is used before release discovery.

`TestAutoUpdateBackupTransaction` executes real local signed installers that
return success but leave each adverse executable beside a target VERSION file.
It checks failure, restored original bytes/modes/metadata/configuration and
only-prior-active service restoration, with valid build-detail and unprefixed
community controls. `TestAutoUpdateVersionProbeHasHardDeadline` exercises a real
TERM-resistant executable. These are source fixtures, not native systemd or
installed customer recovery. Consent, signatures and rollback gates are unchanged.

### Unattended update consent comes from complete configuration

When `system.json` exists, the unattended updater requires one complete JSON
object and the top-level boolean `autoUpdateEnabled`. Matching text in nested
settings, strings, truncated JSON or multiple documents is not consent. Missing
or null opt-in remains disabled. The top-level channel is trimmed and
case-normalised: only stable or its legacy empty/default value admits an
unattended update; RC and unknown channels do not. Invalid field types,
unreadable/nonregular configuration and a missing `jq` fail before any release
download or installer action, without printing configuration contents. `jq` is
already an installer dependency; manual updates remain available if its optional
installation failed. The legacy no-configuration, enabled-timer opt-in and the
independent disabled-timer gate remain unchanged.

The standalone `scripts/installtests/pulse_auto_update_consent_test.go` remains
part of the ordinary installer suite and can also run with
`cd scripts/installtests && go test -race pulse_auto_update_consent_test.go`,
without the installer package's application imports or local listeners.
`TestAutoUpdateRequiresCompleteTopLevelConsent` executes the actual shell gate
against valid and adverse configuration bytes, including padded RC and nested
opt-in. `TestAutoUpdateConsentKeepsTimerAndParserBoundaries` checks legacy timer
consent, missing parser and nonregular configuration. These are source-level
ordinary-user fixtures, not installed timer/systemd or update acceptance.
The registry binds the standalone verifier only to the unattended updater's
runtime policy. It cannot satisfy the archive, PowerShell, Docker or other
installer policies; their existing exact verification obligations remain.

### Server replacement requires admitted bytes and a confirmed inactive service

The server installer's archive path verifies the signature, extracts the
payload, checks its target architecture, copies the executable to a private
staging directory on the destination filesystem, sets its permissions/owner,
and checks its successful version result **before** stopping Pulse.
The installed binary, staged archive and staged source build all use
`probe_pulse_version`. After five seconds the probe receives TERM.
After one more second it receives KILL if still running. The executable
cannot hold the installer open by ignoring the first signal. A missing,
unreadable or mismatched release version fails admission.
This applies to downloads and local `--archive` inputs; rejected local archives
are retained. No failed admission changes installed binary bytes/modes,
VERSION, source-build marker or persistent configuration. Temporary extraction
and executable staging are removed. Signed-file checks remain mandatory.

An explicit version, a signed archive or a source checkout cannot install
a server older than v6 over v6 data. The installer checks the requested
release before backup or download and the staged executable before stopping
the service. An archive with no version in its name still goes through the
executable check. Source builds also check the checkout's VERSION because
a development executable may omit its release number. Skipping token
readiness checks does not skip compatibility. An unidentified installed
release cannot establish that v5 is safe. Restoring v5 requires a matching
installation, data and keys. Compatible v6 rollback remains available.

`TestRootInstallScriptRejectsIncompatibleRollbackBeforeReplacement` checks
both directions across the boundary and compatible targets.
`test_server_installer_stop.py` exercises version selection, a legacy
archive and source builds. A refusal preserves the running service, the
installed files and the caller's archive.

Manual version changes, menu updates and reinstalls must not stop the service
before archive admission or source compilation, so staging failures do not
create an outage. Immediately before binary replacement, the detected service
must return an explicit `inactive` state. An `active` or `failed` unit is stopped
with the existing five-second command bound and read back; only `inactive`
admits replacement. A failed unit does not imply prior workload liveness.

Failed/timed-out reads or stops, transitional states and malformed/empty results
refuse replacement without an automatic restart or retry. Both replacement paths
atomically rename their fully prepared executable over the live path, rather than
moving away the old executable or retrying extraction after deleting it. A
failed rename leaves the previous binary and metadata intact; only a service
confirmed stopped after being `active` is started again, with bounded active
readback. An inactive/failed service is not started by this failure recovery.
Recovery cannot turn the failed update into success. Successful replacement
preserves prior-active attribution for the existing post-update liveness check.

For an archive install, check the install, binary and settings filesystems
again after the stop. If any reports zero space available to the service,
keep the old release and fail the update. Only restart a service that was
running. Tell the owner to free space and restart that service before retrying.
A service can appear active while its notification database is unavailable.
A failed binary copy before the stop must also tell the owner what to check.

The opt-in source-build path also stages the compiled executable, its mode and
owner on the destination filesystem before stopping Pulse. It requires a
successful, bounded, nonblank `--version` result and a nonempty
source revision before admission; development versions need not match a release
tag. Build or staging faults preserve the running service and installed bytes,
modes, VERSION, source-build marker and configuration. Its single atomic rename
uses the same prior-active-only failure recovery. It must not move aside the
live executable, copy over it or remove a pre-existing `pulse.old` recovery file.
Source-build temporary directories are removed on admission, stop and rename
failures. This does not add signed-release trust to an opt-in source build.

`scripts/tests/test_server_installer_stop.py` now executes the actual archive
installer with real tar/copy/rename bytes and fixture-only signing/architecture,
service and ownership boundaries. Download/local admission failures, partial
staging copies, version exits/timeouts, uncertain stops, atomic rename faults,
prior-active-only recovery/readback and retained bytes/modes/configuration are
checked, along with source-build admission/atomic-rename/recovery faults and all
three manual staging-failure flows. The source ordering and no-live-copy
obligations are also checked in `TestRootInstallScriptStagesUpdateBeforeStoppingService`.
The existing root-installer ordering and update-resilience tests remain
independent controls. These ordinary-user fixtures do not establish signature
cryptography, native systemd/installed upgrade acceptance, ancillary-agent
transaction rollback or filesystem/data rollback; those obligations remain
separate.

### Shipped documentation is checked before CI dependency work

Build and Test checks every shipped Markdown mirror immediately after the
`changes` job's checkout, before classification can admit frontend, backend,
script/build or benchmark work. Core E2E does the same before dependency setup
in tier selection and both independent provisioning jobs; a failing tier check
does not admit the browser shards. Existing check names, secret scanning,
Public docs validation, test coverage and failure verdicts remain unchanged.

The check is blocking and unconditional, including dispatches. It uses the
whole-tree mode of `scripts/check_docs_mirror.py`, not staged-only tolerance.
`TestCIDocsMirrorPreflight` parses all four actual workflow entrypoints and
executes their command with the real checker: stale or orphaned shipped guides
stop before a dependency-work marker, while identical copies allow it. This
prevents deterministic documentation faults from consuming expensive CI work;
local controls do not establish hosted queue-time improvement or publication.

### Native helper verification follows helper-only changes

Unified Agent Native Verification admits helper command, protocol, shared
filesystem-prober and update-signature changes on pull requests, alongside the
existing host wire paths. `main` runs the whole matrix once a day, before the
usual afternoon beta cut, instead of repeating it after every merge; that run
catches a break that appears only once merged changes are combined. Its x64 and ARM64 Linux jobs run the full five
helper-boundary packages with race detection and uncached, bounded tests, then
build the actual helper command. A failing test or build is not advisory.
`TestNativeHelperWorkflowCoversChangedSourceAndLinuxBoundaries` rejects each
missing trigger, platform, package, build and concealed failure.

These are ordinary-user native source tests. They do not install or launch a
root helper, relax `PrivateNetwork`, qualify a release, establish signed
old-helper migration/rollback or reproduce PVE/QGA workload recovery. Those
installed acceptance obligations remain separate.

### Report intake remains safe without unreleased documentation

The bug form carries its collection and attachment precautions in the form
itself, in the visible introduction. It stays short: specialist questions live
in `docs/ISSUE_TRIAGE.md` for a maintainer to ask when a report needs one. A
branch-tip troubleshooting link must not be needed to understand the advice for
an installed release. Keep live API and guest-agent checks distinct from downloading an already displayed result;
never request another run during backup freeze/thaw or an unresponsive-host
incident merely to file a report. Existing observations and the original
sequence remain valid evidence.

The bug and feature forms require local privacy review even for exports labelled
sanitized, and warn against attaching credentials, session cookies, secret URLs, private
host/network or personal details, configuration files and raw request exports.
Removing or pinning a documentation link must not remove those precautions or
turn evidence fields into mandatory live checks. The bug form's optional
attachment field is `logs`, labelled "Logs, screenshots, or diagnostics". The
form parsing controls in
`scripts/release_control/release_promotion_policy_test.py` and the existing
community intake tests preserve this installed-version-safe behaviour; they
are source checks, not native diagnostic, guest-thaw or release acceptance.

The connected report-form regression in
`frontend-modern/src/utils/__tests__/docsLinks.test.ts` also checks the bug form
for self-contained safety/privacy text and rejects candidate or branch-tip
documentation links. Repository documentation drift and issue-triage controls
retain their independent intake and runtime-link checks.

### Update History consent does not infer the backup's restore scope

The confirmation names the observed running server separately from the selected
entry's pre-/post-update versions. No version threshold or free-form notes stand
in for actual scope: the current History API does not describe the manifest or
active-store layout. Explain that installation-only recovery leaves active stores
in place but may restore independent installation files; legacy recovery can
also replace install-local configuration/data. Do not promise a settings/alerts
rewind. Full-state recovery still requires a stopped service and a consistent
backup of every active store, via the existing shipped recovery instructions.

Opening/cancelling consent sends no rollback request, pending consent rejects
duplicate actions and cancellation, and a rejected request retains the warning
and refreshes history. Mounted UpdateHistory tests and the production-CSS offline
browser fixture exercise those states; neither proves a binary/data rollback.


### Demo transactions share the service host, not just a workflow queue

The demo runtime profile does not grant or rewrite billing entitlements. Before
the first stop/install/profile mutation, the transaction requires regular,
bounded, unambiguous existing billing state containing `demo_fixtures`; missing
capability or malformed/unavailable state refuses without estate mutation. The
helper rechecks before profile writes and leaves all billing/key bytes,
ownership and modes unchanged, including encrypted or legacy plaintext secrets
and integrity. Only the canonical application verifies HMAC/entitlements and
performs encrypted-at-rest migration; the read-only shape check cannot make a
tampered signature valid. Recovery retains the full original private estate.
Synthetic native fixtures provision their non-secret capability before starting
the transaction on their admitted fresh empty runner, not by granting it during
recovery. Connected Python and `TestBillingState_DemoProfilePreservesCanonicalState`
controls cover these boundaries without asserting installed acceptance.

Stable demo update and recovery keep their existing publication/activation,
exact-tag installer signing key, Tailscale, pinned SSH and environment boundaries.
The mutating paths now share the Relay host's existing
`/var/lib/pulse-deploy/relay/deploy.lock` and one retained systemd transaction.
Every successful path, including a healthy no-op, needs a complete 300-second
local/public/Relay health, version, service PID/restart and new-journal-crash
window. Readiness is separate. Missing observations fail closed.
The fixed Relay observation is its existing `/healthz` endpoint, not a guessed
new route; disposable acceptance also rejects an unknown route rather than
responding healthy to every URL.

Before installation or runtime-profile mutation, stop only Pulse and durably
capture its executable, VERSION, unit/drop-ins and entire persistent data estate. Refuse
insufficient space rather than prune backups/databases. A failed healthy change
restores that complete estate and observes another 300 seconds; the original
operation still fails. An unhealthy recovery baseline is never claimed as a
healthy rollback. Retain its original generated demo history, all snapshots and
failed/uncertain terminal evidence privately. An unresolved estate blocks later
mutation. No source-worker production capability, package upgrade, Relay copy
activation or credential is added.

Receipt I/O failure must not skip the owned stop/restore or shorten either
recovery observation window, including an OSError at the phase/terminal writer
interface itself. Physical restoration and complete observations
remain distinct from retained evidence: any phase/terminal write loss yields
failed, unverified `observation_failed` evidence and blocks later mutation,
even when the old runtime/data are restored. The capture remains private and
retained. No OS error text or private path is returned. A missing terminal may
remain nonterminal on disk; it cannot be fabricated as verified.

The bootstrap observes the exact child's closed systemd result before accepting
a terminal, including favourable JSON made visible by replacement before a
failed directory fsync. The child retains `RemainAfterExit=yes` and failed
units are not automatically collected. Running, missing, malformed or
contradictory child/receipt evidence is not acceptance. This is terminal
observation of the existing transaction, not another dispatch/admission route.
Receipt loss exits 2 rather than an ordinary failed-operation exit 1; new
attempts cannot clear a prior child-bound terminal whose exit disagrees. Older
unbound receipts gain no retrospective result.
Connected verification is in `test_demo_runtime_transaction.py`: receipt I/O
faults after stop/replacement and through recovery preserve complete watches,
capture/runtime/data and cancellation ownership; collector controls cover
writer closure, contradictory exits, unavailable state and repeated non-replay.

SSH observes, but never owns or cancels, the systemd child. Durable intent
precedes submission; the exact request identity is not replayed after a lost
response. Forward cancellation initiates restoration; recovery ignores
TERM/INT/HUP until its watch and terminal receipt are retained. Child, stop,
observer and workflow deadlines cover both full windows. A later browser or
network check must not stop a committed or unrelated service in another SSH
session. These connected source controls do not establish native systemd,
signed installed forward/reverse acceptance, ingress enforcement or customer
recovery. See [demo transaction acceptance](../DEMO_RUNTIME_TRANSACTION.md).

The secret-free public `demo-runtime-native.yml` checks the exact PR/push source
on a fresh hosted runner, using actual systemd and Caddy with disposable TLS and
synthetic executable/data fixtures through the real narrow atomic swaps. Its two real-window cases exercise a
changed executable, a 55-second delayed synthetic failure, observer loss and
TERM during full restoration. It records original/fixture source identities,
actual bounded service observations and cleanup; a missing or failed record is
not acceptance. Only the fixed Relay health URL is rebound to that fixture.
This neither exercises a signed published installer nor proves customer or
production recovery. The driver refuses a non-empty or non-disposable estate
before service operations. Neither this driver nor worker source tests install
host policy. Production activation still requires independent review and the
operational owner's acceptance of the native result and published-source path.

The native proof is also an explicit dependency of both production consumers,
without secret inheritance, inputs or write permission. Path-filtered push
history is not required to schedule that proof. The dispatcher instead binds
one successful native job to the current main workflow-dispatch run, exact
control SHA and attempt, using the attempt-specific job list. Old-attempt,
other-source, pending/failed/skipped, duplicate or incomplete evidence cannot
admit production SSH. No read failure falls back to history or another query.
Verification-only skips the native job and remains non-mutating; only its
explicit condition can admit that skip. A different run cannot cancel the
proof through shared concurrency. Full 300-second forward/recovery, owned
cleanup, signed runtime, production lease and later browser checks are unchanged.
`NativeGateTest` executes the admission/refusal decision; the promotion-policy
suite checks the actual reusable workflow and both consuming dependency graphs.
Passing source controls is not actual native execution or installed convergence.

### Workflow trust scanning reuses patterns, not decisions

`scripts/check_workflow_trust.py` retains at most 64 escaped-key pattern strings
for its fixed audit vocabulary. It still rereads and reparses every workflow
on each audit; file contents, parsed documents and findings are never cached.
Normal block jobs use their captured raw text alongside decoded YAML values
for secret checks, without serialising an unused fallback. A job whose raw
mapping cannot be read keeps both its shape rejection and its serialised
fallback/decoded-secret checks. No permission, credential, runner, cache,
action-pin, trigger or generated-code rule changes.

`scripts/tests/test_workflow_trust.py` verifies bounded pattern reuse, changed
content at the same path, raw/escaped decoded secrets without a fallback dump,
and unreadable-job fallback rejection. The complete existing trust suite and
whole-directory audit remain required through the discovered script smoke suite.

### Superseded pull request validation

Build and Test and Core E2E cancel an older run for the same pull request when
a newer commit starts validation. Branch pushes and manual dispatches retain
their in-progress runs, so busy main and release branches still finish verdicts.
Concurrency groups continue to isolate workflows and refs. Cancellation of an
obsolete PR run supplies no passing evidence for its replacement, which still
needs its own checks. Release publication workflows are unaffected.

### Sharded internal/api backend tests

Build and Test runs the `internal/api` race tests as five `Backend tests
(api-N)` shards instead of one job, because that one package took about 27 of
the 31 minutes of the old `Backend tests (api)` job and set the critical path
of every pull request. Each shard lists the package's tests with `go test
-race -list` from the commit under test and runs one contiguous slice of that
list in go test's own order, so the shards cover every test exactly once,
including tests added later, and a shard that resolves no tests fails. The
order is kept on purpose. Some `internal/api` tests depend on package state
left by the tests just before them, and an interleaved split by name broke
dozens of them. Slices are cut by estimated run time, not test count.
Equal-count quarters ran 1.9, 8.0, 1.5 and 10.3 minutes of tests, because one
contract mock chart test runs about six minutes on the runner and the
integration server tail about twenty seconds per test.
`.github/scripts/select-internal-api-shard.sh` weighs each test by its seconds
in `.github/scripts/internal-api-test-seconds.txt` (the slowest tests only,
plus a `DEFAULT_WEIGHT` line for every unlisted, new or renamed test), finds
the smallest per-shard budget that fits the list into the shard count, and
fills contiguous slices up to it, cutting the tail early if needed so no shard
is empty. The weights only move cut points. Each test is assigned one shard in
a single pass, so a stale weights file can unbalance the shards but never drop
or repeat a test. The weights must describe the GitHub runner, not a
workstation. A first seeding from one local run scaled by guesswork left the
four shards at 4.5, 8.8, 17.1 and 12.5 minutes. Every shard therefore runs
`go test -json` through `.github/scripts/record-internal-api-test-seconds.py`,
which prints only package lines and the output of failing or unfinished tests
(as plain `go test` does), exits non-zero on any failure behind `pipefail`,
and writes each top-level test's seconds to an `internal-api-test-seconds-N`
artifact that is uploaded even when the shard fails.
The same existing artifact includes a `<seconds-file>.failures.json` observation
index, available when its shard ends rather than when every workflow job ends.
It records failed and unfinished top-level source-test identities separately,
known package terminal actions and non-JSON line counts. It exports no assertion
text, package output or parameterised subtest names. Each identity list is capped
at 256 ASCII source names of at most 256 characters, with observed/omitted counts;
missing package completion remains explicit. The artifact's run/source binding
must be reconciled before using the index. Empty lists alone are not a pass,
and this does not replace terminal logs, diagnose failures, grant a retry or
change test selection, race/vet coverage or required check names.
`test_api_failure_index.py` exercises failure/unfinished/package-only/unknown,
privacy and bounds controls; the existing Go shard contract verifies the index
beside unchanged timing output.
Held test output uses a 64 KiB in-memory spool per active root, then secure
temporary storage, rather than an output-sized Python heap. Passing/skipped
roots discard their buffers; failed roots print all their output in arrival
order, and unfinished roots print all their output in sorted root order at EOF.
The threshold changes storage, not log length, timing/index schemas, source
selection or the verdict. Overflow files use anonymous/private temporary files,
not test or subtest labels as filenames, and are closed when each root ends or
the stream is drained. Registered recorder controls stream 96 MiB through four
interleaved roots under a fixed 64 MiB Linux address-space budget, requiring
exact failure/unfinished bytes, quiet pass/skip output and unchanged index
privacy. Smaller Unicode/interleaving controls also check the spill path.
The recorder itself must now fail incomplete or inconsistent execution evidence,
even when the producer exits zero: it requires exactly one passing package
completion, no malformed events, and non-repeated complete top-level executions.
Each CI shard supplies its exact source-derived selection in a `.selected` file
and its `go list` package identity. Every selected test must start and finish
exactly once, without another test or package substituting for it. Explicit
per-test skips remain completed observations; a skipped package is not a passed
shard. Missing/unexpected source names use the same bounded, payload-free index
rules above. The selection is retained in the existing artifact but excluded
from timing refreshes by its non-`.txt` suffix. Real credential-free Go race JSON
controls cover pass, skip, fuzz seeds and examples, ordinary failure, a zero-exit
producer omitting selected tests, and a truncated package completion. This
strengthens CI evidence admission, not installed or native acceptance; cached
Go events remain subject to the existing Go cache semantics.
`.github/scripts/refresh-internal-api-test-seconds.py --run <id>` downloads
those artifacts with `gh run download`, takes each test's median across the
given runs, and rewrites the weights file with `DEFAULT_WEIGHT` set to the mean
of the unlisted tests. Until such runs exist, the weights are a local
`-race -json` run with each region of the list scaled to the seconds the
runner reported for it across the count-based and weighted runs. Five shards
put the six minute contract mock chart test with only its next few
neighbours, and the predicted slowest shard is about 8.5 minutes against about
10 with four, which keeps a 20% slower runner under the 11 minutes of the
Frontend and rest checks. A shard holding most of the
tests passes `-skip` of every other shard's tests instead of naming its own,
which runs the same tests in the same order and keeps the single argument
under the 120,000 byte ceiling. It passes `-skip` alone. The test binary
caches only its last compiled pattern, so `-run .` next to `-skip` recompiled
the long skip pattern for every test and subtest and roughly doubled that
shard. The required check name
`Backend tests (api)` belongs to a verdict job that passes only when every
shard succeeded. `Backend tests (rest-0)` and `Backend tests (rest-1)`
keep their original names, compile dependencies and two-worker matrix. Within
each worker the ordinary source-listed packages exclude exactly `internal/api`,
`internal/monitoring` and `scripts/installtests`. Full runs on `main` (PRs
targeting `main` and pushes to `main`) use three API partitions and four rest
partitions across the seven workers. The fourth and fifth workers in the API
matrix (`index` 3 and 4) run `rest-2` and `rest-3`, so their results remain
required by the protected API verdict; pushes to `main` retain `max-parallel: 3`
on the API matrix to leave hosted runners available for open PRs. When an API
shard selects at least two tests, it splits its contiguous selection into two
balanced contiguous halves through `select-internal-api-shard.sh` and runs both
processes concurrently on the same 4-vCPU runner with `GOMAXPROCS=2` and
isolated `PULSE_DATA_DIR`/`TMPDIR`, then merges their per-test timing and
failure-index receipts fail-closed via `record-internal-api-test-seconds.py --merge`
so the uploaded `internal-api-test-seconds-N` artifact schema is unchanged.
Other full runs (release branches and manual dispatches) use five API and two rest
partitions. The backend race build-object cache (`backend-race-objects-v1`)
restores by exact commit, then same module graph, then same Go toolchain so
dependency bumps reuse unchanged stdlib and third-party race objects before
pruning stale entries.
Each rest worker runs one contiguous source-listed partition of each slow
package through `scripts/release_control/run_go_package_slice.py` (`internal/monitoring`
and `scripts/installtests` in 2-way/3-way partitions, plus `internal/notifications`
and `pkg/metrics` in 4-way `--from-source` main partitions). The worker
verifies that the partitions rebuild the original test list in order.
`run_go_rest_shard.py` schedules the sliced packages first and ordinary packages in the
same measured order on one four-slot queue. A completed slice releases its slot
to the ordinary package tail, rather than reserving two idle slots. Each ordinary
command covers exactly one selected package with `-race`, unchanged vet and
50-minute timeout, and `-p=1`; `GOMAXPROCS=2` still bounds each binary. Every
admitted child must finish successfully before that same protected check can
pass, even after another child fails. Failed or partial discovery admits no
tasks. Source inventory and package selection must be complete, unique and local
to this module. Incomplete JSON execution or failed children cannot be hidden
by another passing command. The existing artifacts retain every task's exit and
duration alongside the unchanged slice coverage. These are four package workers,
not extra hosted jobs; they do not establish a hosted latency improvement.
The queue atomically retains its planned inventory before submission and each
returned child result as it arrives, without waiting behind a slower first child.
`ordinary-packages.json` keeps completed observations in source order and names
unobserved packages separately. `collection_complete=false` is incomplete
collection, not a liveness or passing verdict. An interruption may leave that
snapshot; it cannot erase already retained sibling results or invent outcomes
for the remaining work. A process-start failure records `started=false` and a
null exit, not a fabricated shell exit. The existing always-run coverage artifact
upload retains these snapshots; upload and hosted interruption recovery remain
separate observations. All children must still return zero for the check to pass.
`run_go_package_slice_test.py` drives the actual queue with a held first child,
an early exit-nine child and a successful sibling, checking readable incomplete
snapshots, source-ordered final results and an unchanged failing aggregate.
Its interrupted-write control preserves the previous JSON snapshot, and a real
missing-executable control completes result collection without claiming process
execution or granting a passing check. The final ordered-list verdict remains
compatible with the current stable's source-contract assertions.
Documentation-only changes retain the original explicit
runtime-inapplicable results and required check names.

The slice runner preserves declaration order, `-race`, uncached execution, the
50-minute test deadline and the existing JSON recorder's exact selected-root
and package checks. It chooses only one of `-run` and `-skip`, bounded to
120,000 bytes, and retains each inventory, selection, terminal exits, timings
and bounded failure/skip observations as a source-bound CI artifact. No
maintained test-name list or timing estimate defines coverage. A new root
belongs to exactly one half. The helper and its executable controls live under
`scripts/release_control/`, which the mechanical patch path copies from main;
no unrelated stable source or expansion of the patch contents is needed. The
old job shapes, compile controls and ordinary Go command stay compatible with
source contract tests shipped by the current stable.

Three complete passing main runs on 27 October measured monitoring at
524–719 seconds and installer tests at 605–725 seconds. Whole-package weights
cannot shorten that serial floor. Splitting those suites is a CI scheduling
change, not reduced source coverage or release/native acceptance. Contiguous
halves may expose existing package-state coupling; actual split-suite proof and
required CI, not a prediction, establish whether the partition is valid. Go test steps are not skipped for frontend-only changes, because Go tests
read frontend sources (the `internal/api` contract tests, the
`internal/unifiedresources` code standards walk of `frontend-modern/src`, and
the `internal/telemetry` repository-wide wording scan). Core E2E runs its
non-gating probation tier only outside pull requests, since promotion counts
only main runs.

### Docker SDK dependency compatibility

The Docker consumers use Moby API v1.56.0 and client v0.6.0 together, without
changing other direct module versions. API negotiation remains enabled: the
new 1.56 ceiling is not a requirement that existing daemons implement 1.56.
Container recreation must retain image, environment, persistent binds, restart
policy and normalised capabilities without mutating caller-owned capability
lists. `internal/dockeragent/moby_compatibility_test.go` exercises real HTTP
negotiation and list/create payloads at API 1.44, 1.51 and 1.56; this is synthetic
compatibility evidence, not native daemon or installed-agent acceptance.

Dependency-only changes to either `go.mod` or `go.sum` must invalidate a stale
managed backend binary so development checks cannot unknowingly exercise the
previous SDK. The manifest-only fixtures in
`tests/integration/scripts/managed-local-backend.test.mjs` verify fresh, stale
and rebuilt decisions independently for both manifests.

### Backend preflight resource evidence

The exact-source worker brackets the backend phase with bounded, read-only
resource snapshots in stdout so the launcher's retained log keeps evidence
when the disposable worker directory is removed after failure. The records
include the actual Go toolchain, backend exit status, allowlisted runtime
settings and host/cgroup counters including mapped ancestors. Environment
and process-command dumps, credentials and application data are excluded.
Unmapped hierarchies, missing counters and collection failures are unavailable
evidence, not zero pressure. Collection failure must neither replace a backend
failure nor prevent its ordinary after-boundary observation.

The backend retains errexit semantics, original exit status, test selection,
concurrency and qualification thresholds. Phase-boundary evidence cannot
localise contention to a test, establish causation or clear historical adverse
qualification; abrupt termination may omit the after record. The executed
worker-function fixtures in
`scripts/release_control/internal/release_preflight_test.py` prove successful
and failed backend exits with successful and failed telemetry for both worker
profiles. Collector hierarchy and confidentiality fixtures remain in
`scripts/release_control/internal/release_resource_snapshot_test.py`. Neither
fixture constitutes full-suite or installed-release qualification.

### Scheduled rehearsal source identity

The weekly dry-run workflow starts from GitHub's default-branch event, then
selects the branch governed by that checkout's VERSION. It fetches that branch
once, resolves a commit, and checks the selected commit's VERSION against the
workflow checkout's branch policy before detached checkout. Metadata and
product checks use the selected checkout; a missing branch or policy mismatch
fails closed rather than falling back to main.

Manual dispatch retains its governed event branch and exact event SHA, VERSION
equality and explicit rollback requirement. The one additional dispatch mode
is a fixed no-publication watchdog: `watchdog=true` plus the exact reviewed
main `expected_workflow_sha`, with no candidate, exception, mobile or note
inputs. It checks the main ref and event SHA before checkout, then uses the
same one-fetch governed-source selection and preceding stable rollback
derivation as the schedule. A moving control head fails closed. Ordinary
candidate dispatches cannot use the watchdog SHA or omit explicit rollback.
Summaries distinguish workflow event revision
from tested branch and revision; unresolved selection is not test evidence.
This watchdog is not an admitted release candidate and cannot qualify or
replace the fixed release packet. Its distinct `Release Watchdog at <sha>`
title cannot satisfy an exact-version candidate rehearsal. The candidate-build
job is always skipped in watchdog mode; actual preflight, demo resolver,
no-mutation verification and definitive verdict must all succeed. Delivery's
reviewed dispatcher fixes repository, workflow, main and both inputs, retains
intent before POST and never replays a refused or uncertain watchdog attempt.

A release line can still declare its published stable VERSION after reviewed
runtime fixes land. Watchdog metadata therefore observes the selected source's
supported version stage and preceding stable tag; it does not call the
candidate-promotion resolver, infer an RC, override soak or generate a promotion
envelope. Candidate rehearsals still use that unchanged resolver and all its
explicit rollback, ancestry, runtime-content and soak gates. Branch/VERSION
equality and missing-reference failures remain fatal in both paths. Watchdog
summaries retain actual preflight failure/success separately from the definitive
demo verdict, use the distinct `release-watchdog-summary` artifact, and cannot
be mistaken for the recorder's `rc-to-ga-rehearsal-summary` promotion evidence.

Verification: `rehearsal_source_test.py` executes the source-selection shell
against local Git fixtures. `release_promotion_policy_test.py` pins workflow
ordering, metadata wiring and separate source reporting. The executable fixtures
cover a post-publication runtime change with the same stable VERSION, the
identical candidate's continued promotion refusal, RC/missing-reference/version
failure paths and a failed watchdog's non-promotion summary. Registered
`build_release_assets_test.go` guards that evidence separation. Passing local fixtures
does not establish hosted backend, integration or demo execution; those outcomes
must be observed after landing.

### Immutable release source

Continuous development must not change an admitted release's source. The
preparation PR's qualified head stays fixed on `release-candidate/<packet>`
while its governed source branch continues receiving work. Dispatch verifies
that the canonical PR merged into the version's governed source line, that its
head and ref match the admitted snapshot, and that its merge remains in that
line's published history. A dispatch may also run from
`release-dispatch/<packet>`, a ref reserved for creation after merge. It must
identify a merged PR whose head is `release-candidate/<packet>` at the
dispatched commit, so release secrets can be confined to refs that exist only
after merge while unmerged `release-candidate/*` heads stay outside them. The
snapshot check validates identity only; restricting who can create or move
`release-dispatch/*` refs belongs to a repository ruleset, and until that
ruleset is active the namespace carries no extra trust. Every job that reads a
release, signing or registry credential declares `environment: release`, whose
deployment branch policy admits only `main` and `release-dispatch/*`;
`scripts/check_workflow_trust.py` enforces the declaration. Qualification, workflow execution, compiler dispatch
and published artifacts bind to that head, not a later merge or branch tip.
The source workflow must implement the snapshot input and provenance contract
before the release train spends an exact qualification run on it. Later
changes wait for the next cycle. For a confirmed blocker, the train applies
only the repairs selected on `main` for that frozen RC. For early publication,
`resolve_release_promotion.py` reconstructs the selection from the previous
published tag and compares it with the prepared tree before release metadata.
Existing qualification and publication authority still apply.
`scripts/release_control/release_snapshot.py` owns snapshot identity validation.
Its executable identity cases are in `release_snapshot_test.py`, and the staged
workflow contract is verified in `release_promotion_policy_test.py`.


### Benchmark qualification evidence

The Build and Test benchmark job retains `bench-metadata.txt` together with
baseline timings, candidate timings and their comparison even when the gate
fails. Metadata identifies each checkout's committed HEAD/tree, selected Go
version, platform, sample settings and paired execution order. A nested source
archive must not inherit its enclosing checkout's identity. These identities
are not clean-worktree or binary attestations; a PR checkout may be a synthetic
merge. Diagnostic provenance does not replace the existing regression gate,
frontend dependency audits or exact-candidate qualification. The workflow
wiring is checked by `TestBenchmarkQualificationRetainsProvenance` in
`scripts/installtests/build_release_assets_test.go`; executed collection cases
remain in `scripts/tests/test-ci-benchmarks.sh`.

Paired pull-request runs sample only the packages whose in-module dependency
closure the change reaches, recorded as `selection=` and `packages=` in the
metadata. Module files, unclean or non-Git trees and an unreadable package
graph select every package; unpaired branch runs select every package and take one
sample per benchmark, which proves that it runs and is never compared.
An empty selection leaves nothing to compare and is not a passed comparison of
skipped packages. The comparison step ends successfully on that declaration
alone: an affected selection, an empty package list and two empty timing files.
Every other empty comparison stays refused, and
`scripts/tests/test_benchmark_workflow_contract.py` runs the step's real command
on both. The paired step's wall-clock budget sits below its timeout so
an outgrown suite stops with each package's mean cost per sample, not a bare
timeout; `TestPairedBenchmarksStopInsideTheirBudget` checks that ordering and
the selection and budget cases run in `scripts/tests/test-ci-benchmarks.sh`.

Build and Test partitions the selected inventory into three fixed, disjoint
package shards. Each package retains baseline and candidate on one runner,
both warmups, ten alternating paired rounds, executable hashes and the existing
duration, budget and regression rules. A package comparison never combines
measurements from different hosts. Metadata names the shard and its selected
packages; invalid shards and unassigned packages fail collection. Local runs
default to the unpartitioned inventory. An empty affected shard invokes no Go
test rather than inadvertently testing the repository root.

Each shard uploads a distinct `bench-results-<shard>` artifact on success or
failure. Matrix fail-fast is disabled and the aggregate `Benchmarks` check
accepts only success from the complete matrix; a failed, cancelled, skipped or
missing result stays incomplete. `test_benchmark_workflow_contract.py` executes
the actual verdict shell against those results, while the collector controls
check complete/disjoint membership, sample counts, alternating order and byte
provenance. The native workflow contract checks artifact separation and retains
the budget/deadline ordering. These controls establish collection boundaries,
not a hosted speedup, less total compute, release acceptance or resolution of
an earlier incomplete performance observation.

A pull request's comparison fails on a row only when two independent sets flag it.
When a complete first comparison flags rows, the comparison step measures the
flagged top-level benchmarks again on the same runner, with a full set of paired
rounds and both trees relinked in five function orders, and applies the same
threshold, p-value and sample rules. The second set spends what the first left of
the one wall-clock budget. Incomplete first evidence is final, and a second set
that cannot complete or does not measure every flagged row fails. A clean first
comparison runs nothing more. Both sets are uploaded. `test-ci-benchmarks.sh`
covers collection and verdicts, `test_benchmark_workflow_contract.py` runs the
step's real command, and `TestPairedBenchmarksStopInsideTheirBudget` checks that
the budget is shared.

### Public Helm exact-package receipt

Helm Pages admission uses the immutable published packet, not the continued
availability of its old Actions source-run record. The identity step authenticates
the exact downloaded activation marker with `verify-github-release-integrity.sh`,
bound to the observed release ID, tag and expected source SHA, before parsing it
or writing outputs. It then requires that marker's release ID, source-run ID and
chart digest to match the requested identity. The existing verifier still requires
signed release/asset evidence and canonical hosted checksum provenance; subsequent
OCI recovery still requires exact chart digest, canonical chart-publisher provenance
and source SHA. No unverifiable packet may fall back to an Actions lookup, another
credential, or unchecked chart metadata.

The workflow previously depended on the source Actions record even though chart
recovery already used durable OCI provenance. A current read of the stable source
run returns 404; that establishes unavailability, not deletion or its cause.
`HelmPagesIdentityTests` executes the identity shell and real packet verifier with
offline CLI fixtures for unavailable source runs, legacy/portable provenance,
tampered consumed marker bytes, verification refusals and mismatched identities.
This is source repair proof, not a claim that the historical Helm HTTP404 has been
attributed or that public Pages, reconciliation, demo credentials or a release
have recovered.

The post-activation public Pages verification in `.github/workflows/helm-pages.yml`
must pull the requested chart version through the consumer repository and compare
its archive bytes with the package already recovered through OCI qualification.
Readable chart metadata alone is not a successful convergence receipt. The OCI
manifest digest hashes a different object and must not be compared directly with
the archive. A byte mismatch fails immediately; unavailable downloads retain the
bounded retry, with previous downloaded files removed before each attempt.
Activation bindings, publication authority and containment remain prerequisites.
The executed-shell fixtures in `scripts/release_control/helm_pages_retry_test.py`
cover matching, mismatched, missing and unavailable public packages without
network or publication writes. They are not installed Helm qualification or proof
that any historical published chart was wrong or has been repaired.


The shell-owned multi-tenant integration suite uses a dedicated desktop-only
Playwright configuration selecting the seven multi-tenant scenarios. It must
reject any non-empty E2E tier identity rather than impersonating stable or
probation CI. Normal tier selection retains the multi-tenant quarantine.
Diagnostic reports use invocation-specific roots under the shell runner;
direct npm, setup and helper paths do not inherit its isolation guarantees.
These scenarios do not establish delayed-admission, reconnect, interruption,
installed-customer or release qualification. The executable discovery and
tier-refusal checks in `tests/integration/scripts/managed-local-backend.test.mjs`
protect this boundary without launching a browser.

The shell entrypoint requires Linux child-subreaper support, Python 3 and
`/proc`; unsupported platforms fail closed. Its supervisor owns a unique
0700 cookie directory and overrides inherited cookie paths. Normal completion
reaps writers and removes cookies while retaining reports for inspection.
TERM/INT/HUP stop and reap descendants, including adopted detached writers,
before removing only that invocation's cookies, reports and results. Writers
ignoring TERM receive KILL after five seconds; inability to reap within fifteen
seconds fails cleanup and retains artifacts rather than racing writers.
Supervisor SIGKILL and host failure still require manual scoped cleanup.
`tests/integration/scripts/managed-local-backend.test.mjs` verifies helper path
selection and executes the supervisor and shell interruption fixtures. These
are process/fixture proofs, not real-browser or container-cleanup receipts.

The cross-organisation sharing diagnostic must use cookie-session authentication,
not the primary API-token shortcut: the restricted token is correctly refused
when the browser selects another organisation. It asserts the absence of a
browser token and presence of a session cookie before creating shares. Getting
past that authentication mismatch does not establish sharing success: rendered
Accept/Decline controls and the accepted API state remain required assertions.


### Portable installer lifecycle ownership

The shared shell installer lifecycle directory (outside the least-privilege
profile) and atomic lifecycle-file staging use numeric UID/GID `0:0` when
running as root. They must not depend on a group named `root`, which is absent
on macOS. The least-privilege directory retains its dedicated collector group
and 0750 mode; ordinary root lifecycle directories retain 0700 mode.
Ownership failure aborts directory preparation or file installation before
replacement of the saved installer. The runtime shell fixture
`TestInstallSHLifecyclePortableRootOwnership` in
`scripts/installtests/install_sh_test.go` rejects named ownership and proves
that a failed chown leaves the previously saved installer intact. This fixture
is not native macOS upgrade qualification.


Own server installation, deployment bootstrap behavior, provider-hosted MSP
deployment artifacts, update planning, and server-side update execution
surfaces.

Operator-facing prerelease notes may accumulate already-landed customer
outcomes before the next candidate is cut. Each added product claim must stay
in the existing customer-facing section and have exact packet proof in
`render_release_body_test.py`; a note about repository-scoped Proxmox backup
review must name both PBS server and datastore rather than implying that a
workload or node filter provides the same boundary.
The next-candidate release notes and changelog must also describe newly stable
integration fields when external receivers need them to consume the release;
packet proof keeps the customer-facing summary and detailed changelog aligned.

A published alpha, beta, or RC is a cohort checkpoint rather than a delivery
vehicle for each individual fix. Public checkpoints at the same maturity stage
on one version line are separated by at least 24 hours of observation,
except for a reviewed replacement of a blocked RC. Publish it as soon as
it qualifies and start its full 24-hour soak from that publication.
Compatible fixes and packet evidence may accumulate during that window, while
draft creation and Release Dry Run remain available. Narrow reporter validation
uses immutable issue-and-commit test images and does not force or bypass a new
public preview. Beta is the normal user-validation stage. RC is reserved for a
build believed capable of becoming stable without product changes and must run
the stable-depth integration gate.

Release-note comparison ranges are maturity-specific. Each prerelease compares
against the immediately preceding checkpoint at the same stage. A first beta
compares against the latest alpha when one exists, and a first RC compares
against the latest beta or alpha. The first alpha falls back to the previous
stable release. A stable GA release compares against the previous stable
release, not the final RC, so it can retell the complete release train as a
small number of user-recognizable themes. Stable notes must synthesize the final
product outcomes instead of concatenating prerelease notes or enumerating the
underlying commits.

Release-note synthesis is model-led. The harness supplies the comparison range,
read-only repository and GitHub tools, one unbounded factual investigation, one
independent draft that cannot see the investigation, and a final model that
receives both. The models decide what to inspect, what matters, and how to tell
the release story. The harness owns only the factual release boundary, public
format, safety constraints, and optional per-pass traces. The canonical
release-body validator runs afterward, and one constrained repair pass may
correct formatting without changing the selected meaning. Public bullets stay
individually bounded for readability, but the harness does not impose an item
count that would choose which otherwise-valid user outcomes must disappear.
New customer release notes use plain punctuation and fail validation when they
contain a semicolon or em dash. Already-published packets remain historical
artifacts and retain the punctuation with which they were released.

Visual release-note evidence follows the same model-led boundary. After the
customer story is settled, a model may select no visual views or a bounded set
of views that materially improve it. The harness supplies only safe same-origin
navigation, accessible click and wait actions, deterministic generated data,
and identical rendering of the channel-specific comparison tag and candidate.
Merged PRs carry a Visual evidence section for visible interface changes,
including safe demo screenshots and reproducible route, viewport and steps.
The visual investigation inspects those images and may select public GitHub
attachments or immutable repository screenshots that still represent the final
release. Reuse records bind each
image to its merged Pulse PR in the exact release range. The capture helper
also binds repository screenshot revisions to that PR's reviewed history. It
verifies that provenance, bounds downloads to GitHub image hosting, decodes
PNG/JPEG/WebP without network access and writes the same versioned PNG sidecars
as fresh captures. It builds old/new runtimes only for states needing fresh
captures. Screenshot selection is autonomous within the release dispatch and
does not add a separate visual-plan confirmation prompt. Existing publication
authority and release gates are unchanged.
It does not prescribe product areas or visual themes. Visual evidence discovery
is separate from structured capture selection, so tool-led investigation is not
forced to share one response with rigid JSON. Capture selection uses native JSON
Schema bounds without prescribing its subject matter. An independent omission
audit checks the customer story against the complete factual account before
visual selection. Selected before and now images are staged as draft release
assets, linked from a `See the difference` section, and must be publicly
retrievable before the activation marker commits publication. A current-only
image is permitted when a truthful before view is not available.
Canonical publish triggers rerun visual evidence discovery and selection for the
exact notes and comparison range being dispatched. A committed visual sidecar is
review material only and cannot substitute for that run. The model may still
select zero captures when its investigation finds that screenshots add no
meaningful customer value. Committed sidecars remain schema-valid review
records and retain the evidence-backed reason for selecting captures or none.

Customer-facing notes use one outcome list for features and fixes. Each visible
change is described once under `What's improved`; a parallel `Fixes` section is
forbidden for packets from `v6.4.0-rc.6` onward because it encourages the same
change to be restated with slightly different implementation detail. Internal
toolchain and architecture work stays in the detailed changelog unless it
changes something users can recognize or act on.

Provider-hosted MSP deploy artifacts must package the provider control plane as
a least-privilege Docker provisioner. The packaged compose/setup path must avoid
whole-host and Docker-data read mounts, expose storage admission only through
narrow marker directories, broker Docker daemon access through the socket proxy,
pin trusted proxy CIDRs to the provider network, block tenant bridge access to
cloud metadata endpoints at the host firewall when possible, and pin the Traefik
TLS floor in the dynamic config.

Installer argument persistence includes repeated `--disk-include` values. An
upgrade must recover those values from both split and `--key=value` service
arguments and reproduce them in the generated systemd command without
discarding existing explicit disk exclusions.

Unified Agent installers persist `--command-authority` as an explicit local
service invariant. Fresh installs default to `monitoring-only`; an explicit
command-enabled install uses `command-capable`; an upgrade of an older service
with no marker writes `legacy` to preserve compatibility. A run that itself
names `--enable-commands` (`-EnableCommands` on Windows) raises a recovered
`monitoring-only` marker to `command-capable`; a saved command option never
does. A contradictory monitoring-only plus command-enabled request, with both
named in one run, fails closed, and a least-privilege service is refused before
anything is replaced. Linux systemd units
must grant ambient `CAP_SETUID`/`CAP_SETGID` only to the explicit command-capable
PVE profile; fresh monitoring PVE, PBS/PMG, and least-privilege units retain no
such ambient capabilities. Windows service replacement recovers the same
authority marker from the existing service command line before reinstalling it.

The safe Linux collector profile packages `pulse-agent-helper` as a separate
root-owned binary and activates it through a root-owned systemd socket/service
pair. `/run/pulse-agent/helper.sock` is `root:pulse-agent` mode `0660`; the
service has no Pulse URL or token and is sandboxed with `PrivateNetwork=true`,
`RestrictAddressFamilies=AF_UNIX`, `NoNewPrivileges=true`,
`ProtectSystem=strict`, and `ProtectHome=true`. `PrivateDevices=true` is
forbidden because it would hide the block devices required for SMART telemetry.
The collector binary and unit remain root-owned and non-writable by the service
account, while mutable state is confined to the collector-owned state
directory. Ordinary updates preserve an installed profile and may not migrate a
legacy root/full-trust service implicitly; safe-profile migration, health
verification, and rollback are explicit transactions.
The typed-helper profile keeps automatic updates behind a fixed filesystem
transaction: `/var/lib/pulse-agent/update-quarantine` is collector-owned and
read-only to the helper sandbox, `/var/lib/pulse-agent-helper` is root-only
activation state/staging, and the helper has write access to `/usr/local/bin`
solely to atomically replace the protocol-fixed `pulse-agent` target and its
last-known-good copy. The collector can select no privileged source, target,
path, command, or argument, and direct collector-owned replacement is not a
fallback.
Activation persists a pending identity and bounded rollback deadline before
the new binary is trusted. The replacement collector must pass local readiness
and have a fresh authoritative primary report accepted before it sends the
typed commit; helper startup/restart recovery and the watchdog restore the
last-known-good binary when activation is interrupted, expires, or never
commits. Before replacement, the helper proves the signed artifact is the Pulse
agent command, reports the requested advancing version, and cannot be committed
by a different process or executable digest. Commit and rollback durably reap
the fixed staging and quarantine artifacts. A socket-active check is
insufficient: installer migration and the collector both exercise the
versioned helper health protocol.

The same supported Linux systemd profile can install `pulse-agent-runner` only
through the separate `--enable-action-runner` choice, a private token file,
and the already selected typed helper profile. The runner binary, unit,
configuration, credential, health record, and receipt database are root-owned
and independent from collector state. Before any restart or activation, the
installer stages the bearer and environment on the same root-owned filesystem,
synchronizes the complete temporary file, atomically renames it into place,
and synchronizes the containing directory. It disables and runtime-masks an
existing unit before either file changes, without interrupting the
already-running predecessor, and unmask/re-enables it only after both files are
durably complete. The runtime mask suppresses `Restart=on-failure` during the
transaction; persistent disablement keeps it closed after reboot. A write, ownership,
identity, sync, or rename failure cannot expose a partially written live file
or make mixed authority state bootable. Indeterminate recovery must rebuild
both files before re-enable, and readiness failure re-establishes the
stop/disable/runtime-mask fence plus an authoritative inactive-state check
before classification or rewrite. Stop failure or a still-active process never
restores predecessor files beneath that process. Failure leaves the unit
masked, disabled, and backed up. Activation is transactional: the server
keeps the prior credential valid while a bounded replacement registers without
dispatch authority in a separate pending session slot. Pending reconnects can
replace only that slot and cannot evict or interrupt the active dispatch
transport. The runner durably writes an installer-nonce-bound health
marker in pending state, commits activation, and then replaces the marker with
activated state before the installer removes backups. Commit durably writes
the activated token inventory and, under the same inventory transaction,
performs a bounded exact pending-to-active session-map swap; displaced-socket
cleanup happens only after transaction locks are released. A missing or
superseded pending transport causes a durable inventory rollback and conflict.
If that compensating save fails, memory follows the last known durable active
inventory and activation is reported indeterminate so recovery retains repair
material rather than claiming success. The
installer deletes the prior marker before restart, does not trust filesystem
timestamps, and never restores a prior marker. If readiness fails, it stops the
replacement and restores previous runner-only files only when a bodyless self-
cancellation durably removes the exact pending replacement under the activation
transaction lock. Activation conflict, transport/TLS failure, persistence
failure, or admission-fence uncertainty retains the new credential/runtime and returns a
repair-required failure rather than restoring a potentially revoked secret. It
must first atomically and durably restore the exact requested replacement
bearer to the root-only token file; if that write fails, the runner remains
stopped and re-enrollment is required without predecessor restoration.
Disable and uninstall
remove only remediation and leave monitoring running. The action
credential is never placed in argv or reused as the collector token. The
installer persists the canonical enrollment hostname for runner admission. If
the canonical agent ID is already known, it also writes that non-secret ID to
the root-owned runner environment so the separate runner can register before
the collector's first report populates its identity file; the private identity
file remains the fallback for later-generated IDs. The direct binding takes
precedence consistently during runner startup, activation health, and
self-revocation, and issuance rejects identities outside the runner's bounded
action-identity vocabulary. The installer
uses the Go lifecycle client with a root-only token file for exact durable self-
revocation before local teardown, so the bearer secret does not enter argv. If
any runner artifact exists, server unreachability, TLS/auth failure, or missing
credential stops and disables the runner but retains every artifact for retry or
manual server-side revocation. Runner WS and lifecycle HTTP require HTTPS/WSS
with system/custom CA trust or exact certificate-DER pinning; plaintext is
loopback-only and generic installer insecure/curl `-k` is never inherited.
Collector update recovery may retain its legacy insecure flag without blocking
normal system-root trust for the independently configured runner. Enrollment
must omit the HTTPS runner bypass rather than treating that collector flag as
runner policy. `TestInstallSHActionRunnerRecoveredCollectorTrust` executes
recovery, private config writes and the actual lifecycle binary with confined
system roots, a custom CA and an exact pin. Untrusted and wrong-pin controls
send no credential-bearing request. This does not establish native service
installation, release inclusion or recovery on a reporter's host.
The runner must retain a writable host filesystem because its closed protocol
performs real package, storage, guest, and container mutations;
`ProtectSystem=strict` is therefore forbidden for that unit. This exception
does not apply to the collector or helper and does not relax the runner's
separate identity, credential, network, capability, state, or receipt bounds.

Safe-profile migration is never an ordinary update side effect.
`--safe-profile-inspect` is read-only and reports the current authority,
platform support, provider differences, and unchanged action-runner state;
`--safe-profile-apply` snapshots the collector/helper files and identity before
installing the typed-helper monitoring-only profile; and
`--safe-profile-rollback` restores that committed snapshot without broadening
privilege or changing the independently enrolled runner. These operations fail
closed outside Linux systemd. Appliance, non-systemd, Windows, and macOS
profiles retain an explicitly named legacy/full-trust path until their service,
filesystem, update, helper, and runner boundaries have separate proof.
Apply also fails before mutation when the effective collector fragment differs
from the installer-owned unit or any systemd drop-in is present. Commit requires
the effective non-root/no-ambient-capability unit, a live helper protocol
response, and a registration `lastSeen` newer than the frozen legacy
collector's value. Before the local transition, apply calls the exact
host-bound authority-reduction API and fails closed unless `agent:exec` and
`agent:manage` are durably removed. The rollback manifest restores only the
installer-owned state-root metadata plus the Proxmox registration markers the
apply path can mutate; it never replays collector-controlled descendant paths,
and every rollback strips the legacy command flag rather than reversing the
server-side reduction. Rootful Docker remains an explicit migration
degradation: without a collector-owned, readable and writable rootless runtime
socket, the typed helper supplies summary-only container inventory and the
report carries `collectionMode: typed-helper-summary`. Stats, secondary
inventory, update checks, and actions remain unavailable; the safe profile
never restores Docker by adding the collector to a root-equivalent group.
Safe-profile rootless discovery is deferred until `pulse-agent` exists and
selects across Docker and Podman as one set. Exactly one live socket must be
owned and readable/writable by the collector UID before its URI and runtime
directory enter the service environment. Root-owned, cross-user, unreadable,
remote, and simultaneously usable Docker/Podman endpoints fail closed; the
agent repeats this exact-one admission before the first API probe and on every
reconnect, then requires daemon metadata to attest rootless mode. An exact pin
is recovered only from the root-owned collector service unit when it is not
group/world-writable, so
updates preserve the choice while the socket is offline. The running collector
can move between direct rootless monitoring and typed-helper summary fallback
without a restart or collector action authority. Legacy Docker report-response
commands and autonomous cleanup/update work remain disabled in the safe
collector even while direct rootless monitoring is active. Legacy/root discovery retains
its separate rootful-Docker-first behavior for compatibility.

Live collector-owned rootless-runtime proof is deliberately separated from
the immutable schema-v7 systemd packet. The opt-in
`scripts/run-secure-runtime-rootless-qualification.sh` wrapper creates fresh,
network-isolated Ubuntu/systemd hosts for real rootless Docker and Podman,
never mounts a host daemon socket, and records each host identity separately.
It installs a fresh valid machine ID into each stopped container before first
systemd boot, and the combined validator rejects duplicate Docker and Podman
machine identities rather than accepting a shared image-derived fallback.
The exact qualification packet remains outside the image layers; the image
must pre-create its root-owned, mode-`0700` packet destination before the
wrapper injects artifacts into each stopped disposable container. The image
must also pre-create the separate root-owned, mode-`0700` `/opt/pulse/result`
output boundary; receipts are written there instead of volatile `/run` state so
systemd user-manager cleanup cannot erase completed qualification evidence.
Direct recovery is complete only after the full stable telemetry digest is
observed; the first semantic-only report cannot satisfy the qualification wait.
Final cleanup removes the exact rootless and rootful fixture containers while
both runtime APIs are live, then stops the services and delegated user manager.
After the services stop, Podman cleanup uses the local runtime CLI to reset each
rootless and rootful storage identity before stopping the user manager. It
deletes runtime state only after the kernel mount table proves that no mount
remains at or below any dedicated runtime root; container inventory and unit
state alone cannot authorize storage deletion.
The outer wrapper forgets a tracked container only after strict labeled removal
succeeds, preventing already-removed hosts from producing false manual-cleanup
warnings when a later runtime fails.
Rootless Docker uses its supported `slirp4netns` driver inside the outer
`--network none` container only; an unsupported `host` RootlessKit driver or
an outer default route invalidates the proof. The disposable host uses a
private cgroup namespace without a host cgroup bind mount, creates an active
delegated systemd user manager for the dedicated runtime identity, and removes
that manager's linger state during cleanup.
The qualification control plane must honor the installer's fail-closed
teardown contract: it authenticates the exact collector binding, records the
removal before returning the matching agent ID, rejects the removed bearer,
and provisions a distinct replacement credential for the subsequent legacy
migration. The final uninstall must independently remove that replacement
binding before local files, services, or fixed helper state disappear.
Its standalone `secure-runtime-rootless-v1` receipt must bind the exact
qualification, collector, helper, installer, source-manifest, socket,
fresh-install, legacy-migration, restart, fallback, recovery, ambiguity,
authority, and cleanup evidence before the independent validator can emit a
local artifact-bound self-attestation. All three Go artifacts require explicit
VCS stamping at build time; unavailable revision or clean-worktree metadata is
a build failure rather than an attestable omission. Checking in the harness or passing its
ordinary contract tests is not live qualification. The exact packet at source
commit `60041ad9e60c282c892f944e04f777b874991a5d` passed all eleven canonical
scenarios for Docker and all eleven for Podman on distinct disposable hosts.
Its secret-free receipt SHA-256 is
`7a116d63ab0cd1560482165055f0a8c9158ce0a8333a27bd9e8256582a52dfb5` and
its local artifact-bound attestation SHA-256 is
`566279ecd7d7dfa89c92f24243e9fcd5ae3e295d4284bd559d4be42f1e83b3b5`.
The validator matched 418 governed source hashes, exact artifacts, the two
runtime-specific socket profiles, distinct host and daemon identities, and all
twenty-two scenario records. The sanitized evidence record is
`docs/release-control/v6/internal/records/secure-runtime-rootless-v1-local-qualification-2026-09-01.md`.
This qualifies only the exercised local rootless monitoring, migration,
fallback, recovery, ambiguity, parity, authority, and cleanup paths. It is not
published-release provenance, default-profile authorization, rootless
action/update qualification, or independent security review, so the safe
profile remains opt-in.
When both runtime sockets are present for ambiguity refusal, the validator
checks each entry against that runtime's own recorded GID and mode while using
the current disposable host's collector UID and canonical socket path.
Failed runtime tests must retain the disposable systemd journal and container
log before nonce-bound cleanup; absence of a receipt is not a replacement for
the causal failure record.

Live rootful-runtime proof is also separated from the schema-v7 systemd
packet. The explicit
`scripts/run-secure-runtime-rootful-qualification.sh` wrapper creates distinct
network-isolated Ubuntu/systemd hosts for real rootful Docker and Podman and
never mounts a host daemon socket. The disposable image masks the distro's
Docker and Podman service, socket, auto-update, transient-cleanup, and restart
units plus the distro containerd service before first boot, so exact systemd
running state cannot be confused with expected nested-runtime housekeeping
failures. Each scenario starts only its explicit runtime-specific daemon unit,
rechecks zero failed units before receipt acceptance, proves the explicit
Docker daemon's child containerd exits, and removes the complete Podman socket
boundary during cleanup. Its standalone schema-v1 receipt binds the
exact canonical remote-main commit, immutable Ubuntu base-image digest,
qualification, collector, helper, installer, every compiled installtests
package input, source manifest, canonical root-owned socket, summary inventory,
migration, restart, loss, recovery,
bounded operation, update-preservation, authority-isolation, and cleanup
evidence before the independent validator can emit a local artifact-bound
self-attestation. All Go artifacts require exact clean VCS metadata and all
retained outputs use a private mode-`0700` host directory. Checking in the
tooling or passing its contract tests is not live qualification, published
release proof, default-profile authorization, or independent review.

Release builds and archives carry both helper and runner binaries for the five
Linux targets (`amd64`, `arm64`, `armv7`, `armv6`, and `386`) with checksum,
Ed25519, and SSH signature sidecars. Exact archive/container-context validation
must prove those assets rather than inferring them from collector packaging.
Every canonical candidate also carries one Linux amd64 secure-runtime
qualification packet compiled on a GitHub-hosted runner. That compiler emits
three version-distinct predecessor collectors plus byte-for-byte
reproductions of the ordinary release collector, helper, and runner, a closed
build contract, and portable SLSA compiler provenance. Hosted candidate
assembly rejects the packet unless those three current binaries reproduce the
ordinary payload exactly, then publishes only the predecessor collectors next
to the ordinary current binaries and binds the compiler provenance and build
contract through the normal SBOM, checksum, Ed25519, SSH-signature, immutable
manifest, and assembly-provenance path. The update signing private key remains
absent from compilation and is used only by hosted candidate assembly.
Published prerelease packets automatically enter the separate disposable
Ubuntu/systemd qualification workflow. The release workflow dispatches that
qualification from the exact annotated RC tag, and the child fails unless its
workflow execution ref and SHA equal the peeled tag commit. That workflow consumes the immutable
release assets and four release signatures, runs the canonical twenty-three-scenario
schema-v7 lab, and applies the release-candidate attester against the exact
GitHub release ID, tag, source commit, checksums, compiler provenance, assembly
provenance, and update-key fingerprint. The attester anchors the candidate to
the branch the control plane maps the version to: `origin/main`, where the
release train cuts every release, or a legacy `origin/release/vX.Y` line that
the control plane still maps for a historical version. It verifies that
remote-tracking ref against the canonical origin's live branch tip. The v7 host starts a rootful Docker
daemon inside the disposable systemd container without mounting the hosted
runner socket or exposing a TCP listener. It imports an offline, source-bound
fixture image and proves legacy inventory, summary-only typed-helper parity,
helper restart continuity, degraded status-only reporting during helper loss,
and complete recovery while the collector remains unable to open the rootful
socket. Its retained receipt remains explicit
self-attestation rather than external security review, and successful packet
production or execution does not change the safe profile from opt-in.
This packaging proof does not establish live platform qualification: helper
update staging/activation/restart/rollback on a real systemd host, real
Docker/Podman and Proxmox action execution, systemd migration rehearsal, and
appliance support remain residual qualification work and must not be described
as complete.

Published exact-version install and rollback guidance must preserve the server
and Unified Agent installer boundary. Supported systemd and Proxmox LXC
deployments may use `/bin/update --version vX.Y.Z` only when the installed
helper belongs to the Pulse server installer. Community-scripts Proxmox
containers may own a different `/bin/update` that ignores the version argument.
Generated install and rollback sections must each state this ownership boundary
and link the signed server-installer flow from the candidate's versioned docs,
with the exact installation or rollback target, for absent or unverified helpers.
Operators verify the resulting version after restart.
Runtime deployment detection in `internal/updates/version.go` classifies a
community-scripts container as `proxmoxve` from either the legacy `ct/pulse.sh`
text in `/bin/update` or the `export UPDATE_SCRIPT_NAME="pulse"` line of the
community-scripts/core update bootstrap that replaced it; the Pulse installer's
own helper also classifies native-installer hosts as `proxmoxve`.
Signed installer recipes run in a fresh temporary directory and stop on any
download or signature-verification failure before executing the installer.
`scripts/tests/test_signed_installer_docs.py` executes both documented recipes
with controlled download and verification failures and checks exact-version
forwarding on success.
`/opt/pulse/scripts/install.sh` and release archives' `scripts/install.sh` are
Unified Agent installers and must never be presented as server rollback
commands. Docker guidance instead pins the target image and recreates the
container. The promotion resolver, manual release trigger, rendered release
body, current release packet, and shipped upgrade guide must agree on those
deployment-specific paths.

Images assembled from immutable release payload contexts must restore
executable mode on copied Unified Agent binaries before creating the
architecture-resolved `/usr/local/bin/pulse-agent` link. Detached signature
sidecars remain non-executable. Exact-candidate container qualification must
prove both mode boundaries on the assembled server image before publication,
rather than relying on post-publication image validation. Release validation
may delete invalid assets and rewrite validation annotations only while a
release is still a draft. A post-publication edit is observation, not authority
to mutate or destroy an immutable release; failed revalidation records a
failing status and requires an explicit corrective release path.
Asset-validation banners report asset checks only, never publication readiness.
Both draft and post-publication banners must explicitly distinguish asset checks
from installed-service health, release convergence, clean soak and stable
publication approval, while retaining the individual check summary.
`scripts/release_control/render_release_body_test.py` executes the workflow
wording branch for both states and verifies these reporting limits; this local
proof does not qualify an installed service or authorise release mutation.
The activation marker is part of that complete draft packet: its stored digest
must be checked before publication, and customer convergence is forbidden until
GitHub reports the release immutable and its signed release attestation verifies.
The marker must also retain the verified server and provider control-plane image
digests. Normal and activation-recovery publication both fail closed without
those identities, and convergence may forward only the values read from the
immutable marker to public-container alias promotion.

The accelerated exact-SHA release worker must preserve release-gate fidelity
under its own resource envelope. Bounded frontend static checks and integration
image preparation may overlap, but the full frontend test suite and the
race-enabled backend release suite must run serially. Both suites saturate the
dedicated worker when combined; concurrent execution can stretch otherwise
passing monitoring tests into load-induced failures and must not be used as a
release-latency optimization.

### Provider-MSP unlicensed startup uses one Compose configuration

The provider bundle leaves `CP_PROVIDER_MSP_LICENSE_FILE` blank when evaluation
issuance is deliberately skipped or unavailable. Both pre-issuance and final
setup validation use the same shipped Compose file: a blank host path mounts
`/dev/null` as the required unused secret source and leaves the daemon licence
path unset; a supplied path maps to `/run/secrets/provider_msp_license` and must
validate. Setup no longer substitutes an explicit empty licence path only for
its first configuration parse. Image pins, Docker proxy, storage guardrails,
least-privilege mounts and all Stripe/Relay exclusions are unchanged.

The `Provider MSP startup` PR/main workflow uses exact-source credential-free
checkout and the declared Go/Node graphs on a disposable hosted Linux VM. It
builds real API assets and the release daemon using only synthetic test licences,
then runs the opt-in `TestProviderMSPProductionStartup` Compose transport. Missing
Docker/Compose fails; a skipped test cannot satisfy the job. The test checks actual
mounted secrets, licensed/unlicensed readiness and authenticated plan limits,
account/owner persistence across clean restarts, explicit licence/configuration
refusals, and owned container/network/volume teardown. It does not use an edge
router, customer data, production Docker socket, licence service or release
publisher. The offline process transport verifies the daemon but is not proof of
the native Compose mount or a full provider installation/tenant lifecycle.

The startup acceptance helper treats only command stdout as machine readback.
Successful Compose stderr warnings remain in the test log, never in container
identities, published loopback ports, mount hashes, bootstrap facts or teardown
inventories. Failed commands still fail acceptance and retain both output streams.
`TestProviderMSPStartupCommandReadbackSeparatesStderr` exercises all six readback
shapes with a real child process that emits an unset-variable warning;
`TestProviderMSPStartupCommandFailureRetainsBothStreams` verifies non-zero exit
and diagnostic retention. These offline controls do not establish hosted Compose
readiness, mounted-secret identity, persisted restart or clean owned teardown.

The Linux-only startup fixture and its command controls must be excluded at
compile time on other platforms. A runtime platform skip cannot prevent the
control-plane's Unix-only dependencies from breaking Windows installer checks.
`TestProviderMSPStartupFixturesStayLinuxOnly` exercises Go's file-selection
rules for Linux, Windows and macOS; cross-compilation of the complete installer
test package must also succeed. This does not substitute for execution of the
Windows lifecycle controls or macOS installer and logging checks on native CI.

### Investigation telemetry release notice (17 November 2026)

`docs/releases/TELEMETRY_SCHEMA_V23.md` is the pending disclosure for the first
client release carrying independent investigation-run telemetry. Its Changed
and Before you upgrade sections survive the actual What’s New parser, keeping
the content-free scope and receiver/client rollout boundary visible. The note
is source disclosure, not a release qualification or permission to deploy.
`whatsNewModel.test.ts` verifies the notice and rollout limits remain in the
post-update packet. Existing exact-candidate release gates remain unchanged.

The Helm chart requires one server and `Recreate` on persistent storage.
Old values can include `RollingUpdate` and omit the OpenShift profile.
Keep one writer even with `--reuse-values`. Check agent image and command
defaults when the old chart used a retired unpinned image.

Chart probes must reach the process they check. While an agent probe is
enabled and no `PULSE_HEALTH_ADDR` is supplied, the chart sets it to
`agent.healthPort` on all pod interfaces, because the agent's loopback default
refuses the kubelet. Server probes use `server.probeScheme`, or HTTPS when the
chart's own settings enable it with both TLS files.

A Helm rollback replays the selected revision. Keep a revision with
`Recreate`, the existing image and its matching data before changing
versions. Returning to v5 needs the data backup and keys as well.
An older Helm 4 installation can need `--server-side=false` for the
first strategy change. See `docs/KUBERNETES.md`.

## Canonical Files

1. `cmd/verify-agent-release/` validates the final copied collector artifacts before release packaging.

1. `scripts/verify-agent-executable-identity.sh` builds the exact staged-source packet and requires full format, installer and ARM execution proofs.

1. `internal/agentidentity/version-pattern.txt` is the shared runtime/producer version grammar.

1. `scripts/build-agents.sh` uses the published target matrix and canonical release metadata recipe for developer agent builds.

1. `internal/agentidentity/identity.go` owns executable package, release stamp and Go compiler target identity.

1. `internal/updates/`
2. `internal/api/updates.go`
3. `frontend-modern/src/api/updates.ts`
4. `frontend-modern/src/components/UpdateBanner.tsx`
5. `frontend-modern/src/components/WhatsNewCard.tsx`
5a. `frontend-modern/src/components/WhatsNewContent.tsx`
6. `frontend-modern/src/components/whatsNewModel.ts`
7. `frontend-modern/src/utils/localStorage.ts`
4. `cmd/pulse-control-plane/main.go`
5. `cmd/pulse-control-plane/mobile_proof_cmd.go`
6. `cmd/pulse-control-plane/provider_msp.go`
7. `cmd/pulse-control-plane/provider_msp_backup.go`
8. `cmd/pulse-control-plane/provider_msp_install_proof.go`
9. `cmd/pulse-control-plane/provider_msp_preflight.go`
10. `cmd/pulse-control-plane/provider_msp_proof.go`
11. `cmd/pulse-control-plane/provider_msp_recover.go`
12. `cmd/pulse-control-plane/provider_msp_status.go`
13. `internal/cloudcp/provider_msp_backup.go`
14. `internal/cloudcp/provider_msp_recovery.go`
15. `internal/cloudcp/docker/manager.go`
16. `internal/cloudcp/docker/labels.go`
17. `internal/cloudcp/tenant_runtime_rollout.go`
13. `.github/workflows/build-release-candidate.yml`
13a. `.github/workflows/compile-release-payload.yml`
13b. `.github/workflows/qualify-secure-runtime-release.yml`
14. `.github/workflows/build-and-test.yml` uses `scripts/ci_component_only.py` to select the component-only PR checks and `scripts/ci_backend_only.py` to select the backend-only PR fast path that skips Vitest `frontend-unit` shards.
14a. `scripts/release_control/run_go_package_slice.py`
14. `.github/workflows/create-release.yml`
14. `.github/workflows/deploy-demo-server.yml`
15. `.github/workflows/helm-pages.yml`
16. `.github/workflows/promote-floating-tags.yml`
17. `.github/workflows/promote-private-pro-runtime.yml`
18. `.github/workflows/publish-docker.yml`
19. `.github/workflows/publish-helm-chart.yml`
20. `.github/workflows/qualify-release-containers.yml`
20. `.github/workflows/release-convergence.yml`
21. `.github/workflows/release-dry-run.yml`
22. `.github/workflows/retry-release-convergence.yml`
23. `.github/workflows/update-demo-server.yml`
23a. `.github/workflows/recover-demo-server.yml`
23b. `.github/scripts/recover-demo-runtime.sh`
23c. `.github/scripts/demo-runtime-transaction.py`
23d. `.github/scripts/dispatch-demo-runtime.py`
23c. `.github/scripts/resolve-demo-runtime-profile.sh`
24. `.github/workflows/validate-release-assets.yml`
25. `.github/workflows/install-sh-smoke.yml`
25a. `scripts/check-github-release-immutability.sh`
26. `scripts/release_control/customer_promotion_lease.sh`
27. `pulse-enterprise:.github/workflows/build-pro-release.yml`
28. `pulse-enterprise:scripts/build-pro-binaries.sh`
29. `pulse-enterprise:scripts/build-pro-release.sh`
30. `pulse-enterprise:scripts/validate-pro-release-line.sh`
31. `pulse-enterprise:scripts/validate-pro-release-line_test.sh`
32. `pulse-pro:.github/workflows/promote-paid-runtime-release.yml`
33. `pulse-pro:scripts/validate_paid_runtime_distribution.py`
34. `pulse-pro:scripts/tests/test_validate_paid_runtime_distribution.py`
23. `docs/RELEASE_NOTES.md`
24. `docs/releases/`
25. `docs/MSP.md`
26. `frontend-modern/public/docs/MSP.md`
27. `docs/UPGRADE_v6.md`
28. `frontend-modern/public/docs/UPGRADE_v6.md`
28. `docs/release-control/v6/internal/PRE_RELEASE_CHECKLIST.md`
29. `docs/release-control/v6/internal/RC_TO_GA_REHEARSAL_TEMPLATE.md`
30. `docs/release-control/v6/internal/RELEASE_PROMOTION_POLICY.md`
29. `package.json`
30. `package-lock.json`
31. `frontend-modern/package.json`
32. `frontend-modern/package-lock.json`
33. `frontend-modern/vite.config.ts`
34. `go.mod`
35. `go.sum`
36. `scripts/build-release.sh`
37. `scripts/build-release-binaries.sh`
37a. `scripts/build-secure-runtime-qualification.sh`
38. `scripts/release_build_targets.sh`
39. `scripts/run-release-backend-tests.sh`
40. `scripts/shard_go_tests.py`
37. `scripts/generate-release-notes.sh`
37a. `scripts/capture-release-note-visuals.sh`
37b. `scripts/release_control/capture_release_note_visuals.mjs`
37c. `scripts/release_control/release_note_visuals.py`
37d. `.github/PULL_REQUEST_TEMPLATE.md`
37. `scripts/check-workflow-dispatch-inputs.py`
38. `scripts/clean-mock-alerts.sh`
39. `scripts/com.pulse.hot-dev.plist.template`
40. `scripts/dev-check.sh`
41. `scripts/dev-deploy-agent.sh`
42. `scripts/dev-launchd-setup.sh`
43. `scripts/dev-launchd-wrapper.sh`
44. `scripts/hot-dev-bg.sh`
45. `scripts/hot-dev.sh`
46. `scripts/lib/hot-dev-runtime.sh`
47. `scripts/lib/hot-dev-auth.sh`
48. `scripts/install-container-agent.sh`
49. `install.sh`
50. `scripts/install.ps1`
51. `scripts/install.sh`
52. `scripts/uninstall-sensor-proxy.sh`
52. `scripts/install-mcp.sh`
53. `scripts/install-mcp.ps1`
55. `scripts/pulse-auto-update.sh`
55a. `scripts/installtests/auto_update_systemd.py`
56. `scripts/release_control/internal/record_rc_to_ga_rehearsal.py`
57. `scripts/release_control/record_rc_to_ga_rehearsal.py`
58. `scripts/release_control/release_promotion_policy_support.py`
59. `scripts/release_control/resolve_release_promotion.py`
60. `scripts/release_control/mobile_release_gate.py`
61. `scripts/release_control/mobile_release_gate_test.py`
62. `scripts/release_control/live_runtime_proof.py`
63. `scripts/release_control/live_runtime_proof_test.py`
64. `scripts/release_candidate_manifest.py`
65. `scripts/release_control/validate_artifact_release_line.py`
65a. `scripts/release_control/secure_runtime_attestation_v6.py`
65b. `scripts/release_control/secure_runtime_source_manifest_v6.json`
65c. `scripts/release_control/secure_runtime_attestation_v7.py`
65d. `scripts/release_control/secure_runtime_source_manifest_v7.json`
65e. `scripts/installtests/testdata/secure_runtime_docker_fixture.go`
66. `scripts/release_ldflags.sh`
66a. `scripts/release_update_key.go`
67. `scripts/run_cloud_public_signup_smoke.sh`
68. `scripts/run_demo_public_browser_smoke.sh`
69. `scripts/demo_public_browser_smoke.cjs`
70. `scripts/run_hosted_staging_smoke.sh`
71. `scripts/trigger-release-dry-run.sh`
72. `scripts/trigger-release.sh`
73. `scripts/toggle-mock.sh`
74. `deploy/provider-msp/`
75. `deploy/helm/pulse/`
76. `tests/integration/playwright.config.ts`
77. `tests/integration/QUICK_START.md`
78. `tests/integration/README.md`
79. `tests/integration/scripts/bootstrap-hosted-mobile-onboarding.mjs`
80. `tests/integration/scripts/hosted-mobile-token-runtime.mjs`
81. `tests/integration/scripts/hosted-tenant-approval-store.mjs`
82. `tests/integration/scripts/hosted-tenant-runtime.mjs`
83. `tests/integration/scripts/hosted-tenant-runtime-restart.mjs`
84. `tests/integration/scripts/managed-dev-runtime.mjs`
85. `tests/integration/scripts/relay-mobile-token-helper.go`
86. `tests/integration/tests/helpers.ts`
87. `tests/integration/tests/runtime-defaults.ts`
88. `docker-compose.yml`
89. `scripts/install-docker.sh`
90. `scripts/validate-published-release.sh`
91. `scripts/validate-release.sh`
92. `scripts/release_asset_common.sh`
93. `scripts/backfill-release-assets.sh`
94. `.github/workflows/backfill-release-assets.yml`
95. `.github/scripts/check-demo-reachability.sh`
96. `.github/scripts/setup-demo-ssh.sh`
97. `scripts/trigger-stable-patch.sh`
98. `scripts/verify-github-release-integrity.sh`
99. `scripts/verify-release-container-images.sh`
100. `scripts/release_control/verify_release_container_images_test.py`
101. `.github/workflows/release-lifecycle-rehearsal.yml`
102. `scripts/release_lifecycle_rehearsal.sh`
103. `scripts/release_lifecycle_rehearsal_versions.py`
104. `.github/workflows/dependency-advisory-watch.yml`
105. `scripts/dependency_advisory_watch.py`
106. `tests/integration/scripts/settings-scroll-audit.mjs`
107. `tests/integration/scripts/managed-local-backend.mjs`
108. `scripts/browser_os_packages.py`
109. `scripts/playwright-apt.conf`

`scripts/installtests/run_unix_contracts.py` is the canonical exhaustive native Unix installer execution runner. Its dedicated verification files are `scripts/installtests/native_unix_contract_runner_test.go` and `scripts/tests/test_native_installer_contract_runner.py`. Script-smoke discovery and the native Go wrapper execute that same Python control suite, so phase inventory, failure propagation and real compiled-Go exit behavior retain one verification source.

## Shared Boundaries

The self-hosted evaluation installer asks once before installing packages.
Only an affirmative response or an explicit unattended opt-in seeds
`CP_MSP_ONBOARDING_TELEMETRY=true`. Existing environments keep their choice.
Only provider client containers may receive a recording deadline. They never
receive the platform's deduplication receipt.

Installer-managed helper upgrades restart the verified executable after effective isolated-unit and fixed socket-identity validation. Daemon reload or enabling an already-active socket alone does not replace an old process. Failure to restart aborts the installer and uses the existing safe-profile recovery transaction; collector-only updates still cannot replace the helper or unit.

`frontend-modern/src/utils/localStorage.ts` is a shared browser-preference key
registry, not deployment state. Workload presentation preferences added there,
including the Proxmox guest-memory comparison basis and per-surface workload
column widths, must remain optional, client-local, and backwards-compatible. A
missing or invalid stored memory basis falls back to the shipped guest-allocation
view; missing or invalid column widths fall back to the responsive table layout.
The shareable `cols` query parameter may temporarily override the viewer's
column layout, but it must not rewrite their stored preference. None of these
presentation values can affect install, upgrade, update, release, or
artifact-selection behaviour.

1. `frontend-modern/src/api/updates.ts` shared with `api-contracts`: the updates frontend client is both a deployment-installability control surface and a canonical API payload contract boundary.
   The version payload consumed by this client must preserve the distinction
   between the running app build `version` and the deployable
   `agentUpdateTargetVersion`; update/install surfaces may display the app
   build, but agent update prompts must only use the agent target when the
   backend exposes one.
1. `internal/agentidentity/identity.go` shared with `agent-lifecycle`, `api-contracts`: the executable package, release identity and compiler target authority is shared by agent activation, download API validation and release artifact selection.
1. `internal/agentidentity/version-pattern.txt` shared with `agent-lifecycle`, `api-contracts`: the canonical release-version grammar is shared by runtime executable identity and release producer validation.
2. `internal/api/updates.go` shared with `api-contracts`: update handlers are both a deployment-installability control surface and a canonical API payload contract boundary.
3. `internal/cloudcp/docker/labels.go` shared with `cloud-paid`: hosted tenant Docker labels are both a Pulse Cloud runtime contract boundary and a deployment-installability rollout boundary.
4. `internal/cloudcp/docker/manager.go` shared with `cloud-paid`: hosted tenant container management is both a Pulse Cloud runtime contract boundary and a deployment-installability rollout boundary.
   Tenant runtime containers must use bounded Docker `json-file`
   logging so rollout and canary fleets cannot consume unbounded production
   host storage while they remain running.
   Tenant runtime creation and rollout must also resolve the workspace display
   name from the tenant registry and inject it as `PULSE_TENANT_NAME` next to
   `PULSE_TENANT_ID`; the rollout path is the canonical way a display-name
   change reaches a running client container, because rollout recreates the
   container with freshly resolved environment.
   Provider-hosted MSP workspace creation and preflight must prepare or report
   the configured tenant runtime image, configured Docker network, Docker
   daemon reachability, and storage-admission guardrails before the provider
   treats a fresh install as ready for client onboarding.
   Provider-hosted MSP installability treats `CP_DOCKER_NETWORK` as the
   provider ingress/support network, not the client runtime network. Each
   workspace runtime must be created on a per-tenant bridge derived by the
   Docker manager, with Traefik routing pinned to that bridge through
   `traefik.docker.network`. The packaged compose stack must label the Traefik
   and control-plane support containers so the control plane can attach them to
   each tenant bridge before starting the client runtime.
   The client runtime must be started as the rootless Pulse UID/GID by the
   Docker manager, with tenant data ownership prepared on the host before
   container creation. Provider-hosted installability proof must therefore
   exercise the actual `CreateAndStart` path with the real Pulse entrypoint
   shape, not only raw Docker container creation, so capability drops and the
   read-only root filesystem cannot break first tenant startup unnoticed.
   `pulse-control-plane provider-msp proof` must exercise the first-client
   onboarding path through workspace creation, client-bound install token
   generation, tenant-local unified-agent report ingest, tenant-bound install
   token rotation, rotated-out token rejection, handoff exchange,
   tenant-runtime report schedule creation, portal-visible active-alert rollup
   facts, and duplicate-hostname isolation before provider-hosted MSP
   installability is treated as proven. The proof is license-backed by default:
   `license_file` must be the
   resolved provider MSP plan source unless the operator explicitly opts into
   the local-development `--allow-env-plan` escape hatch.
   When the root-running provider proof mutates files on behalf of an already
   running rootless tenant, it must reconcile the full tenant mount tree to the
   Docker manager's configured runtime UID/GID before the next live-runtime
   stage. Credential rotation, handoff, report ingest, and portal-rollup proof
   must not leave owner-only tenant state readable only by the control plane.
   The same proof surface must also keep adversarial client-boundary probes in
   scope: workspace-limit check/create must be locked against concurrent cap
   bypass, handoff tokens must reject cross-workspace retargeting without being
   consumed, org-bound agent report tokens must not write into another client
   runtime, and rotated-out install tokens must be rejected immediately.
   `pulse-control-plane provider-msp install-proof` is the packaged fresh
   install rehearsal: it must bootstrap the provider owner, run license-backed
   preflight and status checks, run the workspace/runtime proof with cleanup
   delayed until after backup capture, create and verify a recovery archive,
   dry-run restore into a separate target data dir, dry-run failed-workspace
   recovery, remove proof workspaces when requested, and report final
   operational status.
   The packaged provider MSP compose bundle defaults to
   `CP_CONTROL_PLANE_MODE=provider_hosted_msp`, but must allow
   `pulse_hosted_msp` as an operator override for Pulse-operated MSP stacks
   without forking the deployment artifact. Both modes use the same
   `provider-msp` command group, license-backed proof path, isolated client
   runtime containers, and runtime URL shape `https://<client-id>.${DOMAIN}/`.
   `deploy/provider-msp/run-install-proof.sh` is the compose-level operator
   wrapper for that rehearsal. It must validate the provider `.env` and compose
   config, require a reachable Docker daemon, optionally pull the pinned
   provider images, start Traefik before proof workspace creation so isolated
   tenant bridges can attach their ingress support container, run the one-off
   `provider-msp install-proof` command through the packaged control-plane
   service, start the long-running provider stack, and finish with
   `provider-msp status`.
   `deploy/provider-msp/upgrade.sh` is the compose-level pre-upgrade and
   pre-maintenance runner for provider-hosted MSP. It must keep dry-run mode
   non-mutating, validate the provider `.env` and compose config, check
   provider status and preflight, create and verify a fresh backup before
   apply, dry-run restore into a separate target data dir, require backup
   readiness before and after provider service replacement, update the packaged
   Traefik/control-plane services, print the tenant runtime rollout plan for
   `CP_PULSE_IMAGE`, and only execute `tenant-runtime rollout --all --image
   <CP_PULSE_IMAGE>` when the operator explicitly asks for tenant rollout.
   `deploy/provider-msp/setup.sh` is the first-time provider host setup
   artifact. It must install the Docker/compose host prerequisites, create the
   provider data and backup layout, validate the provider Docker network when
   it already exists and otherwise let compose create it with the configured
   subnet, copy the provider MSP deploy bundle into a stable operator
   directory, create a private `.env` from the provider template when needed,
   fail closed on placeholder image refs, missing signed MSP license files,
   Dockerless production provisioning, disabled storage guardrails, or
   Stripe/cloud-signup variables, validate compose, and optionally hand off to
   `run-install-proof.sh` when the provider account name and owner email are
   supplied. Because provider-hosted MSP provisions tenant containers through
   the host Docker socket, the provider data directory must be mounted at the
   same absolute path inside the control-plane container that the host Docker
   daemon will later use for tenant runtime bind mounts.
   Setup must perform its first compose parse with a non-secret placeholder
   when no evaluation file exists yet, pull each resolved digest-pinned image
   without requiring compose secret interpolation, issue the evaluation only
   after those image pulls succeed, and then repeat normal compose validation
   against the installed signed license. Image resolution must accept the
   manifest JSON exposed by current Buildx and retain a human-output digest
   fallback for supported distro-packaged Buildx variants.
   The setup artifact must also generate strong provider secrets when the
   template leaves `CP_ADMIN_KEY` or `CP_TRIAL_ACTIVATION_PRIVATE_KEY` blank,
   enforce minimum admin-key strength and a valid activation signing key before
   compose starts, require `CP_TRUSTED_PROXY_CIDRS` to include the provider
   Docker subnet, create the storage-admission marker directories, and install a
   host-level `DOCKER-USER` rule blocking `169.254.169.254` from tenant
   containers when iptables is available.
   The packaged edge wiring must keep the operator `.env` out of the Traefik
   container: Traefik's environment carries only ACME/DNS material (the
   Cloudflare token passthrough plus the `dns-credentials.env` file that
   `setup.sh` creates with 0600 permissions), never `CP_ADMIN_KEY` or
   `CP_ENTITLEMENT_SIGNING_PRIVATE_KEY`. The wildcard-TLS DNS-01 provider is
   operator-configurable through `ACME_DNS_PROVIDER` (default `cloudflare`):
   with the default provider `CF_DNS_API_TOKEN` is required; with any other
   Traefik dnsChallenge provider, setup must fail closed until that provider's
   credential variables are present in `dns-credentials.env`.
   The setup summary must leave the operator on a working next step, not a
   dead end: it must print the `provider-msp bootstrap` command that creates
   the operator account and portal sign-in link, and the day-2 sign-in
   guidance (re-running `bootstrap` for a fresh owner link and
   `provider-msp portal-link --email` for invited teammates), because the
   bundle default ships without a transactional email provider and the portal
   cannot send sign-in links in that state. `.env.example` must document the
   same commands next to `RESEND_API_KEY` so the runbook and the portal
   sign-in page agree. `provider-msp portal-link` is part of the packaged
   day-2 surface and mints links only for existing account members or pending
   invitees.
   Setup's evaluation and closing guidance must point to Plan for actual paid
   upgrade availability, not promise live Stripe checkout or a time-bound cap
   increase. Operators must remain within the two-client evaluation limit
   until Plan confirms a higher active limit. The ordinary empty-license path
   must not present a lease signing key as a manual purchase step; the explicit
   `--print-lease-signing-public-key` path remains available for separately
   issued custom licenses, which must bind that key.
   Provider-hosted MSP installability must also pass provider-default report
   branding through the packaged tenant environment rather than requiring
   report-specific operator provisioning. The deployable control-plane config
   may carry `CP_REPORT_BRAND_*` values, and `internal/cloudcp/docker/manager.go`
   translates those into generic tenant runtime `PULSE_REPORT_PROVIDER_BRAND_*`
   variables; tenant Pulse runtimes still own report rendering and entitlement
   enforcement.
   `pulse-control-plane provider-msp status` is the non-mutating operational
   companion to that proof: it must report registry readiness, tenant
   state/health counts, stuck provisioning workspaces, Docker runtime
   prerequisites, storage guardrails, and the same license-backed plan identity
   without pulling tenant images unless the operator asks for it. It must also
   surface backup readiness for upgrades and recovery drills by identifying the
   latest verified provider MSP backup archive when one exists, warning when no
   backup is available yet, and offering a strict `--require-backup` status gate
   for pre-upgrade or pre-maintenance checks.
5. `internal/cloudcp/provider_msp_backup.go` shared with `cloud-paid`: provider-hosted MSP backup is both a cloud-paid license/account/runtime continuity boundary and a deployment-installability recovery artifact boundary.
   `pulse-control-plane provider-msp backup create`, `backup verify`, and
   `backup restore` must
   create a Stripe-free recovery archive outside the live
   control-plane/tenant source trees, snapshot SQLite control-plane and
   client databases through an online backup path because client runtimes keep
   running (a client database that cannot be snapshotted is copied as it is,
   with a warning), include tenant runtime directories for all
   non-deleted registry workspaces, include the signed MSP license file when
   the plan source is license-backed, verify the manifest, tenant registry
   snapshot, license artifact, and tenant runtime directories, and fail closed
   on restore when target provider MSP state already exists unless the operator
   explicitly uses the replace gate after stopping the control plane.
   Restore must also fail closed on the size of what it writes. Archive entries
   are attacker-influenced, so the size a tar header declares is a hint used
   only for an early reject, never the bound: extraction must enforce a
   per-entry cap and a cumulative whole-restore cap against the bytes actually
   copied, so a decompression bomb, a sparse entry declaring a huge logical
   size, or a corrupt stream cannot fill the target volume. An entry that
   overruns either cap must fail the restore and remove its partial file rather
   than truncate it into a file that looks complete.
   A restore that fails partway must roll the target back to an empty state.
   The replace gate has already deleted whatever it replaced, so leaving the
   half-written tree behind hands the operator a control plane that looks
   bootable and forces the retry through the replace gate again; the failure
   must instead clear the restore targets it wrote and say so in the error.
   `backup verify` applies the same entry rules as restore, so an archive that
   restore would refuse fails before the replace gate deletes anything. Relative
   links inside one client's directory are restored after every file is in
   place; any other link, hard link or device entry is refused.
6. `internal/cloudcp/provider_msp_recovery.go` shared with `cloud-paid`: provider-hosted MSP failed-workspace recovery is both a cloud-paid license/account/runtime continuity boundary and a deployment-installability recovery artifact boundary.
   `pulse-control-plane provider-msp recover` must offer a dry-run plan and an
   explicit execution path for failed, stuck provisioning, and unhealthy active
   client workspaces; it must require the signed provider MSP license source by
   default, refuse to recover from missing tenant data, and reuse the canonical
   tenant-runtime rollout path before marking the workspace active again.
7. `internal/cloudcp/tenant_runtime_rollout.go` shared with `cloud-paid`: hosted tenant runtime rollout is both a Pulse Cloud runtime contract boundary and a deployment-installability release-rollout boundary.
7. `scripts/install.ps1` shared with `agent-lifecycle`: the Windows installer is both a deployment installability entry point and a canonical agent lifecycle runtime continuity boundary.
   It must expose a non-mutating preflight for the exact Windows agent
   architecture before Administrator-only install changes, accept token-file
   enrollment input, and avoid interactive download-failure prompts when
   launched by generated non-interactive onboarding commands. A completed
   install must own a durable rotating ProgramData log, verify that log
   together with local `/readyz`, and fail closed if required SCM recovery
   actions or non-crash recovery cannot be configured. The Windows native CI
   path must run the reusable lifecycle harness rather than stopping at a
   parser check or foreground self-test.
8. `scripts/install.sh` shared with `agent-lifecycle`: the shell installer is both a deployment installability entry point and a canonical agent lifecycle runtime continuity boundary.
   Action-runner recovery must keep the root service disabled and runtime-masked
   when its effective systemd target fails the installer-owned FragmentPath,
   drop-in, executable, identity, environment, network, or hardening checks.
   An indeterminate server activation may retain the replacement credential and
   files, but it may restart them only after a fresh daemon reload and complete
   effective-target validation; repair-required state is never permission to
   start a unit the same transaction rejected.
   If re-establishing that repair fence fails after inspection temporarily
   unmasks the unit, the installer must surface the fence failure and retain
   predecessor repair artifacts; it must not claim the unit is masked or
   discard the only local evidence needed for manual recovery.
   A caller-supplied `--state-dir` must remain canonical across rendered
   systemd, launchd, OpenRC, rc.d, SysV, NAS wrapper, bootstrap, and reference
   environment artifacts. Update and uninstall without a repeated custom path
   must discover it from the active process or managed service before looking
   at default-path state; explicit custom-path operations must not fall back
   to another default instance. `connection.env` records the canonical state
   and token-file paths without storing the token value. On least-privilege
   installs that file, the saved offline installer, and its integrity record
   live under a separate root-owned installer lifecycle directory rather than
   the collector-writable runtime state directory. Update rewrites the same
   secure service shape, and uninstall removes the discovered canonical
   directory rather than only `/var/lib/pulse-agent`, but recursive removal is
   permitted only when an explicit/default/platform selection or protected
   lifecycle record grants exact authority for that path.
   Token-bearing generated Unix commands must create the ephemeral token file
   after root or sudo elevation under a root-owned mode-0700 bootstrap
   directory, set the token file to mode 0600, and remove the directory on
   every exit. A fresh install must not depend on executing an already-installed
   lifecycle binary to trust an invoking-user-owned temporary token file.
   Post-install verification must not declare server registration
   unconfirmed from a single lookup: the local `/readyz` gate flips before the
   agent's first report cycle completes, so the installer polls the server
   lookup for a bounded retry window before warning. Once the canonical local
   agent ID exists, verification must prefer it over hostname so a previous
   registration cannot impersonate the just-installed process. A 401 or a 403
   caused by missing reporting scope is definitive and short-circuits; a 403
   `agent_lookup_forbidden` during post-start verification is a transient
   first-use ownership race and must keep polling for the new ownership rather
   than falsely rejecting the fresh install credential (#1644).
   When Proxmox integration is enabled, the installer must also report the
   agent's Proxmox registration outcome in its own output: it waits a bounded
   window on the agent state directory, surfaces the reason recorded in a
   `proxmox-<type>-registration-blocked` marker as an installer error with
   remediation, reports success on a `proxmox-<type>-registered` marker, and
   clears those marker families when resetting Proxmox state for a fresh
   registration.
   That verdict is per Proxmox product, not per host. A machine running both
   PVE and PBS registers each product separately and now holds one bootstrap
   grant per canonical type (#1644), so the installer must read the agent's
   `proxmox-detected-types` marker, wait for an outcome from every product it
   names, and print a success or denial line for each. It must not let the
   first marker it finds decide the whole install: a blocked second product
   cannot suppress the first product's confirmed registration, and a confirmed
   first product cannot mask the second's denial. Agents that predate the
   detected-types marker keep the previous first-outcome-wins timing so a
   single-product host does not wait out the full window, and the reset path
   clears the detected-types marker alongside the rest.
   Existing-agent update commands copied from the settings UI must use the
   installer-owned `--update` mode rather than serializing a fresh enrollment
   token into platform notice links. In `--update` mode, `scripts/install.sh`
   must recover the server URL, token-file state, identity material, CA trust
   settings, insecure flag, and persisted agent id from the local installed
   agent state, must fail closed when no existing installation or connection
   state is present, and must refuse to silently become a new install command.
   That recovery must not depend only on a v6 `connection.env`: v5.1.x agents
   that predate persisted connection state may recover the existing URL, token,
   feature flags, identity, and trust posture from the running `pulse-agent`
   process or its systemd service definition, then persist the upgraded runtime
   back through the v6 token-file service-argument path rather than keeping the
   raw token in process arguments. That fallback remains required when the
   operator supplies `--url` on the update command but token, identity,
   feature-flag, or trust continuity still exists only in legacy process or
   service state. Legacy v5.1.x Linux services that relied on the Go agent's
   implicit `/var/lib/pulse-agent/token` fallback may recover that default
   token file only after local process, service, or saved-state context has
   supplied the agent connection shape; the token file alone is not enough to
   convert a missing-state update into a new install. Because v5.1.x agents
   used Go's single-dash flag spelling, the installer-owned recovery path must
   accept both single-dash and double-dash forms for recovered agent args
   without weakening the existing missing-state failure behavior.
   Disk exclusions share that continuity contract. `--disk-exclude` accepts
   device names, device paths, and mount-point patterns, and every repeated
   value must survive live-process or service recovery, update re-entry,
   service rendering, and restart without being collapsed or reordered.
   FreeBSD and pfSense updates have the same continuity obligation without
   Linux procfs or systemd: the installer must read live process arguments via
   `ps` (and environment via `procstat` when available), then fall back to the
   installed rc.d service's `command_args` and `PULSE_*` exports. The parser
   must preserve quoted argument values without evaluating service-file shell
   content, and the rewritten rc.d service must use `--token-file` rather than
   retaining a recovered raw token.
   Every process-termination step the installer performs, and every one it
   writes into a generated boot or watchdog wrapper, must match only the agent
   that installer instance owns. `pkill -f` applies its pattern to the whole
   command line and a leading `^` anchors only the start, so a pattern that
   does not bound its far end also matches a co-installed agent whose binary
   name extends the same prefix, and installs, upgrades, and wrapper restarts
   then take that second agent down with no diagnostic. Binary-anchored
   patterns must therefore terminate at a whitespace-or-end boundary, and a
   deliberately path-agnostic sweep must match the process name exactly rather
   than a bare command-line substring.
   Platforms whose agent runs under a generated watchdog wrapper rather than an
   init system must also stop the previous wrapper before starting a new one,
   and must stop it before the agent it supervises. Killing a supervised agent
   while its wrapper still loops merely races the respawn, and appending a
   second wrapper leaves two loops contending for one agent id with no install
   error to show for it. NAS install paths must be symmetric on this point:
   every branch that writes and launches a wrapper owes the same teardown.
   Uninstall and teardown carry the same ordering obligation for the same
   reason: a wrapper left looping while its agent is removed simply restarts
   the agent that was just stopped. Teardown may match wrappers more broadly
   than install, because it must also reach a wrapper invoked by a relative
   path or stranded at a superseded location, but it stays bound at the far end
   so a backup copy of a wrapper, or an editor holding one open, is never a
   termination target.
   FreeBSD-family uninstall must stop the rc.d daemon(8) supervisor before
   removing the binary, then remove service registration, rc.conf enablement,
   boot wrappers, PID files, token/state, and residual processes before it can
   report success. A checksum-verified native rehearsal must cover install,
   update, reboot persistence, and clean uninstall rather than treating a
   cross-build as complete lifecycle proof.
   Download verification must use a SHA-256 tool that exists on the target
   platform. FreeBSD base ships `sha256(1)` and neither GNU `sha256sum` nor
   Perl `shasum`, so the unified installer and the MCP installer must fall back
   through the available digest tool instead of refusing an otherwise correct
    download. The shared installer helper owns that fallback so every download
    (agent, typed helper, action runner) is verified consistently.
    FreeBSD and pfSense installs must likewise leave the agent with a durable,
    installer-owned rotating log. rc.d has no journal and `daemon(8)` discards
    the child's stdout, so the rendered rc.d service must carry the agent's
    `--log-file` and the install summary must point at that file rather than
    `/var/log/messages`, which pfSense does not ship.
   The shell installer must disclose `--enable-commands` as Pulse command
   execution, disabled by default, and must name both Patrol actions and
   Proxmox LXC Docker inventory as the operator-visible reasons to enable it.
   When enabled, the terminal summary must also state that Proxmox LXC Docker
   inventory still requires explicit server-side
   `PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY=true`.
   The shell installer must also accept `--enable-failure-logs` and
   `--disable-failure-logs`, write `--enable-failure-logs` into the service
   arguments when chosen, and report the choice in the terminal summary as
   "Failed container log lines". It is off by default. Argument recovery during
   an update or reinstall keeps an installed `--enable-failure-logs` unless the
   run named a choice (`FAILURE_LOGS_EXPLICIT`), so `--disable-failure-logs` is
   never undone by the recovered service arguments.
   `--proxmox-backups-from-pbs` follows the same rule through
   `PROXMOX_BACKUPS_EXPLICIT`, in both the full recovery and the Proxmox-only
   recovery that `--update` runs, and `--proxmox-backups-from-pbs=false` is the
   way off. It is off by default. The root server installer's equivalent is
   `PULSE_AUTO_BACKUP_PERMS=false`.
   Host-local opt-outs already on the installed service are carried through
   `install.sh --update` and every `install.ps1` run, though neither installer
   has an option for them: `--disable-auto-update`,
   `--disable-docker-update-checks` and `--disable-registry-credentials`, plus
   `--disable-ceph` and `--disable-cluster-peer-sensors` in `install.sh`.
   For command-enabled PVE agents, the generated systemd unit must keep the
   normal service hardening except for the two flags that block host-side
   `pct exec` / `lxc-attach`: `NoNewPrivileges=false` and
   `RestrictSUIDSGID=false`. That exception is deployment-owned operator truth
   for the Proxmox LXC Docker inventory path and must not leak into non-PVE or
   non-command agent installs.
   Independently of the install-time command flag, the unit for **any** PVE
   agent must grant `AmbientCapabilities=CAP_SETUID CAP_SETGID`. `lxc-attach`
   into an unprivileged guest writes `/proc/<pid>/uid_map`, which requires
   `CAP_SETUID` in the parent user namespace; `NoNewPrivileges` removes it from
   the effective set and simultaneously blocks the setuid
   `newuidmap`/`newgidmap` fallback, so the socket probe fails with
   `write_id_mapping: 61 Operation not permitted`. Gating this grant on the
   install-time flag is not sufficient, because command execution is also
   enabled from the server at runtime (`applyRemoteConfig`) without rewriting
   the unit; an agent switched on that way could run commands but never attach
   to unprivileged guests, so Docker inside them silently vanished from the
   Proxmox page. The grant is deliberately narrower than the
   `NoNewPrivileges=false` exception above: it restores only the privilege
   `lxc-attach` needs and leaves the rest of the sandbox intact.

9. `scripts/run-secure-runtime-rootful-qualification.sh` shared with `agent-lifecycle`: the rootful runtime qualification wrapper is both an agent lifecycle typed-helper provider-boundary proof entry point and a deployment installability proof harness.

10. `scripts/run-secure-runtime-rootless-qualification.sh` shared with `agent-lifecycle`: the rootless runtime qualification wrapper is both an agent lifecycle provider-boundary proof entry point and a deployment installability proof harness.
1. `scripts/verify-agent-executable-identity.sh` shared with `agent-lifecycle`: reproducible canonical executable, installer and emulated ARM update proofs are owned jointly by agent lifecycle and artifact delivery.

## Extension Points

### Exact executable identity and ARM target selection

After compiled-payload and native signing replacements, `scripts/build-release.sh`
checks every published agent target with `cmd/verify-agent-release/` and the
shared identity authority before archive, checksum and release-signature assembly.
The Windows signing producer checks the flag recipe exit status and nonempty
output before compiling. Canonical agent builders consume the release flag recipe
verbatim, including its stamp-assignment spelling. These gates validate artifacts without publishing them. The sealed production
inventories include the verifier's main source; its ordinary unit tests remain
source-CI inputs and are excluded from production provider seals. The standalone
proof checks the general v7 production-source boundary and the verifier/identity
inputs in all four manifests, copied recovery recipe syntax and order, and the
Docker-agent compiler target on the host and emulated ARMv6/ARMv7.

`internal/agentidentity/identity.go` is the common authority for the canonical
main package, supported GOOS/GOARCH/GOARM targets and bounded release stamp.
Release builds use `scripts/release_ldflags.sh`; `make build-agents` uses
`scripts/build-agents.sh` and the published release matrix. Non-trimpath linker
metadata may repeat one identical stamp. Conflicting identities fail closed.
Server download validation checks executable package, target and exact version.
The normal and typed-helper updaters check bounded `--version` and
`--release-identity` output after format, checksum and required signature checks,
before self-test or activation. Static metadata is a signed-artifact contract,
not source or symbol authentication; recorded stamp flags must corroborate the
canonical symbol when linker metadata is present.
Windows rename and saved continuity state share that refusal boundary.
Pro server selection and the dormant Docker helper consume the same target
authority. The published unified agent disables the older Docker updater.
Installer `--update --state-dir <existing-state-dir>` recovers local saved
credentials and installation identity and selects ARMv6 from local armv6l.
Tokens and hostnames never establish CPU or installed-executable identity.


1. Add or change deployment-type detection, update planning, or apply behavior through `internal/updates/`
2. Add or change release-build metadata injection, Docker build-context allowlists, release artifact assembly, hosted secure-runtime qualification compilation and attestation, governed promotion metadata resolution, artifact release-line validation, post-install live-runtime claim proof, the canonical version file, operator-facing release packet content, model-selected visual release-note capture, historical published-release integrity backfill, release asset validation status publication, download endpoint checksum/signature header proof, end-to-end install.sh smoke against staged or published release assets, or the canonical in-repo v6 upgrade guide through `scripts/build-release.sh`, `scripts/build-release-binaries.sh`, `scripts/build-secure-runtime-qualification.sh`, `scripts/release_build_targets.sh`, `scripts/run-release-backend-tests.sh`, `scripts/shard_go_tests.py`, `scripts/release_asset_common.sh`, `scripts/backfill-release-assets.sh`, `scripts/release_ldflags.sh`, `scripts/release_update_key.go`, `scripts/check-workflow-dispatch-inputs.py`, `scripts/capture-release-note-visuals.sh`, `scripts/release-preflight-worker.sh`, `scripts/run-release-preflight.sh`, `scripts/verify-github-release-integrity.sh`, `scripts/verify-release-container-images.sh`, `scripts/release_control/secure_runtime_attestation_v6.py`, `scripts/release_control/secure_runtime_source_manifest_v6.json`, `scripts/release_control/secure_runtime_attestation_v7.py`, `scripts/release_control/secure_runtime_source_manifest_v7.json`, `scripts/release_control/verify_release_container_images_test.py`, `scripts/release_control/capture_release_note_visuals.mjs`, `scripts/release_control/release_note_visuals.py`, `scripts/release_control/live_runtime_proof.py`, `scripts/release_control/live_runtime_proof_test.py`, `scripts/release_control/mobile_release_gate.py`, `scripts/release_control/render_release_body.py`, `scripts/release_control/resolve_release_promotion.py`, `scripts/release_control/validate_artifact_release_line.py`, `scripts/release_control/record_rc_to_ga_rehearsal.py`, `scripts/release_control/internal/record_rc_to_ga_rehearsal.py`, `scripts/release_control/release_promotion_policy_support.py`, `pulse-enterprise:scripts/build-pro-binaries.sh`, `pulse-enterprise:scripts/build-pro-release.sh`, `pulse-enterprise:scripts/validate-pro-release-line.sh`, `.dockerignore`, `Dockerfile`, `docs/RELEASE_NOTES.md`, `docs/releases/`, `docs/UPGRADE_v6.md`, `docs/release-control/v6/internal/RELEASE_PROMOTION_POLICY.md`, `docs/release-control/v6/internal/PRE_RELEASE_CHECKLIST.md`, `docs/release-control/v6/internal/RC_TO_GA_REHEARSAL_TEMPLATE.md`, `scripts/validate-release.sh`, `scripts/validate-published-release.sh`, the operator dispatch helpers `scripts/trigger-release.sh` and `scripts/trigger-release-dry-run.sh`, and the governed release workflows `.github/workflows/backfill-release-assets.yml`, `.github/workflows/build-release-candidate.yml`, `.github/workflows/compile-release-payload.yml`, `.github/workflows/create-release.yml`, `.github/workflows/deploy-demo-server.yml`, `.github/workflows/helm-pages.yml`, `.github/workflows/install-sh-smoke.yml`, `.github/workflows/promote-floating-tags.yml`, `.github/workflows/promote-private-pro-runtime.yml`, `.github/workflows/publish-docker.yml`, `.github/workflows/publish-helm-chart.yml`, `.github/workflows/qualify-secure-runtime-release.yml`, `.github/workflows/recover-release-activation.yml`, `.github/workflows/release-convergence.yml`, `.github/workflows/release-dry-run.yml`, `.github/workflows/retry-release-convergence.yml`, `.github/workflows/update-demo-server.yml`, `.github/workflows/validate-release-assets.yml`, and `pulse-enterprise:.github/workflows/build-pro-release.yml`
   The governed release-build surface also includes
   `scripts/prepare-release-container-context.sh` for exact-candidate container
   assembly.
   Operators may configure an external Linux amd64 worker for the two trigger
   helpers. `scripts/run-release-preflight.sh` must resolve an immutable pushed
   commit, stream the worker implementation stored in that commit over SSH,
   and select either the rehearsal or release profile.
   `scripts/release-preflight-worker.sh` must use a dedicated checkout and
   persistent dependency/build caches while running the portable frontend,
   backend, image-build, and browser-smoke checks that historically caused
   costly hosted-workflow restarts. It must not receive signing keys, package
   publication credentials, or any other release authority. An unconfigured
   worker remains an operator acceleration choice, not a new canonical release
   gate; the typed release gates and the self-contained GitHub release workflow
   remain authoritative.
   Worker startup must compare the complete `go`-prefixed toolchain identity
   from `go.mod` with `go env GOVERSION` so a formatting mismatch cannot reject
   an otherwise exact toolchain or conceal a real version drift.
   The worker must activate an installed `mise` toolchain before its tool
   checks, because it runs over a non-login ssh shell where profile hooks do
   not load; it must leave `GOTMPDIR` unset by default so unix-socket test
   fixtures resolve under `/tmp` exactly as on GitHub runners; and it must
   publish the smoke stacks on a host port pair it has verified free
   (honouring `PULSE_RELEASE_PREFLIGHT_E2E_PORT`), probe health and update
   status on that port, and hand Playwright the same base URL, because a
   worker may also host long-running Pulse instances on `7655` and `17655`
   and a port collision fails the smoke only after every other stage passed.
   Browser smoke must preserve private workspace ownership across the Docker
   user-namespace boundary. On rootless Docker, container `0:0` maps to the
   daemon owner; on rootful Docker, the browser uses the worker's host UID/GID.
   The worker must read the daemon's security options, reject unreadable or
   malformed identity information, and probe the mounted, lockfile-installed
   Playwright CLI before the expensive suites and image build. It must not
   download a replacement CLI or broaden checkout permissions to hide a mount
   identity failure.
   Race-instrumented Go builds must place `GOTMPDIR` under the worker's
   persistent run directory and remove that bounded scratch directory on exit;
   a small WSL `/tmp` tmpfs must not turn release qualification into a false
   product failure.
   The exact-SHA worker must start frontend quality, backend qualification, and
   integration-environment preparation as independent lanes after producing
   the frontend embed bundle. Its receipt must distinguish elapsed wall time
   from the sum of overlapping phase times.
   Release preparation runs on a fresh GitHub-hosted VM for every channel.
   Previous source execution must not influence admission or the outputs that
   start the release dependency graph. It retains a complete exact-SHA checkout
   and all snapshot, source and workflow identity checks. Frontend, backend and
   exact-container qualification also use fresh hosted VMs for every channel,
   independently of Windows-signing policy. Existing capacity planning, inner
   watchdogs and qualification criteria remain unchanged.
   Signing, package publication, and release mutation authority must remain on
   hosted jobs. The bundle job must be independent from frontend quality so
   backend and browser-smoke lanes can start as soon as the bundle is available.
   Cross-platform compilation for every release channel runs once on the
   fresh GitHub-hosted compiler VM using only public embedding keys in a
   separately dispatched GitHub Actions workflow run. The release
   candidate and SignPath workflow run must contain only GitHub-hosted jobs;
   its hosted handoff job may dispatch and wait for the isolated compiler run,
   and compilation must remain separate from signing authority. GitHub can
   answer 404 for a run it has only just created, so that wait must tolerate
   failed run reads for up to ten minutes in a row within its own deadline, and
   must still verify the exact run identity and result afterwards. The compiler
   workflow must execute from the same exact workflow SHA as the parent release
   and must produce one exact-version, exact-source-SHA manifest
   covering the complete frontend and binary payload. That manifest may cover
   canonical relative paths in the payload tree but must reject absolute,
   traversing, or noncanonical names. The upload step must expose GitHub's
   immutable artifact id and archive SHA-256 digest. The hosted candidate job
   must retrieve that exact id, fail closed unless GitHub's artifact API binds
   its name, digest, isolated compiler workflow-run id, and head SHA to the
   exact release source,
   verify the downloaded archive digest itself, and then verify the inner
   payload manifest
   before applying required native binaries, packaging, update-signing, SBOM
   generation, validation, or upload. It must record that verification beside
   the final candidate manifest and must not rebuild the verified payload.
   Every candidate step that reads the requested version under `set -u` must
   bind `inputs.version` explicitly in that step's environment. In particular,
   the exact-SHA compiled-payload verifier must not depend on a version binding
   from an earlier sibling step, because GitHub Actions does not preserve
   step-local environment variables across steps.
   Private signing material and publication credentials must never enter the
   compilation job.
   Post-publication secure-runtime qualification must authenticate before it
   executes. The publication workflow dispatches the reviewed qualification
   control from protected `main`, with the immutable RC tag as its sole source
   input. The qualification workflow must prove its own repository, workflow
   ref and workflow SHA are that `main` control, then check out the detached
   release tag and verify its commit is on the governed release line. Its
   checkout may report either canonical HTTPS origin spelling, with or without
   `.git`; it must reject every other origin before normalising to the exact
   `.git` spelling required by the packet attester. Normalisation must not
   relax the separate remote tag, branch, release and artifact identity checks.
   `.github/workflows/qualify-secure-runtime-release.yml` may download
   caller-owned release assets only into a non-executable holding directory.
   `scripts/release_control/secure_runtime_attestation_v7.py` must copy the six
   binaries, four collector signatures, checksum manifest, assembly and
   compiler provenance, and build contract into one private snapshot, verify
   the immutable release/tag/source identity, hosted compiler chain, canonical
   build contract, production update-key signatures, and exact digests against
   those copies, and publish the snapshot only after every check passes. The
   privileged systemd container must mount that exact snapshot read-only and
   must never execute directly from the download directory. The post-run
   attester must consume the same snapshot paths.
   The outer systemd qualification container must retain `--network none`:
   it may create a non-loopback host-interface canary only as a veth pair
   wholly inside that container's network namespace, with no runner bridge,
   egress attachment, or default IPv4 route. The immutable RC lab uses this
   reachable local canary to distinguish host-network access from the typed
   helper's private network isolation. Canary setup and the no-default-route
   check must fail qualification before that lab if the boundary is absent;
   they must not skip the lab or change the release packet under test.
   The lab writes its receipt and transcript as root inside that container.
   After a passing lab and before attestation, the workflow must hand the
   evidence directory to the runner user without altering its content, so the
   attester can read the receipt and write the attestation beside it.
   Between `helper_update_watchdog_rollback` and
   `helper_update_interrupted_recovery`, the lab must verify the durable
   `/var/lib/pulse-agent/.pulse-update-failed.json` cooldown record for `V4`
   (`failures == 1`, `retryAt` one hour after recovery) and remove that
   per-scenario record before advertising `V4` again, keeping
   `qualify-secure-runtime-release.yml` within its 45-minute budget without
   weakening the production failed-update cooldown.
   PVE jobs must consume their runner users' persistent local Go and npm caches
   directly; disposable-runner Actions cache restore/save phases must remain
   disabled because archiving those same caches adds network work after the
   useful test or compilation process has already completed.
   Private Pro compilation must additionally bind the exact Pulse and
   pulse-enterprise commits in a manifest-covered identity record. It runs once
   on a fresh hosted VM for every channel without restored build caches,
   then crosses the same immutable GitHub artifact-id, archive-digest, run-id,
   head-SHA, and inner-manifest verification boundary before any hosted private
   signing or publication step. The compiler must build only the public Unified Agent matrix
   actually embedded in Pro archives plus the Pro server matrix. The public
   frontend build is a required source-checkout prerequisite because every Pro
   server embeds that exact-SHA
   bundle, so it must overlap the public-agent matrix but must not enter the
   transferred payload. Rebuilding the unused public MCP, server, or
   control-plane payload is not part of this boundary. The
   cross-repository handoff must remain manifest-bound, use compressed artifact
   transfer, and let a hosted runner with sufficient free space skip destructive
   image/toolchain cleanup. The hosted private job must verify both SHAs before
   release signing, R2 upload, private-registry publication, or paid-runtime
   staging.
   Full public compilation may likewise overlap the frontend with agent and
   MCP targets, but its matrix wait set must include only active compilation
   children so the independent frontend child cannot be counted as a completed
   binary task. Every matrix child must be joined successfully before the
   compiled manifest is created, and successful frontend completion must be
   joined before any server or control-plane target that consumes the embed
   directory starts.
   Public and Pro server archives must use the shared canonical staging helper
   and may assemble independent target archives concurrently with a bounded
   worker count. The verified dual-SHA Pro path must stage its five archives
   directly from the precompiled public-agent and Pro-server payloads; it must
   not build, sign, and then discard a complete public release packet first.
   A public server archive carries the agent, privileged helper and action
   runner for its own platform only. The in-app updater of the installed
   version unpacks the whole archive, often into a RAM-backed `/tmp`, so other
   platforms' agents exhaust a 1 GB container. `validate-release.sh` rejects
   them. The running server fetches other platforms from the same release, for
   which every agent, including macOS, is published as a bare signed asset.
   When it cannot, `scripts/install.sh` and `scripts/install.ps1` name the missing
   file and link to the server's own guide for adding it from the complete archive.
   `pulse-v<version>.tar.gz` stays complete for offline use, and
   `install.sh --archive` installs the server for the host's platform from it, after a disk space
   check that grows with the archive. `validate-release.sh` requires every bare agent file and the
   server binaries in the complete archive. Pro archives also carry
   their own platform's agent only: from v6.13.0 the Pro build
   sets `PULSE_RELEASE_PLATFORM_ONLY_PRO_ARCHIVES=true` and gives its image build a
   complete archive of the same agents. Without that setting they stay complete.
   A Pro server without GitHub access adds other agents from the public complete
   archive, never by installing it. The v6.13.0 notes and `UNIFIED_AGENT.md`
   say so. The notes link to the guide of a published version, not to main.
   Container qualification must consume the verified immutable candidate
   archives through `scripts/prepare-release-container-context.sh`, assemble
   the prebuilt runtime, agent, and provider control-plane targets without
   recompiling source, and compare every embedded executable digest with the
   candidate bytes
   before exercising the same local runtime through the Helm install/upgrade
   smoke. The reusable `qualify-release-containers.yml` workflow owns this
   proof. That reusable qualifier must not accept a caller-selected source
   revision: it inherits the caller event's immutable `github.sha`, checks out
   that commit without persisting credentials, verifies the checked-out HEAD,
   and binds candidate-manifest verification to the same SHA before executing
   repository code. Standalone candidate dispatches and dry runs invoke it inside the
   candidate workflow; publishing releases invoke it as a sibling of inert
   draft staging so qualification and upload overlap without weakening the
   activation join.
   A provider-isolation security fix also requires a live two-installation
   Docker result before a candidate carrying it is published. On protected
   `release/v*` pushes, Build and Test checks out the event SHA, preloads a
   digest-pinned helper image, and runs the opt-in provider-pair case against a
   fresh daemon; a skipped test is not a pass. The case provisions the same
   tenant ID in two independently named provider networks, verifies each
   provider's support containers attach only to its own tenant network,
   refuses a same-name unowned network, and checks that cleanup of one
   provider neither detaches nor removes the other's resources. This is
   source-line acceptance, not candidate-image or installed-service proof.
   After packet freeze, the reusable container qualifier repeats the case
   against its already assembled and digest-verified exact-candidate control-
   plane image before Helm smoke. It requires the explicit live-test PASS and
   retains the caller SHA and immutable payload binding; the earlier branch
   result cannot substitute for this candidate qualification or vice versa.
   The server executable and its detached Minisign and SSH signatures are one
   architecture-bound payload unit; cross-archive deduplication must allow
   those three files to differ while continuing to reject drift in every
   universal agent, installer, and script input.
   Images keep every agent for use without network access. When the server
   archives omit them, the preparer adds them from the universal archive of the
   same candidate and requires files present in both to be identical.
   Before publication, `scripts/validate-release.sh` requires every bare agent,
   helper and runner file to be non-empty, listed once in `checksums.txt`, and
   accompanied by its `.sha256`, `.sig` and `.sshsig` files.
   For every edition, updating an existing server with `install.sh --archive`
   takes the version from the archive name and does not need GitHub. A Community
   server that already runs that version gets the menu, whose reinstall also
   repairs the service file. With a renamed archive and no `--version`, Pulse Pro is refused and a Community
   server gets the update menu.
   The container payload must validate the three Windows no-extension aliases
   against their exact `.exe` targets and then omit them, because the image
   recreates those aliases deterministically and the immutable payload
   manifest remains regular-file-only.
   Each alias is a three-member delivery contract: the extensionless binary,
   `.sig`, and `.sshsig` paths must resolve respectively to the signed `.exe`,
   `.exe.sig`, and `.exe.sshsig` files. Archives that carry the Windows
   agents must create those aliases only after signing the payload, and both
   source-built and exact-candidate images must recreate and qualify all three;
   otherwise the download handler rejects the local Windows agent and falls
   through to a release asset with the wrong filename identity.
   Helm Pages convergence must promote the immutable chart artifact produced
   and qualified by the exact create-release run. It must bind that artifact
   to the activated source run, tag, commit, and activation marker, and must
   not repeat chart packaging or the pre-activation kind install/upgrade smoke.
   An existing chart release must explicitly report a non-draft state before
   convergence uploads assets, edits metadata, or advertises it through Pages.
   Matching assets visible to the authenticated workflow do not make a draft
   publicly downloadable. Draft or unknown publication state fails closed
   without implicitly publishing an operator-owned draft. Published matching
   assets remain reusable without replacement. The executable retry fixtures
   in `scripts/release_control/helm_pages_retry_test.py` and the release-policy
   test `test_helm_pages_retry_requires_explicitly_published_chart` protect this
   boundary; they are not live publication or installed Helm qualification.
   Release-to-convergence and cross-repository child-run observation should
   use short bounded polls so GitHub indexing cannot add tens of seconds after
   a required exact run or activation marker has already completed.
   Paid-runtime convergence must retain the download-page browser audit, live
   private broker/image proof, and public-runtime mismatch proof, but may run
   the independent browser and public-boundary checks as a sibling of the
   lease-bound broker mutation so customer-path evidence is not serialized.
   Every sibling proof that calls the tailnet-only license or broker endpoint
   must independently establish the pinned Tailscale connection before that
   call. A connection in the mutation sibling cannot supply network or DNS
   state to another hosted job, and the private distribution validator must
   enforce this placement structurally.
   Candidate archive validation must extract the complete required member set
   from each archive in one gzip pass and validate independent platform and
   universal archives concurrently, allowing the hosted runner to schedule
   decompression across all available virtual CPUs.
   This credential-free lane may run against the isolated rootless
   Docker daemon owned by the low-priority PVE build identity; it must not gain
   host-Docker access, signing keys, registry login, or package-write authority.
   The public orchestrator may stage the exact private packet and private image
   concurrently with public qualification when it binds the anticipated tag to
   the immutable public commit, uses a run-scoped R2 prefix, and keeps the live
   paid-runtime broker unchanged. Public readiness must still verify the final
   tag and every public artifact before convergence may activate that inert
   private staging packet for customers.
   The same rule applies to public exact-version Docker images. Once the
   immutable candidate exists, their credentialed publication may overlap
   container qualification and draft creation when release-line validation is
   bound to the anticipated exact 40-character source SHA, verifies that SHA is
   reachable from the governed release branch, and rejects an existing tag at
   any other commit. Exact-version registry tags are public publication surfaces.
   The candidate predicate must require all exact-source candidate checks,
   including container qualification, draft validation, installer smoke and
   private Pro qualification, before the first public Git tag, Docker tag or
   Helm chart write. `publish_release_tag`, `publish_docker`,
   `publish_helm_chart` and `activate_release` each carry that exact predicate,
   guarded by `!cancelled()` so integration skips are judged explicitly and
   workflow cancellation still blocks every writer. No echo-only join job may
   stand in for it. Restricted drafts bind `target_commitish` without pushing
   a Git ref and do not retain checkout credentials. Only the qualified Git-tag
   publication job retains credentials for its authenticated ref write. Draft
   state never authorizes rewriting an existing public tag.
   `activate_release` then requires the published tag and verified Docker and
   Helm digests directly before activation or floating-alias promotion, and
   `release_commit_verdict` restates every candidate result in place of the
   former readiness join. A failure before qualification
   leaves the unexposed candidate repairable under its intended version. A
   failure during public distribution retains the exposed source identity for
   recovery or a clearly explained successor, since registries are not atomic. The exact-version server and provider control-plane image builds
   are independent consumers of the same immutable container payload and must
   publish and attest in separate matrix jobs. Each matrix leg independently
   verifies the exact checkout and candidate manifest. After both legs finish,
   the reusable workflow must resolve the `v`-prefixed and unprefixed tags on
   Docker Hub and GHCR to one digest per image, verify each registry's keyless
   provenance against the exact source SHA and reusable signer workflow, and
   export those two digests. Parallel assembly therefore cannot weaken the
   readiness join or leave activation trusting a mutable registry tag.
   The backend runner must compile the race-enabled `internal/api` test binary
   once, enumerate every top-level test from that exact binary, and generate a
   deterministic manifest proving a complete, disjoint partition. Each
   partition must preserve the exact order emitted by that binary; sorting or
   hash distribution is not equivalent while legacy tests still exercise
   package-global state. The planner must prefix-compress the exact test-name
   regex and keep a shard in one test-binary process whenever that encoded
   argument fits below the configured byte ceiling. That ceiling must never
   exceed 120,000 bytes, retaining explicit headroom below Linux's 131,072-byte
   per-argument limit. A shard may split only at deterministic contiguous
   batch boundaries when its compressed exact-name regex exceeds the configured
   ceiling. Tests at those boundaries must initialize their own package-global
   prerequisites rather than inheriting state from a prior process. On the
   dedicated 8-vCPU release worker, three API shards and the remaining Go packages may then
   execute concurrently with isolated data directories. A failed shard must
   fail the complete backend gate and terminate every descendant test process;
   sharding must never select a coverage subset or leave orphan race binaries
   consuming the worker. Auto-sharding must not make a permanent one-shard
   decision from the transient memory peak created by sibling credential-free
   release compilers. On an 8-vCPU worker it may wait up to 120 seconds for
   those bounded compile processes to exit, and it must then admit the widest
   shard count the measured available guest memory supports — 10 GiB for three
   race binaries plus the concurrent package graph, 8 GiB for two — degrading
   the shard count instead of failing the release at admission. Those floors
   are grounded in the 2026-08-21 direct worker probe that measured a ~7.5 GiB
   footprint for the complete three-shard gate (8.9 GiB MemAvailable floor
   from a 16.4 GiB idle start, zero swap); the prior 16 GiB requirement
   exceeded the worker's own idle availability and could fail an otherwise
   healthy release. Shard CPU width must be weighted by planned test volume.
   Top-level tests execute serially inside one test-binary process, so a
   shard's wall time tracks the serial duration of its planned range rather
   than its CPU width; the width that matters is runtime, GC, and race-
   detector headroom for the prefix shard's thousands of unit tests, which
   the ~15-test wait-bound integration tails cannot use (prefix shard
   measured 569s at 2 procs versus 484s at 4 on the 2026-08-21 worker
   probes). The volume-weighted allocation must never oversubscribe the
   worker's vCPUs across concurrent shards. The exact RC.6 graph uses measured named boundaries: the fast
   prefix ends at
   `TestWebSocketOriginAllowsTrustedForwardedHostedOriginIPv6Loopback`, and
   the repeated integration-server tail is divided after
   `TestServerInfoEndpointMethodNotAllowed`. The planner fails closed if those
   anchors disappear or reorder, and the manifest records them while
   continuing to prove exact ordered, complete, disjoint coverage. The backend
   job owns a 40-minute ceiling, preserving post-step and runner-cleanup
   headroom above both the 1,106-second slowest API shard observed during the
   first `v6.4.0-rc.9` qualification attempt and the inner watchdog, while each
   invocation retains the canonical 30-minute Go timeout as protection against
   a stuck package.
   The warm-path release-control performance objective is 15 minutes or less
   from dispatch to definitive publication/convergence. This objective is an
   optimization target, not permission to weaken exact-SHA qualification,
   signing, artifact integrity, installer smoke, or convergence proof.
   Customer convergence should be dispatched as soon as the immutable draft
   and applicable private packet are staged, so its credential-free activation
   waiter can absorb hosted-runner startup while the readiness join finishes.
   That early run remains inert until it verifies the exact public activation
   marker. If the exact source release run terminates without an uploaded
   marker, the waiter must fail promptly without acquiring the promotion lease
   or mutating a customer surface. If GitHub's release API proves the exact
   marker asset is already uploaded but the public download edge still returns
   a transient 404, the waiter must allow a separate bounded propagation grace
   before failing. A publicly readable marker with the wrong immutable identity
   fails immediately rather than consuming that grace.
   The rehearsal diagnostic spec is opt-in by design, so both the hosted
   rehearsal and its worker profile must set `PULSE_E2E_DIAGNOSTIC=1`; invoking
   that spec while leaving it skipped is not browser proof.
   Normal releases are single-build promotions. The exact pushed SHA must
   produce one release candidate with the policy-required native signing lanes
   through `.github/workflows/build-release-candidate.yml` while independent
   release checks run in parallel. `create-release.yml` may stage only that
   candidate after `scripts/release_candidate_manifest.py` verifies its version, source
   SHA, filenames, sizes, and SHA-256 values. The GitHub release must remain an
   unpublished draft until every exact-version customer artifact required by
   the cut has passed its owned proof. It must then be published and publicly
   verified before any mutable customer pointer or live environment advances.
   After complete local packet validation, the GitHub-hosted candidate assembly
   job must issue SLSA v1 provenance over every file represented by the
   pre-provenance candidate manifest. It must preserve the resulting portable
   Sigstore bundle as `release-build-provenance.sigstore.json` before sealing
   the final immutable candidate manifest. The publication job may transport
   only that manifest-bound bundle; it must not replace candidate-build
   provenance with a later publication-bound attestation.
   Standard post-upload validation
   must compare that manifest with GitHub's server-side asset digests instead
   of downloading the complete release packet again. Historical repair and
   release-edit validation may use the full-download fallback because those
   paths do not have a same-run candidate manifest.
   The candidate job timeout must cover signed multi-platform assembly, full
   local packet validation, manifest creation, and artifact upload; the
   observed release path requires a 60-minute ceiling even though the build
   itself is expected to finish much earlier.
   Tarball entry validation must extract the requested files once per archive;
   it must not decompress a multi-gigabyte release archive again for every
   required entry, and the release-promotion contract test must reject a return
   to per-entry archive streaming.
   A manually dispatched release rehearsal must activate the same
   candidate build whenever its required `version` input is non-empty and must
   apply the same channel-specific native-signing policy as a publish run.
   macOS notarization remains mandatory for both prerelease and stable
   candidates. Windows Authenticode is unavailable for stable candidates from
   `v6.3.2` onward under the standing owner policy until production credentials
   and certificate authorization are explicitly confirmed ready. Prerelease
   candidates and stable candidates under that standing unavailable policy may
   retain checksum and detached-signature verification without Authenticode
   while the release packet explicitly discloses the unknown-publisher warning.
   New stable versions must not require per-version unsigned allowlist updates
   while this state is active. Restoring signing requires a reviewed policy and
   code change after the release owner confirms readiness; external account
   state alone must not change release behavior. When Authenticode is enabled,
   a cheap signing-configuration job
   must report every missing secret for the platforms required by that
   candidate before either platform runner is allocated. Stable Windows signing must use SignPath's GitHub
   trusted-build-system action by default, submit an immutable GitHub artifact
   by id, verify every returned executable, and retain evidence binding the
   request, source SHA, signer identity, and file digests. A repository-secret
   PFX backend is an explicitly selected break-glass fallback only.
   Production SignPath signing requests require manual approval in the
   SignPath UI, so the Windows signing lane must split submission from
   collection: the build job submits the immutable artifact without waiting
   and records the signing request id, and a separate collection job absorbs
   approval latency, downloads the signed result for the recorded request,
   verifies it, and writes evidence. A collection timeout must fail with
   operator re-run guidance, and re-running the failed collection job must
   reuse the recorded request rather than rebuilding or resubmitting. The
   compiled payload, secure-runtime packet and signed macOS binaries must be
   retained as long as the recorded request, or a late approval cannot finish.
   macOS command-line agent notarization must fail closed unless
   `notarytool --wait --output-format json` reports `Accepted`, then verify the
   exact candidate bytes with strict `codesign`. Bare Mach-O command-line
   binaries are not app bundles, so `spctl --assess --type execute` is not a
   valid post-notarization gate for this artifact shape.
   Scheduled watchdog rehearsals omit that input and must skip candidate
   signing while retaining the non-publish policy and integration checks.
   Release-facing agent-paradigm blurbs under `docs/releases/` must describe
   `pulse-mcp` as a generic MCP adapter for MCP-speaking clients, not a
   client-specific release artifact, and full-surface token guidance must come
   from the manifest-owned `requiredScopes` list so release notes cannot drift
   away from the shipped adapter.
   The `install-sh-smoke.yml` workflow runs end-to-end against staged or
   published release assets in a privileged systemd container. During a
   release cut it downloads the exact draft assets through the authenticated
   GitHub Release API; manual post-publication checks may use the public release
   URL. It downloads `install.sh` and `install.sh.sshsig`,
   runs the README-documented `ssh-keygen -Y verify` step against the
   real signed asset using the README's pinned key, re-checks the
   server-installer banner / `--version)` arg handler / agent-banner
   absence against the published bytes (not just the local build), then
   actually runs `bash install.sh --archive <tarball> --disable-auto-updates`
   inside the container and asserts `systemctl is-active pulse`, a 200
   from `/api/health`, and a version match from `/api/version`.
   `create-release.yml` must call this workflow as a downstream
   `workflow_call` after `validate-release-assets.yml` succeeds and before
   customer activation for every release that is neither a draft-only nor a
   `historical_asset_backfill_only` run; without
   that wiring the smoke gate exists but never protects a release. Draft-only
   release runs are not a publication boundary and must stop after staged
   release validation, skipping the install smoke, Helm chart staging, mutable
   pointer promotion, private Pro publication, and final activation sequence.
   The README's pinned `pulse-installer` ed25519 key must verify
   `install.sh.sshsig` for the published release; this is enforced by
   `scripts/validate-release.sh` at build time and re-verified by
   `install-sh-smoke.yml` against the served asset.
   Provider MSP evaluation installation must use a dedicated
   `pulse-provider-msp-v<version>.tar.gz` release asset, never a source-branch
   archive. The asset must contain the complete `deploy/provider-msp/` bundle,
   stamp the control-plane and tenant Pulse images to the same exact release
   tag before `setup.sh` resolves them to registry digests, and participate in
   the normal immutable candidate manifest, checksum, detached-signature,
   release upload, and activation-read checks. Until such an asset is actually
   published, `docs/MSP.md` and its shipped frontend copy must fail closed and
   describe evaluation onboarding as request-assisted rather than directing
   operators to execute mutable source as root.
3. Add or change root server installer, shell installer, Docker bootstrap installer, Windows installer, container-agent installer, legacy sensor-proxy cleanup, repo-root compose defaults, or auto-update script behavior through `install.sh`, `scripts/install.sh`, `scripts/install-docker.sh`, `scripts/install.ps1`, `scripts/install-container-agent.sh`, `scripts/uninstall-sensor-proxy.sh`, `docker-compose.yml`, and `scripts/pulse-auto-update.sh`
   Canonical server deployment paths also stamp the privacy-bounded outbound
   telemetry deployment label without changing runtime behavior: the image
   defaults to `container_other`, repo-root Compose overrides it to
   `docker_compose`, documented direct Docker commands set `docker_run`, and
   the root server installer writes `systemd` into its generated unit. The
   runtime accepts only the fixed labels documented in `docs/PRIVACY.md` and
   must collapse an arbitrary operator value to its container/binary fallback
   rather than exporting an image name, path, command, URL, or free-form text.
   The root `install.sh` server installer owns its fresh-host dependency
   bootstrap for supported Debian, Ubuntu, and Proxmox targets. It must install
   `curl`, `wget`, `ca-certificates`, and `openssh-client` before installing
   release archives, with `jq` as an optional reliability dependency; release
   signature verification depends on `ssh-keygen` from `openssh-client` and
   must not fail on a minimal supported host solely because that package was
   absent before installation started.
   The server systemd unit that root `install.sh` writes
   (`install_systemd_service`) hardens with `NoNewPrivileges=true`, which
   strips setuid and file capabilities from every child the server executes.
   ICMP availability probes exec the system `ping` binary, so the same
   hardening block must also grant `AmbientCapabilities=CAP_NET_RAW` with a
   matching `CapabilityBoundingSet=CAP_NET_RAW`; dropping either regresses
   ICMP availability checks to permanent failure on every systemd install
   (discussion #1554). `scripts/installtests/root_install_sh_test.go`
   (`TestRootInstallServiceGrantsIcmpProbeCapability`) pins the pairing, and
   `docs/CONFIGURATION.md` documents the `systemctl edit` override for units
   written before the grant existed.
   Unattended update execution must fail closed on service availability
   (#1630): `scripts/pulse-auto-update.sh` `perform_update` must leave the
   service running on every exit path when it was active before the attempt,
   including the installer-exits-nonzero rollback branch. The generated
   `pulse-update.service` gates on `ExecCondition=systemctl is-active`, so a
   service left stopped also silently disables every future unattended run.
    This is enforced by a `service_was_active`-guarded restart in each rollback
    branch plus the `ensure_service_restarted` RETURN-trap backstop, and pinned
    by `scripts/installtests/pulse_auto_update_test.go`
    (`TestPerformUpdateRestartsServiceWhenInstallerFails`,
    `TestEnsureServiceRestartedHonorsPriorServiceState`) and
    `scripts/tests/test-pulse-auto-update.sh`. The `ensure_service_restarted`
    RETURN-trap backstop must disarm itself with `trap - RETURN` on its first
    invocation (#2128): a RETURN trap is not scoped to `perform_update`, so
    leaving it installed re-runs it when a later function returns, and the
    function-local `installer_tmp`/`signature_tmp` are gone by then — under
    `set -u` the updater then aborts with `installer_tmp: unbound variable`
    after a successful update, failing `pulse-update.service` even though the
    install and version verification succeeded. Both trap installs (the early
    service-only trap and the tempfile trap) must disarm, and the tempfile trap
    must expand `${installer_tmp:-}`/`${signature_tmp:-}` so a stray invocation
    cannot abort the script. Pinned by
    `scripts/installtests/pulse_auto_update_test.go`
    (`TestPerformUpdateDoesNotLeakReturnTrap`). For the same reason, root
   `install.sh` writes outside the hardened update unit's writable set
   (`ProtectSystem=strict` with `ReadWritePaths` covering the install dir,
   config dir, `/tmp`, the auto-update helper's directory and the unit
   directory — everything else, including `/bin` and `/etc/profile`, stays
   read-only) must be idempotent and non-fatal warnings rather than errexit
   aborts: the `/bin/update` helper heredoc, the PATH appends to
   `/etc/profile` and `/etc/bash.bashrc`, and the `/usr/local/bin/pulse`
   convenience symlink (`install_binary_symlink`, which must also keep an
   already-correct link without rewriting it). An abort in any of these kills
   the installer after the new binary is installed and the service is
   stopped, landing in the rollback branch above; transient read-only
   remounts hit the same paths on unhardened installs. Pinned by
   `scripts/installtests/root_install_sh_test.go`
   (`TestRootInstallScriptUpdateHelperWriteIsNonFatalOnReadOnlyPath`,
   `TestRootInstallScriptBinarySymlinkIsIdempotentAndNonFatal`) and
   `scripts/tests/test-install-update-resilience.sh`.
   The top-level `install.sh` asset published on GitHub Releases must be the
   root Pulse SERVER installer (the LXC / systemd / Proxmox VE installer that
   accepts `--version vX.Y.Z`, `--rc`, `--stable`, and friends). The rendered
   AGENT installer (`scripts/install.sh`) ships only inside release tarballs
   at `./scripts/install.sh` and inside Docker images at
   `/opt/pulse/scripts/install.sh`, and is served at the running server's
   `/install.sh` endpoint; it is intentionally never the top-level GitHub
   Releases asset. `scripts/pulse-auto-update.sh` and the root `install.sh`'s
   own `--rc` / `--stable` / `--version` self-refetch flows all fetch
   `releases/<tag>/install.sh` and execute it via `bash -s -- --version vX.Y.Z`,
   and the README quickstart documents the same pattern. Publishing the agent
   installer in that slot silently breaks every one of those flows because the
   agent installer rejects `--version` as an unknown argument; this drift
   shipped across v6 rc.1 → rc.5 (April 12 → May 11, 2026) before being caught.
   Installer-facing command-execution copy must remain aligned with the served
   agent installer: Proxmox LXC Docker inventory may be described only as an
   opt-in host-side path that requires both agent command execution and server
   guest-Docker inventory opt-in.
   `scripts/validate-release.sh` must therefore fail the release if the
   published `install.sh` does not carry the server-installer banner, does not
   handle `--version)` in its argument parser, contains the agent installer
   banner string, or does not print the server installer's version-pinning
   help line when invoked with `--help`.
   The served `/install.sh` endpoint must only ever hand out the AGENT installer,
   never the top-level GitHub `install.sh` release asset (which, per the rule
   above, is the SERVER installer and rejects the "Install on Linux" wizard's
   `--url` / `--token-file` with "Unknown option"). Two layers enforce this and
   both must hold: (a) `internal/api/unified_agent.go::handleDownloadInstallScriptCommon`
   serves the locally bundled agent installer and has no GitHub fallback at all —
   it must never proxy the GitHub `install.sh` asset; a present-but-unsigned local
   agent installer is served as-is (nothing on the `curl ... | bash` agent path
   verifies the signature headers, so an unsigned-but-correct local script beats a
   signed-but-wrong proxied one) and a genuinely-missing local script fails closed
   with 503; and (b) a server install should still deploy the script's
   `.sig` / `.sshsig` sidecars next to it (`/opt/pulse/scripts/install.sh.sig`,
   `.sshsig`) so the served script carries signatures. The Docker image deploys
   these sidecars (`Dockerfile`); `install.sh`'s `deploy_agent_scripts` must
   deploy them for LXC / systemd installs too. The original gap (sidecars never
   deployed on LXC, so the endpoint proxied the SERVER installer) shipped as the
   rc.6 agent-wizard regression (issue #1470).
   The agent installer update path must also cover legacy v5 process-state
   recovery as a first-class installability behavior: a tokenless
   `--update --url <server>` command copied from the v6 UI must be able to
   upgrade an already-running v5.1.x `pulse-agent` that was launched with
   `--url`, `--token`, feature flags, and identity arguments even when
   `connection.env` is missing or incomplete. The upgraded service must be
   rendered through the shared exec-argument builder and use the secure
   `--token-file` runtime path, and explicit update URL arguments must not
   suppress legacy recovery of the remaining connection, identity, feature, or
   trust fields.
   Root `install.sh` Proxmox server auto-registration must not persist a newly
   created monitoring token into Pulse until the installer has applied the
   token ACLs and smoke-tested that exact `PVEAPIToken` against the local
   Proxmox `/api2/json/nodes` endpoint. A failed token smoke check must leave
   the installer in a manual-completion state instead of POSTing
   `/api/auto-register`.
   Deployment bootstrap token behavior remains a deployment-installability
   trust boundary even when the handler is API-owned. `internal/api/deploy_handlers.go`
   must preserve server-derived `owner_user_id` lineage on bootstrap tokens and
   enrollment runtime tokens while keeping deploy binding metadata limited to
   deploy facts such as cluster, job, target, source agent, and expected node.
4. Add or change server update transport and release-note presentation through
   `internal/api/updates.go`, `internal/updates/`,
   `frontend-modern/src/api/updates.ts`,
   `frontend-modern/src/components/UpdateBanner.tsx`,
   `frontend-modern/src/components/WhatsNewCard.tsx`,
   `frontend-modern/src/components/WhatsNewContent.tsx`,
   `frontend-modern/src/components/whatsNewModel.ts`, and
   `frontend-modern/src/utils/localStorage.ts`
   Server update planning must attach the canonical upgrade-readiness verdict
   to `/api/updates/plan` responses before an operator starts a v6 update, and
   `POST /api/updates/apply` must recompute the same verdict and reject
   `blocked` updates server-side rather than trusting the settings UI alone.
   The verdict belongs to the update plan, not to a separate migration wizard:
   it must combine updater capability, rollback availability, registered agent
   continuity, and agent reporting token scope so v5-to-v6 continuity problems
   are visible before relaunch. The root `install.sh` non-UI path must run a
   conservative v5-to-v6 local preflight before replacing the binary, blocking
   unreadable token state and warning about missing, expired, or soon-expiring
   agent reporting scopes without pretending shell-only inspection can prove
   live registered-agent continuity.
   The authenticated running-release notes endpoint must fetch only the exact
   published tag for the running release, cache both hits and misses, stay
   unavailable for source/development builds, and return the canonical release
   body without inventing a second changelog source. The update banner may
   preview only the curated `Highlights` section from update-check metadata,
   while the post-update card must offer the release's categorized user-facing
   change sections (`Added`, `Improved`/`Changed`, `Fixed`, `Security`,
   `Breaking changes`, `Deprecated`, or `Removed`) as a changelog once per
   later installed release. Automatic release communication is limited to a
   compact non-blocking update notice; the detailed changelog may open only
   after explicit operator action (from the post-update notice, clicking the
   running release version in the footer, or the What's new action in Settings
   -> Updates). Preparing that notice records the version
   immediately so a reload cannot turn it into a recurring prompt.
   `frontend-modern/src/utils/localStorage.ts` owns that browser-session notice
   reservation boundary so the release notice and the GitHub gratitude prompt
   cannot create a one-two sequence. The post-update dialog is designed to be
   scanned quickly, headed by the version and release date: authored Breaking
   changes always lead at the top, followed by curated Highlights and optional
   `See the difference` images so users immediately see what changed. Compact
   Known issues, short change lists, and brief Before-you-upgrade instructions
   render directly inline, while long Known issues lists, large multi-section
   change lists, and multi-item Upgrade notes collapse into compact expandable
   rows with item counts (plus an Expand all control for change groups) so
   large releases never become a wall of text. Release authors must put
   critical risks and required safety actions in Breaking changes or Known
   issues, and keep customer release notes concise and user-focused rather than
   mirroring an exhaustive PR inventory.
   A release visual can link to /software-updates only when the build makes
   the page available. This does not trigger a separate upgrade prompt.
   Screenshot URLs must be exact-version public release PNG sidecars, never
   arbitrary remote images or raw PR attachment URLs. Before/now comparisons
   load through the authenticated exact-version release-asset endpoint, which
   validates body references, bounded PNG data and GitHub redirect hosts
   without loosening the application's same-origin image policy. Comparisons
   stack at narrow widths, link to full-size assets and degrade to readable
   text if an image cannot load. A release without grouped change sections
   shows its Highlights list as the changelog, while
   a first baseline, malformed or development version, missing release, or
   metadata-only release stays silent. Text is sanitized independently of
   screenshot rendering and cannot expand the chat Markdown trust boundary.
   For the pre-update preview, release rendering keeps Highlights to at most
   three short plain-text bullets of no more than 140
   characters each, with links, code, issue references, and nested structure
   reserved for the categorized or full release notes. Each Highlights bullet
   names a specific change and where users find it, never a theme or benefit
   slogan, because the preview is all a user reads before installing.
   `scripts/generate-release-notes.sh` and
   `docs/releases/RELEASE_NOTES_TEMPLATE.md` carry that authoring rule as
   the shape of a bullet, not a shipped change a later release could copy.
   The post-update communication boundary does not announce telemetry payload
   changes. Those are disclosed in the dated `Payload changes` section of
   `docs/PRIVACY.md` and in the release notes of the first release that carries
   them, so `frontend-modern/src/components/WhatsNewCard.tsx` renders only the
   release notice and the notice reservation recognizes only the release notice
   and the GitHub gratitude prompt as owners. A retired payload-update banner
   paired a disclosure with a one-click disable action; `security-privacy` now
   owns when an in-app telemetry notice is warranted and forbids that pairing.
5. Add or change local dev-runtime orchestration, managed ownership, browser-runtime proof wiring, frontend/backend coherence diagnostics, canonical developer entry wrappers, deterministic dev auth seeding, dependency manifest floors, frontend build chunking, or dev-runtime helper control surfaces through `scripts/hot-dev.sh`, `scripts/hot-dev-bg.sh`, `scripts/lib/hot-dev-runtime.sh`, `scripts/lib/hot-dev-auth.sh`, `scripts/dev-deploy-agent.sh`, `Makefile`, `package.json`, `package-lock.json`, `frontend-modern/package.json`, `frontend-modern/package-lock.json`, `frontend-modern/vite.config.ts`, `go.mod`, `go.sum`, `scripts/dev-check.sh`, `scripts/toggle-mock.sh`, `scripts/clean-mock-alerts.sh`, `scripts/dev-launchd-setup.sh`, `scripts/dev-launchd-wrapper.sh`, `scripts/run_demo_public_browser_smoke.sh`, `scripts/demo_public_browser_smoke.cjs`, `scripts/com.pulse.hot-dev.plist.template`, `tests/integration/scripts/managed-dev-runtime.mjs`, `tests/integration/playwright.config.ts`, `tests/integration/tests/helpers.ts`, `tests/integration/tests/runtime-defaults.ts`, `tests/integration/README.md`, and `tests/integration/QUICK_START.md`
   First-run browser helpers are part of that dev-runtime proof boundary. They
   must preserve the setup-created API token in the shared runtime state, prefer
   deterministic token authentication after setup, and may use the server setup
   API as a fallback only when the UI wizard fails to complete cleanly under the
   managed hot-dev runtime.
   A successful token probe and a protected workspace URL do not establish
   completed browser bootstrap. Token, cookie reuse and password login wait for
   the mounted authenticated app shell on its resolved workspace destination
   before returning control to a journey. A mounted shell at `/`, `/login` or
   `/infrastructure` still has a default redirect pending and cannot admit the
   next deep link. Browser rejection
   remains an authentication failure rather than a reason to accept the URL or
   retry login. `tests/integration/scripts/fixture-auth.test.mjs` exercises the
   actual token helper with delayed and rejected bootstrap; the runtime-home
   onboarding browser contract also holds a real protected-state request.
   Its cookie control withholds the admission facet and resource snapshot,
   proves a mounted entry still fails admission, then releases the snapshot
   and follows the requested install handoff without being redirected away.
   That regression creates and revokes its own token through the admitted
   session and shared browser-token helper. It must work with cookie-only and
   primary-token fixtures without replacing their remembered credential.
   Protected full-page navigations also await that mounted-shell boundary
   before judging a consuming panel. A loading root is not a ready workspace.
   The delayed-token browser regression owns a fresh page and holds only that
   page's bootstrap reads, so reads from a departing document cannot release
   or stall its control. Responsive threshold edits leave the whole desktop
   row or use the card's Save control before asserting a staged change.
   The Core E2E Docker stack explicitly sets bounded development-only general
   and update request budgets for isolated browser contexts sharing one bridge
   IP. Production limits and authentication limits remain enforced. The API
   contracts subsystem owns validation and exhaustion semantics.
   Core E2E retains a tier's HTML diagnostic report when it fails or produces
   a first-retry trace/failure screenshot, including a retry that passes. Small
   JUnit results are retained for every completed tier. Stable receipts are
   uploaded before probation starts, and both tiers keep the existing three-day
   retention. Artifact presence controls retention, not release readiness or
   probation promotion.
   Settings browser audits scroll the actual application content owner to its
   observed bottom. Traversal must scale with the populated estate rather than
   stop after a fixed number of wheel steps. The browser geometry regression
   `tests/integration/scripts/settings-scroll-audit.test.mjs` retains native
   Chromium/WebKit traversal of short and 30,000px content plus the positive
   horizontal-overflow control; the live mobile audit keeps its bottom and
   overflow assertions. Infrastructure onboarding uses this same content-owner
   audit, including its bottom-position assertion. Its SPA route assertions
   observe the requested URL rather than wait for the document's load event.
   Organization audits use the worker's authenticated cookie context to create
   and activate their API fixtures before entering the workspace. A single
   authenticated detail read scoped to the new organization verifies its ID
   and allows up to 60 seconds for the first tenant monitor startup within
   the existing journey deadline. The browser still selects the organization
   and checks the result under its usual assertion deadline. The initial
   load observes the complete organization list without an intervening reload.
   The audit owns created organization IDs before preparation starts, so a
   preparation failure still reaches the same explicit cleanup boundary.
   License activation has a 15-second server request deadline and tenant
   deletion permits 30 seconds of graceful shutdown. Their fixture requests
   use explicit 20-second and 35-second bounds so the default 10-second browser
   action timeout cannot discard the server verdict. The overall journey
   deadlines and ordinary API request timeout remain unchanged. Shared creation
   cleans up an ID when activation fails before returning it, and batch cleanup
   attempts every owned ID while retaining failures. The controlled organization
   fixture tests preserve rejection, timeout and incomplete-shutdown failures.
   Managed native backend teardown copies its final server log to the existing
   test-results directory before removing its runtime root. Missing pre-launch
   logs still permit cleanup; a failed diagnostic copy cannot silently discard
   the runtime containing that evidence.
   Bottom position and horizontal width are judged from the same browser snapshot.
   If content reflows after traversal, the audit finishes the changed extent before
   accepting that snapshot. A scroll reset with an unchanged extent remains an
   error. Native browser controls reproduce a reflow between the old separate reads,
   verify the newly revealed footer and retain both overflow and scroll-reset
   negative controls. Core E2E runs this native geometry proof once, in shard 1
   after Chromium/WebKit installation and before image admission or container
   startup. Its failure stops that shard and reaches the existing E2E verdict.
   The proof must not depend on probation admission or ignore a failed command.
   The built `index.html` must not modulepreload lazy route chunks: the SRI
   plugin runs with `preloadDynamicChunks: false` so cold start fetches only the
   entry and its static vendor imports (route-level code splitting stays
   effective on slow devices), while dynamic-import integrity remains enforced
   through the generated import map `integrity` block. Reintroducing whole-app
   preloading is a governed regression, not a tuning knob.
   `frontend-modern/scripts/check-bundle-size.mjs` pins this posture against the
   built output (modulepreload links limited to the entry's static imports,
   import map `integrity` coverage of every built JS asset) and is the accepted
   build-output verification proof for `frontend-modern/vite.config.ts` changes
   under the `frontend-build-output` path policy, alongside the dev-runtime
   orchestration proofs for dev-server-facing edits to the same file.
   Managed browser verification must also restart an existing hot-dev session
   when a verification lock is active or the runtime auth file no longer matches
   the deterministic dev user/hash. `tests/integration/scripts/run-playwright.mjs`
   owns the run-scoped `HOT_DEV_VERIFY_LOCK_FILE` handoff so overlapping browser
   proof cannot reuse stale first-run credentials.
   Its npm entrypoint must attempt the existing posttest teardown once whenever
   pretest was launched, including a nonzero setup exit or a failed test launch.
   Failed setup skips Playwright and retains its original exit; teardown failure
   may fail success but cannot turn an earlier failure into success. The handoff
   stays held through teardown and is removed only if this invocation wrote it
   and its complete contents still match. A failed lock preparation starts
   neither setup nor teardown, and a non-hot-dev invocation never removes a
   pre-existing verification lock. This is an ownership observation, not a new
   exclusive lock or protection against an independent writer racing unlink.
   `tests/integration/scripts/run-playwright.test.mjs` executes the actual
   entrypoint with controlled pretest, Playwright and posttest child processes,
   retaining exit precedence, identical run/state handoffs, partial-runtime
   cleanup and foreign/replaced-lock preservation. Script smoke discovers it
   through `scripts/tests/test-e2e-runner-cleanup.sh`. These command-level
   controls do not establish real managed-runtime teardown, descendant reaping,
   catchable-signal recovery, Windows execution or browser acceptance; the
   existing owned shell supervisor and native/browser proofs remain separate.
   The managed and foreground hot-dev entrypoints must share one network-default
   contract: local dev binds frontend and backend traffic to loopback by default
   so installed LAN agents cannot accidentally treat a developer laptop as the
   active Pulse control plane. LAN exposure for agent/mobile testing must be an
   explicit `PULSE_DEV_LAN=true` opt-in; only that mode may bind Vite/backend
   listeners to `0.0.0.0`, include LAN origins, or advertise the detected LAN
   browser entrypoint.
   The canonical shortcut for the installed homelab-agent case is lab-agent
   mode: `PULSE_DEV_LAB_AGENTS=true` must enable LAN exposure plus the
   Proxmox guest Docker detection/inventory opt-ins together, and the
   repo-root wrapper surface must expose that mode through `npm run dev:lab`,
   `npm run dev:restart:lab`, `npm run dev:status:lab`,
   `npm run dev:verify:lab`, and `npm run dev:foreground:lab`. The frontend
   workspace package and Makefile must delegate their lab-agent targets through
   those same repo-root npm wrappers rather than duplicating raw launcher
   commands or teaching developers to paste one-off environment strings.
   After a developer explicitly starts lab-agent mode, the managed and
   foreground hot-dev launchers may remember that local workspace opt-in in
   ignored `tmp/` state so ordinary managed restarts do not silently strand
   already-installed LAN agents or lose the Proxmox guest Docker inventory
   flags. Clean checkouts must still default to loopback-only development, and
   an explicit `PULSE_DEV_LAB_AGENTS=false` / `PULSE_DEV_LAN=false` launch must
   clear the remembered opt-in and return the workspace to local-only binding.
   The hot-dev supervisor must also recover its managed PID file from a live
   `hot-dev-bg.sh supervise` process before treating the runtime as unmanaged.
   Backend health monitoring must distinguish HTTP startup grace from a missing
   backend process: a missing `./pulse` process may be tolerated only for the
   short configured missing-process grace, after which the managed runtime must
   restart it instead of waiting for the full HTTP warmup window.
   Managed hot-dev first-run recovery is part of the same proof boundary:
   non-production dev data directories must seed the deterministic E2E
   bootstrap token when no token file exists, and browser helpers must prove
   the target first-run handoff UI rendered instead of accepting a route match
   while the setup wizard is still blocking the app.
   Hot-dev must also recreate the local Pro audit signing key env binding when
   first-run reset removes the runtime `.env`; otherwise the Pro backend fails
   closed before binding the API port and the supervisor loops without ever
   reaching browser-verifiable health.
   Hot-dev backend launches, supervisor child launches, and takeover restarts
   must also preserve `LOG_LEVEL` and the Proxmox guest-Docker opt-in
   environment (`PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION`,
   `PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY`, and
   `PULSE_PROXMOX_GUEST_DOCKER_INVENTORY_VMIDS`) so live dev verification of
   host-side LXC Docker inventory does not silently restart into default-off
   monitoring.
   Browser authentication helpers used by release and managed-runtime E2E must
   keep session creation below the backend login limiter. Shared helpers must
   treat an HTTP 429 response from `POST /api/login` as the retryable
   `Too many requests` outcome instead of collapsing it into a generic
   connection failure, and release suites that run many scenarios against one
   compose backend must prefer worker-scoped authenticated storage state over
   repeated per-test password logins.
   Multi-tenant release helpers must also treat organization switching as a
   visible runtime-state contract: after persisting `pulse_org_id` and reloading,
   the helper must wait for the Organization selector to hold the requested org
   before a scenario navigates onward, so an interrupted org-list bootstrap
   cannot fall back to `default` and mask the scoped UI under test.
6. Add or change governed release-promotion workflow inputs, operator-facing promotion metadata, the canonical version file, artifact publication lineage enforcement, release note or changelog packet composition, stable-promotion rehearsal summaries, or the optional exact-SHA external-worker acceleration through `.github/workflows/create-release.yml`, `.github/workflows/helm-pages.yml`, `.github/workflows/promote-floating-tags.yml`, `.github/workflows/promote-private-pro-runtime.yml`, `.github/workflows/publish-docker.yml`, `.github/workflows/publish-helm-chart.yml`, `.github/workflows/recover-release-activation.yml`, `.github/workflows/release-convergence.yml`, `.github/workflows/release-dry-run.yml`, `.github/workflows/retry-release-convergence.yml`, `.github/workflows/update-demo-server.yml`, `docs/RELEASE_NOTES.md`, `docs/releases/`, `docs/release-control/v6/internal/RELEASE_PROMOTION_POLICY.md`, `docs/release-control/v6/internal/PRE_RELEASE_CHECKLIST.md`, `docs/release-control/v6/internal/RC_TO_GA_REHEARSAL_TEMPLATE.md`, `scripts/check-workflow-dispatch-inputs.py`, `scripts/release-preflight-worker.sh`, `scripts/run-release-preflight.sh`, `scripts/release_control/mobile_release_gate.py`, `scripts/release_control/mobile_release_gate_test.py`, `scripts/release_control/render_release_body.py`, `scripts/release_control/validate_artifact_release_line.py`, `scripts/release_control/record_rc_to_ga_rehearsal.py`, `scripts/release_control/internal/record_rc_to_ga_rehearsal.py`, `scripts/release_control/release_promotion_policy_support.py`, `scripts/trigger-release.sh`, and `scripts/trigger-release-dry-run.sh`
   That release-promotion boundary also owns prerelease note packet lineage:
   shipped RC notes must remain historically accurate, the top-level
   `docs/RELEASE_NOTES.md` index must continue to point at the current shipped
   and draft packets coherently, and each later RC should get its own draft or
   published release-notes, changelog, and support packet instead of silently
   rewriting the already-shipped `rc.1` operator context in place.
   The same boundary also owns packet discoverability and operator execution
   clarity: the release index must point at the full current RC packet rather
   than only one markdown file, and prerelease runbook commands should stay
   parameterized to the current candidate version instead of hard-coding stale
   `rc.1` examples once later RCs exist.
   Published release bodies must also stay publication-safe even when operators
   feed draft packet content into the workflow: `.github/workflows/create-release.yml`
   must render the public release body through a canonical sanitizer instead of
   publishing `Draft Release Notes` framing, `_DRAFT.md` packet links, or
   duplicate appended `Installation` / `Promotion Metadata` sections verbatim.
   From the release after `v6.4.0-rc.1` onward, that renderer also owns a
   customer-facing communication contract. Public notes lead with one short
   outcome paragraph, use scannable symptom-led changes, and reserve `Before you
   upgrade` or `Known issues` for information users must act on or understand.
   From v6.4.6 onward, the authoring tools and renderer accept a short plain-text
   `Highlights` list and grouped customer sections (alerts, storage, PBS, NAS,
   updates, Pro, service health, security or other improvements). A narrow patch
   may retain `What's improved`. Groups must be non-empty and not duplicate the
   same change, bullets remain bounded, and internal status headings stay out.
   The install-metadata checks bind the current version in the notes title and
   retain Windows signing/warning, companion compatibility and exact stable
   rollback disclosures. Stable maturity and promotion lineage remain bound by
   the changelog and release metadata, not a mandatory public boilerplate
   sentence. Historical published notes are not edited or re-rendered to fit a
   later authoring template.
   The rootful qualification source manifest retains the complete compiled
   install-test package, including the release-notes helper and its exact
   authored-copy fixture, copied-API/temperature/MSP/container-CPU guidance,
   native guidance tools, native-agent frontend prerequisite controls and demo
   transaction tests. Every compiled installer
   test must appear in the manifest's exact paths even though recursive
   production roots exclude `_test.go`; the real manifest reader must hash
   each of those files. Accepting new installer tests must not silently narrow
   that attested source boundary. Canonical Governance runs the rootful
   attestation validator tests on pull requests and main, so a newly compiled
   installer test missing from the exact-path manifest fails CI. This includes
   the split update, removal, fixture-runner, provider-startup and Windows
   controls; production roots still exclude their own `_test.go` files.
   The compiled package's control-plane startup dependency also binds
   `internal/cloudcp`, `pkg/cloudauth` and `pkg/netutil`, with the four
   committed Cloud favicon/portal embed files explicitly hashed. These are
   source inputs, not a change to their rendered content or a new service run.
   Source-binding validation does not execute native/rootful qualification or
   establish installed recovery.
   Qualification counts, readiness assertions, release gates, workflow
   narration, artifact identity, and promotion metadata stay in governed
   workflow summaries and evidence records rather than the public changelog.
   The renderer appends only concise `Install` and exact `Roll back` sections;
   `docs/releases/RELEASE_NOTES_TEMPLATE.md` and
   `scripts/generate-release-notes.sh` are the canonical manual and generated
   authoring entry points for this shape.
   `docs/UPGRADE_v6.md` and its shipped frontend copy
   `frontend-modern/public/docs/UPGRADE_v6.md` must also stay byte-aligned with
   the current RC support packet so upgrade guidance does not keep pointing
   operators at retired rollout/support docs after a later RC packet is
   prepared.
   The upgrade guide's license and entitlement guidance must also stay aligned
   with the free-first self-hosted GA posture: it may describe activation,
   recovery, and signed support handoffs, but it must not teach ordinary
   self-hosted users to start a general in-app trial or depend on hosted AI
   quickstart acquisition as part of the upgrade path.
   The same guide must treat bounded monitored-system, guest, or
   child-resource volume caps after self-hosted v6 activation or migration as
   regressions, not as upgrade outcomes or paid-plan differentiators.
   Release notes, changelog packets, and operator support packets under
   `docs/releases/` must follow the same rule when they mention licensing:
   historical RC context may be preserved, but current self-hosted v6 guidance
   must not present monitored-system volume, child-resource volume, guest
   capacity, or trial eligibility as the active paid model.
   When those packets describe Relay, they must use the same paid-feature
   wording as the pricing contract: secure remote access to the Pulse web UI,
   Pulse Mobile pairing for handoff, push notifications, and 14-day history,
   not generic mobile-app monitoring access.
   Current stable release notes, changelog packets, and operator support packs
   must also preserve the Infrastructure-first navigation contract: they may
   mention Dashboard only as historical context or generic custom-user tooling,
   not as the current default landing route or a current primary v6 surface.
   The active prerelease cut must keep the repo-root `VERSION` file aligned
   with the current RC packet itself: when the governed line moves from `rc.1`
   to `rc.2` or later, the staged release-notes packet, changelog packet, and
   operator support packet must describe that same candidate instead of leaving
   the branch on a newer version string while the in-repo packet still speaks
   for an older RC.
   Later corrective RCs such as `rc.3`, `rc.4`, `rc.5`, `rc.6`, and `rc.7`
   must also carry the live stable rollback target and any prerelease
   trust-root continuity caveat in the
   current release notes, changelog, operator support pack, upgrade guide, and
   release-control evidence record before the release workflow is dispatched.
   The `rc.7` prerelease packet keeps v6 on the opt-in prerelease channel,
   records the current stable rollback target as `v5.1.35`, and must take
   precedence over prepared stable `v6.0.0` packet wording until an actual
   stable GitHub release exists.
   When a draft packet is updated after the candidate tag or draft release has
   already been prepared, the packet must record an exact previous-RC to
   current-candidate commit coverage audit, include any new artifact
   validation or release-pipeline assertions in the release-control evidence,
   and refresh the draft release from the new branch head before publication.
   If more candidate commits land after that audit but before the release
   workflow is dispatched, the same packet must be refreshed again against the
   new candidate head, including the exact commit count, candidate commit hash,
   changed-scope summary, and any new release-risk themes introduced by those
   commits.
   Installer-resolution fixes that affect stable versus prerelease selection
   are one of those release-risk themes and must be named in the current RC
   packet before the release workflow is restarted.
   Release-validation proof corrections that unblock an RC draft, including
   backend CI proof fixes that do not change runtime behavior and runtime
   guard fixes discovered by the release workflow itself, must still be named
   in the audit record and reflected in the candidate commit hash, commit
   count, and changed-scope summary before the workflow is restarted.
   Release workflows and demo-update workflows must derive the OpenSSH
   installer trust key from `PULSE_UPDATE_SIGNING_PUBLIC_KEY`, not from a
   duplicated hand-copied key. The release workflow must fail before
   publication if the repo-root server installer or auto-update script does
   not trust that configured signing key, and the demo-update workflow may
   patch the derived trust key into an immutable historical tagged installer
   copy before executing that installer for an already-published RC.
   A metadata-only packet refresh may identify the last validation commit that
   introduced release risk separately from the packet-refresh commit itself,
   but it must make that distinction explicit in the release notes and audit
   record before dispatch.
   For the `rc.4` release packet, that distinction is explicit: the
   code-backed validation-risk range ends at the config watcher lifecycle fix,
   while a later packet-only refresh may be the branch head used for the final
   release workflow dispatch.
   Reports about betas and release candidates use the ordinary bug form. It and
   active demo/update metadata must stay on generic or current-RC wording
   instead of hard-coding stale `rc.1` examples once later candidates exist.
   GA signoff must also treat prerelease feedback intake as a live surface, not
   a one-time issue export: the owned checklist and release runbook must force
   a last-pass review of new issues, new issue comments, Discussions, and
   equivalent actionable RC reports before a candidate is
   declared feature-complete.
   Paid-user GA is part of that same release boundary: the public Pulse release
   workflow builds OSS `pulse-v...` artifacts only, so release docs and runbooks
   must require a same-tag/same-version `pulse-enterprise` Pro package for
   customer-facing publication, verify `pulse-pro-v...` archives identify
   `Pulse Pro`, and keep the paid install/upgrade path pointed at Pro artifacts
   or a verified paid image before any paid-user Pro runtime claim is made.
   During the v6 RC phase, private Pulse Pro archive prefixes and Docker tags
   must retain the RC suffix from the exact public Pulse RC tag; GA-shaped
   `6.0.0` Pro archive names, R2 prefixes, and Docker tags are reserved for the
   intentional v6 GA publish. Public GitHub release assets and the
   public `rcourtman/pulse` Docker image must be described as community builds
   where paid customers are likely to install or upgrade, and generated public
   release bodies must send Relay, Pulse Pro, and eligible legacy customers to
   `https://pulserelay.pro/download.html` for the private Pulse Pro Docker image
   or Linux/LXC archive. Public Docker and install docs must also preserve a
   `PULSE_IMAGE`-aware compose image line and warn that any hardcoded
   `image: rcourtman/pulse:...` line must be replaced before the private
   Pulse Pro compose commands can move an existing Docker install off the
   community image. The root installer must accept private `pulse-pro-v...`
   archive filenames through `--archive` so direct Linux and Proxmox LXC users
   can keep the normal service setup while installing the private Pulse Pro
   runtime.
   The in-app updater must never install a public community build on the
   compiled Pulse Pro binary: when the running edition is Pro (recorded by
   `pkg/edition`, flipped to `pro` in `enterpriseruntime.Initialize` alongside
   `coreaudit.SetLogger`/`server.SetBusinessHooks`, and keyed off the compiled
   binary — never license-active state), `internal/updates` offers and applies
   updates exclusively through the license server download broker
   (`GET /v1/downloads/pulse-pro` with the installation token and instance
   fingerprint, per `internal/updates/pro_update.go`), verifying the private
   archive against the same pinned `pulse-installer` SSHSIG key plus the
   broker manifest sha256, and refusing GitHub-shaped download URLs outright.
   Public release metadata is consulted separately, without private credentials,
   only to identify a newer published release still awaiting Pro delivery.
   The broker's download and sidecar URLs are signed: the query string is a
   short-lived credential. `internal/updates` must name a failed download in
   errors, update status, update history and log lines by scheme, host and
   path only (`displayURL` and `withDisplayURL` in
   `internal/updates/display_url.go`), because that text is shown in the
   browser and stored. The request itself keeps the full signed URL. Found
   2026-12-07, when a rejected broker link put the whole signed URL in the
   "Update Failed" dialog on a stable 6.10.0 install.
   The broker's `docker.image` is already digest-pinned (`image@sha256:...`),
   with the same digest again in `docker.image_digest`; the download page
   prints it as the compose `image:` line. `proDockerUpdateCommands` in
   `internal/updates/pro_update.go` must accept that form, carry the bare
   image and the digest separately, and refuse an image pinned to any other
   digest. Until 2026-12-07 it read the field as a bare image, built
   `image@digest@digest`, matched neither compose command and dropped the
   commands, so a Docker install was told the download service could not be
   reached and a Pro container was told the license server had sent no update
   commands. Test fixtures must use the broker's real form. Proof:
   `TestProDockerUpdateCommandsImageForms`.
   The broker is dual-channel (pulse-pro side, 2026-07-22): the stable
   manifest slot answers every request by default, and a separate rc slot
   answers `channel=rc`. The Pro updater must send `channel=rc` on the broker
   request for rc-channel installs and must leave the channel parameter unset
   for stable-channel installs, keeping the stable request byte-identical for
   brokers that predate the parameter. A stable-channel install therefore
   tracks the broker's stable slot; the existing client-side guard (a
   stable-channel install refuses a prerelease broker pin and reports "no
   update" with a warning) stays as the backstop for a single-manifest or
   drifted broker.
   An unactivated Pro binary refuses to apply and directs the operator to
   `https://pulserelay.pro/download.html` and the `install.sh --archive` path.
   This is required because the community self-update flow (the in-app GitHub
   path, `install.sh` defaults, and the unattended
   `scripts/pulse-auto-update.sh` timer — which must skip when the installed
   binary reports `Pulse Pro`) targets the public `rcourtman/Pulse` community
   assets and would replace the Pro binary and silently strip Audit, RBAC,
   Reporting, and SSO from a paying customer. A community binary with an
   active paid license is still community and must keep its normal
   self-update; the `frontend-modern` update banner keeps the in-app apply
   affordance for auto-updatable Pro deployments (the broker path preserves
   the Pro runtime) and surfaces the portal path for deployments the updater
   cannot drive, such as Docker.
   The one sanctioned way a community binary moves onto the Pro runtime from
   inside Pulse is the explicit runtime switch in
   `internal/updates/pro_runtime_switch.go` (`GET /api/updates/pro-runtime`,
   `POST /api/updates/pro-runtime/apply`). It never infers a switch from
   licence state on an ordinary update: only a request carrying
   `SwitchToProRuntime` takes the broker path on the community edition. The
   broker decides eligibility from the activation's licence (a 401/403 is
   reported as `not_eligible`, any other failure as `unavailable`), and the
   check makes no network call without activation credentials. The in-place
   switch is limited to systemd and Proxmox LXC deployments, accepts the Pro
   build of the running version or newer and refuses an older broker pin, and
   runs the same apply pipeline as an update (signed archive, manifest hash,
   pre-install self-test, backup, restart), so the recorded update-history
   entry keeps the normal rollback back to the community build. Docker
   installs get the broker's digest-pinned Docker command block as
   `ProRuntimeSwitch.docker` instead, never the community image.
   The switch check applies the same stable-channel guard as the Pro update
   check and apply (`stableChannelRefusesProPin` in `pro_update.go`): a
   stable-channel install whose broker pin is a prerelease is answered
   `prerelease_only` with the pinned version and is offered neither the
   in-place switch nor the Docker command block, so a stable install is never
   moved onto a preview Pro build; rc-channel installs are still offered it.
   The switch picks its broker channel with `resolveProRuntimeSwitchChannel`,
   not the update channel setting alone: a running preview build reads the rc
   slot even while the setting is the default stable, because a switch changes
   the runtime and not the version, and the stable slot is older than any
   preview build. Check and apply must resolve the channel through that one
   function, and an explicitly requested channel still wins. Until 2026-12-07
   a 6.11.0-beta.4 community container on default settings was answered
   `older_release` and told to wait for the next Pulse Pro release while the
   Pro build of 6.11.0-beta.4 sat in the rc slot. Proof:
   `TestProRuntimeSwitchPreviewBuildReadsPreviewChannel`.
   `frontend-modern/src/api/updates.ts` exposes `checkProRuntimeSwitch` and
   `applyProRuntimeSwitch` against those endpoints, and
   `frontend-modern/src/components/Settings/updatesSettingsModel.ts` exports
   `getBrokerRegistryLoginPrompt` so Docker switch guidance reuses the same
   password-free registry login sanitizer as Pro container updates.
   A Docker deployment of the compiled Pro binary is part of that same
   boundary: the container cannot self-replace its binary and a Pro compose
   file pins the previous image digest, so `internal/updates/pro_update.go`
   must relay the broker manifest's Docker command block (login plus compose
   pull/up referencing `image@sha256:<digest>`, never a mutable tag) as
   `UpdateInfo.dockerUpdate` on the update-check response for Docker
   deployments, behind the same stable/rc channel guard as the binary path,
   failing closed when the broker block is missing or not digest-pinned.
   Withhold the entire command block when the data directory is on the
   container layer or a memory mount. A direct consumer of the update
   check can otherwise replace the container without reading the plan.
   In-app update guidance (the Settings updates surfaces, the update banner,
   and the docker update plan in `internal/updates/adapter_installsh.go`)
   must never show the community `rcourtman/pulse` pull commands when the
   compiled runtime is Pro.
   Customer-facing private Pro RC/GA promotion is part of that same boundary:
   for every non-draft v6 release, `create-release.yml` must call the private
   `rcourtman/pulse-enterprise` `Build Pro Release` workflow as soon as the
   governed tag and unpublished draft exist, in parallel with public asset
   validation. It must pass the exact public tag/version, set
   `upload_to_r2=true` and `publish_docker_image=true`, and wait for the exact
   private image and signed R2 packet to succeed. The dispatcher must request
   workflow-run details from GitHub and poll the exact returned run ID; it must
   never infer its child from the newest matching workflow/branch/timestamp,
   because version-scoped release concurrency and manual dispatches can overlap.
   Before it creates the unpublished draft, `create-release.yml` must prove the
   private payload can resolve its source: the `prepare` job must read
   `docs/release-source-pairs/<expected_source_sha>.json` from
   `rcourtman/pulse-enterprise` and fail unless that file exists and declares
   `pulse_sha` equal to the frozen public commit. A missing or mismatched
   declaration must stop the run before any draft release object exists, so a
   private build that cannot resolve its pair never orphans another draft. The
   check is a fact check only; the release train selects the pair, pairing the
   candidate with Enterprise `main` at its cut.
   Only after public release asset validation, staged install smoke, exact
   public Docker publication, exact Helm OCI publication, durable convergence
   dispatch, and the publicly readable activation-commit marker may the
   convergence run call the private `rcourtman/pulse-pro` `Promote Paid Runtime
   Release` workflow with the same version and R2 prefix.
   The promotion workflow downloads the signed proof packet and runs
   `scripts/promote_paid_runtime_release_packet.sh --release-dir <proof-packet-dir> --execute-live`
   from `repos/pulse-pro`. That command is the canonical live-broker promotion
   path because it validates the signed proof packet, installs the exact
   manifest on `pulse-license`, runs the customer-path live proof, and restores
   the previous remote manifest if the gate fails. GA promotions also require
   `--allow-ga-prefix`. A failed private build leaves the GitHub release
   unpublished. A failed live promotion leaves the already committed GitHub
   release public, restores the previous broker manifest, and fails the
   separately retriable convergence workflow. It must not turn the activation
   workflow red or imply that GitHub publication rolled back.
   The activation marker must bind the exact staged R2 prefix. The Pulse caller
   must pass that prefix with its exact customer-promotion lease SHA and
   convergence run ID to `pulse-pro:.github/workflows/promote-paid-runtime-release.yml`.
   That mutator must reject missing or stale ownership, verify the live public
   Pulse lock ref, lease commit message, active workflow run, and activation
   marker before packet handling and again immediately before broker mutation.
   Those public cross-repository REST reads must be deliberately unauthenticated
   with bounded retry rather than depend on the repository-scoped `pulse-pro`
   `GITHUB_TOKEN`. Its Actions concurrency key may serialize only the validated
   Pulse lease SHA. That makes copied valid dispatches target-identical and
   sequential without letting arbitrary invalid values replace the legitimate
   pending child. The ref lease remains the cross-release serialization primitive.
   A promotion-only failure must be recoverable by rerunning the complete
   convergence workflow: the paid-runtime R2 prefix is derived from
   run-stable values (the run's creation date and run id, never the
   wall-clock date at attempt time), and the private build dispatch sets
   `reuse_existing_packet=true` so `Build Pro Release` validates a complete
   signed packet already present at that prefix, skips the rebuild, and lets
   the promotion re-execute against the packet the earlier attempt uploaded.
   A rebuilt packet from identical inputs is waste and lineage churn; a
   non-empty prefix that fails packet validation must fail the private build
   instead of being overwritten.
   The caller itself re-dispatches only one failure: a refusal by the mutator's
   current-main source check. That check runs before credentials, so nothing
   was mutated. Every failed job must have failed only that step, and
   `pulse-pro` main must have moved off the refused run's head. The caller then
   dispatches again on the new main, up to five attempts within one hour. Any
   other failed step, an unchanged head or a cancelled run stays terminal.
   Only the terminal failure is annotated, so reconciliation still reads
   exactly one private run URL. On 12, 17 and 24 October 2026, unrelated
   `pulse-pro` merges during the run's queue and validation window caused five
   such refusals, and each one failed convergence.
   A successfully uploaded `release-activation.json` asset is the irreversible
   release commit, not the earlier `draft=false` PATCH by itself. Before that
   marker, `activate_release` must verify the draft identity and every required
   public asset and return failures to draft quarantine. The convergence run is
   dispatched first but must wait for a marker bound to the exact tag, target
   commit, release ID, source release run, and convergence run. Successful
   marker upload is the irreversible commit because convergence can observe it
   immediately; activation-side read-back failure after upload must not
   quarantine the release. Once that marker is public, the
   release remains committed and mutable-surface failures become explicit
   convergence debt rather than a fictional release rollback.
   GitHub retains historical `published_at` metadata when a release is returned
   to draft. Retry eligibility and staged activation identity must therefore use
   the current `draft=true` state plus the absence of the irreversible marker,
   rather than treating a retained timestamp as current publication. A draft
   that already contains `release-activation.json` must never be retargeted or
   resumed. Checkout-free activation jobs must also pass the repository
   explicitly to `gh release upload`; local git discovery is not a valid
   dependency at the irreversible marker boundary.
   The same explicit-repository rule applies to reusable convergence jobs that
   check out only a nested mutation branch such as `gh-pages`: every `gh
   release` read or write must pass `--repo "${GITHUB_REPOSITORY}"` rather than
   depending on current-directory repository discovery.
   A failed activation after immutable readiness has passed may use the
   activation-only recovery workflow. Recovery must accept only a completed
   failed `create-release.yml` run whose failures are confined to activation.
   The run may come from `main` or from a release-train snapshot ref
   (`release-candidate/<packet>` or `release-dispatch/<packet>`). A snapshot run
   is admitted only when main's `release_snapshot.py` proves it ran at the
   merged head of exactly one `release-candidate/<packet>` release PR; the
   source run's own `prepare` job ran that ref's code and proves nothing.
   Recovery itself refuses to run unless dispatched on `main`, so that check is
   main's code.
   Recovery must also
   require the successful `release_readiness` DAG join as the canonical proof
   that every immutable gate succeeded when the source run has that job, and
   reject every failure outside the activation boundary. Runs made after the
   join was folded into its writers have no `release_readiness` job; for them
   recovery requires a successful `publish_release_tag`, which carries the
   candidate predicate itself, and at least one job and only successful jobs
   under each of the `publish_docker` and `publish_helm_chart` caller IDs.
   Old-shape runs must keep recovering exactly as before, and recovery must not
   grow a per-display-name gate catalog beyond those caller-ID prefixes. It must revalidate GitHub's stored
   asset digests against that source run's unexpired candidate manifest, and
   require the same draft release ID, tag, target commit, and absent activation
   marker. It then dispatches a fresh durable convergence owner and repeats the
   activation commit without rebuilding or replacing any candidate artifact.
   Because a newly dispatched Actions run can be visible before its workflow
   name and display title are coherently indexed, both normal and recovered
   activation use a bounded metadata-propagation wait before rejecting the
   convergence owner; a terminal owner still fails immediately.
   Once recovery publishes the exact activation marker, a later failed-job
   rerun of the source release workflow must treat that committed state as an
   idempotent success rather than reject it merely because the release is no
   longer a draft. That adoption must fail closed unless the public marker
   still binds the source run's exact tag, target commit, release ID, R2 prefix,
   and numeric convergence owner; the marker names a completed successful
   `recover-release-activation.yml` dispatch for that same tag and source run;
   and its convergence owner is an exact mainline
   `release-convergence.yml` dispatch for the same lineage. An unrelated public
   marker, an unqualified recovery run, or mismatched convergence metadata must
   remain a release failure and must never be overwritten by the rerun.
   Every convergence job that calls a reusable workflow must explicitly grant
   all permissions requested by that callee. In particular, Helm Pages
   convergence requires both `actions: read` to retrieve the exact source-run
   chart and `contents: write` to update the versioned Pages index; omitting a
   required caller permission is a workflow startup failure, not retriable
   customer-surface debt.
   One immutable-readiness join must cover the staged release packet, staged
   install smoke, exact public Docker images, exact Helm OCI chart, and (for
   v6) the exact Pro image and signed packet. After that join, activation must
   publish the marker before the Docker floating aliases,
   paid-runtime broker manifest, public Helm Pages index, or stable demo may
   advance. The separate convergence workflow must hold the global
   `release-customer-promotion-lock` ref lease across those mutations. This
   avoids version-scoped release runs racing global customer state and avoids
   GitHub Actions concurrency's replaceable pending slot. Under the lease,
   committed releases are compared per stable/RC channel. Every committed
   release must add its chart to Helm Pages under the lease, including an older
   release that finishes after a newer one. Superseded runs skip only Docker
   aliases, paid-runtime broker state, and stable demo deployment, so overlapping
   or out-of-order completion cannot move a rollback-prone channel backward or
   omit a committed chart version. The reusable alias, Pages, and demo mutators
   must not expose direct workflow dispatch paths that bypass the lease; the dry
   run retains non-mutating demo verification. A failed surface fails only convergence;
   the full workflow is retried so it reacquires the lease and safely replays
   all idempotent surfaces.
   The activation marker preserves its original convergence run ID. Once that
   run is completed, a fresh successor convergence dispatch from fixed workflow
   code may adopt the same immutable tag, source run, target commit, release ID,
   R2 prefix, and activation-marker digest. Adoption happens only after lease
   acquisition and writes a unique owner record into the exact lease commit.
   The record name includes the new run ID and run attempt; downstream demo and
   paid broker mutation must read it from the passed lease commit and verify the
   exact filename and SHA-256. A unique evidence tag retains that exact commit
   after the active lease ref is released. The release remains sealed after
   publication, while every successor gets immutable, run-scoped Git evidence.
   Reading a floating ref or a clobbered constant record is forbidden because
   cached prior bytes could authorize stale ownership.
   Convergence retry is a current-control reconciliation, not unconditional
   replay of the failed run's checkout. An hourly or manual pass must inspect
   the current immutable stable and preview channel heads; that schedule is the
   retry mechanism, because GitHub does not deliver `workflow_run` for
   convergence runs dispatched with `GITHUB_TOKEN`, and no event-driven retry
   path may be presented as one. Discovery must not fall back behind a mutable
   channel head. Before mutation, reconciliation must bind the exact mainline
   workflow-dispatch identity, release, source run, activation marker and
   original convergence owner. The immutable marker outlives Actions history:
   an original owner that GitHub definitively reports as not found is terminal,
   because GitHub deletes only completed runs or runs older than two weeks, so
   both the reconciler and the successor's adoption wait proceed from the
   marker alone, while any other owner read failure keeps waiting or fails.
   Reconciliation must also reject malformed marker digests; suppress a
   newer matching run; and enforce one aggregate attempt budget across reruns
   and successor runs. If the failed run used the current default-branch commit,
   the complete run is rerun. If its checkout predates current controls, a fresh
   default-branch convergence run is dispatched using only immutable identity
   inputs recovered from the activation marker. Pre-commit owner renewal remains
   limited to the original run while its exact source release run is active and
   does not consume the post-commit convergence-debt budget.
   A support-only private Pro prerelease image is a narrower exception for
   customer verification of an already-fixed defect. It may dispatch the private
   `Build Pro Release` workflow with `publish_docker_image=true`,
   `upload_to_r2=false`, the exact `vX.Y.Z-rc.N` `pulse_ref`, and the matching
   `X.Y.Z-rc.N` version. That path may publish only the explicit private Docker
   tag, for example `license.pulserelay.pro/pulse-pro:X.Y.Z-rc.N`; it must not
   move `latest`, stable semver tags, R2 manifests, broker download metadata,
   public GitHub release assets, or the public `rcourtman/pulse` image.
   The repo-root VERSION file is part of the same governed boundary and must
   not drift as an
   unowned release-cut switch: changing the version string for a new RC or
   stable cut belongs to this subsystem and its release-promotion proof path.
   Stable promotion is part of that same lineage boundary: once a governed
   `6.0.0` candidate is prepared, the canonical stable packet names under
   `docs/releases/` may only be reused after the already-shipped RC packet is
   preserved under explicit historical filenames, the top-level
   `docs/RELEASE_NOTES.md` index keeps both the stable packet and the preserved
   RC packet discoverable, and `docs/UPGRADE_v6.md` points operators at the
   live stable support transition instead of a retired prerelease packet.
   The first stable `6.0.0` GA packet must keep the promoted prerelease tag,
   rollback target, exact GA date, and exact v5 end-of-support date aligned
   across release notes, upgrade guidance, support policy, promotion records,
   and release-promotion resolver proof before workflow dispatch. For the
   2026-07-04 cutover candidate, that packet is
   `promoted_from_tag=v6.0.0-rc.7`, `rollback_version=v5.1.35`,
   `ga_date=2026-07-04`, and `v5_eos_date=2026-10-02`.
   That stable cut must also move the repo-root Docker compose default and
   `scripts/install-docker.sh` fallback from the final RC image tag to the
   stable `6.0.0` image tag in the same commit as `VERSION=6.0.0`.
   Stable patch releases after `6.0.0` stay on this same governed release
   boundary but do not need a fabricated same-version RC tag for a routine
   patch. `resolve_release_promotion.py` owns the machine boundary: the
   rollback target must be the latest preceding stable tag, the candidate must
   descend from it, no same-version RC may already exist, and the diff may not
   touch authentication/tenant isolation, licensing/billing authority,
   persisted-data/schema migration, relay/mobile trust protocol, or
   installer/updater/rollback execution. Those risk classes require exercised
   RC lineage unless active customer harm is recorded with
   `hotfix_exception=true` and a non-empty `hotfix_reason`. First-GA and minor
   stable promotions still require explicit promoted prerelease lineage and
   soak proof. Stable patch release
   packets must also enumerate every customer-visible support fix included in
   the cut, and the release-asset proof must pin the current packet to those
   runtime fixes so a patch that includes support work cannot ship as a
   metadata-only release note. If a customer-visible runtime fix lands after a
   stable packet is prepared but before publication, the next dispatch must
   update both the release notes and changelog and bind that named fix in the
   release-promotion packet proof.
   Release integration failures must leave enough evidence to classify the
   failure after the compose stack is torn down. `create-release.yml` must
   upload the Playwright report and a `release-integration-failures` artifact
   containing Playwright `test-results/` plus
   `release-integration-diagnostics/docker.log`; that Docker log must capture
   container state and the Pulse test server plus mock GitHub server logs.
   Failure diagnostics and the inspection-only packaged Helm chart artifact are
   kept for three days, since no job or workflow downloads them. Artifacts that
   later jobs, recovery or other workflows consume keep their own retention.
   The release integration job must also name at least one current,
   non-quarantined browser spec. For the v6.1.0 release line that proof is
   `tests/66-organization-sharing-approval-ui.spec.ts`; the job must not point
   back at the wholly quarantined `tests/03-multi-tenant.spec.ts`, because
   Playwright would correctly select zero tests and turn every publication
   attempt into the same deterministic harness failure.
7. Preserve release-matched installer and Helm operator documentation links through `scripts/install.sh`, `.github/workflows/helm-pages.yml`, `.github/workflows/publish-helm-chart.yml`, and the chart metadata itself so deployment guidance and packaged chart metadata do not drift back to branch-tip `main` docs when a release line or promoted tag already exists.
   The same governed Helm boundary also owns `deploy/helm/pulse/` itself:
   chart metadata, default values, templates, and generated chart docs must
   be packaged from the validated release tag, which the release train cuts
   from `main`, rather than mutating `main` after release or packaging from
   whatever branch GitHub happened to check out.
   The chart's `agent.enabled=true` workload must point at an image that is
   actually published. The default `agent.image.repository` must be the main
   `rcourtman/pulse` image (the only agent-capable image `publish-docker.yml`
   pushes; the same workflow also pushes the MSP `pulse-control-plane` image,
   which is not an agent runtime); the agent template must override the server
   ENTRYPOINT via
   `agent.command` so the pod runs as a unified agent; and the runtime stage
   of `Dockerfile` must ship an arch-resolved `/usr/local/bin/pulse-agent`
   symlink that picks `pulse-agent-linux-{amd64,arm64,armv7}` per `TARGETARCH`
   so a single command default works across multi-arch nodes. The unmaintained
   `ghcr.io/rcourtman/pulse-agent` is forbidden as a chart default: no release
   workflow publishes it, and the only release tag it ever carried is a stray
   `v6.0.0-rc.3`. No workflow may reference that package at all, buildcache
   refs included — a `cache-to` there recreates an empty package in the
   repository's Packages sidebar that reads like a pullable agent image. The
   `agent_runtime` build cache belongs at
   `ghcr.io/<owner>/pulse:agent-buildcache`, alongside the runtime stage's own
   `pulse:buildcache` tag. `scripts/validate-release.sh` must assert the
   `/usr/local/bin/pulse-agent` symlink exists, points at one of the
   supported Linux arch binaries, and is executable in the published image.
   `create-release.yml` must trigger `publish-helm-chart.yml` via an explicit
   `workflow_call` after `validate_release_assets` succeeds and before final
   activation, not rely on
   GitHub's `release: published` webhook. The webhook does not fire when a
   release is created as draft and later PATCHed to `draft=false` (the path
   `create-release.yml` uses for draft validation), so without the explicit
   call the chart silently never publishes — v6 rc.1 through rc.5 all
   shipped without any chart on the GitHub Pages helm index. The
   `publish-helm-chart.yml` workflow must therefore expose a `workflow_call`
   input schema (`chart_version`, `app_version`) alongside the legacy
   `release` and `workflow_dispatch` triggers, and its chart-version
   resolver must prefer inputs over the release-event tag when inputs are
   present so all three entry paths converge on the same identity.
   Because that resolver writes its outputs through
   `scripts/write_github_output.py`, the workflow must check out the
   repository before the resolver step runs; de41ea1883 introduced the
   script call ahead of the checkout and every chart publish failed until
   the v6.4.3-rc.1 run exposed it.
   `helm-pages.yml` must not treat chart-releaser's "no chart changes
   detected" no-op as a successful Pages publication for a newly published
   release version. A successful Pages workflow must create or update the
   `helm-chart-<version>` release asset and assert that `gh-pages/index.yaml`
   contains `version: <version>` before the workflow exits green. It must be an
   awaited `workflow_call` from `create-release.yml`, not an asynchronous
   `workflow_run` child of Docker publication. It must package from the exact
   validated release tag without committing generated metadata back onto the
   governed source branch. It must refuse a draft or quarantined GitHub release,
   then prove the public Pages repository can resolve and download that exact
   chart version as a post-activation promotion gate.
   After pushing the OCI chart, `publish-helm-chart.yml` must prove the
   pushed chart is readable from GHCR without registry credentials by logging
   out of `ghcr.io` and running `helm show chart` against the versioned chart
   reference. The workflow must not mask package-visibility drift with
   best-effort GitHub Packages visibility API calls: invalid or unauthorized
   visibility endpoints create false success and noisy release logs, while the
   unauthenticated chart read is the customer-facing availability contract.
   `create-release.yml` must apply the same explicit `workflow_call` to
   `promote-floating-tags.yml`. The legacy `workflow_run` chain off
   `publish-docker.yml` is forbidden because it creates a second, implicit
   owner that may move aliases outside the activation sequence. The exact-image
   publisher must publish only immutable version tags; `promote-floating-tags`
   is the sole owner of `rc`, `latest`, major, and major/minor aliases for both
   `pulse` and `pulse-control-plane` on Docker Hub and GHCR. It must expose
   `workflow_call` inputs for the tag, channel, source SHA, and both
   activation-committed image digests; refuse a draft or quarantined GitHub
   release; and depend on successful activation in the create-release wiring.
   Immediately before mutation it must re-resolve all exact-version tags and
   reverify both registries' provenance against those committed identities.
   Alias creation must use registry-specific `image@sha256:...` sources rather
   than dereferencing the mutable version tag again, and every resulting alias
   must resolve back to the expected digest before convergence succeeds.
   Generated chart docs are part of the packaged release artifact, not a
   disposable byproduct: when the stable candidate version changes, the checked
   in `deploy/helm/pulse/README.md` output must be regenerated from the same
   chart metadata and release line so published Helm docs, chart version
   badges, and packaged archive metadata all describe the identical cut.
   Chart monitoring surfaces must only expose metrics emitted by the shipped
   runtime. Retired Pulse Assistant explore-prepass metrics, values, schema
   entries, README rows, and PrometheusRule templates must not remain in
   `deploy/helm/pulse/` after interactive Assistant chat routes directly
   through the operator-selected model.
   External helper binaries fetched by governed release workflows are part of
   the same supply-chain boundary and must be checksum-verified before they are
   executed.
   Release-grade Go builds must use `scripts/release_ldflags.sh` as the
   canonical source for embedded version, commit, license, and update trust-root
   identity, and must disable Go's automatic VCS stamping with
   `-buildvcs=false` in `scripts/build-release.sh`, `Dockerfile`, and the demo
   deployment build so generated frontend or release-packet files cannot leak a
   misleading dirty-tree marker into published binary metadata.
   Release validation must prove that installer script download endpoints return
   signature headers, and unified-agent download endpoints must return checksum and signature headers whose checksum value matches the served binary.
8. Add or change the non-secret Pulse Cloud public signup route smoke through
   `scripts/run_cloud_public_signup_smoke.sh`. That smoke must prove either
   the open signup route contract or the intentionally closed redirect contract,
   and valid magic-link probes must remain opt-in so routine public checks do
   not send email accidentally.
9. Add or change operator-facing hosted tenant runtime canary rollout, tenant
   runtime container log-retention bounds, batch runtime contract
   reconciliation, canonical hosted route/public URL generation, or
   control-plane runtime-registry reconciliation through
   `cmd/pulse-control-plane/main.go`, `internal/cloudcp/docker/manager.go`,
   `internal/cloudcp/docker/labels.go`, and
   `internal/cloudcp/tenant_runtime_rollout.go`
   The batch reconcile command must be restorative as well as corrective:
   when a tenant registry row and tenant data remain but the canonical or
   recorded Docker container is missing, dry-run must classify the tenant for
   mutation and the live command must recreate the container, prove health, and
   rewrite the registry runtime identity through the same control-plane path.
10. Add or change the canonical hosted staging smoke operator path through `scripts/run_hosted_staging_smoke.sh`, `tests/integration/scripts/bootstrap-hosted-mobile-onboarding.mjs`, `tests/integration/scripts/hosted-mobile-token-runtime.mjs`, `tests/integration/scripts/hosted-tenant-approval-store.mjs`, `tests/integration/scripts/hosted-tenant-runtime.mjs`, `tests/integration/scripts/hosted-tenant-runtime-restart.mjs`, and `tests/integration/scripts/relay-mobile-token-helper.go`.
    Hosted mobile proof helpers must create and delete only disposable
    proof-shaped workspaces through the normal control-plane provisioner,
    fetch onboarding payloads without logging bearer tokens or mobile deep-link
    secrets, and seed hosted approvals through a single explicit tenant runtime
    restart when a release proof needs transactionally visible approval state.

## Forbidden Paths

1. Leaving deployment bootstrap, installer, or update-runtime files unowned under broad monitoring or generic API ownership
2. Duplicating deployment-type update planning, installer release resolution, or updater handoff behavior outside the canonical update engine and installer scripts
3. Treating update transport as payload-only contract work when it also defines live deployment and upgrade behavior
4. Disabling SSH host-key verification, enrolling unknown keys, or hiding remote trust failures in unattended legacy cleanup

## Completion Obligations

Executable identity changes require real stripped ELF, PE and Mach-O controls,
exact prerelease and prefix-collision rejection, compiler ARM target checks,
and refusal before normal, Windows rename or typed-helper state mutation.
Installer recovery proof must preserve saved credentials and installation ID.
Emulation and native device/release qualification remain distinct boundaries.

### Windows exact-ID unregistration before local erasure

After independent SCM absence, `scripts/install.ps1` must recover the existing
connection/credential/identity and confirm one unregistration response with
Boolean `success: true` and the exact, case-sensitive requested `agentId`.
A hostname lookup, HTTP success alone, malformed acknowledgement, credential
read error or failed configured CA must not authorise erasure. A failure exits
nonzero and retains binary, identity, credentials and logs; the service can
already be absent. Do not print private HTTP exceptions or create a new token.
Only state without saved connection, identity or credentials permits local-only
repeat cleanup, which is not server revocation. Optional-auth servers remain
supported without inventing a credential.

`TestInstallPS1UninstallRequiresExactServerConfirmationBeforeErasure` binds the
caller ordering and refusal, and `TestInstallPS1UninstallRegistrationRuntime`
executes the actual complete branch with confined service/filesystem/request
controls in the existing native Windows job. Linux skips of PowerShell controls
are explicit, not runtime acceptance. The native lifecycle server must return
the product's exact-ID acknowledgement rather than generic success. Shipped
Help must describe both retained-state and older-script limits and have actual
Docs desktop/narrow browser proof; neither Help nor doubles establish native
installed removal, credential revocation, publication or whole-issue recovery.


`scripts/installtests/safe_profile_migration_test.go` covers activation ordering, old-helper replacement, effective-unit failure, restart failure and fixed-target refusal in a disposable shell harness, alongside isolation rendering/admission for 386 and unknown platforms. Actual active-helper forward/reverse migration, protected state/identity and prior-active restoration still require authorized native execution; shell stubs are not that proof.

1. Update this contract when canonical deployment or installer entry points move
2. Keep deployment runtime and shared API proof routing aligned in `registry.json`
3. Preserve explicit coverage for installer parity, update planning, and deployment bootstrap behavior when these surfaces change. Shell installer update recovery changes must keep `scripts/installtests/install_sh_test.go` covering both persisted `connection.env` recovery and legacy running-process/service recovery across Linux and FreeBSD/rc.d, including single-dash v5 agent flags, non-procfs process inspection, and the rule that upgraded service args use `--token-file` instead of raw `--token`.
   Legacy sensor-proxy cleanup changes must keep `scripts/installtests/uninstall_sensor_proxy_test.go` covering strict host-key options, explicit known_hosts isolation, missing or mismatched trust failure, and the SSH-free local-only path, while `scripts/release_control/ssh_host_key_policy_test.py` continues to ban verification bypasses repo-wide.
4. Keep stable and prerelease packet lineage explicit when `docs/releases/` or
   `VERSION` changes: preserve already-shipped RC packets under dedicated
   historical filenames before reusing canonical stable names, keep
   `docs/RELEASE_NOTES.md` and `docs/UPGRADE_v6.md` coherent with that
   lineage, and prove the result through the release-promotion metadata path.
5. Keep paid Pro runtime packaging explicit whenever release runbooks, release
   packets, or paid-user GA guidance changes: public OSS release archives are
   not sufficient proof of paid self-hosted Pro readiness unless the matching
   `pulse-enterprise` Pro artifact/image path is built, identified, and linked
   for paid users. Support-only private Pro prerelease Docker images may be cut
   from an exact governed prerelease tag, but they must keep the explicit
   prerelease tag in the customer pull command and must not be treated as a
   stable, latest, R2, or download-page promotion.
6. Keep `deploy/helm/pulse/README.md` regenerated and release-matched whenever
   chart metadata or the governed release version changes so packaged Helm docs
   remain on the same validated cut as `Chart.yaml`.
7. Keep managed-runtime first-session helpers deterministic: shared browser
   helpers under `tests/integration/tests/helpers.ts` may only drive the live
   setup wizard through the current managed runtime after refreshing the
   canonical dev reset route, authenticated completion must expect the
   Infrastructure landing path rather than the retired `/dashboard` route, and
   any helper changes that rely on hot-dev browser/backend behavior must keep a
   managed-runtime recovery proof updated in the same slice.
   When those helpers complete first-run setup, they must preserve the API token
   emitted through the setup handoff and write it back to the managed runtime
   state before later authenticated entry attempts. Stale configured tokens may
   be discarded after backend auth failure, but reset and re-entry must still
   use backend-owned dev reset, admin-bypass, session-login, or token-auth paths
   instead of deleting runtime files, rebuilding bootstrap state, or accepting
   the retired dashboard route as proof of authentication.
   Release E2E suites that use those helpers must avoid turning scenario count
   into repeated password-login pressure: worker-scoped authenticated storage
   state is the canonical multi-scenario shape, and helper retry proof must
   preserve explicit 429 login-rate classification.
8. Keep root-level Playwright wrapper routing on the canonical managed browser
   truth. `playwright.config.ts`, `tests/integration/playwright.config.ts`,
   and `tests/integration/tests/runtime-defaults.ts` must resolve the same
   browser base URL precedence so repo-root browser proofs attach to the live
   managed hot-dev shell or runtime-state browser URL instead of silently
   falling back to the embedded `:7655` frontend when a managed browser shell
   is already the active truth. When both `PLAYWRIGHT_BASE_URL` and
   `PULSE_BASE_URL` are present, browser attachment must prefer
   `PLAYWRIGHT_BASE_URL` while backend-oriented setup and health helpers may
   still use `PULSE_BASE_URL`. That shared helper must also honor
   `PULSE_E2E_REPO_ROOT` for runtime-state and managed-session discovery so
   isolated verification harnesses can relocate managed runtime state without
   mutating the live repo root.
9. Keep hosted staging smoke fail-closed and repo-tracked. `scripts/run_hosted_staging_smoke.sh`
   and the hosted onboarding helpers under `tests/integration/scripts/` must
   require explicit target environment input, compose the canonical hosted
   signup/billing Playwright evals with the hosted mobile onboarding proof, and
   avoid implicit production defaults or lane-local shell fragments that bypass
   the checked-in proof pack.
10. Keep governed release, publish, and deployment automation supply-chain
   pinned. The canonical workflow surface under `.github/workflows/` must use
   immutable action SHAs, GitHub-hosted jobs must target an explicit Ubuntu LTS
   runner image instead of `ubuntu-latest`, and checked-in CI/test Dockerfiles
   under this subsystem must pin base images by immutable `@sha256` digest and
   must not depend on floating `:latest` base tags. Workflow dispatch inputs,
   secrets, and attacker-controlled event metadata must enter generated runner
   scripts through explicit environment variables; `${{ }}` interpolation in
   a `run` program is not an acceptable data boundary.
   Whenever that policy changes, update the owning workflow/install proof files
   in `scripts/installtests/build_release_assets_test.go` and
   `scripts/release_control/release_promotion_policy_*` in the same slice.
11. Keep mobile impact explicit on governed server releases. Every release
   publish and manual release dry run must record one of the canonical mobile
   decisions (`no-mobile-impact`, `existing-mobile-build-compatible`,
   `mobile-candidate-uploaded`, or `mobile-candidate-required`), and
   `mobile-candidate-required` is a blocking state until the mobile candidate
   is built/submitted and the release is rerun with `mobile-candidate-uploaded`
   evidence. Compatibility or uploaded-candidate decisions must carry evidence
   text rather than relying on memory. A `mobile-candidate-uploaded` release
   packet must also name the exact iOS build number and Android version code in
   its release notes and changelog, and must distinguish TestFlight or Play
   internal-testing availability from a public store rollout.
12. Keep forward release signing pinned to an explicit trust root. Governed
   release scripts, Docker release builds, and historical backfill paths must
   accept the active private signing key only alongside a non-secret expected
   public key or equivalent pinned identity, and they must fail closed before
   publication if the signer drifts from that expected trust root.
13. When the governed update signer changes, the canonical operator-facing
   release docs under `docs/releases/` and the governed upgrade guide
   `docs/UPGRADE_v6.md` must state the continuity impact explicitly. Those docs
   must not imply automatic updater continuity from a historical signer unless
   the actual trust-migration path is already shipped and exercised.
14. Keep `docs/MSP.md` and `frontend-modern/public/docs/MSP.md` byte-synchronized
   and fail closed on provider MSP evaluation installation whenever a signed,
   evaluation-capable exact-version release asset is not yet published. Any
   future installation command must verify the dedicated archive with the
   pinned release key before extraction or root execution.
15. Keep `docs/UPGRADE_v6.md` and
   `frontend-modern/public/docs/UPGRADE_v6.md` byte-synchronized. The shipped
   copy is part of every release packet, and `docsLinks.test.ts` must fail when
   release preparation changes only one side.
16. Keep generated install and rollback instructions deployment-specific.
   `scripts/installtests/build_release_assets_test.go` must reject a release
   trigger, promotion resolver, rendered release body, current upgrade guide,
   or current release packet that routes systemd/LXC rollback through the
   Unified Agent installer, and must retain explicit Docker image guidance.
17. Bind every publishing release dispatch to the exact commit admitted by the
   caller. `.github/workflows/create-release.yml` must require a full
   40-character `expected_source_sha` and, before checkout, reject the run
   unless both `GITHUB_SHA` and `GITHUB_WORKFLOW_SHA` equal that commit.
   `scripts/trigger-release.sh` and `scripts/trigger-stable-patch.sh` must send
   the exact remote candidate SHA they already verified; branch ancestry or a
   later branch tip is not equivalent release admission.
18. Keep the frontend type-surface dependency and its compiler lib aligned.
   `frontend-modern/package.json` and `frontend-modern/package-lock.json` must
   pin a single `@types/node` line at or above the reviewed floor with its
   `undici-types` companion resolved consistently, and
   `frontend-modern/tsconfig.json` must declare the `ES2022` lib whenever the
   source uses `Array.prototype.at()`/`String.prototype.at()`. `@types/node`
   before 26 shipped an `.at()` compatibility polyfill that masked the missing
   lib; a bump that removes it must keep
   `frontend-modern/src/security/__tests__/dependencySecurity.test.ts` proving
   the manifest range, the locked `@types/node`/`undici-types` versions and the
   `ES2022` lib declaration stay in step.

## Current State

`SESSION_STORAGE_KEYS.SELF_HOSTED_PLAN_TASK` holds one known feature name
in the checkout tab so the user can resume after the switch to Pulse Pro.
A new checkout tab can have separate session storage. Only when the user
starts checkout, `STORAGE_KEYS.PENDING_PLAN_CHECKOUT` shares the optional
task name and a two-hour expiry on this origin. An incomplete return
marks the need for key entry so both tabs stop offering checkout.
This never extends the expiry. Completion, cancellation or manual key
activation clears the pending checkout. Plans discards expired tasks.
Neither value contains a license key, identity or destination URL.
`pricingHandoff.ts` ignores
unknown names and missing storage, keeps these values out of checkout
requests and clears the tab's task when the user follows the return action.
Covered by `pricingHandoff.test.ts` and `ProLicensePanel.test.tsx`.

### Patch publication reads (26 December 2026)

`stable_patch.py` asks GitHub again, up to three more times, when a release read times out
or GitHub reports a server error. A refusal, a missing release or malformed evidence still
stops publication at once, and nothing is ever assumed in place of a failed read.
Proof: `test_brief_github_failures_are_read_again_but_refusals_are_not`.

### Copies that stay root (26 December 2026)

- Without `setpriv` the installer still copies as root. Agent files never open a device or
  pipe, and the script copy reads the folder that was checked, not whatever has its name.
- A source build records its version through `write_file_as_pulse`, and a new `.env` is only
  ever created, never written through a link.
Proof: `TestAgentFileCopyNeverWritesThroughALink`,
`TestAgentScriptCopyHasOnlyTheServiceAccountsRights`.

### Install folder hand-over (26 December 2026)

- `pin_install_folder` opens a folder inside the install folder once, refuses a link, and
  refuses root's own unpacked release under another name. Root hands `bin` and `scripts`
  over only through that opened folder, before it makes any folder of its own there, and
  reads nothing from the unpacked release after the final hand-over.
- `write_file_as_pulse` creates each agent file itself, so a link at that name stops the
  copy even where the account cannot be switched.
- Text sent to a model also has a password in a cut-off XML element, short names in nested
  JSON, escaped `sig` values and URL passwords without a user name masked.
Proof: `TestInstallerKeepsItsUnpackedReleasePrivate`,
`TestAgentFileCopyNeverWritesThroughALink`, `TestTextMasksCredentialsAndLeavesTheRest`.

### Keep agent downloads intact on a failed write

The service account prepares all bundled agent programs and sidecars in a
private stage on the binary filesystem. Only complete writes may replace
the served files. A failed write must keep the previous files and fail the
installation. If the server was already replaced, say so and tell the
owner to check the disk and rerun the installer. Only a previously running
service gets a recovery start. Each rename is separate.

### Follow-up to the local security review (26 December 2026)

- Root never writes agent programs into the install folder's `bin` by name. It refuses a
  linked `bin`, pins the real folder, and the service account writes the files. The staged
  Pulse program uses the same pinned folder.
- A scripts folder locked by hand no longer stops an update.
- Both HTTP listeners are built by one function that always limits stalled request bodies.
- A container log read and a slow response that a password admitted end when it changes.
- Text sent to a model also has Teams and Telegram credentials, escaped webhook addresses
  and short JSON password names masked. Patrol notifications keep every address unlinked.
- Generated chat titles and command output stay out of the log.
Proof: `TestInstallerCopiesDoNotFollowPlantedLinks`,
`TestAgentProgramCopyHasOnlyTheServiceAccountsRights`, `TestServersLimitStalledBodies`,
`TestTextMasksCredentialsAndLeavesTheRest`.

### Small protections (26 December 2026)

- A client that stops halfway through sending a request body is disconnected after a
  minute without data. Slow uploads that keep moving and long responses are not limited.
- Once a host has a saved SSH key, a later scan never adds a key of another type. If none
  of the scanned keys is the saved one, the connection is refused as a changed key.
- An agent enrolment token sent over SSH is written to a new file that only root can read.
- Alert messages link to Pulse only through its own public URL, never through an address
  that a monitored system reported.
- The log records the length of a chat message, not its text.
- The hosted licence refresh reads at most 16 KiB before it checks anything.
Proof: `pkg/server/body_deadline_test.go`, `TestEnsureWithEntriesNeverAddsKeysToASavedHost`,
`TestWriteTokenCommandIsPrivateBeforeTheTokenArrives`, `TestWebhookPayloadsCarryTheAlertLink`,
`TestHandleChat_Success`, `TestHostedRefreshRefusesAnOversizedBody`.

### Slow agent downloads no longer hold a place (26 December 2026)

When the server fetches an agent file from GitHub for another platform, at most two
are in memory at once. Each moves to a private temporary file in the data folder as
soon as it has been fetched, so a client that reads slowly or stops cannot make other
downloads wait. At most six are stored at once. Beyond that, or if the file cannot be written, it is served from memory as before.
Responses now state their length, and the five-minute limit is unchanged.
Proof: `TestStalledDownloadsLeaveRoomForOtherReleaseAssets`,
`TestReleaseAssetIsServedWithoutATemporaryFile` in `internal/api/unified_agent_more_test.go`.

### Updates replace a linked agent script (26 December 2026)

The server installer publishes regular files at the agent script and signature
names, and removes a link or folder that stands there first. The service account
does the copying and writing, so a folder swapped for a link gives access to nothing
it could not already read. Root opens only the release's own files and moves the
finished folder into place.
Proof: `TestAgentScriptsReplaceLinkedAndRealFolders`,
`TestAgentScriptCopyHasOnlyTheServiceAccountsRights`.

### Unreleased notes: old role names, agent proxies and Ollama (26 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` says who must be given their roles
again after single sign-on, how to move a connection to another agent, and which
Ollama models now get filtered requests. Installing and updating are unchanged.

### Unreleased notes: clusters, joined machines and expiring tokens (26 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` says what to set again after a cluster
address change, who can join or split machines, and that expiring tokens cannot
change roles. Installing and updating are unchanged.

The agent installer's APT check option only gives permission to look. Its output and the release notes say that checks install nothing, and that installing from Pulse also needs remote commands on that machine. Release notes describe Software updates as an optional Preview, never as an upgrade warning.

### The server installer treats service-owned files as untrusted (26 December 2026)

The `pulse` account owns the install and data folders and can put a link in
either at any time. `install.sh` and `scripts/pulse-auto-update.sh` start the
installed binary only through `run_as_pulse`, which leaves root's rights and
groups behind whenever that account, `setpriv` and `setsid` exist. New binaries
are copied by `fill_binary_stage` from inside a checked staging folder, and the
`bin` folder is made reachable whatever the umask. `pin_staging_dir` keeps the
download, its extraction and the staged agent scripts on the folder root made,
even if its name changes. `own_file_for_pulse` leaves a
link's target alone and says so. Agent files, `VERSION` and the source-build
marker replace a link instead of following it. `install_auto_update_assets`
takes the update helper only from the signed download, which is where every
release already had it.
Proofs: `TestVersionProbeRunsAsTheServiceAccount`,
`TestStagedBinaryRunsAsAnotherAccountUnderPrivateUmask`,
`TestInstallerCopiesDoNotFollowPlantedLinks`, `TestStagingFolderSurvivesANameSwap`,
`TestAgentScriptStagingSurvivesANameSwap`,
`TestInstallerDoesNotFollowLinksInServiceAccountFolders`,
`test_server_update_timer.py` and `test_auto_update_service_state.py`.

### Unreleased notes: availability checks in organisations (26 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` asks organization admins to save their
checks once, and says those checks do not use a web proxy. `docs/MULTI_TENANT.md`
says the same.

### Unreleased notes: browser remote access and deployment logins (26 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` tells Cloud Companion users to set up
a sign-in before they update, and says how to remove a login set through Docker,
Helm or systemd. `docs/CLOUD_COMPANION.md` and `docs/CONFIGURATION.md` say the same.

### Unreleased notes: Patrol updates and Patrol without AI (24 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` lists scheduled updates by Patrol as a Pro
highlight that is off until somebody turns it on. It says that the everyday checks start by
themselves, that stable releases show them once AI is on and that beta versions can show
them without AI, because `patrolWithoutAI` can be at another stage in each.

### Unreleased notes: reports in v6.13.0 (1 January 2027)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` tells Pro users why figures in a report
can differ from the same report made by an earlier version: peaks, alerts,
availability and metrics without data. It also says what a missed schedule shows,
and that due reports wait three minutes after a restart.

### The Windows token file is limited on every language (24 December 2026)

`scripts/install.ps1` replaces the saved agent token file with a new one, limits it to
SYSTEM and Administrators by SID, and only then writes the token. Group names are translated
on localized Windows, so the old command could fail there without saying so. A failure now
prints a warning and the install continues. Proof: `TestInstallPS1LimitsRuntimeTokenFile`.

### Browser helpers follow Patrol's page (23 December 2026)

`tests/integration/tests/helpers.ts` opens the alert review from Patrol's Overview.
Installing, updating and packaging Pulse are unchanged.

### Integration helper for the alert review (22 December 2026)

`openPatrolAlertReview` in `tests/integration/tests/helpers.ts` opens the alert
review from Patrol's Inbox. Specs that exercise alert review call it, because the
Inbox now lists Patrol's findings. No install or deployment behavior changed.

Packaged feature availability comes from the embedded `frontend-modern/src/utils/featureReleases.json` and the stamped binary identity. Docker and native servers use `scripts/release_ldflags.sh`. Only a numbered alpha or beta qualifies for Preview. RC and stable share feature visibility. The update channel is unchanged. No stage changes here.

The native and container builds use the same Go registry beside the JSON list. Secure runtime qualification binds both files and the release policy package without scanning frontend build output or dependencies.

The rootful, rootless and v7 agent source manifests include the Linux tunnel probe and its disabled release implementation. Changing either source invalidates qualification evidence.

The offline APT replay pins `github.com/knqyf263/go-deb-version` for
Debian version ordering without invoking dpkg. Build the replay only
outside the release tag. Verify with `go list -tags release -deps ./cmd/pulse ./cmd/pulse-agent`
that neither the matcher nor its version library enters a shipped binary.
The experiment adds no installer dependency, network access or service.

The next release including local APT consent must include the APT change from RELEASE_NOTES_UNRELEASED.md. Preserve the default-off upgrade warning, the Settings > Infrastructure path and the local restart instructions. The next release including the VM memory alert change must likewise carry its warning that some Proxmox VMs stop sending memory alerts, and the Alerts > Thresholds > Proxmox path to keep them.

The v6.12.0 notes must also carry "What moved in v6.12.0" from the same file: Actions inside Alerts, the Availability tab hidden until a first check, Patrol's everyday checks starting for installs that use AI, and the five-minute wait for CPU and critical temperature alerts. `whatsNewModel.test.ts` keeps these in the upgrade notes the app shows.

### Failed imports and updates say why (24 December 2026)

`HandleApplyUpdate` in `internal/api/updates.go` names the step a quick failure stopped at,
from the manager's status, and points to the server log. What an update downloads, checks,
installs and rolls back is unchanged. Proof: `internal/api/updates_test.go`.

The same notes must say, in a level-three section that names the release, that updating an agent older than v6.11.0 turns its APT checks off and how to turn them back on. As plain paragraphs that text never reached the published notes.

The same notes must carry "Readings and alerts that may change", and any merge that shifts a reading or raises new alerts adds its line there. Keep it under Upgrade notes: What's New drops a top-level heading it does not recognise.

A release is cut from its latest beta, not from main. A change that merges after that beta was cut ships in the next version, so its note goes in a section that names the next version. Under the old version it is never published.

"Sign-in and permission changes in v6.12.0" goes with them. It says who is affected by the proxy role, saved secret, expiring token, command approval and webhook template changes, and what to do. It does not describe how older versions behaved.

`render_release_body.py` adds these sections to the published body: every level-three section under Upgrade notes in RELEASE_NOTES_UNRELEASED.md that names the release, such as v6.12.0, goes under Before you upgrade in that release and its prereleases. A section already in the authored notes is not repeated. A section that names no release never ships, so the renderer test rejects it. Canonical governance runs that test on every pull request, because a note that breaks the release-note format, such as one with a semicolon, would otherwise first fail while the release is being created.

### Windows Authenticode restoration via SignPath Foundation (9 December 2026)

On 2026-12-08 SignPath Foundation issued and installed `Release certificate 2026`
(`3334b8a8-c8e0-4399-9cc9-07076bfd57b5`, GlobalSign GCC R45 CodeSigning CA 2020,
subject `CN=SIGNPATH FOUNDATION, O=SIGNPATH FOUNDATION, L=Lewes, S=Delaware, C=US`,
valid `2026-12-08` through `2027-12-03`, SHA-1 thumbprint
`A89857A8A1A3FB5EBD7367BA47AC96A16D931718`) in the HSM, transitioning `Pulse`
and `release-signing` to `VALID`. On 2026-12-09 the release owner updated
`SIGNPATH_EXPECTED_CERTIFICATE_SUBJECT` on `rcourtman/Pulse`, aligned the
SignPath `release-signing` allowed branches (`main` and ruleset-protected
`release-dispatch/*`) with GitHub's `release` environment, and restored
mandatory Windows Authenticode signing for stable releases from `v6.11.0`
onward (`WINDOWS_AUTHENTICODE_AVAILABLE = True` in
`scripts/release_control/resolve_release_promotion.py` and restored stable
`require_windows_signing` in `.github/workflows/release-dry-run.yml`).

This supersedes the 2026-08-25 standing unavailable policy (recorded in
`docs/release-control/v6/internal/records/windows-authenticode-restored-owner-approval-2026-12-09.md`).
Prereleases (`alpha`, `beta`, and `rc`) continue to ship without Authenticode
while preserving exact-SHA immutable manifests, SHA-256 checksums, and detached
signatures. Every production SignPath request remains gated on manual approval
in the SignPath UI by an authorized approver and exact `signtool` / signer
subject verification before candidate assembly.

- Unattended Pulse Pro updates (2026-11-30): Activated Pulse Pro systemd and Proxmox VE installations now support opt-in overnight in-app updates via `internal/updates/pro_auto_update.go` (02:00 to 06:00 local time with deterministic per-install jitter, durable state and failed-version suppression in `<DataPath>/pro-auto-update-state.json`, and startup reconciliation via `ReconcilePendingProAutoUpdate`). `ApplyUpdate` pins `ExpectedVersion`, enforces `RejectMajorUpgrade`, acquires the shared installation-directory `flock` (`internal/updates/install_lock_unix.go`) also used by `RollbackToBackup` and `scripts/pulse-auto-update.sh`, verifies the `Pulse Pro ` version prefix in `selfTestNewBinaryWithOptions`, runs `PreApplyCheck` before backup or binary replacement, and hands off restart through `SetRestartHook` into `pkg/server/server.go`'s graceful shutdown drain while keeping operation admission closed. `PULSE_DISABLE_AUTO_UPDATE` acts as a server-side and script-side host veto.

### Opt-in Preview channel automatic updates and host capability detection (30 November 2026)

`scripts/pulse-auto-update.sh` now supports explicit opt-in unattended updates on the `rc` (Preview) channel in addition to `stable`, while preserving all existing stable-only, signature, edition, lock, and rollback gates:

- Declares `PULSE_AUTO_UPDATE_CHANNELS="stable rc"` so the runtime backend can detect whether the installed host script supports Preview automation.
- Requires top-level `autoUpdatePreviewConsent: true` alongside `autoUpdateEnabled: true` on `rc` so dormant `{"updateChannel":"rc","autoUpdateEnabled":true}` configs remain disabled.
- Selects the highest eligible Preview release via object-bound `jq` checks on `releases?per_page=100` (accepting stable releases and published `alpha`, `beta`, or `rc` tags matching `v?MAJOR.MINOR.PATCH-(alpha|beta|rc).N` with matching `prerelease` flags) and SemVer 2.0.0 numeric prerelease ordering (`version_greater_than`).
- Re-verifies persisted consent and channel under the install-directory `flock` when invoked through `main()`.
- `internal/updates/auto_update_capability.go` exposes `DetectAutoUpdateCapability()` so Settings accurately reports whether the running host supports stable and Preview automatic updates (or why it does not: Docker, Pulse Pro, source build, missing or disabled timer, missing helper, or outdated stable-only helper).

### QNAP boot updates preserve unrelated startup work (27 October 2026)

The agent installer stages a same-filesystem autorun replacement and admits
only complete, exact Pulse entries through the existing NAS boot filter.
Unrelated startup jobs/comments remain intact. Incomplete, foreign, linked or
oversized input and pending setup/removal recovery stop replacement; boot text
is syntax-checked without execution. Failed staging keeps the original and
recovery rather than truncating the live file. Both append and flash unmount
must succeed before persistence is reported; failure may follow an earlier
agent stop and never triggers an automatic restart.

`TestInstallSHQNAPBootReplacementPreservesUnrelatedJobs` runs the actual writer
and registration caller with confined filesystem and manager controls. The
existing `TestInstallSHNASBootOwnersQuiesceBeforeRecoveryErasure` also consumes
its output. Native QNAP reboot/update/removal and #2897/#1617 recovery remain
separate; source fixtures do not establish installed acceptance.

### QNAP upgrade stops earlier agents through /proc (24 December 2026)

In #1317 a v5.1.19 install ran `pkill` on a real NAS and the old wrapper and
agent kept running beside the new pair. `stop_qnap_agents` therefore reads
`/proc` and signals wrappers before agents, at any install location, matching
names exactly. An agent gets up to ten seconds to finish before it is killed.
If one is still running after that, the install fails before it writes a new
wrapper, instead of reporting success with two agents or the old one.

QTS supplies its tools through BusyBox, so
`TestInstallSHQNAPFixturesPassWithOnlyBusyBoxTools` runs the QNAP fixtures with
only BusyBox applets and Bash on `PATH`. It skips where BusyBox is missing. The
process fixtures use a private `/proc` layout and a modelled `kill`. None of
this is a run on a QNAP device.


### Hosted chart verdict writer has no proposed executable

Build and Test's optional workload-chart evidence job retains a read-only
repository token while running the PR-built executable. Its proof maps only
exit 0 to success and 78 to neutral; any other exit fails. The separate check
writer has only `checks: write`, no checkout or proposed executable, uses the
exact PR head and defaults missing proof output to failure. The raw timing and
capacity artifact and evidence summary remain necessary: a neutral check
establishes neither the 90 ms budget nor release or installed acceptance.
Dependabot/fork token limitations remain explicit, not alternate credentials.
`TestChartSLOWorkflowPreservesInconclusiveAndFailure` executes the actual YAML
shells with a synthetic proof exit and a credential-free capturing provider,
covering success, neutral, budget failure and a broken proof. It checks the
read-only evidence/separate-writer admission and missing-output failure path.
No real check is created, workflow dispatched or latency workload executed.
The hosted envelope includes only the proof's bounded single-CPU provisioning
agent attribution, never arbitrary background work. Both its passing and
over-90-ms child results must reach the unchanged success/failure shell mapping;
only genuinely competing capacity can map a budget-only result to neutral.
The workflow-shell control preserves the actual over-budget report through
both neutral and failure paths. This changes no release or install gate.

### Registered Windows native-exit completion proof (8 October 2026)

The workflow's seven immediate native exit checks and the lifecycle harness's
five checks are verified from `scripts/installtests/install_ps1_test.go`, the
registry-named completion proof for this boundary. The existing assertion
methods have moved there unchanged from `native_windows_exit_test.go`; the
shared parsers and native PowerShell execution controls remain in that file.
Each removed guard and either `continue-on-error` mutation must still be
rejected. No registry relaxation or runtime command change is made. Offline
Linux source proof must retain PowerShell-unavailable skips; actual native
Windows service lifecycle and exit propagation remain hosted CI obligations.


### Server reset observes every writer before deleting configuration (8 October 2026)

The root installer's existing `--reset` intent retains the binary and unit
files. Before changing services or data it records bounded, usable load,
active and enablement states for its timers, in-flight updaters and servers.
Default historical `pulse`/`pulse-backend` writers sharing configuration are
included; an explicit custom instance affects only its selected units.
Missing optional units are inert; a missing selected server, failed/empty
query, unknown or transitioning state refuses reset before any mutation.

Timers stop before updaters, which stop before servers. Only enabled timers
are temporarily disabled, preserving persistent versus runtime enablement;
server/updater enablement is never changed. Roles are recorded explicitly, not
inferred from service-name suffixes: a custom server named `*-update` is still
a server and must regain prior liveness. Stop/disable results require
readback and every writer is reconciled again immediately before deletion.
A failed stop, changed unit identity, reactivation or enablement drift preserves
configuration, reports incomplete reset and never attempts automatic restart.
A failed deletion leaves services/timers stopped for manual reconciliation.

After deletion only prior-active servers are restarted, with observed active
state and unchanged load/enablement required before timers are restored.
Prior-inactive/failed servers stay stopped. Timers regain their recorded
active and enabled states, with final readback required for completion. An
interrupted updater is deliberately **not replayed**, and this is reported.
Any restoration failure is an incomplete action, not success. This is bounded
quiescence, not an exclusive lock against an independent administrator starting
a unit after observation; concurrent manual lifecycle operations remain unsafe.

`server_reset_safety_test.go` executes the actual sourced reset path against
stateful on-disk systemctl doubles and fixture-only deletion. It covers all
writer observations, ignored stops/disablement, readback failure, reactivation,
prior state/runtime enablement, updater non-replay, restoration/deletion failures,
optional-unit absence, mixed idle-server/active-timer restoration and custom-instance
isolation. Stalled observation and stop controls exercise the real timeout deadline.
The root installer test
also pins bounds on every systemd call. These are offline source controls, not
native systemd, signed-installer or installed reset acceptance.


The helper remains network-isolated on all targets, and restart activates the installer-owned replacement rather than retaining old code after reload. Published security guidance discloses the PVE IPC limitation and partial-result semantics. This is not a published release or installed PVE acceptance.

### Demo runtime footprint qualification

The demo transaction executes no general installer. It verifies the activated
stable archive with the pinned SSH key/namespace, selects only regular bounded
Linux/amd64 server and VERSION members, and rechecks their exact hashes before
atomic sibling swaps. VERSION is in the owned rollback snapshot; runtime hashes
remain fixed through forward and restored 300-second observations. No agent,
script, helper, unit/timer, service-account, package or backup-rotation effect is
claimed or applied. CI production mutation requires a successful main native
run whose engine/dispatcher/driver/workflow final content matches current main,
and refuses newer matching failures, pending runs and unavailable evidence.
The v6.4.5 full-installer VERSION rollback defect and this route's signed/native
limits are retained in DEMO_RUNTIME_TRANSACTION.md.


### Existing-install auto-update consent (1 October 2026)

A manual update, version-pinned rollback or reinstall is not consent to turn
on unattended updates. The root server installer's three existing-install
prompt paths share `offer_existing_auto_updates`: missing timers and explicitly
disabled settings default to **No**, including Enter and non-TTY reads. Only
`y`/`yes` (case-insensitive), or the existing explicit enable option, opts in.
Explicit CLI choices are not prompted again. Existing enabled or disabled timer
assets still refresh without changing their enablement; fresh installs remain
opt-in. Readiness, signature validation and persistent-data backup are unchanged.

`auto_update_intent_test.go` executes the real main flows for update, rollback,
same-version reinstall and both menu actions, covering absent/disabled/enabled
timers, Enter, EOF, invalid/no/affirmative input and explicit CLI choices.
`root_install_sh_test.go` binds those paths to the shared choice, and
`build_release_assets_test.go` binds the signed published lifecycle rehearsal to
its new intent check. The rehearsal now retains only the boolean choice and
timer enablement/activity before and after upgrade and rollback, fails changed
or unavailable observations, and does not pass a disable flag to hide the bug.
Its Python tests execute the observer/comparator against intact, changed and
unreadable fixtures. These source proofs are not native installed acceptance;
the published containing installer and both actual lifecycle phases still need
their terminal observations.

### Credential-safe Proxmox bootstrap (1 October 2026)

Current PVE auto-registration metadata accepts the credential-free setup artifact: all command aliases use a private-file handoff and `downloadURL` equals the tokenless script URL. This replaces earlier requirements to embed setup tokens in commands/URLs. The older coherent server artifact is accepted read-only during upgrades, never executed. Host, type, canonical filename/URL, masked hint and live expiry remain required. Root-installer JSON parsing and registration pass secrets through descriptor/stdin input rather than Python/curl argv, and the setup response is no longer persisted as a plaintext /tmp diagnostic. No install source, API scope, trust exception, release selector or success condition is widened.


### Update progress stream delivery

`GET /api/updates/stream` is the in-app updater's progress feed and must never
look like a stalled update. The handler marks the response `text/event-stream`
with `Cache-Control: no-cache, no-transform` and `X-Accel-Buffering: no` so
reverse proxies and compressing intermediaries do not hold events back, and the
gzip middleware keeps excluding event streams. `SSEBroadcaster.AddClient` in
`internal/updates/sse.go` writes the connection preamble and the current cached
status and flushes them before returning. Every later status and heartbeat
travels the same broadcast path and reaches a client through that client's
single ordered writer under the client lock, so frames arrive in emission
order and no two goroutines write one ResponseWriter. A slow client only
fills its own bounded queue. Heartbeats and broadcasts never wait on a
client's writer. The inactivity sweep reads activity atomically and never
takes a client lock while holding the registry lock.
The broadcaster owns the writer lifecycle. A client ID is admitted only
while no live or retired client holds it, because owners remove clients by
ID. A retired ID is released only when its owner's `RemoveClient` has
collected the client, not when the writer exits, so a delayed owner can
never remove a newer stream. A duplicate is refused and the browser
reconnects under a new ID. Any
path may retire a client: the handler, the inactivity sweep, a write failure
or recovered panic, or `Close`. Retiring closes `Done` and moves the client
to a retired set under the registry lock, without waiting on the client.
`Close` and the sweep then expire a write still in flight, including a
connection preamble that is blocked before the handler reaches its wait.
Only the owning handler's `RemoveClient` (`Manager.RemoveSSEClient`) waits.
It runs outside every broadcaster and manager lock. It expires a write still
in flight with an immediate write deadline through `http.ResponseController`.
It then returns only after the client's writer goroutine has stopped and
marks the client collected. A per-client lifetime lock orders every
interruption before that point, so nothing touches the ResponseWriter
afterwards. Concurrent or repeated removals of one client all wait, so
whatever retired a client first, no write or flush reaches its
ResponseWriter after `HandleUpdateStream` returns. The handler needs no
caller-side fence. On the production route the deadline passes through the
protected-stream token guard, which forwards it without waiting behind a
blocked write, and the middleware writers to the net/http connection. The
guard watches every guarded read for request-context cancellation, whatever
the credential, and on cancellation expires a write it admitted, including
a preamble the handler itself is blocked in. A stalled peer that keeps its
connection open therefore ends the stream promptly on shutdown, removal or
request cancellation, and within the guard's 15-second recheck on token or
session withdrawal.
`SSEBroadcaster.Close` waits only for its own loops, and `Manager.Close`
writes `closed` under `lifecycleMu` and `progressMu`. It then releases both
before waiting for the broadcaster and heartbeat loops, so shutdown never
waits on a stalled peer. After `Close` the status snapshot still updates
while nothing is delivered. `internal/updates/sse_lifecycle_test.go`,
`internal/api/update_stream_lifecycle_test.go` and
`internal/api/token_stream_shutdown_test.go` prove this with held writes,
blocked preambles, duplicate IDs, concurrent removal and shutdown, write
failures and panics, heartbeats and reconnects. The last drives the full
production router with token and proxy readers on a stalled TCP connection
through shutdown, a blocked preamble, credential withdrawal, request-context
cancellation with the peer still connected, and disconnect.
An admitted apply or rollback owns the shared update status from admission
onward. `Manager.admitUpdateOperation` in `internal/updates/manager.go` claims
the single operation slot and advances an operation generation under
`updateMu`. `CheckForUpdatesWithOptions` captures its status eligibility and
that generation when it starts. It publishes through `publishCheckStatus`,
which re-checks both under `updateMu` and performs the status write,
progress-channel hand-off and SSE broadcast in that same critical section.
Both hand-offs are non-blocking. A check that was running when an operation
was admitted, or that started while one was in flight, therefore never
replaces that operation's progress or terminal status in `/api/updates/status`,
the SSE cached status, the progress channel or any stream, including when the
check returns after the operation has ended. Only checks started after the
operation released its slot publish again. Suppression covers status
publication only. The check's returned result or error, the per-channel
check cache and the effective-channel check observation are recorded as
before, and genuine apply and rollback errors still publish. Lock order is
`updateMu`, then `statusMu`, then `lifecycleMu`, then `progressMu`, then the
broadcaster's locks. Nothing holding a later lock acquires `updateMu`.
`internal/updates/manager_check_status_ownership_test.go` proves this
concurrently through real checks, a held apply download and a rollback, on
the status snapshot, the SSE cache, the progress channel and a live SSE
client. The modal's filter for update-check chatter remains a client-side
defence, not the ownership boundary.
Comment heartbeats run every 15 seconds. `UpdateProgressModal` must not trust
an open-but-silent EventSource. It also polls `/api/updates/status` after
`UPDATE_STREAM_SILENCE_FALLBACK_MS` without a stream message, ignores polled
stages that would move progress backwards or are update-check chatter, keeps
reloading only once `/api/version` reports a different version, and after
`UPDATE_PROGRESS_STALL_TIMEOUT_MS` without movement shows a reload-to-check
state instead of an endless spinner. A failed status poll is never restart
evidence on its own. The modal enters its restart phase only when the backend
reports `restarting` or `completed`, or, unconfirmed, when the stream has
closed and consecutive polls fail after the update reached `applying` or
`restoring`. An unconfirmed restart keeps polling so a later progress or
`error` status still wins, and the same-version reload fallback in
`resolvePostUpdateReload` applies only after a confirmed restart. When the
modal opens before the running version is known it fetches `/api/version`
immediately and also adopts the update store's version once it loads, but
only while no restart signal has been seen. With no baseline it never reloads
on unconfirmed completion, and after confirmed completion it reloads only
once a probe has seen the old process go away, or after the bounded fallback. `internal/updates/sse_test.go`,
`internal/updates/sse_lifecycle_test.go`,
`internal/updates/manager_check_status_ownership_test.go`,
`internal/api/update_stream_lifecycle_test.go`,
`internal/api/token_stream_shutdown_test.go`, the
stream handler tests in `internal/api/updates_test.go`, and
`frontend-modern/src/components/__tests__/UpdateProgressModal.test.tsx` are
the proof surface.

### Provider MSP upgrades move an install to a new release bundle

`setup.sh` resolves the image pins in `.env` to digests once, so `upgrade.sh`
only ever re-pulled the release a provider first installed; moving to a new
release meant finding the new digests by hand, and none of that release's
fixes reached the install. Run from a newly extracted and verified release
bundle (it carries `VERSION` and no `.env`), `upgrade.sh` now works on the
existing install (`PULSE_PROVIDER_MSP_INSTALL_DIR`, default
`/opt/pulse-provider-msp`): it resolves the bundle's `CONTROL_PLANE_IMAGE` and
`CP_PULSE_IMAGE` tags (stamped by `scripts/build-release.sh`) to digests and
prints current and target pins. It runs the status gate, preflight and the
verified backup with the new release's control plane through a shell override,
which compose prefers over `.env`, so those checks carry the new release's
fixes while nothing on disk changes. Only then does it keep a
`.env.pre-upgrade-<time>` copy, install the same bundle files `setup.sh`
installs, write the new pins and start the new images. `--keep-image-pins`
keeps hand-set pins. The runner also pulls the tenant runtime image before the
first status check, which otherwise failed every upgrade to a new
`CP_PULSE_IMAGE` with "not present locally". Verified on 2026-09-24 against
the walkthrough lab with a v6.4.5-rc.2 bundle: the pins resolved from the real
registry, and when that release's own status check failed the upgrade stopped
with `.env`, the compose file and `upgrade.sh` byte-identical and the control
plane unchanged. Regression coverage:
`TestProviderMSPUpgradeFromBundleRepinsToTheBundleRelease` in
`scripts/installtests/provider_msp_deploy_test.go`.

### Provider MSP install proof never strands a client slot

`run-install-proof.sh`, which setup's summary recommends before the first real
client, creates its temporary proof workspaces on the provider's own account,
so they count against the same client limit. It now checks for room before
creating any and refuses with the counts ("the proof creates 2 temporary client
workspaces but this account has 0 free (3 of 3 in use)"). Previously, on a
two-client evaluation that already had a client, it created the first proof
workspace, was refused the second, and returned no report, so its cleanup had
no workspace list and the first proof workspace stayed behind in one of the
evaluation's two slots. A proof that fails part-way now returns the IDs it
created, and `install-proof` removes them. Verified on 2026-09-24 against the
walkthrough lab: refusal before any workspace was created, client count
unchanged. Regression coverage:
`TestProviderMSPProofRefusesWithoutFreeSlotsAndCreatesNothing` in
`cmd/pulse-control-plane/provider_msp_proof_test.go` and
`TestProviderMSPInstallProofCleansUpWorkspacesFromAPartialProof` in
`cmd/pulse-control-plane/provider_msp_install_proof_test.go`.

### A lapsed provider MSP install still starts and upgrades

A provider-hosted install whose licence is past expiry and grace (an
evaluation that ran out, or a paid plan that was not renewed) now starts its
control plane instead of crash-looping on licence validation, so the portal
and its Plan tab stay reachable to buy or renew. `provider-msp status`, which
`upgrade.sh` gates on, prints `license_lapsed=true` as information rather than
a failure, so such an install can still be upgraded. Client runtimes keep
enforcing the lapse themselves and new clients are refused until a current
licence is in place. Verified on 2026-09-24 on the walkthrough lab with an
evaluation that lapsed 20 days earlier. Regression coverage:
`TestProviderMSPStatusReportsALapsedLicenceWithoutFailing` in
`cmd/pulse-control-plane/provider_msp_status_test.go`.

### Provider MSP setup points buyers at the portal

`deploy/provider-msp/setup.sh` no longer tells an evaluating provider to
"request an upgrade" at a pulserelay.pro form that waited on a human reply with
a checkout link. The evaluation log line and the closing summary both say to
buy from Plan in the provider portal, where checkout binds the platform's lease
signing key without a copy step, and the summary no longer prints that key as
something the provider must send. `./setup.sh --print-lease-signing-public-key`
remains for a custom licence. `TestProviderMSPSetupLeavesPlatformRunning` and
the evaluation-issuance test in `scripts/installtests/provider_msp_deploy_test.go`
pin both lines.

### Provider MSP setup leaves the platform running

`deploy/provider-msp/setup.sh` now ends by starting `traefik`,
`docker-socket-proxy` and `control-plane` and waits for the control plane to
run before printing its summary. It previously stopped at "setup prepared"
with only the bootstrap command as the next step, so a first-time provider's
sign-in link answered `404` until `run-install-proof.sh` or a manual
`docker compose up -d` happened to start the control plane. The first-run
message also names only the three values a provider must supply (`DOMAIN`,
`ACME_EMAIL`, and the DNS-01 credential) instead of listing fourteen, most of
which have working defaults or are generated. PR #2212 reports a v6.4.1
first-run 404 and a 200 after starting the platform; this assigned candidate
has not repeated that live-host proof.

### Provider MSP setup asks for its three values before installing

Through v6.7.0, `deploy/provider-msp/setup.sh` installed Docker and then
stopped, asking the provider to edit a root-only `.env` from a second session
and press Enter. It now asks for `DOMAIN`, `ACME_EMAIL` and the Cloudflare
token first (the token without echo), or takes them from
`PULSE_PROVIDER_MSP_DOMAIN`, `PULSE_PROVIDER_MSP_ACME_EMAIL` and
`PULSE_PROVIDER_MSP_CF_DNS_API_TOKEN` for an unattended run, and seeds only a
new `.env`, created with mode 0600. Each value is held to characters that
compose and `set_env_value` read literally. A blank answer keeps the old
edit-and-continue path for other DNS-01 providers. Setup names the two DNS
records the certificate needs (`DOMAIN` and `*.DOMAIN`) and prints the
bootstrap, portal-link and install-proof commands with `sudo`, because `.env`
is readable by root only. `docs/MSP.md` chains the bundle download,
signature, checksum, extraction and setup with `&&`, so a failed verification
stops before anything runs as root.
`TestProviderMSPSetupAsksForFirstRunValuesUpFront` and
`TestProviderMSPEvaluationDocsUsePublishedSignedBundle` pin both. Checked on
macOS bash 3.2 and bash 5 against a scratch install directory; not yet run on a
fresh Ubuntu host.


### Provider MSP Traefik takes ACME settings from .env, and setup reports the certificate

From the first provider bundle (2 June 2026) through v6.7.0,
`deploy/provider-msp/docker-compose.yml` mounted `traefik.yml` as Traefik's
static configuration and set `TRAEFIK_CERTIFICATESRESOLVERS_*` variables for
the ACME email and DNS-01 provider. Traefik reads static configuration from
exactly one source and the file wins, so those variables were ignored: every
install registered with Let's Encrypt as `admin@example.com`, which Let's
Encrypt refuses, no certificate was issued, and the portal and every client
address refused TLS under `sniStrict`. `ACME_DNS_PROVIDER` was ignored the same
way. Lab walkthroughs used a self-signed override and never saw it. Reproduced
on a fresh Ubuntu 24.04 VM with a clean ACME store on 3 November 2026: the
shipped files fail with `invalidContact` for `example.com`; copying
`ACME_EMAIL` into the installed `traefik.yml` moves issuance on to the DNS
challenge.

The static configuration now lives in compose `command:` flags, which Compose
fills from `.env` (`ACME_EMAIL`, `ACME_DNS_PROVIDER`,
`PULSE_PROVIDER_MSP_DOCKER_NETWORK`); `traefik.yml` is gone from the bundle,
from setup's and upgrade's install lists and from `scripts/validate-release.sh`,
and setup and upgrade delete an installed copy. On the same VM the fixed files
registered the real email and failed only at the placeholder Cloudflare token,
and `ACME_DNS_PROVIDER=route53` reached Traefik's route53 provider.

Setup no longer ends at "running" while the portal is unusable:
`check_portal_readiness` waits up to `PULSE_PROVIDER_MSP_CERT_WAIT_SECONDS`
(180) for a certificate whose SANs include `*.DOMAIN`, probing
`127.0.0.1:443` with `openssl s_client`. It stops early on Traefik's
`Unable to obtain ACME certificate` log line and translates refused email,
Cloudflare permission, DNS propagation and rate-limit failures. It checks that
this host can resolve `DOMAIN` and a name under it, and prints the report
before the optional install proof and again in the summary, with the `.env`
edit and a `docker compose up -d --force-recreate traefik control-plane` retry
(the control plane carries the `DOMAIN` routing labels). Verified on
that VM for a refused email, a refused Cloudflare token, an unresolvable host
name and, with a self-signed wildcard certificate and hosts entries, the ready
report. A real Let's Encrypt issuance later passed on a disposable VM using
hand-added DNS proof records; the Cloudflare API with a real token is still
unexercised. `docs/MSP.md` carries the one-line v6.7.0 workaround while
it pins that bundle. `TestProviderMSPTraefikStaticConfigComesFromComposeFlags`,
`TestProviderMSPSetupReportsPortalReadiness` and
`TestProviderMSPEvaluationDocsUsePublishedSignedBundle` pin the change.

### Provider MSP clients survive a support-container recreate

Recreating the control plane or Traefik detaches it from each client's
isolated network. The health monitor now reattaches both support containers
on startup and each pass, and restarts rather than stops an unhealthy client.
The original PR reports a two-client v6.4.1 lab reproduction and recovery on
the same installation on 2026-09-23; that is not installed acceptance of this
integrated source. Reconnection selects support containers from the configured
provider ingress network. Both reconnection and new workspace provisioning
require exact tenant ownership and tenant-runtime labels on an existing
isolated network before attaching containers; provisioning refuses an
unlabelled same-named network instead of adopting it. A legacy client without
an isolated network remains a reconnection no-op.
Client removal follows the same installation boundary: the Docker manager
identifies the managed client's network by its derived name and exact tenant
and runtime labels, not by a generic tenant-network label alone. It must force
disconnect only this provider's role-labelled support containers that are
still attached to that network, selecting them through the configured provider
ingress network. A recreated or other provider's support container is not a
cleanup target. `internal/cloudcp/docker/manager_test.go` covers the network
selection and disconnect filters; source-only coverage does not replace a
two-provider installed upgrade, recreation and cleanup check.

### Provider MSP operations accept a renewed licence

`provider-msp preflight`, `proof`, `recover` and `backup` treat a licence
the control plane renewed into its data directory (plan source
`renewed_license`) the same as the host `CP_PROVIDER_MSP_LICENSE_FILE`,
through `ProviderMSPPlanSourceIsSignedLicense`. Only the development
environment fallback is still refused. Without this, the first paid renewal
would have made every day-2 command refuse to run on the platform it was paid
for. Backups keep including the host licence file, and a restored platform
fetches its renewed licence again on the next refresh. Regression coverage:
`TestProviderMSPPreflightAcceptsRenewedLicenseSource` in
`cmd/pulse-control-plane/provider_msp_preflight_test.go`.

### Provider MSP upgrades work once a client exists

`deploy/provider-msp/upgrade.sh` and `run-install-proof.sh` run
`provider-msp status` through `docker compose run --no-deps`, a container
attached only to the provider ingress network. Client health is now read from
the runtime image's recorded Docker HEALTHCHECK rather than an HTTP dial into
each client's isolated network, so `upgrade.sh --dry-run` plans cleanly on an
install with real clients instead of failing with `unhealthy active
workspaces`. Install proofs that only ever ran against an empty install could
not see this; verification on 2026-09-23 used a v6.4.1 bundle with one client
whose container Docker reported healthy.

### Provider MSP without a DNS token (5 November 2026)

`deploy/provider-msp/setup.sh` no longer requires a DNS API token. With a blank
token it writes `ACME_CHALLENGE_SETTING_1`, `ACME_CHALLENGE_SETTING_2` and
`PORTAL_CERTIFICATE_SANS_LABEL`, which `docker-compose.yml` interpolates in place
of the DNS-01 flags and wildcard label, and `CP_PER_CLIENT_CERTIFICATES=true`.
Blank or absent values keep DNS-01 and the wildcard exactly as before, so an
existing `.env` is unchanged by setup or `upgrade.sh`. With no domain, setup builds
`pulse.<ip>.sslip.io` from a public IP read from outside and sets
`PROVIDER_MSP_TRIAL_ADDRESS=true`; that address is trial-only, since each agent's
service file fixes the client address.

Shared trial names sit under one Let's Encrypt limit. Readiness retries a refused
order, and only a first run may rename to the other service, because an install
that may have clients must keep its address. Real Let's Encrypt issuance, port-80
failure and a real agent were proven on a public host; the 429 paths are covered
by `scripts/tests/test_msp_portal_readiness.py` fakes only.

### Reviewed frontend dependency security floors

The 2026-09-21 npm-minor-patch group raises the reviewed floors of the
`frontend-modern` build tooling and runtime libraries without changing the
installer, artifact, signing, promotion or rollback boundary. `dompurify`
moves to 3.4.15, `highlight.js` to 11.12.0, `solid-js` to 1.9.15,
`@types/node` to 26.6.1, the `@typescript-eslint/*`/`typescript-eslint` set to
8.70.0, `autoprefixer` to 10.6.1, `eslint-plugin-solid` to 0.18.0, `postcss` to
8.5.28, `prettier` to 3.9.8, and `vite-plugin-solid`/`vite-plugin-sri-gen` to
2.11.14/1.7.4. `@playwright/test` stays pinned at 1.56.1, so browser-test
parity is unchanged.
`frontend-modern/src/security/__tests__/dependencySecurity.test.ts` pins the
manifest ranges and locked floors so a later downgrade is rejected.

### Reviewed brace-expansion and DOMPurify advisory floors (30 Sep 2026)

`frontend-modern/package-lock.json` moves every locked `brace-expansion` copy
to 1.1.21 or 5.0.12 for `GHSA-q2hr-2g5m-vwhr` (quadratic `{a},b}` rewrite CPU
denial of service, affecting below 1.1.21 and 4.0.0 to 5.0.11), which failed
the required frontend dependency audit on every pull request. `brace-expansion`
is reached only through build and lint tooling. The locked `dompurify` moves
from 3.4.15 to 3.4.16 for `GHSA-p98j-92pf-mc4p` (an `IN_PLACE` `afterSanitize`
hook that removes a node could leave detached event handlers armed, affecting
3.4.13 to 3.4.15). DOMPurify ships in the frontend bundle, and the change is a
patch release inside the reviewed `^3` range. The change is lockfile only, with
no manifest range change, and leaves the installer, artifact, signing,
promotion and rollback boundary unchanged.
`frontend-modern/src/security/__tests__/dependencySecurity.test.ts` raises the
`brace-expansion` floors to 1.1.21 and 5.0.12 and the reviewed `dompurify`
floor to 3.4.16, so a later downgrade is rejected.

### braces removed from the frontend dependency graph (3 Oct 2026)

`GHSA-vfj7-8cjw-p6xm` affects every `braces` release (up to 3.0.3) and has no
patched version, so the required frontend dependency audit failed with seven
high findings on every pull request that changes the dependency graph. All of
them were dev-only: Tailwind CSS 3 reached `braces` through `chokidar`,
`fast-glob` and `micromatch`, and `jscpd` 4 through `@jscpd/finder` and
`fast-glob`. Every `fast-glob` and `micromatch` release depends on `braces`, so
an override cannot close it. `frontend-modern` therefore moves to Tailwind CSS
4.3.3 through `@tailwindcss/vite` (dropping `postcss.config.js`,
`tailwind.config.js`, `autoprefixer` and the direct `postcss` dependency) and to
`jscpd` 5.4.0, which has no runtime dependencies; `npm audit` over the full graph
then reports no findings. `npm audit --omit=dev` was already clean, so no shipped
bundle code changes for security reasons, and the installer, artifact, signing,
promotion and rollback boundary is unchanged. The stylesheet keeps the v3
rendering: it pins the v3 palette, font stacks and line heights, keeps the v3
cascade order, and restores the v3 `space-*`, `divide-*`, hover, border, ring,
placeholder and button-cursor behaviour. Tailwind CSS 4 is tested on Safari
16.4, Chrome 111 and Firefox 128 and later. The production stylesheet itself
needs cascade layers (Safari 15.4, Chrome 99, Firefox 97), because the build
lowers media range syntax and nesting and folds palette opacity modifiers to
static colors; that is below the container-query floor (Safari 16, Chrome 105,
Firefox 110) the platform tables already required.
`frontend-modern/src/security/__tests__/dependencySecurity.test.ts` now rejects
any locked `braces` copy, so the advisory cannot return through a later
dependency, and drops the `autoprefixer` floor because the package is gone.

### Reviewed npm-minor-patch refresh (5 Oct 2026)

The `frontend-modern` refresh of the existing six-package group (#2352) raises
`lucide-solid` 0.545.0 -> 0.577.0, `@types/node` 26.6.2 -> 26.6.3,
`typescript-eslint` and its parser/plugin 8.70.0 -> 8.71.0, and the exact
`prettier` pin 3.9.8 -> 3.9.9. Every locked typescript-eslint helper follows
8.71.0. Official metadata and whole-tarball SHA512 observations establish the
selected package identities, not their installed behaviour or an audit verdict.
The formatter patch preserves spaces between copied code and prose when shell
variables contain dollar signs. `dependencyTooling.test.ts` exercises that real
formatter case and rejects a stale installed formatter.

The formatter control loads the Node package through native `createRequire`,
so it exercises the same parser-bearing implementation as repository tooling.
Vite's unchanged browser conditions otherwise select the parser-free standalone
bundle even in a Node test environment; no production resolver or assertion is
weakened to accommodate that distinction.

`dependencySecurity.test.ts` raises the reviewed locked floors, checks every
nested typescript-eslint copy against its wrapper, and permits only an exact
stable Prettier 3.x pin at or above 3.9.9 whose lock matches the declaration.
Its positive/negative controls distinguish a reviewed patch from a downgrade,
range, prerelease or unreviewed major. Existing DOMPurify, Vitest, YAML,
brace-expansion and nanoid floors remain; `braces` remains absent. Tailwind 4,
jscpd 5, the ES2022 library declaration, Playwright 1.56.1 and every unrelated
module/override are unchanged. The icon library still ships in the UI; the
other five declarations are development-only. No new UI, installer, signing,
release-selection, promotion or rollback boundary is introduced. Full exact-graph
checks, the strict full-graph audit and fresh representative browser rendering
remain necessary before acceptance; a prepared lock or acquisition is not proof.

### Reviewed DOMPurify and Vitest advisory floors (22 Oct 2026)

`frontend-modern/package.json` moves `dompurify` to `^3.4.17` and `vitest` and
`@vitest/coverage-v8` to `^4.1.12`, and `frontend-modern/package-lock.json`
locks those versions. `GHSA-cg2g-xh64-v4q7` (critical `SAFE_FOR_TEMPLATES`
bypass through attached shadow roots), `GHSA-mrv2-3pqr-j5jr` (an `IN_PLACE`
hook that removes a parent or sibling left detached handlers armed) and
`GHSA-c6gr-qvv4-5v3f` (SMIL `attributeName=href` guard skipped under
`application/xhtml+xml`) affect DOMPurify up to 3.4.16, and
`GHSA-qxg6-89mg-rqv8` and `GHSA-xp26-3454-mjgp` affect `@vitest/mocker` below
4.1.12. Published on 22 October 2026, they failed the required frontend
dependency audit on every pull request. DOMPurify ships in the frontend bundle
and the change is a patch release inside the reviewed `^3` range; Vitest is
development-only. The lock also takes the `chai`, `obug`, `std-env` and
`tinyrainbow` versions the new Vitest ranges resolve and one deduplicated
`picomatch` 4.0.7, and leaves the installer, artifact, signing, promotion and
rollback boundary unchanged.
`frontend-modern/src/security/__tests__/dependencySecurity.test.ts` raises the
Vitest floor to 4.1.12 and the reviewed `dompurify` floor to 3.4.17, so a later
downgrade is rejected.

### Reviewed DOMPurify 3.5.0 advisory floor (4 Dec 2026)

`frontend-modern/package.json` moves `dompurify` to `^3.5.0` and
`frontend-modern/package-lock.json` locks 3.5.0 with its unchanged optional
`@types/trusted-types` edge. `GHSA-qm7q-q8h9-jg8q` and `GHSA-hrxw-jjj6-2g2j`,
published on 4 December 2026, affect the locked 3.4.17 and are cleared by
3.5.0, which fixes further `SAFE_FOR_TEMPLATES` reparse bypasses and
`IN_PLACE` fail-closed gaps; upstream publishes no further 3.4.x release.
DOMPurify ships in the frontend bundle. Its 3.5.0 behaviour changes affect DOM
node and `IN_PLACE` input, custom elements inside SVG or MathML, and
`sanitize()` calls made from hooks. Pulse sanitizes rendered Markdown and chat
HTML as strings, without `IN_PLACE`, DOM input or custom-element handling, and
its one `afterSanitizeAttributes` hook only sets link `target` and `rel`, so
those changes do not apply. The installer, artifact, signing, promotion and rollback boundary is
unchanged. The Dependabot proposal for the same version (#5877) cannot carry
this contract update and is superseded by this change.
`frontend-modern/src/security/__tests__/dependencySecurity.test.ts` raises the
reviewed `dompurify` floor to 3.5.0, so a later downgrade is rejected.

### Reviewed @types/node 26.6.2 refresh

The 2026-09-23 `npm-minor-patch` group (Dependabot #2189) advances the
`@types/node` type-surface dependency from 26.6.1 to 26.6.2 in both
`frontend-modern` and `tests/integration`, with no other direct version change
in those two manifests. The portal `internal/cloudcp/portal/frontend` part of the
same group is a separate `ws` override refresh that requires a portal bundle
decision and is owned separately, so it is not carried here. `@types/node` is a
dev-only declaration package: it does not enter the shipped frontend bundle,
the installer, the artifact, signing, promotion or rollback boundary. The
`dependencySecurity.test.ts` reviewed floor for `@types/node` moves to 26.6.2 so
a later downgrade below this review is rejected, and `@playwright/test` stays
pinned at 1.56.1, so browser-test parity is unchanged.

Verification status: the `frontend-modern` offline dependency snapshot is bound
to the previously locked `@types/node` 26.6.1, so `npm ci --offline` against the
updated lockfile cannot resolve the 26.6.2 tarball in this assignment. The
manifest/lock/contract/proof change is prepared and its static version
assertions hold, but a host dependency acquisition on a later launch is required
before the frontend suite can be executed against the new lockfile. No passing
frontend suite or release acceptance is claimed here.

### Manual update freshness

Manual update checks carry explicit freshness to the update manager. They bypass
its saved-channel cache and replace that cache only after a successful provider
check. A forced provider failure cannot masquerade as a successful cached check.
Background checks retain their cache policy. Unknown release dates are omitted
from UpdateInfo JSON rather than encoded as the zero time. Targeted manager tests
exercise stale-cache replacement and unknown/known date serialization. This
contract does not install updates or establish release qualification.


### Candidate notes cover restored Proxmox node network details

The current v6.4 candidate notes record that configured PVE node interface
names and IPv4/IPv6 addresses are visible without a linked agent. This is a
runtime presentation addition only: it changes no installer permission,
artifact, upgrade, rollback, signing, or promotion boundary.
`frontend-modern/src/utils/__tests__/docsLinks.test.ts` pins the candidate-note
line so the release packet cannot silently omit the user-visible restoration.

Pulse v6.2.1 is the first active published release with the signed,
evaluation-capable provider MSP deploy bundle. Public MSP guidance pins that
exact version, verifies its detached SSH signature and checksum before root
execution, and continues to reject the moving `main` archive. Future release
guidance may advance the pin only after the new exact-version provider asset
and sidecars pass the same publication barrier.

The shell installer's legacy/root container-runtime discovery prefers a working
rootful Docker daemon over any rootless socket (#1647).
`discover_rootless_container_runtime` in `scripts/install.sh` first calls
`system_docker_runtime_is_active` — a `docker info` check with
`DOCKER_HOST`/`CONTAINER_HOST` stripped, falling back to probing
`/var/run/docker.sock` directly — and returns without discovering anything
when the system daemon answers. Only when no rootful Docker is live does it
glob `/run/user/*` for rootless docker/podman sockets and pin
`PULSE_DOCKER_RUNTIME`/`CONTAINER_HOST`/`PODMAN_HOST`/`XDG_RUNTIME_DIR` into
the agent service environment. This applies to auto-detection and explicit
`--enable-docker` runs alike, so a transient socket-activated rootless Podman
API socket can no longer capture the agent unit on hosts whose real runtime is
rootful Docker.

The typed-helper safe profile deliberately does not reuse that broad
`/run/user/*` selection. It waits until the dedicated collector account has
been provisioned, filters sockets by exact UID ownership and collector
read/write access, combines Docker and Podman candidates into one ambiguity
set, and writes service environment pins only for one exact match. The runtime
independently enforces one live collector-owned Unix endpoint before probing
daemon metadata, requires the selected daemon to attest rootless mode, and
repeats the check when recovering a lost socket. An exact standard-path pin
from a root-owned existing service unit survives update-time socket downtime;
the live process can recover direct monitoring from helper summary mode and can
fall back to a complete helper summary after repeated direct loss.

Stable and stable-dry-run callers now select SignPath as the canonical Windows
Authenticode backend. The reusable builder fails fast on missing configuration,
submits the GitHub-hosted unsigned artifact through the pinned official action,
verifies all returned executables, and stores request/source/signer/digest
evidence beside the candidate manifest. Release Dry Run now has a terminal
verdict covering the exact-SHA candidate and no-mutation demo lane. Stable
rehearsal `29927692302` confirmed that the external SignPath project was not
configured and stopped without creating a public release. The release owner
subsequently approved and exercised a `v6.1.0`-only unsigned-Windows exception.
On 2026-07-23 the owner separately approved a `v6.1.1`-only exception for the
emergency patch addressing active customer update harm. The new decision must
flow through the normal exact-SHA candidate, checksum, detached-signature,
manifest, published-digest, and definitive-verdict controls with an explicit
owner reason and public Unknown Publisher disclosure.
On 2026-07-26 the owner approved the same bounded path for `v6.1.2` because the
company's SignPath verification application remains in processing. This
decision is limited to `v6.1.2`, retains the exact-SHA and integrity controls,
and requires the public release notes to disclose that Windows binaries are
not Authenticode-signed and may show Unknown Publisher.
Every caller of the reusable release-candidate builder must delegate
`actions: write` alongside `contents: read`; only the hosted compiler-handoff
job receives that effective permission so it can dispatch the isolated PC
workflow, while the Windows signing and final assembly jobs narrow themselves
back to `actions: read`. GitHub validates that nested permission even when a
prerelease skips Authenticode signing.
SignPath Foundation also requires every job leading up to an open-source
signing request to execute on GitHub-hosted runners. Stable release
preparation, the parallel frontend bundle, backend qualification, signing
configuration, and the Windows build/submission dependency chain therefore
remain GitHub-hosted regardless of an unsigned-Windows exception. The
credential-free PVE compiler executes in an entirely separate workflow run and
never supplies the artifact submitted to SignPath. The hosted release workflow
dispatches it by exact source SHA, validates the returned compiler-run identity,
and only the hosted final assembler joins its separately verified output after
native signing. This keeps every job in the SignPath workflow run hosted rather
than relying on a sibling-job interpretation of SignPath's OSS rule. Rehearsals `32631653966` and
`32635525554` lost different matrix compiler processes on the PVE runner under
four-way compiler and frontend pressure. The single-build compiler now admits
only a worker with explicit memory/disk headroom, limits the matrix to two
concurrent workers, uploads one immutable GitHub artifact, and lets the hosted
assembler verify the API identity, archive SHA-256, exact source/version inner
manifest, and complete payload without recompiling it. Stable container and Helm
qualification also runs hosted after rehearsal `32636149901` exhausted the
persistent PVE build runner's disk while assembling the first candidate image;
the candidate payload had already verified successfully. Prerelease container
qualification retains PVE acceleration so runner-capacity maintenance remains
separate from the stable release boundary.

The provider MSP proof command validates its handoff target with the same
host-local redirect contract as runtime token minting and exchange. Proof input
must reject absolute, scheme-relative, backslash-authority, encoded-separator,
and control-character targets before constructing the handoff request.

The preceding stable `v6.2.0` cut set the repo-root `VERSION`, repo-root
`docker-compose.yml` image default, `scripts/install-docker.sh` fallback, and
Helm chart release metadata to the same `6.2.0` release version. This stable
minor release uses `promoted_from_tag=v6.2.0-rc.11`,
`rollback_version=v6.1.2`, and the explicit version-bound decision recorded on
2026-08-09 to waive the remainder of the normal 72-hour soak. The workflow
input `hotfix_exception=true` transports that approved waiver through the
shared promotion resolver; it does not reclassify v6.2.0 as a patch hotfix.
The exact stable `main` SHA must pass the no-publication dry run before the same
SHA is dispatched through the single-build publish workflow. The release moves
stable/latest install pointers and stable semver aliases only after the exact
public and private candidate paths pass. The v6.2.0 line validates
request-derived origins, verifies legacy-cleanup SSH hosts, aligns Settings and
resource reads with session authority, recovers oversized WebSocket state,
converges agent and PBS lifecycle behavior, restores the deliberate self-hosted
commercial opt-in posture, closes the historical credential-containment gate,
and retries GET when Proxmox reports HTTP 405 or 501 for unsupported HEAD
availability probes. The exact `main` SHA must pass the integrated release
checks and immutable-candidate build before the single-build workflow crosses
its public mutation boundary.
Every release cut, including a prerelease, now gates that mutation boundary on
the complete frontend unit suite, frontend type-checking, and a deterministic
render smoke against the verified frontend bundle. The smoke must render
Proxmox nodes and workloads, Docker hosts and containers, Kubernetes clusters
and pods, and Alert thresholds with an omitted-zero disk payload; an error
boundary or uncaught browser error fails the cut. Failures retain Playwright
diagnostics. The same release workflow also executes the generated self-signed
and custom-CA Windows installer commands through Windows PowerShell 5.1 before
release assembly, so the first HTTPS fetch is release proof rather than a
string-shape assertion.
The active stable `v6.4.0` cut sets the repo-root `VERSION`, repo-root
`docker-compose.yml` image default, `scripts/install-docker.sh` fallback, and
Helm chart release metadata to the same `6.4.0` release version. This stable
minor release uses `promoted_from_tag=v6.4.0-rc.12`,
`rollback_version=v6.3.2`, and the explicit version-bound owner decision
recorded on 2026-08-28 to accept a shortened soak and the bounded product fixes
after that published candidate. The workflow input `hotfix_exception=true`
transports that approved waiver through the shared promotion resolver. It does
not reclassify v6.4.0 as a patch hotfix. The integrated single-build workflow
must pass its exact-SHA preflight and immutable readiness gates before
publication. Under the current single-build policy, a separate Release Dry Run
is optional. Stable/latest install pointers and stable semver aliases move only
after the exact public and private candidate paths pass. The release makes the append-only
event log authoritative for alert history and active-state reconstruction;
adds per-alert snooze, recurring scoped maintenance, destination severity
routing, repeatable escalation schedules, and external dead-man monitoring;
keeps informational alert severity distinct across configuration, persistence,
API responses, filters, email, ntfy, and mobile push presentation;
adds rolling-window metric policy and predictive storage-capacity alerts;
makes host SMART policy configurable without duplicating Proxmox disk risk;
keeps empty Unraid storage slots neutral instead of degrading array health;
converges infrastructure detail presentation; and strengthens independently
verified Docker actions plus atomic deployment enrollment and credential
persistence. The rc.11 corrective set extends that boundary to token creation,
agent-install issuance, and agent-removal revocation; corrects version-specific
Anthropic cost estimates; merges complete cross-source disk identities; retains
uniquely resolved dismissed TrueNAS SMART risk; and stabilizes narrow alert
investigation, shared chart interaction, responsive inline View preferences,
and the mobile Settings workspace.
The rc.12 corrective set makes the GitHub Atom release-feed fallback retain a
publication timestamp and resolve the exact architecture-specific archive URL,
so an API rate limit cannot leave the in-app Start Update action without an
installable asset. Missing URLs also produce an explicit operator-facing error,
and the Unraid sentinel boundary now keeps empty array slots neutral through
both agent collection and server monitoring. The final cutoff also prevents
standalone Proxmox provider instances with reused short node names from sharing
one linked agent without exact endpoint or TLS-fingerprint proof.
The rc.13 corrective set bounds unchanged stopped-container detail inspection
to a 15-minute refresh ceiling while preserving live running and lifecycle
state, which removes one daemon call per historical container from each normal
30-second report. It also restores same-name standalone Proxmox host-agent
links when unique provider-observed interface addresses disambiguate the sites,
while reused addresses remain ambiguous and fail closed.
The post-rc.12 cutoff also checkpoints a crash-safe active-state recovery envelope after durable
lifecycle failure and prevents any Pulse host interface from satisfying an
external dead-man signal. The stable server cut is classified
`existing-mobile-build-compatible`. The changes since
`v6.4.0-rc.6` add the canonical `alert_fired`
mobile push type, but preserve the existing `view_alert` navigation action and
all route, request/response, pairing, and authorization contracts. Published
Pulse Mobile iOS build 12 and Android versionCode 9 already route
`action_type=view_alert`, so the server cut is classified
`existing-mobile-build-compatible`; no companion upload or public mobile-store
rollout is part of this stable release. Published candidate source revision
`763e95138b840bae795ad6ca5affe930cfd0ef80` contains that navigation behavior,
and Pulse Mobile revision `471d158e7bca7348a2cd8e7e36b8b44f343934bb`
synchronizes the generated compatibility inventory with no required runtime
navigation change.
Stable `v6.4.0` skips SignPath under the standing unavailable policy and
retains exact-SHA, checksum, detached-signature, immutable-manifest,
published-digest, and Unknown Publisher disclosure controls. Signing returns
only after the release owner explicitly confirms that production credentials
and certificate authorization are ready and a reviewed policy/code change
restores it.

The preceding `v6.4.0-rc.9` qualification used exact source SHA
`dac72894a2ccaa6af2458ff88f38344cd5ce1abd`. Release run `33130438386`
passed preparation, frontend qualification, Windows installer smoke, release
smoke, private staging, immutable multi-platform candidate assembly, macOS
signing and notarization, exact-candidate container and Helm smoke, public
Docker staging, Helm staging, release-asset validation, and installer smoke.
All three race-enabled backend shards also reported `PASS`, with the slowest
shard completing in 1,106 seconds, but the job was cancelled by its 20-minute
job ceiling during completion. That cancellation caused immutable readiness to
skip and the activation verdict to fail closed. GitHub release `378204006`
therefore remains an unpublished draft, its annotated tag and exact-version
artifacts remain immutable, convergence run `33131402971` made no customer
pointer changes, and stable/latest remains `v6.3.2`. At the
`v6.4.0-rc.10` source SHA, the backend job had a 40-minute ceiling while
retaining the per-invocation 30-minute Go timeout, so setup, bundle transfer,
planning, and cleanup overhead could no longer cancel a successfully completed
suite. `v6.4.0-rc.10` fixed forward from that infrastructure failure.

The preceding `v6.4.0-rc.10` qualification used exact source SHA
`827017e196ede706d27876d27637712b5b165dcc` and release run `33132798478`.
Its first attempt staged the immutable tag, draft, 217 exact-version assets,
container images, Helm chart, and private runtime, while every non-backend
release gate passed. The three-shard backend plan assigned all eight worker
CPUs to API processes (`4/2/2`) while also running the non-API package graph
with default Go concurrency. On a cold worker the prefix shard reached its
cumulative 30-minute test-binary watchdog after completing 2,910 of its 3,624
top-level tests; the two 15- and 16-test tails passed independently, so this
was bounded runner oversubscription rather than an individual hung test. The
unchanged immutable retry completed the full backend job in 11 minutes 52
seconds. Activation recovery run `33135968998` then committed GitHub release
`378221878` with 220 assets and an exact-lineage activation marker; canonical
convergence owner `33135994780` passed Docker RC aliases, Helm Pages, and the
private paid-runtime broker and released the global promotion lease. The
release is public as a prerelease, while stable/latest remains `v6.3.2`.

Future release qualification on `main` must not depend on a warm worker. On
the canonical 8-vCPU, three-shard PVE plan, the backend runner reserves two
single-CPU package workers initially for the non-API graph and gives the API
shards a volume-weighted `4/1/1` allocation. Each whole non-API package runs
with `-p 1` and `GOMAXPROCS=1`. The combined declared width is
therefore eight CPUs instead of eight API CPUs plus unbounded non-API package
concurrency. Each
API shard has a 45-minute cumulative watchdog, the non-API graph retains its
30-minute per-package watchdog, and the enclosing job has a 70-minute ceiling.
Stable `v6.4.2` rehearsal `33417470872` supplied the measured hosted-worker
evidence for that outer budget: all three race-enabled API shards passed in
1,911, 1,437, and 1,777 seconds, while the non-API graph continued passing
packages until the former 55-minute ceiling canceled it during the expanded
secure-runtime install-test package. The added headroom does not weaken or
extend either inner watchdog. Constrained
one-vCPU hosts run the API shard and whole packages serially rather than knowingly
oversubscribing the host. The deterministic CPU allocator and release guards
pin this partition and reject a job ceiling that could pre-empt the API
watchdog.

The first stable `v6.4.0` qualification attempt, release run `33220050114` at
exact source SHA `41428f46a3573802f3e89a51a40f92cf4434d0b6`, exposed the
other release worker class. Stable releases use a four-vCPU GitHub-hosted
runner, where auto mode selected two equal-count API shards of 1,829 and 1,828
tests. Shard 1 passed in 1,797 seconds, but shard 2 was still making forward
progress at `TestLimitedAPITokenCannotCreateBroaderToken` when its cumulative
2,700-second watchdog fired. Every other release gate passed, activation
failed closed, release `378812881` remained an unpublished draft, and
convergence run `33220806414` changed no customer pointers. This is measured
partition imbalance rather than a hung product test. Four-vCPU release workers
must therefore use the same three-way cost boundary as the PVE worker, with a
non-oversubscribed `1/1/1` API allocation plus one initial non-API package worker. The
existing 10-GiB admission floor still degrades the shard count on constrained
hosts instead of weakening the watchdog.

Beta.3 backend job `123003682684` at `d8402d1da91e` completed all three API
shards in 601, 833 and 1,007 seconds, but the non-API graph retained only one
worker until the enclosing 70-minute job was cancelled. The runner now releases
each completed API shard's actual width to queued whole packages. It never
exceeds the original vCPU budget; API roots, race/vet checks, 45-minute API and
30-minute per-package deadlines, and the 70-minute hosted ceiling are unchanged.
Source `go list` must complete before any runtime child starts. Existing package
weights only order the complete non-API inventory, longest first. Every package
gets a separate data directory, and any failed child fails the gate and cleans
up its siblings. Each task has its own process group: failure signals every
group before waiting, with bounded TERM-to-KILL escalation, rather than racing
a recursive process-tree snapshot against child creation.
The failed task's own group remains in that cleanup set even after its leader
exits, so a surviving descendant cannot disappear with the released PID.
Already completed children are joined by their retained PID, because Bash
`wait -n` can otherwise omit their saved exit status. A no-job race triggers
reconciliation of the same PIDs, never a task replay or an assumed pass.
`test_release_backend_queue.py`, discovered by script smoke,
executes the actual runner with controlled children at one, four and eight CPUs,
including partial discovery and both branch failures. The hosted artifact
retains source-listed package/API coverage and actual start/finish CPU leases;
missing terminal entries are not passes. This repairs a scheduling fault, not
a product defect diagnosis or qualification of the interrupted candidate.

The legacy FreeBSD/SysV removal controls select the native runner's Python
interpreter with `-I -S`, as the existing NAS controls do. A private site-hook
adverse control proves that ambient startup output cannot contaminate manager
readback. Five-second production observations and all refusal/retention rules
remain unchanged. Fixture failures retain fixed model roles/numeric bounded
command exits, observation counters and modelled state rather than only the
generic production refusal. The earlier stopped-FreeBSD fixture failure has no
retained per-operation result; isolation fixes a demonstrated fixture weakness,
not an established cause of that historical failure or native removal proof.

Activation-only recovery must distinguish the immutable binary packet from
governed release-note presentation sidecars. Release run `33223712880` passed
its immutable readiness join and retained draft release `378812881`, but its
first recovery rejected the generated comparison PNGs as assets outside the
candidate manifest. `verify-release` therefore permits only bounded,
non-empty `release-note-*-before.png` and `release-note-*-now.png` sidecars
with GitHub-provided SHA-256 metadata. Missing or changed candidate assets and
every other extra filename remain hard failures; recovery does not rebuild or
replace the qualified candidate.

Recovery run `33223074961` retargeted the unpublished draft and annotated tag
to corrected source SHA `148b9a0e329c488d1a4401060008543988c81113`, but its two
exact-version Docker publication legs validated release-line policy before the
independent draft-resume job had moved the tag. Both failed closed on the old
tag target without publishing or activating customer pointers. Exact-version
Docker staging may continue to overlap container qualification, backend tests,
and the other independent release gates, but it must depend on successful
draft creation or recovery so release-line validation always observes the
current immutable tag target.

Stable release run `33223712880` at exact source SHA
`58b07ef36cc815c2309ba43874ca5365f928ff77` subsequently passed every
immutable release gate on failed-job attempt 2, including the complete
race-enabled backend suite and release readiness. Activation remained
fail-closed because the first attempt's convergence owner had already ended
after the original backend failure. Activation-only recovery run `33227557895`
then exposed two independent draft-integrity conditions before publication:
the draft retained two unreferenced screenshot assets from a superseded visual
plan, and the manifest verifier treated all release-note screenshots as
unexpected even when the validated release body referenced them. The reusable
validation workflow had detected that mismatch but lost the Python exit status
through `tee`, so its job incorrectly reported success. Release validation and
activation recovery must preserve the verifier's pipeline status, require the
immutable candidate asset set plus exactly the non-empty, server-digested
release-note screenshots referenced by the validated body, and reject every
unreferenced asset. Recovery remains activation-only and may not rebuild or
replace the qualified candidate.

Activation recovery run `33227705135` published stable `v6.4.0` and bound
customer convergence to run `33227719830`. Docker aliases, Helm Pages, and the
paid-runtime broker converged, but the stable demo's large-estate restore left
the v6.4.0 process unresponsive and the public health endpoint unavailable.
The convergence owner was cancelled after the restore exceeded its bounded
health window; its global promotion lease released successfully. Dedicated
demo recovery run `33228777096` reproduced the failure with the exact installed
binary and unit, preserved the Relay process, restored the prior runtime
configuration, and compensated by stopping only `pulse.service`. A tagged
runtime may therefore enter the 50-node, 48-hour-seed public demo profile only
when it carries an explicit `mockLargeEstateStartupReady` marker earned by that
complete startup and browser proof. The eager-history and update-cohort source
markers remain necessary but are not sufficient. Runtimes without the explicit
proof marker use the governed 8-node, two-hour-seed legacy-bounded profile.
Both normal convergence and recovery force
`PULSE_MOCK_SEED_METRICS_STORE=false`: persistent mock-store backfill is an
isolated local-development opt-in, and carrying it into the public demo can
block startup while its existing metrics database is synchronously backfilled.
Failed stable-demo recovery must also retain bounded, redacted service evidence:
structured systemd state, bounded process metadata, and only startup- or
health-relevant recent journal lines. When the listener never opens, the
recovery sends `SIGQUIT` only to the already-failed Pulse PID before stopping
it, retaining a bounded Go goroutine dump instead of guessing which persisted
store is blocking synchronous startup. Diagnostics run after compensation-safe
recovery failure, carry a hard SSH timeout, and remain part of the existing
14-day recovery artifact rather than widening the recovery mutation boundary.
The retained stack for run `33229793872` proved that the failed large bootstrap
left more than 5,000 `IncidentStore.saveAsync` goroutines contending on one
persistence mutex while durable mock alert lifecycle events were replayed.
Stable-demo recovery therefore archives and clears only the fixed generated
demo operational-memory files (`ai_incidents.json` and `alerts/events.db` plus
SQLite sidecars), together with the fixed retired `alert-history` JSON recovery
sources that otherwise repopulate the cleared event log, before restart. A
failed bounded restart restores that archive;
success discards it. Customer configuration, active-alert recovery state,
metrics history, the binary, unit, and Relay remain outside this reset.
The authenticated browser proof waits on the visible connection-status role
and its accessible backend/stream detail, not on the `Connected` label itself:
the responsive header deliberately keeps that text visually collapsed until
hover even when the live stream is healthy.

The preceding `v6.4.0-rc.8` qualification attempt used exact source SHA
`bac7e5d9526d76a6b4e34738511b07609dda80ed`. Release run `33128595650`
passed preparation, frontend bundle, Windows installer smoke, release smoke,
private staging, immutable candidate assembly, and macOS signing and
notarization, then failed the frontend gate because stale severity coverage
treated the newly first-class `info` value as an unknown warning. Review also
found that the overview presentation sent truly unknown severity strings to
the informational palette instead of the contract's warning fallback. The run
was cancelled before a public tag or GitHub release was created. Exact fix
commit `fcf872fb5` gives `info` an explicit blue branch, fails unknown values
safe to warning, adds canonical and coverage proof, and carries the corrected
browser receipt. `v6.4.0-rc.9` fixes forward from that failed immutable
qualification without moving stable install pointers or stable semver aliases
from `v6.3.2`.

The preceding `v6.4.0-rc.7` publication attempt built and staged exact candidate
artifacts from source SHA `595c369d85796f86855b4cf8335b9bb371d28462`,
but the backend release gate failed before public activation. Its tag and
versioned artifacts remain immutable, and `v6.4.0-rc.9` supersedes the failed
candidate without moving stable install pointers or stable semver aliases from
`v6.3.2`.

The preceding `v6.4.0-rc.6` cut published from exact source SHA
`8fde82b8a24229fffb628732d10fc320be643099`. Its tag and versioned artifacts
remain immutable; later `v6.4.0` prereleases supersede it without moving stable install
pointers or stable semver aliases from `v6.3.2`.

The preceding `v6.4.0-rc.5` cut published from exact source SHA
`3b21d4c257a5e140af05af0973ce6cb1f1effc4d`. Its tag and versioned artifacts
remain immutable; later `v6.4.0` prereleases supersede it without moving stable
install pointers or stable semver aliases from `v6.3.2`.

The preceding `v6.4.0-rc.4` cut published from exact source SHA
`8fb7b3764183168f93140d83e2b18b4e953b6cd8`. Its tag and versioned artifacts
remain immutable; later `v6.4.0` prereleases supersede it without moving stable
install pointers or stable semver aliases from `v6.3.2`.

The preceding `v6.4.0-rc.3` cut published from exact source SHA
`cf0ca6f127540e9997c2eb97eeed32f27619d242`. Its tag and versioned artifacts
remain immutable; later `v6.4.0` prereleases supersede it without moving stable
install pointers or stable semver aliases from `v6.3.2`.

The preceding `v6.4.0-rc.2` publication attempt built and staged the exact
candidate artifacts but failed release convergence before public activation.
Its tag is immutable and the candidate is superseded by later `v6.4.0`
prereleases; stable
install pointers and stable semver aliases remained on `v6.3.2`.

The preceding prerelease `v6.4.0-rc.1` cut set the repo-root `VERSION`,
repo-root `docker-compose.yml` image default, `scripts/install-docker.sh`
fallback, and Helm chart release metadata to the same `6.4.0-rc.1` release
version. It opened the `v6.4.0` candidate line from `main` with
`rollback_version=v6.3.1` and did not move stable/latest install pointers or
stable semver aliases.

The active prerelease `v6.4.3-rc.1` cut sets the repo-root `VERSION`, repo-root
`docker-compose.yml` image default, `scripts/install-docker.sh` fallback, and
Helm chart release metadata to the same `6.4.3-rc.1` release version. It follows
stable `v6.4.1` and opens the published `v6.4.3` candidate line. It opens that
line from `main` after the `v6.4.2` tag was staged on 2026-08-31 but never
activated publicly: the private Pro build failed its
compiler memory gate and the release commit verdict failed, so the latest
published stable remains `v6.4.1`. This prerelease keeps
`rollback_version=v6.4.1`, publishes a versioned public GitHub prerelease plus
versioned Docker and Helm artifacts, and does not move stable/latest install
pointers or stable semver aliases. The candidate carries the complete unpublished
`v6.4.2` change set plus the corrections landed after that tag, including the
stale PBS Backup Running state (#1815), the Windows Unified Agent auto-update
404 (#1820), and shared-token same-hostname agent identity collapse (#1753). No
governed mobile-facing path changed from `v6.4.1`, so the release decision is
`no-mobile-impact`; published Pulse Mobile builds remain compatible and no
companion upload or public mobile-store rollout is part of this candidate. The
prerelease Windows path retains exact-SHA, checksum, and detached-signature
verification without Authenticode. Stable `v6.4.3` also skips SignPath under the
standing unavailable policy from `v6.3.2` onward, with public Unknown Publisher
disclosure and the existing signed integrity controls.

The tagged but unpublished `v6.4.2` cut set the repo-root `VERSION`, repo-root
`docker-compose.yml` image default, `scripts/install-docker.sh` fallback, and
Helm chart release metadata to the same `6.4.2` release version. This patch
release uses the stable hotfix path with `rollback_version=v6.4.1`,
`hotfix_exception=true`, a release-owner reason, and no fabricated same-version
RC tag. The governed branch is `main`. The active customer harm is two stable
authorization failures: authenticated non-administrator organization members
can reach infrastructure action control, and SSO-only deployments can treat
every authenticated IdP user as an instance administrator without an explicit
grant. The exact pushed `main` SHA must pass the integrated candidate checks
before publication. No governed mobile-facing path changed from `v6.4.1`, so
the release decision is `no-mobile-impact`. The standing
SignPath-unavailable policy from `v6.3.2` onward still applies, with public
Unknown Publisher disclosure and the existing signed integrity controls.

The preceding stable `v6.4.1` cut sets the repo-root `VERSION`, repo-root
`docker-compose.yml` image default, `scripts/install-docker.sh` fallback, and
Helm chart release metadata to the same `6.4.1` release version. This patch
release uses the stable hotfix path with `rollback_version=v6.4.0`,
`hotfix_exception=true`, a release-owner reason, and no fabricated same-version
RC tag. The active customer harm is the published `v6.4.0` server image's
non-executable embedded Unified Agent, which breaks Helm agent workloads and
direct agent entrypoints. The exact pushed `main` SHA must pass the integrated
candidate checks before publication, including the new pre-publication image
mode proof. No governed mobile-facing path changed from `v6.4.0`, so the
release decision is `no-mobile-impact`. The standing SignPath-unavailable
policy from `v6.3.2` onward still applies, with Public Unknown Publisher
disclosure and the existing signed integrity controls.

The preceding stable `v6.3.2` cut set the repo-root `VERSION`, repo-root
`docker-compose.yml` image default, `scripts/install-docker.sh` fallback, and
Helm chart release metadata to the same `6.3.2` release version. This patch
used the stable hotfix path with `rollback_version=v6.3.1`,
`hotfix_exception=true`, a release-owner reason, and no fabricated same-version
RC tag. The emergency reason was metrics-history memory growth that could wedge
a memory-limited Pulse runtime plus offline-policy alert noise on stable. The
exact pushed `release/v6.3.2` SHA passed the integrated candidate checks before
publication. No governed mobile-facing path changed from `v6.3.1`, so the
release decision was `no-mobile-impact`. Release run `32896554952` failed
closed during SignPath request submission; the release owner then established
the standing SignPath-unavailable policy from `v6.3.2` onward. Public Unknown
Publisher disclosure plus checksum, detached-signature, immutable-manifest and
published-digest controls remain mandatory.

The preceding stable `v6.3.1` cut set the repo-root `VERSION`, repo-root
`docker-compose.yml` image default, `scripts/install-docker.sh` fallback, and
Helm chart release metadata to the same `6.3.1` release version. This patch
release uses the stable hotfix path with `rollback_version=v6.3.0`,
`hotfix_exception=true`, a release-owner reason, and no fabricated same-version
RC tag. The emergency reason is active customer harm across notification
delivery recovery, Docker command continuity, local subscription setup, and
Synology Docker host load. The exact pushed `main` SHA must pass the
no-publication dry run and integrated candidate checks before the same SHA is
dispatched through the single-build publication workflow. No governed
mobile-facing path changed from `v6.3.0`, so the release decision is
`no-mobile-impact` and no companion build or store rollout is required.
Windows Authenticode was mandatory for `v6.3.1` unless the release owner
recorded a new explicit version-bound unsigned-Windows exception; the prior
`v6.3.0` decision could not be reused for this patch. On 2026-08-23 the release
owner recorded that separate `v6.3.1` exception after exact-SHA rehearsal
`32634435531` reached SignPath and proved the production certificate remained
`CSR PENDING`, leaving the `release-signing` policy invalid. This changes only
the Authenticode requirement: public Unknown Publisher disclosure and the
exact-SHA, checksum, detached-signature, immutable-manifest, and
published-digest controls remain mandatory.
Exact-SHA dry run `32637439888` and release run `32639641733` subsequently
passed on `2f3d2249973293da3ae6783592c68ebd0f5d1280`. Convergence run
`32640756239` initially failed without acquiring the promotion lease because
GitHub's public asset edge returned HTTP 404 for the already-uploaded activation
marker after the source run completed. Attempt 2 adopted that immutable marker
and passed Docker aliases, Helm Pages, paid-runtime broker promotion, stable
demo update and browser proof, the definitive convergence verdict, and lease
release. The waiter now treats a successful source run with an API-visible
uploaded marker as bounded propagation rather than an absent commit, while a
failed source run, a successful run with no uploaded marker, or a readable
marker with the wrong immutable identity still fails closed.

The preceding stable `v6.3.0` cut set the repo-root `VERSION`,
repo-root `docker-compose.yml` image default, `scripts/install-docker.sh`
fallback, and Helm chart release metadata to the same `6.3.0` release version.
This stable minor release uses `promoted_from_tag=v6.3.0-rc.6`,
`rollback_version=v6.2.1`, and the explicit version-bound decision recorded on
2026-08-22 to accept the shortened soak and bounded post-RC cutoff after the
canonical production telemetry review. The workflow input
`hotfix_exception=true` transports that approved waiver through the shared
promotion resolver; it does not reclassify v6.3.0 as a patch hotfix. The exact
stable `main` SHA must pass the no-publication dry run before the same SHA is
dispatched through the single-build publish workflow. The release moves
stable/latest install pointers and stable semver aliases only after the exact
public and private candidate paths pass. This release establishes the new
minor-release packet with durable scoped Patrol
objectives, validated read-only observers, verified work receipts, agent action
preflight with stable refusal codes, large-estate response improvements, and
monitoring correctness fixes. The advanced branch also carries the decision-first
Patrol inbox, first-class Actions workspace, canonical platform-admission
projection, and bounded concurrent unified-resource hydration. Subscription-backed
Patrol turns bound command cleanup after an idle deadline so descendant-held
output pipes cannot extend the caller-owned stall budget. This candidate also
adds canonical estate summaries and search, a real-delivery activity log,
least-privilege agent installation, and bounded Docker-in-LXC discovery while
preserving unreadable settings and AI state. The stable server cut is
classified `existing-mobile-build-compatible`. The changes since
`v6.3.0-rc.6` do not require a Pulse Mobile client change and preserve the
existing mobile, Relay, onboarding, and mobile-facing API contracts, so no
companion upload or public mobile-store rollout is part of this stable release.
For `v6.3.0-rc.5`, credential-free public and private payload compilation ran
on dedicated PVE workers with persistent caches. Platform archive validation,
exact-candidate container and Helm smoke, backend shards, frontend checks,
mobile qualification, and paid-runtime checks overlap where their credential
and mutation boundaries permit it. Publication consumes the immutable payloads
and manifests from that exact source run; it must not rebuild release binaries
after qualification. Post-publication Helm and paid-runtime convergence likewise
consume source-run artifacts and retain exact-SHA, installer, signature,
public/private artifact, and definitive convergence proof.
For `v6.3.0-rc.6`, the release path retains credential-free PVE compilation
while requiring the measured memory floor for API race shards after a
bounded admission wait. Production chart and resource-query services move
their complete handler, cache, tenant-store, and high-scale query suites out of
the residual root package so the Go scheduler can overlap real domains rather
than test-only shells. Public server and provider control-plane image
publication uses independent matrix jobs that each revalidate the exact
checkout and candidate manifest. Private packaging transfers only the products
consumed by Pro assembly, and paid-runtime Docker and direct-binary mismatch
proofs execute concurrently without weakening either proof. All immutable
candidate, signing, installer, public/private integrity, activation, and final
convergence joins remain mandatory.
The v6.3.0 stable cutoff at
`53ba9786c5522a6839f9cbd3d01c02402556f9eb` adds fail-closed release dry-run
diagnostics, native-agent fixture portability, measured backend shard
admission, Patrol provider-unavailable recovery, per-resource alert override
correctness, and cross-estate host identity preservation on top of the
published `v6.3.0-rc.6` lineage. The 2026-08-22 release-owner record binds the
shortened-soak and post-RC risk acceptance to aggregate production telemetry:
18 active `rc.6` installs across binary and Docker, 56 recorded update
successes and zero update failures, no rollback or version-departure signal,
and no follow-up notification-failure or governed-action-failure increase; the
preceding `rc.5` cohort likewise showed no rollback and one forward transition
to `rc.6`. The record states the modest sample and young `rc.6` follow-up
window explicitly rather than presenting them as 72-hour soak evidence.
The release owner separately approved a v6.3.0-only unsigned-Windows
exception because Authenticode signing is not yet available. This independent
decision does not broaden the soak waiver. The Windows packet must disclose
the Unknown Publisher warning and retain exact-SHA, checksum,
detached-signature, immutable-manifest, and published-digest verification.
Release run `32493044910` exposed the memory-driven one-shard backend fallback
before publication: all 3,736 top-level API tests were encoded into one
`-test.run` argument and Linux rejected the invocation with `Argument list too
long` before any API test executed. The canonical planner now bounds each
deterministic contiguous batch by encoded regex bytes as well as test count.
That failed run and its inert private staging child were cancelled; no public
tag or GitHub release was created, and the corrected candidate must run from a
new exact source SHA.
Release run `32497250921` then proved that naïve byte-bounded alternation was
not semantically sufficient: its third fresh test-binary process reached
`TestEstablishSession` without the package-global session store historically
initialized earlier in the ordered suite. Prefix compression reduces the exact
3,736-test expression from 182,429 bytes to 110,384 bytes, so the release
planner can keep the measured fast prefix in one process at the 120,000-byte
ceiling instead of fragmenting it into naïve alternation batches. The two session-establishment tests
now initialize their own persistent session store, removing the boundary-order
dependency instead of relying on a larger process. The planner still records
the complete test-name digest, proves each compressed expression is an exact
ordered partition, and rejects any configured ceiling above 120,000 bytes.
That failed run and its private child were cancelled before publication; no
public tag or release was created.
The publish body keeps its `Highlights` section within the governed three-item
limit while preserving the packet's operator-facing summary of read-only
observer coverage, estate-first platform search and facets, and real delivery-
attempt visibility. The detailed packet must also retain the bounded Docker-in-
LXC and supported least-privilege Unified Agent statements instead of dropping
them during publish-body condensation.
The preceding prerelease Windows path retained exact-SHA, checksum, and
detached-signature verification without Authenticode. Stable `v6.3.0` uses the
separately recorded version-bound unsigned-Windows exception: the public notes
must state that its Windows binaries are not Authenticode-signed and may
display an Unknown Publisher warning. The immutable-candidate, checksum,
detached-signature, manifest, and published-digest controls remain mandatory.

The preceding `v6.3.0-rc.1` publication attempt was quarantined before the
GitHub release commit point when its exact private Pro staging run was
cancelled. No GitHub release or remote git tag remains. Because `main` advanced
materially after that attempt, the next dispatch uses `v6.3.0-rc.2` rather than
retargeting the earlier version to a different exact SHA.

The preceding `v6.2.2-rc.2` candidate used the same support-prerelease path and
rollback target. It added host-local Docker/Podman registry credentials for
private-image update checks and smartmontools 7.5 `power_mode` object decoding
for guarded rotational-disk probes while retaining the first-candidate packet.

The preceding `v6.2.2-rc.1` candidate used the same support-prerelease path and
rollback target. It established the cumulative security, monitoring-scale,
resource-policy, agent, Relay, alerting, update, and release-qualification
packet and recorded the then-relevant existing-mobile-build compatibility
decision for Pulse Mobile 1.0.0 iOS build 12 and Android versionCode 9.

The preceding stable `v6.2.1` cut sets the repo-root `VERSION`, repo-root
`docker-compose.yml` image default, `scripts/install-docker.sh` fallback, and
Helm chart release metadata to the same `6.2.1` release version. This emergency
patch uses the integrated exact-SHA candidate and definitive release verdict
because the release range repairs active customer
harm in agent download preflight, Agent Doctor credential recovery, strict
subscription-provider tool schemas, and fresh Pro activation discovery. The
same cut includes the frontend-primitives-owned update verdict age from #1601,
so a cached "Up to date" result identifies when its backing check ran. The
installer/updater risk boundary requires the explicit patch hotfix reason even
though the workflow performs the normal immutable-candidate checks before its
publication boundary. Windows executables must be Authenticode-signed through
SignPath by default. For `v6.2.1`, failed release run `31343128024` proved that
the external `Release certificate 2026` CSR remained pending, and the release
owner approved a version-bound unsigned-Windows exception. The Windows packet
must disclose that it is not Authenticode-signed and may display an Unknown
Publisher warning while retaining exact-SHA, checksum, detached-signature,
manifest, and published-digest verification. Stable `v6.2.2` and later restore
mandatory Authenticode unless another explicit version-bound decision is
recorded. The mobile decision is `no-mobile-impact` because the patch does not
change the checked-in mobile API, Relay, pairing, approval, push,
authentication, or onboarding contracts.
This patch release uses the stable hotfix path with
`rollback_version=v6.2.0`, `hotfix_exception=true`, a release-owner reason, and
no fabricated same-version RC tag.
The stable server cut is classified `existing-mobile-build-compatible`. The
synchronized Pulse Mobile 1.0.0 iOS
build 12 and Android versionCode 9 candidates, both using runtime version 2,
remain distributed to the existing beta cohort through TestFlight and Play
open testing. The v6.2.0 changes preserve the checked-in mobile API, Relay,
pairing, approval, push, authentication, and onboarding contracts; no
additional companion upload or public store rollout is part of the stable
server cut. Exact-SHA dry run `31306697834` failed closed before candidate
assembly because the SignPath `Release certificate 2026` CSR remained pending.
The release owner then separately approved a v6.2.0-only unsigned-Windows
exception. The Windows packet must disclose the Unknown Publisher warning and
retain exact-SHA, checksum, detached-signature, manifest, and published-digest
verification; this decision is not inherited by later releases.
The separately authorized `v6.2.1` exception is recorded in
`docs/release-control/v6/internal/records/v6.2.1-unsigned-windows-owner-approval-2026-08-10.md`.
The first RC11 publication attempt, run `31274524321`, passed every immutable
release gate and briefly crossed the draft boundary, then failed before the
irreversible activation marker because the checkout-free activation job relied
on local git repository discovery. The error trap returned the release to draft
quarantine and the orphaned convergence run was cancelled. The metadata-only
correction targets the marker upload repository explicitly, adds a qualified
activation-only recovery path that reuses the already validated RC11 packet,
and accepts GitHub's retained historical `published_at` value only while the
release's current state remains `draft=true`; RC11 keeps the same version
identity and code-backed validation-risk head.
The preceding `v6.2.0-rc.10` attempt used the same support-prerelease path with
`rollback_version=v6.1.2`, but it is an abandoned partial candidate rather than
the current public-testing identity. Run `31267947317` staged its annotated tag,
unpublished draft and exact-version release assets, public Docker images, public
OCI Helm chart, and private Pro runtime from
`76e07be290892ed8453bbed942855c1e7f673232` before install smoke failed. Because
those immutable-looking versioned artifacts escaped the draft boundary, RC10
must not be retargeted to another source revision; RC11 provides the clean
successor identity while the RC10 evidence remains available for audit.
The preceding `v6.2.0-rc.9` candidate used the same support-prerelease path
with `rollback_version=v6.1.2` and pinned the same four install surfaces to
`6.2.0-rc.9`. It is superseded by this cut and no longer governs the install
pins; its packet stays in `docs/releases/` as the historical candidate record
for the `v6.2.0` line.
The preceding `v6.2.0-rc.8` candidate used the same support-prerelease path
with `rollback_version=v6.1.2` and pinned the same four install surfaces to
`6.2.0-rc.8`. It is superseded by this cut and no longer governs the install
pins; its packet stays in `docs/releases/` as the historical candidate record
for the `v6.2.0` line.
The preceding `v6.2.0-rc.7` candidate used the same support-prerelease path
with `rollback_version=v6.1.2` and pinned the same four install surfaces to
`6.2.0-rc.7`. It is superseded by this cut and no longer governs the install
pins; its packet stays in `docs/releases/` as the historical candidate record
for the `v6.2.0` line.
The preceding `v6.2.0-rc.6` candidate used the same support-prerelease path
with `rollback_version=v6.1.2` and pinned the same four install surfaces to
`6.2.0-rc.6`. It is superseded by this cut and no longer governs the install
pins; its packet stays in `docs/releases/` as the historical candidate record
for the `v6.2.0` line.
The preceding `v6.2.0-rc.5` candidate used the same support-prerelease path
with `rollback_version=v6.1.2` and pinned the same four install surfaces to
`6.2.0-rc.5`. It is superseded by this cut and no longer governs the install
pins; its packet stays in `docs/releases/` as the historical candidate record
for the `v6.2.0` line.
The preceding `v6.2.0-rc.4` candidate used the same support-prerelease path
with `rollback_version=v6.1.2` and pinned the same four install surfaces to
`6.2.0-rc.4`. It is superseded by this cut and no longer governs the install
pins; its packet stays in `docs/releases/` as the historical candidate record
for the `v6.2.0` line.
The preceding `v6.2.0-rc.3` candidate used the same support-prerelease path
with `rollback_version=v6.1.2` and pinned the same four install surfaces to
`6.2.0-rc.3`. It is superseded by this cut and no longer governs the install
pins; its packet stays in `docs/releases/` as the historical candidate record
for the `v6.2.0` line.
The preceding `v6.2.0-rc.2` candidate used the same support-prerelease path
with `rollback_version=v6.1.2` and pinned the same four install surfaces to
`6.2.0-rc.2`. It is superseded by this cut and no longer governs the install
pins; its packet stays in `docs/releases/` as the historical candidate record
for the `v6.2.0` line.
The preceding `v6.2.0-rc.1` candidate used the same support-prerelease path
with `rollback_version=v6.1.2` and pinned the same four install surfaces to
`6.2.0-rc.1`. It is superseded by this cut and no longer governs the install
pins; its packet stays in `docs/releases/` as the historical candidate record
for the `v6.2.0` line.
Authenticode signing through SignPath is the canonical Windows signing backend
for the `v6.2.0` line. After exact-SHA dry run `31306697834` failed closed on
the pending SignPath release-certificate CSR, the release owner approved a
`v6.2.0`-only unsigned-Windows exception. It preserves the exact-SHA candidate,
checksum, detached-signature, manifest, published-digest, owner-reason, and
public Unknown Publisher disclosure controls. Stable `v6.2.1` and later
restore mandatory Authenticode unless policy records another explicit,
version-bound decision.

The active stable `v6.1.2` cut sets the repo-root `VERSION`, repo-root
`docker-compose.yml` image default, `scripts/install-docker.sh` fallback, and
Helm chart release metadata to the same `6.1.2` release version. This patch
release uses the stable hotfix path with `rollback_version=v6.1.1`,
`hotfix_exception=true`, a release-owner reason, and no fabricated
same-version RC tag. It consolidates the post-`v6.1.1` Proxmox, TrueNAS,
metrics, availability, agent lifecycle, operator-state, and security fixes.
The exact stable `main` SHA must pass the integrated release checks and
immutable-candidate build before the single-build workflow crosses its public
mutation boundary. The same workflow must finish Docker, Helm, stable demo,
install-smoke, public-health, floating-tag, paid-runtime, and
definitive-verdict lanes before the cut is complete. No mobile-facing path
changed from `v6.1.1`, so the release decision is `no-mobile-impact` and no
companion build or public mobile-store rollout is required. Stable `v6.1.2`
uses an owner-approved, version-bound unsigned-Windows exception while the
SignPath company-verification application is still processing. Windows users
must receive an Unknown Publisher disclosure, and the release candidate must
retain exact-SHA, checksum, detached-signature, manifest, and published-digest
verification. Stable `v6.1.3` and later restore mandatory Windows Authenticode
unless policy records another explicit version-bound decision.

The preceding stable `v6.1.1` cut used the stable hotfix path with
`rollback_version=v6.1.0` and an owner-approved, version-bound unsigned Windows
exception. Pulse Mobile `1.0.0` iOS build `11` and Android versionCode `9`
remained the compatible candidate builds without a companion upload or public
store rollout.

The preceding stable `v6.1.0` cut used
`promoted_from_tag=v6.1.0-rc.4`, `rollback_version=v6.0.5`, and the
one-version release-owner cutoff exception
recorded on 2026-07-22. The workflow input `hotfix_exception=true` carries that
approved soak bypass through the existing promotion resolver; it does not
reclassify the release as a patch hotfix. The exact stable `main` SHA must pass
the no-publication dry run before the same SHA is dispatched through the
single-build publish workflow. The release publishes versioned GitHub, Docker,
and Helm artifacts and advances the stable/latest install pointers and stable
semver aliases. It promotes
the expanded Pulse Intelligence action and verification lifecycle, the
operator-facing Actions inbox, monitor-first product workflows, governed host
and storage operations, native-agent update safety, Windows logged-readiness
and recovery proof, OIDC callback recovery, and fail-closed security hardening
behind RC validation before the next stable minor release. The second candidate
extends that cumulative scope with model-led Patrol qualification,
subscription-backed Claude transport, typed Docker update and restart recovery,
a governed commercial lifecycle, and additional fail-closed authentication and
installer hardening. The third candidate
carries release-candidate feedback fixes: host agent install tokens mint the
command-execution scope the operator asks for with first-use command-channel
binding, ZFS pool membership resolves nvme-eui and namespace-suffixed member
references, TrueNAS storage reads the served API shapes, Patrol findings can
notify through alert channels, and in-app updates select releases by highest
version.
The fourth candidate adds the canonical Operational Trust attention and action
loop, availability and protection posture across unified resources, more
reliable alert state transitions, report-only Unified Agent observer
destinations with destination-scoped transport policy, and release-candidate
feedback fixes across Assistant, storage, Docker, responsive tables, and
session continuity.
The stable cutoff includes the fifth-candidate work that sharpens
infrastructure identity and fleet truth, moves
Agent Doctor into a routed, filterable diagnostic workflow with copyable
reports and platform-correct host-local cleanup handoff, adds SAS and SCSI SMART
coverage, restores actionable agent-update controls, fixes Patrol finding and
proposal provenance, improves metrics and audit-store concurrency, and prepares
the stable Windows SignPath signing path. For `v6.1.0`, the release owner
explicitly waived Authenticode after the first stable rehearsal exposed
unavailable external SignPath configuration. The unsigned Windows binaries
remain exact-SHA and manifest-bound with checksum, detached `.sig`/`.sshsig`,
and published-digest verification, and the release notes disclose the Unknown
Publisher state. That `v6.1.0` decision does not itself authorize another
version.
The `v6.1.0` stable server cut was classified
`existing-mobile-build-compatible`. Pulse
Mobile `1.0.0` iOS build `11` and Android versionCode `9` remain the existing
candidate builds; the canonical core/mobile contract proves that `v6.1.0`
serves their route, scope, payload, pairing, and push requirements, including
the relay-mobile Patrol attention scopes corrected after rc.4. No companion
build upload or public mobile-store rollout is part of this server release.
The same release boundary provides one canonical in-app release-note
experience. Update checks preview curated Highlights, while the authenticated
running-version endpoint supplies the same published body to the post-update
modal. That modal leads with Breaking changes (when present), curated
Highlights, and optional release screenshot comparisons, keeps short Known
issues, compact change lists, and brief Upgrade notes inline, and collapses
long Known issues, large multi-section change lists, and multi-item Upgrade
notes into scannable expandable rows with item counts. Historical
Added/Improved/Fixed categories remain readable. PR visual evidence can be
selected autonomously and copied into versioned release assets, with fresh
captures available for missing or stale views. Source/development builds and
metadata-only releases stay quiet. The compact notice records the running
release immediately and opens the shared scrollable dialog only on request.
The initial GA promotion
metadata remains
`promoted_from_tag=v6.0.0-rc.7`, `rollback_version=v5.1.35`,
`ga_date=2026-07-04`, and `v5_eos_date=2026-10-02` for the first stable
`6.0.0` cut.

The shell-installer boundary carries root-agent service hardening for Linux
installs. Installer-rendered agent units must keep the health/metrics listener
loopback by default, allow explicit disablement or network-scrape opt-in
through `--health-addr` / `PULSE_HEALTH_ADDR`, and preserve conservative
systemd sandboxing alongside the root full-telemetry service model instead of
silently reopening an all-interface root HTTP listener.

Generated TrueNAS CORE rc.d services must use `/usr/sbin/daemon -r` with a
supervisor pidfile (`-P`) separate from the child pidfile (`-p`) and must stop
older child-pidfile installs by killing the daemon supervisor before the child
so installer upgrades do not leave the old agent process running.

This subsystem now makes deployment planning, updater orchestration, and the
non-shell installer/update scripts explicit inside the current self-hosted
release-confidence lane instead of leaving them as implied behavior around the
core runtime.

The canonical v6 upgrade guide now follows the free-first self-hosted GA
posture for install and support guidance: it describes activation, recovery,
and BYOK/local AI setup, while explicitly keeping general in-app trials,
trial-return callbacks, and hosted AI quickstart acquisition out of the
ordinary upgrade path.
That same upgrade guidance and the current shipped release notes must describe
v5-to-v6 agent upgrades through the current Infrastructure install surface:
`Settings → Infrastructure → Install on a host` is the supported path for both
first installs and in-place agent upgrades, and v6 may only show agent
version/status details after the upgraded agent authenticates and sends a fresh
report rather than from an offline inventory of pre-upgrade v5 services.

That same release-confidence lane now also owns the shipped Helm chart path,
so release automation, packaged chart metadata, and chart-runtime smoke no
longer depend on unowned `deploy/helm/pulse/` files while the governed
release workflows package and publish those artifacts.

That same lane also owns version-pinned Docker bootstrap defaults. The repo
root `docker-compose.yml` sample and `scripts/install-docker.sh` must default
to the governed `VERSION` cut instead of floating `:latest`, so self-hosted
operators only move to a newer image when they choose a newer explicit tag or
override `PULSE_IMAGE`.
For every RC or stable release cut, those Docker defaults must move with the
same governed `VERSION` change and the installer proof in
`scripts/installtests/install_docker_sh_test.go` and
`scripts/installtests/build_release_assets_test.go` must assert the repo-root
compose image default, standalone installer fallback constant, and packaged
Helm metadata. A draft release workflow failure caused by stale image or chart
pins is a release-packet blocker until the defaults, tests, and evidence
record are refreshed from the new branch head.
For the active stable `v6.1.2` cut, the repo-root compose default and
`scripts/install-docker.sh` fallback must both pin `6.1.2` whenever the
governed `VERSION` is that stable cut. The stable promotion guard remains in
force and rejects leftover `-rc.` defaults.
For the active prerelease `v6.4.3-rc.1` cut, the repo-root compose default and
`scripts/install-docker.sh` fallback must both pin `6.4.3-rc.1` until the next
governed stable cut moves them forward. The tagged but unpublished `v6.4.2`
cut pinned `6.4.2` until this candidate moved them forward. The stable promotion guard remains in
force and rejects leftover `-rc.` defaults. Each new release moves
these two pins together with the repo-root `VERSION` and the Helm chart metadata
in the same commit; a cut that leaves any of the four on a superseded value is a
release-packet blocker.
For the preceding stable `v6.4.1` cut, the repo-root compose default and
`scripts/install-docker.sh` fallback both pinned `6.4.1`.
For the preceding stable `v6.4.0` cut, the repo-root compose default and
`scripts/install-docker.sh` fallback both pinned `6.4.0`.
For the preceding stable `v6.3.2` cut, the repo-root compose default and
`scripts/install-docker.sh` fallback both pinned `6.3.2`.
For the preceding stable `v6.3.1` cut, the repo-root compose default and
`scripts/install-docker.sh` fallback both pinned `6.3.1`.
For the preceding stable `v6.3.0` cut, the repo-root compose default and
`scripts/install-docker.sh` fallback both pinned `6.3.0`.
For the preceding stable `v6.2.1` cut, the repo-root compose default and
`scripts/install-docker.sh` fallback must both pin `6.2.1`. The stable
promotion guard remains in force and rejects leftover `-rc.` defaults. Each
new release moves these two pins together with the repo-root `VERSION` and the
Helm chart metadata in the same commit; a cut that leaves any of the four on a
superseded value is a release-packet blocker.
The RC11 packet records `2018aa8a9a965d693982e260f525f6cc4f49aa41` as
the code-backed validation-risk head. That head covers 68 commits and 241 files
since RC9 across request-origin and SSH trust, settings RBAC and responsive
layout, WebSocket recovery and resource deltas, agent and PBS lifecycle,
commercial-surface rollback, Proxmox availability fallback, release-control
hardening, and customer artifact promotion. The monitoring-contract correction
and metadata-only release-preparation commits may be the workflow dispatch head
because they do not change that code-backed release-risk range.

`internal/updates/` is the live deployment and upgrade planner. It owns
deployment-type detection, update-plan generation, adapter selection, server
update sequencing, and rollback-aware update state for supported Pulse
deployments.
That same boundary also owns the canonical running-version contract for
release binaries: `internal/updates/version.go` must prefer the build-injected
version string provided by the runtime entrypoint over git or working-tree
fallbacks, so shipped release builds report the exact promoted version even
when the install path has no `.git` metadata or a stale `VERSION` file nearby.
Runtime bootstrap must seed that build version before the server starts rather
than leaving version detection to deployment-local filesystem guesses.
That same version boundary now also owns the working-line development base:
the checked-in `VERSION` file is the canonical intended semver base for
current v6 development, and source/dev runtime detection must append git build
metadata to that base instead of inheriting accidental prerelease tag lineage
from `git describe`. Non-published prerelease bases such as `6.0.0-dev`
therefore remain prerelease for branch policy, release-control blocked
records, and future release promotion planning, but they must not be treated
as shipped RC lineage or as published release-asset versions.
That same version boundary now also owns the canonical usage-data release
identity. `internal/updates/version.go` must classify raw runtime version
strings into normalized release identity fields for browser preview payloads
and operator telemetry reporting, so unpublished `git describe` / manual / dev
builds cannot pollute published stable or RC adoption reads just because they
share a semver-looking prefix.
Runtime version responses consume that same identity. Build metadata such as
`6.4.1+test.1913.bd37ae18`, development bases, and sentinel versions are source
builds even when their version was injected by release build tooling. Their
exact version remains visible, but they expose no published release channel
and do not enter the release-update flow. The existing `BUILD_FROM_SOURCE`
marker retains the same source-only update restriction. Published stable and
preview builds retain their normal channel and update behavior.
The development flag in that identity is defined by the `0.0.0` sentinel, not
by prerelease spelling. `normalizeVersionString` assigns `0.0.0-<sanitized>` to
every build string it cannot parse as a release version, so any version whose
major, minor, and patch are all zero must report `version_channel` `dev` and
`version_is_development` true, and must never simultaneously report as a
published release — including a sentinel that happens to spell a preview stage,
such as `0.0.0-rc.1`. Matching only the prerelease texts `dev` and `dev.*` left
`0.0.0-test-version`, `0.0.0-dev-pro`, and `0.0.0-qual-*` reporting as ordinary
prereleases with the development flag clear, so a receiver-side read that
filtered on that flag alone kept counting them as real installations.
That release-build metadata path is now explicit too: `scripts/release_ldflags.sh`
is the canonical owner for server and agent build ldflags, and release artifact
assembly must route through it instead of hand-writing overlapping `main.Version`,
`internal/updates.BuildVersion`, `internal/dockeragent.Version`, or license-key
injection fragments across `scripts/build-release.sh`, `Dockerfile`, and the
demo-deploy workflow. Shipped binaries, installable container images, and
governed deployment-build workflows must all carry the same build metadata
contract rather than depending on whichever local ldflags string happened to be
updated last.
That same governed release lineage now also owns artifact attestation and
secret-safe container builds. Release workflows must publish max-level image
provenance plus SBOM attestations, push keyless GitHub/Sigstore attestations
for the published server and provider control-plane images, and attest the
generated release packet assets from the `release/` directory. The exact-SHA
candidate compiler must validate and embed the governed license and update
public keys once, record the resulting runtime and control-plane binaries in
the immutable candidate manifest, and send only those verified bytes to image
qualification and publication. `publish-docker.yml` must not receive release
signing material or license-key build inputs and must not recompile either
binary.
Source-built release-grade Docker targets remain a fail-closed diagnostic and
development boundary. When those targets are used, they must pass the license
public key through a BuildKit secret mount rather than a Docker build argument,
pair it with the non-secret `PULSE_LICENSE_PUBLIC_KEY_SHA256` cache key, and
verify the fingerprint before embedding the key. The matching installability
proof lives in `scripts/installtests/build_release_assets_test.go` and
`scripts/release_control/release_promotion_policy_test.py`.
The standalone hosted control-plane image is part of the same release-license
boundary. `deploy/provider-msp/Dockerfile.control-plane` must build
`cmd/pulse-control-plane` with `-tags release`, canonical
`scripts/release_ldflags.sh server` metadata, and the embedded governed license
public key. Its source-built target must retain the BuildKit secret and
`PULSE_LICENSE_PUBLIC_KEY_SHA256` fingerprint gate, while its published
prebuilt target must consume the manifest-bound control-plane binaries from
the exact candidate. Provider-hosted MSP uses
that control-plane image for signed MSP-license enforcement, so it must not be
possible to publish a provider MSP control-plane image that accepts
`PULSE_LICENSE_DEV_MODE` or `PULSE_LICENSE_PUBLIC_KEY` runtime overrides.
`.github/workflows/publish-docker.yml` must publish and attest
`rcourtman/pulse-control-plane` and
`ghcr.io/<owner>/pulse-control-plane` from that Dockerfile, with the same
version tags and prerelease/latest tag policy as the main Pulse runtime image.
The reusable Docker publisher must accept the exact container artifact name
and source SHA from its owning release run, verify both against the exact
checkout and candidate manifest, and expose no standalone dispatch that could
silently rebuild different bytes for an existing release tag. Before draft-tag
creation it may validate an anticipated tag only through that exact SHA; if the
tag already exists, its peeled commit must match the anticipated SHA.
Each publisher and verifier job first switches to a new, empty Docker client
directory under the runner temp directory, before QEMU, Buildx, registry login,
build or attestation. The public QEMU and Buildx images are then pulled without
inheriting a hosted runner's Docker Hub login, and the project logins write only
to that directory. An existing directory fails the step; a registry refusal
stays terminal with no retry or mirror. `actions/attest` reads only the home
Docker client configuration, so after both project logins the publisher copies
that directory's `config.json` to `$HOME/.docker/config.json` before any
attestation and always removes the copy at the end of the job; otherwise the
attestation push presents the runner's rejected login (run 49943263055).
`TestPublishDockerIsolatesRunnerRegistryLogins`
in `scripts/installtests/build_release_assets_test.go` holds the ordering.
That same supply-chain boundary also owns the checked-in build roots
themselves. `Dockerfile` must pin its Node, Go, and Alpine bases by immutable
manifest-list digest so multi-arch release builds do not silently drift onto a
different upstream filesystem just because a mutable tag was republished.
The governed frontend and container lines are Node.js `24` and Alpine `3.24`.
Every `actions/setup-node` release, governance, security, integration, and
native-agent job, the release-preflight worker, the developer container, and
the release frontend stages must stay on Node.js `24`; local integration setup
must reject a different major instead of treating newer non-LTS majors as
equivalent. Workflow selectors may use the governed major or an exact stable
`major.minor.patch` pin within it; ranges, previews, other majors and unresolved
selectors are not parity evidence. `TestNodeToolchainParity` checks the actual
workflows, and `TestNodeToolchainSelectors` checks both allowed forms and those
rejections without removing an exact runtime pin from a qualification job.
Shipped and test Dockerfiles must pin every external base to a full
manifest-list digest, and checked-in integration Compose images must do the
same. Node.js `24` is normally supported through `2028-04-30` and Alpine
`3.24` through `2028-06-01`; a weekly repository check must fail once either
governed line has less than 180 days of normal upstream support remaining so a
replacement can be qualified before delivery depends on an unsupported line.
The governed v6 release Go patch level is part of that same boundary:
`go.mod`, `scripts/.go-version`, `scripts/install-go-toolchain.sh`,
`scripts/build-release.sh`, the Go builder stages in `Dockerfile` and
`deploy/provider-msp/Dockerfile.control-plane`, and the Pro release workflows
must stay aligned on the same patched `1.26.x` floor before a release can be
treated as shippable. When `govulncheck` reports called standard-library
vulnerabilities in the current patch level, the canonical fix is to advance the
governed release toolchain and immutable Go builder digest together, not to
suppress the scanner or produce release artifacts with an older patched-over
runtime.
The hosted control-plane source builder and integration mock builder are both
on the reviewed `golang:1.26.12-alpine` digest
`sha256:d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd`.
`TestProviderMSPGoBuilderMatchesIntegrationMock` pins their exact agreement;
it does not pull the image, prove its registry contents, or qualify a deployed
control plane. The release publisher's prebuilt control-plane target is a
separate path and does not rebuild its binary from this stage.
The release workflow locates an existing release for its tag with one listing
of up to 100 releases and all their assets, about 25 MB, which GitHub answers
with an HTTP 504 often enough to fail a release by itself (observed on the first
beta). That read is retried up to five times with backoff and accepts only a
complete listing of valid pages, so a failed or truncated read can never be
mistaken for "no existing release" and stage a duplicate draft. Exhausting the
attempts fails the job with an explicit error.
The release container image verification reads registry digests with `docker buildx
imagetools inspect` and checks provenance with `gh attestation verify`, both
against Docker Hub and GHCR. Those reads are idempotent and routinely meet a 5xx
from the public registries (a Docker Hub 502 during a blob copy failed the first
beta's release), so each is retried up to four times with doubling backoff from
10 seconds. Only the successful attempt's output reaches the step output, so a
half-printed failed attempt cannot corrupt the verified digests. A moved tag or an
invalid attestation fails identically on every attempt and is delayed by the
backoff, never masked.
The release backend test runner warms the `pulse-agent` build cache once, after
compiling the race-enabled API test binary and before any shard starts, with
the full CPU count. `TestHostAgentCredentialFileHandoff` compiles the agent
itself under a fixed three-minute limit, and each API shard runs with a small
pinned `GOMAXPROCS` that the test's child compiler inherits. A cold agent build
is about 250 CPU-seconds, so under the pin it fails at 180 seconds with
`signal: killed` (reproduced; the first beta's release failed on it twice),
while a warmed cache makes the same pinned run a 16-second test. The race
build of the test binary does not warm that plain build.

The release renderer appends a `## Source comparison` section after Roll back: a link to
GitHub's comparison of the release tag with the stable rollback target it was given
(`/compare/<rollback target>...<tag>`, from the candidate tag and rollback target the
workflow already passes; the base is whatever lower stable target was supplied, not
necessarily the immediately previous release). The link names bare refs, so a branch that shares
a tag's name would win on GitHub; no such branch exists today. A `tags/` prefix, which
GitHub's documentation describes for choosing the tag, returned HTTP 404 on the web
comparison URL for tags that exist (checked on 2026-10-13 against v6.5.0 and
v6.6.0-beta.2, with a nonexistent tag as a control), so the bare form is used. It is a pointer and not a
complete list, because GitHub shows at most 250 commits in a comparison, so a larger release
is only partly visible through it and the section says so. It is advisory. The comparison
helper skips a missing or malformed tag or base, including a trailing newline, non-ASCII
digits or numbers too large to convert, and raises nothing. The renderer's existing argument
and body checks still apply to the whole render, so a rollback target that smuggles in a
heading still fails the existing duplicate-Install check. A body that validated
before still validates without the section, and an expected-body comparison still rejects a
changed or deleted section when its expected body contains one. This does not establish that
every historical published body meets today's other requirements. The post-update changelog
dialog reads only recognised category headings, so a separate heading placed after Roll back
is ignored by it; a `<details>` block placed inside a recognised category would be retained,
and the sanitizer drops its collapse behaviour. Making the section required, and adding a
generated row-level inventory that does prove completeness, needs a declarative contract
record in the preparation snapshot: a marker in the body alone could be deleted to restore
legacy acceptance, and a frozen in-flight release keeps its own renderer.

As of 2026-12-15, the governed release floor is Go `1.26.12`. It supersedes
`1.26.11` for five reachable standard-library advisories reported by
`govulncheck` (`GO-2026-7037`, `GO-2026-7039`, `GO-2026-7049`, `GO-2026-7051`,
and `GO-2026-7052` in `net/http`, `mime/multipart`, and HTTP/2 header/trailer
handling). The 2026-11-11 floor of `1.26.11` remains the minimum for the
`net/http` `MaxBytesReader` header race (`GO-2026-6859`, CVE-2026-97054). The 2026-10-21
floor of `1.26.10` remains the minimum for the `crypto/x509` distrust of the
compromised eMudhra intermediate CAs (CVE-2026-111943, Go issue 82345).
Pulse's certificate-verifying outbound TLS clients, such as licence, update,
webhook and AI-provider connections, verify chains with that package, so an
older compiler leaves an interception path open even though `govulncheck`
need not report a called symbol for a trust-store change. The 2026-10-11 floor
of `1.26.9` remains the minimum for the 2026-10-08 `net/http`, `crypto/tls`,
`html/template`, `os`, and `net/textproto` advisories, and the
`golang.org/x/net` floor is `v0.60.0` for the same advisories. Source-built
container stages pin the Docker Official Images manifest list for
`golang:1.26.12-alpine`,
`sha256:d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd`;
the checked-in toolchain files and release-script guards must reject an older
compiler so local, exact-candidate, provider control-plane, and container builds
cannot silently reintroduce the vulnerable runtime.
The frontend development-tool dependency boundary must retain patched Vitest
and mocker versions at or above `4.1.11`, with the V8 coverage provider matched
to the runner, which prevents reintroducing redirect-mock file reads
(GHSA-82fw-gwwq-j7x9). `js-yaml` must stay out of the locked graph: no tool needs
it, and its advisories (GHSA-2883-xcg3-v3hh, GHSA-2xrw-5p2q-h55j) then cannot
recur. Every `ws` copy must be at or above `8.23.4`, every `minimatch` copy at or
above `11.0.25`, and every `@isaacs/nonrecursive-glob-match` copy at or above
`1.1.11`. The
`frontend-modern/src/security/__tests__/dependencySecurity.test.ts` proof must
check manifest floors and all installed lockfile copies, including nested
copies; a successful production build alone does not establish this property.
Vitest migration must preserve test assertions while using constructable
constructor mocks and explicit standalone mock-history cleanup. Dependency
updates must retain the required full-graph audit rather than suppressing it.
The same boundary keeps Vite on 6.x at or above `6.4.5`: 6.4.4 bundles the
patched `launch-editor` (GHSA-587h-7wmj-h5pm, GHSA-r825-w8mm-5pxw,
GHSA-698v-4r3x-3vcv) and 6.4.5 applies the dev-server `server.fs` check after
stripping the query. These reach only the local dev server, never the built
product, and the same proof file pins the manifest range and the single locked
copy.

The October deserialization/parsing advisory floors are Seroval `1.6.3`
(GHSA-p6vx-979v-rg4c and GHSA-jp82-f5mq-hwhp), postcss-selector-parser `7.1.6`
(GHSA-rj75-hqrm-r3gf), and source-map-js `1.2.2` (GHSA-68fv-2mgg-jv7q).
Maintained-major overrides apply to every copy, without downgrading Solid,
typography, Tailwind, or the other reviewed dependency floors. The Seroval
override intentionally supersedes Solid's `~1.5.4` requirement; the unchanged
seroval-plugins `1.5.5` peer accepts Seroval `^1.0`. The selector-parser override
intentionally supersedes typography's exact `6.0.10` dependency. Such overrides
require actual consumer compatibility, not just a version assertion:
`dependencyTooling.test.ts` checks shared consumer resolution, cyclic/plugin
serialization, typography pseudo placement, named maps and PostCSS source
content. `dependencySecurity.test.ts` checks all three manifest/lock floors,
including nested copies. Exact acquired-graph source/build/browser validation
and the complete hosted audit remain distinct obligations; official patch
metadata and a lockfile do not by themselves clear an audit failure.

Ordinary frontend CI must check Solid's actual locked Seroval and plugin
dependency edges before installing the graph. An npm override cannot silently
reuse an older compatibility proof after the consumer changes its requirements.
`scripts/check-frontend-serialization.mjs` preserves the exact qualified
Solid `1.9.15` / Seroval `1.6.3` root override of `~1.5.4` and the separately
controlled current tuple below; otherwise each
resolved serializer must satisfy Solid's full stable tilde range, including
nested consumers and dependencies. New range forms require review. The
standalone regression suite rejects the Solid `1.9.16` / `~1.6.8` update with
stale Seroval `1.6.3` or plugins `1.5.5`, accepts matched updates, and checks
the non-optional pre-install CI wiring. This is a graph-admission check, not
official-byte authenticity, a security-audit verdict or installed UI proof;
the existing security floors and actual consumer tests remain required.

The current serializer override is deliberately narrower than a maintained-major
range: Solid `1.9.17` continues to declare Seroval and seroval-plugins `~1.6.8`,
while the root Seroval override is pinned to `1.7.3`. The unchanged root
seroval-plugins `1.6.8` still declares its Seroval peer as `^1.0`. Seroval's
Node `>=20` requirement fits the declared Node 24 build. No new Solid, plugin,
declared edge or nested resolution can borrow this exact compatibility
exception. The pre-install guard tests enforce those limits; the old `1.9.15`
exception is not evidence for this tuple. The complete lock retains the
canonical representation of the unchanged optional Tailwind WASI bundle and
all unrelated dependency floors.

`solidSerialization.test.ts`, run by the ordinary frontend test command, uses
the installed Solid Node server export, not a mock Serializer or only the
standalone Seroval API. Its actual resource/Suspense and late streaming paths
must preserve cyclic/shared values, typed view offsets and shared buffers,
default URL/Headers plugins, script-text escaping, nonces, render scopes and
`noScripts`. Installed versions/resolution must match the committed lock. The
existing standalone plugin consumers and security floors remain required.
These executable controls and a structural guard do not themselves qualify an
unexecuted graph: exact acquired-graph source/type/build and consuming desktop/
narrow-browser proof, with inspected pixels, and the complete hosted dependency
audit remain required. Older-graph passes and official resource observations
cannot substitute for them or establish advisory clearance.

That same dev-runtime dependency-manifest boundary now also owns the maintained
Docker engine module floor. `go.mod`, `go.sum`, and
`internal/cloudcp/docker/manager.go` must route hosted runtime orchestration
through the maintained `github.com/moby/moby/api` and
`github.com/moby/moby/client` modules instead of reviving the legacy
`github.com/docker/docker` line, so managed-runtime manifests and hosted
runtime rollout control do not silently inherit an unfixed Docker SDK
advisory path.
That same Docker release-build boundary also owns the embedded frontend's
shipped-doc inputs and the Docker context allowlist that makes those files
available to release builds in the first place. When the frontend embed build
syncs public docs from the repo root, `Dockerfile` and `.dockerignore` must
jointly stage the canonical shipped docs set into the container build context
before `npm run build` runs, rather than relying on a workstation-local
checkout layout or leaving hosted runtime image builds unable to resolve
`/app/docs/*.md`, `SECURITY.md`, or `TERMS.md`.
The shared Pulse server runtime must also ship the local Apprise notification
CLI promised by the alert destinations surface. `Dockerfile` must install an
explicitly pinned Apprise release in a separate builder stage, copy that
environment into `pulse-runtime-base`, retain only the runtime Python
interpreter there, and verify the exact CLI version in both stages. Because
hosted, E2E, and self-hosted server images all derive from that base, local
Apprise delivery—including Telegram `chat_id:topic` targets—must not depend on
an operator modifying a running container or on a mutable Alpine package
version.
That same Docker build graph must keep hosted tenant runtime images separate
from release-installer assembly. `Dockerfile` must expose a `hosted_runtime`
target derived from the shared Pulse server runtime base that copies only the
server runtime assets and does not depend on rendered installers, embedded
agent binaries, or installer signing material. The published self-hosted
`runtime` and `agent_runtime` targets must keep using the release-assets stage
so official release images still carry signed installer and agent download
assets, and any build that declares `PULSE_UPDATE_SIGNING_PUBLIC_KEY` must
continue to fail closed unless the matching signing secret is mounted.
The `agent_runtime` image is a Unified Agent deployment and defaults to both
host and Docker modules (`PULSE_ENABLE_HOST=true`,
`PULSE_ENABLE_DOCKER=true`). Operators may still set
`PULSE_ENABLE_HOST=false` for an intentional workload-only deployment, but
the image must not silently force that narrower mode and remove a previously
reported machine from the Hosts surface.
The legacy `scripts/install-container-agent.sh` compatibility wrapper must
match that default by forwarding `--enable-docker --enable-host`; it may point
operators who need workload-only behavior to the canonical installer's
explicit `--enable-host=false` option, but must not choose that opt-out for
them.
When that wrapper has no adjacent canonical installer, it must download the
remote `install.sh` into an owned private temporary directory and admit a
successful, nonempty, syntactically valid Bash response before executing any
of it. A failed or truncated transfer, an empty response, or a trailing syntax
error must not execute an otherwise valid prefix. The local installer route,
literal argument forwarding, explicit TLS opt-out and installer exit status
remain intact. Remote execution keeps the stdin identity so the canonical
installer still verifies its signed offline-removal copy rather than trusting
the temporary transport file as a local installer. Temporary download files
are removed on ordinary completion or failure. This is transfer/syntax
admission, not a replacement for the canonical installer's artifact signature
checks or proof of installed recovery.
That same update-runtime boundary now also owns bounded rollback retention,
stale temp cleanup, download-stream retry, and disk-space fail-closed behavior
for self-hosted app updates. `internal/updates/` must prune stale retained
rollback snapshots and orphaned `pulse-update-*` temp directories before
allocating staging space, select the managed temp root with the largest free
headroom for ephemeral download/extraction work (while keeping persistent
rollback backup selection anchored on the runtime data directory when it meets
the required space), fall back to an alternate temp root for archive extraction
when the download root fills up, rank every disk-backed candidate with room
ahead of any memory-backed one (`tmpfs` or `ramfs`, read from the probed
filesystem type) whatever free space the memory-backed root reports, and use a
memory-backed root only with a logged warning when no disk-backed root fits,
because a Proxmox LXC's `tmpfs` `/tmp` reports host memory as free space and
staging there exhausted a 1 GiB container during extraction. The space counted
for a memory-backed root leaves 256 MiB free inside both the host budget and
every visible cgroup memory limit. `internal/memlimit` walks the same hierarchy
for the server runtime and for staging. Each limit is compared with its own
current usage, including shared parent groups. A known cap without a readable
usage count cannot admit memory-backed staging. The download checks space again
when opening the file and stops at that budget even for a streamed response
without a declared size (#5422). See `internal/memlimit/limit_test.go` and
`internal/updates/update_temp_root_tmpfs_test.go`. Reclaim the downloaded archive immediately
after extraction, retry transient mid-stream download disconnects and truncated
transfers with partial-file cleanup, end a download attempt when no data arrives
for a minute rather than while a slow connection still progresses, clear history references when an old
snapshot ages out of retention, and reject extraction/backup work early with a
concrete space error instead of drifting into partial update failure on small
LXC or single-disk installs. Proof: `internal/updates/manager_backup_runtime_test.go`
and `internal/updates/manager_retry_test.go`.

When staging fails, the update error identifies each checked directory.
It distinguishes free disk space, usable memory and a path that could not be
checked. Only describe older agent downloads in the current installation.
Count the primary file once after checking its identity, platform and release.
A different version alone does not establish that a file can be removed.
See `internal/updates/install_files_test.go`.

The root server installer shares that same fail-closed update-space boundary:
`install.sh` must preflight staging and install-directory filesystem headroom
before it stops the running Pulse service or downloads/applies a release
archive, combining the required headroom when `/tmp` and the install directory
share one filesystem. The install.sh update adapter must advertise that same
operator prerequisite so in-app updates do not understate the staging
requirement.
The same governed promotion path must now stay explicit too:
`scripts/release_control/resolve_release_promotion.py` is the canonical owner
for stable-versus-prerelease metadata validation shared by `.github/workflows/release-dry-run.yml`
and `.github/workflows/create-release.yml`. Promotion rollback targets, promoted
prerelease lineage, soak checks, and GA/v5 notice metadata may not drift between those
two workflows through duplicated inline shell validation.
One scoped exception keeps the drift watchdog viable: scheduled
`release-dry-run.yml` runs carry no `workflow_dispatch` inputs (GitHub does
not apply input defaults to `schedule` events), so the rehearsal step passes
`--derive-rollback-latest-stable` and the resolver fills the empty
`rollback_version` with the latest stable repository tag preceding the
rehearsal version. The derivation flag is gated on admitted watchdog mode
(schedule or the exact-main, candidate-input-free dispatch envelope described
above); ordinary candidate rehearsal dispatches and real promotions must still
supply an explicit stable `rollback_version`, and the resolver still fails
closed when the input is empty and the flag is absent.
`scripts/release_control/validate_artifact_release_line.py` is the canonical
owner for follow-on artifact workflow release-line validation shared by Docker
publication, floating-tag promotion, Helm chart publication, and Helm Pages
publication. It must keep first stable/minor promotions tied to matching
prerelease lineage while allowing stable patch tags to follow the previous
stable tag without fabricating same-version RC tags.
That same promotion-governance boundary also owns the release-dispatch helpers
and artifact follow-on workflows that consume those same decisions. Demo
deployment, Docker publication, Helm chart publication, Helm Pages release, and
the manual `trigger-release*.sh` entrypoints must all derive their governed
release line from control-plane metadata before they touch public artifacts or
deployment targets, rather than treating tag names or workflow triggers as
enough proof on their own.
For stable patches, which the release train does not schedule,
`scripts/trigger-stable-patch.sh` is the
noninteractive operator path. It derives the latest stable rollback, consumes
the canonical `docs/releases/RELEASE_NOTES_vX.Y.Z.md` packet, infers
`no-mobile-impact` only when no mobile-facing path changed, and dispatches one
dry-run or publish workflow. `create-release.yml` must independently require a
successful `workflow_dispatch` `Release Dry Run` for the exact candidate SHA
and version from the previous 24 hours, so the UI and alternate helpers cannot
bypass the preflight. That dry run must call `update-demo-server.yml` in
verification-only mode against the latest stable release. It must prove
Tailscale, SSH host identity, runtime version, frontend parity, public health,
and browser smoke without changing the host.
The reusable demo workflow's resolver must check out the repository before it
calls `scripts/write_github_output.py` to emit the selected tag and target.
This checkout is credential-free; a verification-only dry run must not fail
before its demo checks merely because the output helper is absent.
That same release-validation boundary also owns draft-versus-published asset
state. Every normal `.github/workflows/create-release.yml` cut validates the
uploaded packet while the release is still a draft and must pass `draft=true`
into `.github/workflows/validate-release-assets.yml`. Draft-only runs stop at
that state; publication runs continue through the readiness barrier. Neither
path may misclassify staged validation as post-publication revalidation.
That same reusable-validation call boundary also owns permission handoff.
`.github/workflows/create-release.yml` must explicitly grant the nested
`.github/workflows/validate-release-assets.yml` call the write scopes it
requests (`contents: write` and `issues: write`), rather than inheriting the
release pipeline's top-level read-only default and failing at workflow startup.
The staged installer-smoke boundary owns the same fail-closed handoff for
unpublished assets. GitHub requires write-level repository access to read draft
release metadata and asset bytes, even when the consumer only performs GET
requests. The `install_sh_smoke` call in `.github/workflows/create-release.yml`
and the `smoke` job in `.github/workflows/install-sh-smoke.yml` must therefore
grant `contents: write`; the workflow-level default remains read-only and the
smoke job must not receive unrelated write scopes.
That same validation status boundary must preserve release identity when it
annotates a draft or failed release. Every release-body or draft-state PATCH
from `.github/workflows/validate-release-assets.yml` must carry the intended
`tag_name` and `target_commitish`, then verify the API response still matches
those values, so validation status updates cannot detach a draft release back
onto GitHub's generated `untagged-*` placeholder.
That same governed release boundary also owns unpublished draft retry
reconciliation. Re-running `.github/workflows/create-release.yml` for the same
unpublished tag must locate the existing draft release, retarget its git tag
and release `target_commitish` to the current governed release-line head, and
continue publication without requiring an operator to delete the tag manually;
published tags remain immutable and must still fail closed.
That same release-dispatch boundary now also owns mobile impact gating for
server releases. `.github/workflows/create-release.yml`,
`.github/workflows/release-dry-run.yml`, `scripts/trigger-release.sh`, and
`scripts/trigger-release-dry-run.sh` must require an explicit mobile release
decision before a governed release packet can proceed. A server-only release may
record `no-mobile-impact`; a mobile/relay/onboarding/API-compatible release may
record `existing-mobile-build-compatible` with proof; a release that already
has a matching TestFlight/Play candidate may record `mobile-candidate-uploaded`
with build evidence; and `mobile-candidate-required` must fail closed until the
mobile candidate exists. This gate does not auto-submit App Store/TestFlight or
Play builds, but it prevents release packets from silently ignoring the mobile
track.
The compiler handoff in `.github/workflows/build-release-candidate.yml` must
likewise request `return_run_details: true` when it dispatches
`.github/workflows/compile-release-payload.yml`, then bind artifact retrieval
to the returned `workflow_run_id`. Exact-run qualification must not depend on
an API-version default that may return an empty dispatch response.
That same release-trust boundary owns the distinction between source proof,
release-artifact proof, and post-install live-runtime proof. Publication or
successful installation may establish `release-validated`; neither may be
described as `live-verified` or fixed on hardware without a fresh passing
receipt from `scripts/release_control/live_runtime_proof.py` for the named
target and exact running version. For the Proxmox protection-posture
persistence regression, collection must fail on an empty successful-posture
cohort or while any posture with `lastSuccessfulPointAt` remains `unknown`.
The receipt must bind the expected and observed versions, normalized target
origin, packaged-versus-development runtime state, TLS verification, UTC
collection time, aggregate posture results, failing resource IDs, and response
SHA-256 values. The verifier must reject failed, stale, edited, source-build,
development-build, TLS-unverified, wrong-target, and wrong-version receipts.
Credential values belong only in named environment variables and must never be
written to command arguments or receipts. A missing or failed receipt is an
enforced lower claim level, not an operator-waivable proof gap.
That same upload boundary must tolerate transient GitHub release-asset API
failures. `.github/workflows/create-release.yml` must retry every
`gh release upload` operation with bounded backoff before failing the release
job, because a single 5xx response during upload can otherwise strand a draft
release with a partial asset set and no validation run.
That same public release-body boundary also owns publish-safe packet rendering.
When operators pass draft packet markdown to `.github/workflows/create-release.yml`,
the workflow must sanitize draft-only framing and append the standardized
installation and promotion metadata sections exactly once, rather than trusting
raw packet text to already be publish-safe.
User-visible fixes added to an assembled candidate packet must remain bound to
release-body verification: the exact claim is pinned in
`scripts/release_control/render_release_body_test.py`, and the complete packet
must still pass canonical shape validation. The `v6.4.0-rc.2` packet therefore
binds the non-running container stale-health correction under **Fixes** without
changing candidate artifact identity or dispatch authority.
The stable `v6.4.0` packet synthesizes the complete difference from `v6.3.2`
rather than concatenating candidate notes. It retains the supported TrueNAS
typed-counter claim, post-rc.12 Docker and Proxmox corrections, rolling-history
snapshot fix, standing unsigned-Windows disclosure, mobile compatibility
decision, rollback target, and owner-authorized expedited-promotion record.
Packet proof must reject notes that drop those required release boundaries or
cease to pass canonical shape validation.
Release-note transport is file-backed and fail-closed: operator helpers must
send the Markdown through JSON input rather than multiline form-field
substitution, and every `gh workflow run --json` input value must be encoded as
a string because the GitHub CLI unmarshals that payload into a string map before
GitHub applies the workflow's declared input types. The renderer must reject
missing standalone title/section structure before any tag or draft mutation,
and draft creation must compare GitHub's stored body with the exact rendered
file before asset upload.
`validate-release-assets.yml` must repeat the structural check before validating
assets, preserve the authored body through validation-status edits, and compare
the API response with the pre-edit body. A malformed edited body is quarantined
as a draft without deleting otherwise valid assets.
That same frontend-release boundary also owns shared header-composition proof.
`.github/workflows/release-dry-run.yml` and `.github/workflows/create-release.yml`
must both run the same `lint:headers` audit so a branch that would be rejected
by the real publish workflow cannot pass the governed dry run only because the
rehearsal skipped that header-composition gate.
That same dry-run backend gate must run non-race Go package tests serially with
`go test -p 1 ./...` so release SLO proof reflects product behavior rather
than cross-package contention on 2-core hosted runners.
That same governed demo-deployment boundary now owns the post-GA single-demo
contract. `.github/workflows/create-release.yml`,
`.github/workflows/update-demo-server.yml`, and `.github/workflows/deploy-demo-server.yml`
must treat `demo-stable` as the only active public demo target. Stable releases
may update it only from the lease-owning convergence workflow with an exact
stable tag and matching activation marker. The historical deploy workflow is a
non-mutating verification wrapper and must never deploy branch-tip source.
Prerelease tags must not create or update a second public v6 preview target by
default, and any future preview surface requires a new explicitly governed
target instead of reusing the retired v6-preview path.
That same demo deployment boundary also owns service-identity and public-shell
parity proof. Stable demo runs default to the `pulse` service identity, must
prove that the SSH target reports the governed expected hostname before any
installer or binary copy runs, and demo deploy/update verification must prove
that the public demo HTML serves the same frontend entry asset as the target
service or freshly built artifact rather than treating a passing `/api/health`
response as enough evidence that the public shell actually updated. That proof
must use a deterministic HTML parser for the actual module entry script rather
than brittle escaped shell regex or a first-match asset scrape that can fail
differently over SSH or select the wrong preloaded chunk.
The governed demo update workflow also owns the runner-to-host network path.
It must establish the canonical Tailscale connectivity step
before SSH setup so stable or preview targets may stay on governed private
hostnames or Tailscale IPs, rather than silently depending on public SSH
reachability from GitHub-hosted runners. The workflow must use the current
pinned Tailscale GitHub Action, its target `ping` readiness gate, and the shared
`.github/scripts/check-demo-reachability.sh` TCP/22 diagnostic before SSH key
capture. A successful tailnet join alone is not connectivity proof.

The shared helper's `diagnose` mode is local-only after a failed setup action:
it must not ping the peer or attempt direct TCP as a fallback. Its `check` mode
requires recognised local `Running` state before any probe, then a successful
tailnet ping before TCP/22. Missing, malformed or non-running daemon state is
an incomplete setup result, not proof that the demo is down. Failed ping is
retained without another diagnostic ping or TCP attempt. Status diagnostics
report only allowlisted backend states and peer-presence/online/active booleans;
they never print tailnet addresses, DNS names, tags, relay locations, raw JSON
or local CLI errors. Tailnet and TCP probe stdout/stderr are also suppressed
on both success and failure; their exits and bounded, topology-free verdicts
remain visible. Diagnostic success cannot establish connectivity or
installed acceptance, and neither mode changes credentials or authorises
replaying a provider refusal.

After that network preflight, shared SSH
setup must wait for configured demo hostnames to resolve, accept configured IP
literals without a DNS precheck, and then capture host keys with bounded
short retries before any installer or binary copy runs; a long `ssh-keyscan`
loop must not hide an ACL, peer-propagation, firewall, or sshd failure.
`release-convergence.yml` must call the update workflow as a reusable job after
the irreversible activation commit. Its `Customer Promotion Convergence
Verdict` must require stable demo runtime, frontend, public health, and browser
proof. During a stable release cut, the
update workflow must wait for the activated public release assets and install
the exact requested version through the normal signed release path. It must not
accept an unpublished draft release ID or install draft assets into the live
demo. The stable demo update may run in parallel with the other mutable
customer pointers only after activation, and the definitive verdict must await
its proof. A demo failure is retriable convergence debt and cannot retroactively
unpublish the committed GitHub release. An
asynchronous dispatch or manual SSH deployment is not release completion. A one-shot `ssh-keyscan`
against a private demo target is not sufficient release or deploy proof.
Checkout-free mutation guards must address the Pulse repository explicitly
when querying release state; they must not rely on `gh` discovering a local git
checkout before the workflow's checkout step has intentionally been admitted.
The repository binding must use GitHub's exact `GITHUB_REPOSITORY` context so
the guard remains explicit without hard-coding an owner or fork identity.
Those same workflows also own customer-visible browser truth for the public
demo shell. Health checks and entry-asset parity are necessary but not
sufficient; after those checks pass, the governed helpers
`scripts/run_demo_public_browser_smoke.sh` and
`scripts/demo_public_browser_smoke.cjs` must exercise the public demo in a real
Chromium session and prove both that the login shell renders and that a public
demo login reaches the connected workspace instead of failing open on API-only
reachability or remaining on the authenticated loading shell. The proof must
use visible UI state rather than Playwright `networkidle`, because the public
demo can keep background activity alive after the page is already usable.
Since v6.5.0 demo mode signs a fresh visitor in with the published demo
credentials, so the login form never stays on screen for a first visit. The
smoke therefore proves that a fresh visitor reaches the connected workspace
when the server reports demo mode, then sets the frontend's tab-scoped
`pulse-demo-auto-login` marker in a separate context to keep proving the login
form and a manual demo sign-in. The policy test pins that marker to
`frontend-modern/src/utils/localStorage.ts`, so a rename fails source checks
instead of the live demo step.
That same demo-update verification boundary also owns the canonical v6 mock
runtime state contract. `.github/workflows/update-demo-server.yml` must verify
mock-mode readiness through the unified `/api/state` `resources[]` collection,
not legacy `nodes`, because v6 intentionally strips per-type arrays from the
state payload.
That same stable demo-update boundary must also restore the canonical demo
runtime `.env` before verification on every run, including when the service is
already on the requested version and the binary update is skipped. The workflow
must set `DEMO_MODE=true`, converge the governed `PULSE_MOCK_*` fixture
defaults in the service's resolved runtime `.env`, seed the hidden
`demo_fixtures` capability into the default-org demo `billing.json` entitlement
state, restart the selected service, force the release-build demo-fixture
entitlement sync through authenticated `/api/license/runtime-capabilities`, and
then prove both
`/api/system/mock-mode.enabled` and `/api/state.resources[]` converge. A
passing `/api/version` or `/api/health` response alone is not demo readiness.
If the workflow mutates an existing demo `billing.json`, it must remove the old
`integrity` field so the running application re-signs the entitlement state
through the canonical billing-state migration path instead of silently treating
the privileged deployment mutation as tampering.
That same operator-proof boundary also now owns the canonical hosted staging
smoke entrypoint. `scripts/run_hosted_staging_smoke.sh` must stay as the
repo-tracked operator command that composes the hosted signup/billing eval pack
with the hosted mobile onboarding bootstrap helpers under
`tests/integration/scripts/`, and those helpers must fail closed onto explicit
target cloud host and control-plane URL input instead of silently defaulting to
production infrastructure. When the operator does not pin
`PULSE_E2E_HOSTED_TENANT_ID`, that entrypoint may auto-select the newest active
tenant exposed by the authenticated `/admin/tenants?state=active` control-plane
view, but it must still fail closed when no active tenant is available.
Those same governed release workflows also own the operator-facing wording for
that promotion metadata. Human-visible workflow inputs, summaries, and error
messages must describe the path as a prerelease or preview flow rather than
implying a near-ready release candidate, while machine-owned identifiers such
as `rc`, `rc-to-ga-*`, and `v6.0.0-rc.1` remain the canonical internal keys.
That same downstream-dispatch boundary also owns release-ref fidelity. When
`.github/workflows/create-release.yml` fans out to governed staging or
post-activation workflows such as Docker publication or demo updates, it must dispatch those
workflows on `needs.prepare.outputs.required_branch` rather than GitHub's
default-branch workflow definition, so prerelease automation cannot silently
fall back onto stale `main`-branch inputs or older demo verification logic.
That same release-fidelity boundary also owns governed Helm publication. The
Helm release workflows must derive the owning branch from the target version via
`control_plane.py --branch-for-version` before any chart mutation or packaging,
must check out either that governed release branch or the validated release tag
before touching chart contents, and must never hardcode `main` as the push or
package source for prerelease Helm publication.
Pre-activation release proof and versioned chart publication have different
trust jobs and must stay that way: `.github/workflows/create-release.yml`
must smoke the Helm chart against a locally built release-line image before the
tag is activated, while `.github/workflows/helm-pages.yml` must continue
smoking the immutable published tag image so chart publication cannot silently
pass on branch-only fixes that never made it into the released artifact.
That same promotion-governance package also owns the dated rehearsal-record
materialization path. The public recorder
`scripts/release_control/record_rc_to_ga_rehearsal.py` and its internal module
must remain the canonical route from a `Release Dry Run` run ID or summary
artifact to `docs/release-control/v6/internal/records/`, and they must fail
closed on missing artifact metadata or silent record overwrites rather than
encouraging hand-written repair of governed promotion fields.
That same operator packet boundary also owns the exact stable-promotion command
sequence and public self-hosted GA flip or rollback packet. The canonical
commands for `trigger-release-dry-run.sh`, rehearsal-record materialization,
preview public deploy or audit, production public deploy or audit, and rollback
back to the approved v5 posture must live in the governed release docs rather
than only in chat, tickets, or operator memory.
That same prerelease framing requirement also applies to installer and update
runtime copy: `install.sh`, `scripts/pulse-auto-update.sh`, and
`internal/updates/manager.go` must present `rc`-tagged builds as prerelease or
preview paths in menus, CLI help text, operator diagnostics, and runtime logs
rather than as release-candidate promises.
That same update-check boundary also owns release selection order: because
v5-line maintenance releases interleave with v6 releases in the same GitHub
repo (v5.1.36 was created the day before v6.0.5), `internal/updates/manager.go`
— both the release-list path and the Atom feed fallback — and
`scripts/pulse-auto-update.sh` must select the highest parseable version
eligible for the channel rather than trusting GitHub's `created_at` ordering
or the `/releases/latest` pointer, so a more recently created lower-version
release can never mask the newest stable and strand installs until the next
release ships. Stable-channel selection must keep excluding draft releases,
metadata-flagged prereleases, and prerelease- or non-semver-shaped tags
(`helm-chart-*`), and the `rc` channel must keep offering the newest stable to
prerelease installs so an rc line that lands on stable (6.0.0-rc.x → 6.0.5)
moves its installs forward instead of stranding them. Proof:
`internal/updates/manager_stranded_upgrade_test.go` and
`scripts/installtests/pulse_auto_update_test.go`
(`TestGetLatestStableVersionPrefersHighestVersion`).
When GitHub's release API is rate-limited, the Atom fallback must also return
an installable current-platform archive URL and the entry's release timestamp,
not merely a version string. The archive URL may be derived only from the
validated Pulse tag and the governed deterministic release-asset naming
contract; the normal apply pipeline must still verify its pinned SSHSIG and
checksum before installation. A fallback response that advertises an update
with an empty download URL is a release-blocking defect because the UI cannot
start the apply request. Proof: `internal/updates/manager_retry_test.go`.
The Atom feed is a last resort only, never the primary release source: it
carries just the ten newest entries and every Pulse release now spends three
of them (the release, its Helm chart release, and a release-convergence tag),
so it cannot see a stable release that sits behind a preview cycle. The
release-list path must therefore cope with GitHub's real payload, where each
6.4.x release embeds hundreds of assets and one 30-release page is several
megabytes. `internal/updates/release_metadata.go` streams the list and the
single-release notes response token by token under the
`maxReleaseMetadataBytes` byte bound, retaining only tag, name, body, draft,
prerelease, publish time, and the Pulse server archive assets, so memory
tracks what the updater keeps rather than the response size. Buffering the
whole response behind a small bound is a release-blocking regression: it made
every stable-channel check fail on main and left 6.4.3-rc.1, which has the
bound without the fallback, unable to discover any update (#1881, #2282).
The release-list path must retain only server-shaped Linux archives, not
`pulse-agent-*` or `pulse-mcp-*` components. It may advertise an update as
available only when that release contains the exact server archive for the
running architecture and tag. A missing exact archive leaves the download URL
empty and the update unavailable; it must not fall back to another component,
architecture or version. This keeps an incomplete release visible as metadata
without presenting an unusable or wrong installation path.
ARMv6 and ARMv7 are separate server archives despite both binaries reporting
`GOARCH=arm`; the updater uses the release binary's embedded `GOARM` build
setting to choose between them, and offers neither if that setting is missing
or unrecognised. It must not assume ARMv7 for every ARM installation.
Malformed metadata stays a hard error and only the typed over-limit condition
may fall through to the feed. Proof:
`internal/updates/issue2282_release_metadata_stream_test.go`.
The update check must also leave a content-free record of its own outcome.
`internal/updates/check_observation.go` stores the closed outcome, the
effective channel, and whether an update was offered for every check on the
install's effective channel, and ignores explicit previews of another channel.
Lookup failures carry their category (`network_error`, `metadata_error`,
`rate_limited`) without changing the error text operators see, and usage
telemetry exports only that record at schema v18. An update discovery failure
that records nothing is a regression, because a failed check never reaches the
update history and is otherwise invisible in the fleet (#2285). Proof:
`internal/updates/issue2285_update_check_observation_test.go`.
`UpdateCheckFailureMessage` turns that same category into the fixed sentence
the settings page shows. It never includes the error text, which can name a
private update server or carry a remote response.
The observation describes installability, not merely version ordering. Positive
release fixtures must include the exact server archive; a newer release that
lacks that archive is not offered and records `metadata_error`, rather than
`up_to_date` or `available`. A compiled Pro install without usable broker
activation credentials returns its existing operator warning but records
`skipped`, never `up_to_date`; this unavailable result must not be cached across
a later activation. A stable-channel Pro check against a prerelease-only broker
pin records `no_release`. No version, URL, credential or warning text enters
the telemetry observation.
Those same workflows must also fetch and dispatch the governed release branch
derived from release-control metadata instead of hardcoding `pulse/v6`,
`pulse/v6-release`, `main`, or any later branch literal inline; when a stable
maintenance line such as `5.1.x` remains live after the active profile has
moved on, that branch routing must come from an explicit control-plane release
line override instead of being guessed inside the workflow.
That same branch-policy contract must survive step boundaries inside the
workflows themselves: `.github/workflows/create-release.yml` and
`.github/workflows/release-dry-run.yml` must pass the resolved
`steps.branch_policy.outputs.required_branch` value into the promotion-policy
validation step environment before that step fetches refs or invokes
`resolve_release_promotion.py`, rather than assuming a shell-local
`REQUIRED_BRANCH` variable still exists from an earlier step.
That same `internal/updates/` boundary now also owns runtime data-dir
authority for temp, backup, and cleanup behavior: `manager.go` must resolve
its working directories through the shared runtime data-dir helper instead of
rebuilding `PULSE_DATA_DIR` plus `/etc/pulse` fallback logic inside each
update stage.
That same boundary also owns outbound update transport safety: env-configured
update server bases must normalize to absolute HTTP(S) URLs without userinfo,
and release API, feed, download, and checksum requests must resolve from
validated URL objects instead of raw string concatenation or request creation
from unchecked inputs. `ApplyUpdate` must canonicalize the supplied download
URL through that shared validator before version inference, history emission,
or transfer work begins.
That same boundary also governs owned filesystem scans inside the update
manager: when `internal/updates/manager.go` enumerates already-owned extract,
temp, backup, or restore directories, it must rejoin discovered entry names
through the shared storage-path helper instead of rebuilding raw
`filepath.Join(dir, entry.Name())` paths.
That same storage boundary also governs update-history persistence:
`internal/updates/history.go` must normalize its owned data directory and
resolve the fixed `update-history.jsonl` leaf through the shared storage-path
helper instead of joining raw caller-provided directory strings.
That same runtime env contract also governs `pulse mock`: the CLI may not keep
writing a separate `mock.env` sidecar when supported runtime installs already
carry mock-mode ownership through `.env`. Mock enable/disable/status must use
the canonical runtime `.env` path, with any install-dir `.env` probe treated as
compatibility only.
`scripts/toggle-mock.sh` is under the same rule: it may read legacy
`mock.env` sidecars only to migrate existing local demo settings into the
canonical runtime `.env`, but mode changes must write canonical `.env` files
only and must not recreate root, dev, or runtime `mock.env` sidecars.
That same dev-runtime boundary also owns the default mock density used for
local demos. `scripts/toggle-mock.sh` must seed the same `PULSE_MOCK_*`
defaults as `internal/mock.DefaultConfig`, so managed runtime toggles, local
demo restarts, and CLI mock status all converge on one canonical dataset
instead of drifting across shell helpers.
The canonical Proxmox mock density targets a large public-demo estate so
platform-first pages exercise multi-cluster grouping and the production
workload-windowing path on first boot. `mock_default_entries()` in
`scripts/toggle-mock.sh`, the public demo deployment environment in
`.github/workflows/update-demo-server.yml`, and `internal/mock.DefaultConfig`
carry the same baseline: 50 Proxmox nodes with 10 VMs and 8 LXCs each, arranged
as eight six-node clusters plus two standalone nodes; 5 Docker hosts with 14 containers
each, 4 standalone Pulse-managed hosts, and 3 Kubernetes clusters
(production + staging + edge) with 5 nodes, 40 pods, and 14
deployments each. Bumping any owner requires bumping the others (and
the matching `scripts/tests/test-toggle-mock.sh` fixtures) so toggle
CLIs, managed runtime restarts, public demo convergence, and the in-binary
default never drift apart. Existing installations with explicit custom
`PULSE_MOCK_*` values retain those values during legacy-sidecar migration.
Because the reusable deployment workflow executes from its caller revision
while installing an exact tagged binary, it must inspect that tag before
converging the runtime environment. The 50-node profile is permitted only when
the tagged runtime contains both bounded eager guest history and cohort-based
metric updates. A stable tag that predates either capability must receive the
bounded compatibility profile across every fixture family: 8 Proxmox nodes
with 6 VMs and 4 LXCs per node, 2 Docker hosts with 8 containers each, 2
generic hosts, and 1 Kubernetes cluster with 3 nodes, 12 pods, and 4
deployments. That profile retains two hours of eager history and uses a
five-minute history sample interval plus a 15-second full-estate update cadence,
preventing newer workflow defaults from imposing an unqualified synchronous
bootstrap, memory, and CPU load on an older binary before it binds health.
The manually dispatched stable-demo recovery path consumes that same resolver
and may mutate only the resolver-owned bounded mock-profile values before
restarting the already-installed `pulse` service. It must retain the current stable binary,
unit, drop-ins, Relay process, and billing state; prove the expected hostname
and release version plus public health, frontend parity, and authenticated
connected-workspace browser readiness;
and restore the prior runtime configuration while stopping the failed service
if post-mutation validation fails. It must not install artifacts, invoke release
convergence, or accept caller-selected target/version inputs.
Mock toggles are runtime transitions, not just environment-file edits. A
successful `scripts/toggle-mock.sh on|off` run must leave the managed browser
entrypoint serving the requested `/api/system/mock-mode` state through the
frontend proxy before the command reports success. When macOS launchd or
another managed wrapper hands ownership to a replacement `hot-dev-bg.sh supervise`
process during the restart, `scripts/hot-dev-bg.sh` must adopt the healthy
supervisor, refresh the managed pid file, and continue instead of surfacing a
false startup failure. `scripts/toggle-mock.sh` may only continue after a
non-clean managed restart when that browser-entrypoint proof confirms the
requested mock state; otherwise it must fail explicitly or use an intentional
fallback.
That same hosted runtime rollout boundary also owns public routing identity for
managed tenants. `internal/cloudcp/docker/labels.go`,
`internal/cloudcp/docker/manager.go`, and
`internal/cloudcp/tenant_runtime_rollout.go` must derive one canonical hosted
route host and `PULSE_PUBLIC_URL`, keep that addressing lowercase-safe for
mixed-case tenant IDs, and treat same-image runtime routing drift as rollout
drift that requires a canonical recreate rather than silently reconciling the
registry against stale Traefik labels or runtime env.
That same operator boundary also owns fleet remediation of that runtime
contract. `cmd/pulse-control-plane/main.go` and
`internal/cloudcp/tenant_runtime_rollout.go` must expose one canonical
batch-reconcile path that preserves each tenant runtime's current image line,
supports dry-run planning before mutation, and converges existing hosted
tenants onto the canonical runtime contract without relying on ad hoc host
scripts or one-off manual tenant loops.
That same hosted runtime container boundary owns startup ownership repair:
entrypoints may repair writable runtime data paths, but must not recursively
`chown` immutable image paths such as `/app` or `/opt/pulse`, because overlayfs
copy-up makes every tenant recreate consume image-sized writable disk.
That same rule applies to live runtime behavior too: config loading and reload
watching may not treat `mock.env` as a parallel primary-path control surface.
Supported mock-mode runtime state must come from the canonical `.env` contract,
and `.env` reload handling must own `PULSE_MOCK_*` updates and monitor reload
triggers directly.

The shell installer, Windows installer, container-agent installer, and
unattended auto-update scripts are part of the same runtime boundary, not just
release artifacts. `scripts/install.sh`, `scripts/install.ps1`,
`scripts/install-container-agent.sh`, and `scripts/pulse-auto-update.sh`
define supported deployment entry points and update behavior, even when the
shell and Windows installers also sit on the shared agent-lifecycle boundary.

`scripts/install-mcp.sh` and `scripts/install-mcp.ps1` extend the
installer family with a fourth entry point: a stdio MCP server
adapter (`cmd/pulse-mcp/`) that integrators run on their own
machine to expose the same Pulse Intelligence capability manifest
used by Pulse Assistant to OpenCode, Claude Desktop, Claude Code, or
other MCP-speaking clients. The installers fetch a published
`pulse-mcp-<os>-<arch>` binary from the latest GitHub Release,
verify SHA256 against the same `checksums.txt` the rest of the
release uses, first verifying `checksums.txt.sshsig` against the pinned
Pulse release key and failing closed if either integrity artifact is missing,
invalid, or ambiguous, and place the binary at `~/.local/bin/pulse-mcp`
(Unix) or `$LOCALAPPDATA\pulse-mcp\pulse-mcp.exe` (Windows). The
binary takes no version ldflags because it reads the manifest
from the Pulse instance it points at. `scripts/build-release.sh`
builds `pulse-mcp` for the same multi-OS matrix as the unified
agent (linux-amd64/arm64/armv7/armv6/386, darwin-amd64/arm64,
freebsd-amd64/arm64, windows-amd64/arm64/386), packages
per-platform tarballs and zips into `RELEASE_DIR`, and the
`.github/workflows/create-release.yml` upload step attaches both
the bare binaries and the install scripts as release assets so
`https://github.com/rcourtman/Pulse/releases/latest/download/pulse-mcp-<os>-<arch>`
and `.../install-mcp.sh` are stable redirect targets the
installers consume. macOS notarization is intentionally skipped
for v1: the README documents the Gatekeeper bypass and the
install-script flow downloads the same unsigned binary, with the
audit trail of signed-manifest and SHA256 verification preserved.
Because the shell installer is itself an executable bootstrap trust boundary,
release assembly must include `install-mcp.sh` in the authenticated checksum
manifest and emit its checksum and detached-signature sidecars before upload;
validating only the binary that an unauthenticated installer chooses is not a
complete install chain. Local and post-publication validation require every
published installer entry exactly once in that signed manifest.
The adapter's complete request/response tool-list projection, manifest
projection, capability and governance metadata formatting, request/response
tool filtering, typed input-schema projection, and API route/body call
projection semantics remain owned by `ai-runtime` and `api-contracts`;
deployment-installability owns building, publishing, installing, and launching
the same binary. README guidance may describe the manifest-provided typed
`inputSchema` arguments that MCP clients receive, including operator-state,
finding, and action tools, but those schemas remain an API/AI contract rather
than an installer or release-asset behavior.
README and startup guidance may describe API-token setup for the installed
adapter, but the set and order of advertised token scopes must be derived from
the manifest-owned `internal/agentcapabilities.RequiredCapabilityScopeList`
helper or the README generator's Markdown projection over that helper, not from
a deployment-local hardcoded scope list. Packaging may ship that guidance, but
it must not become a second owner of which scopes the current Pulse
Intelligence surface requires.
README guidance may also describe client setup for the installed adapter, but
server name, command, base URL flag/default, token environment variable, and
supported config families must be derived from
`internal/agentcapabilities.MCPClientConfigMarkdown` over
`Manifest.MCPAdapter`, not from deployment-local OpenCode, Claude, or
`pulse-mcp` setup snippets. Packaging may ship the generated prose and
installers, but it must not become a second owner of MCP client configuration.
Patrol finding tool scopes follow the same boundary: release assets may ship
the generated guidance, but the `ai:execute` requirement for Patrol finding
review and lifecycle calls comes from the manifest/API authorization contract,
not deployment-local monitoring-scope wording.
README guidance may also describe MCP workflow prompts, but the prompt
inventory must be derived from the shared `internal/agentcapabilities`
`ProjectPulseWorkflowPrompts` / `MCPPromptInventoryMarkdown` path. Packaging
may ship the generated prose, but it must not carry a deployment-local prompt
catalog.
README guidance may also describe capability-specific stable error codes, but
the error-code inventory must be derived from the shared
`internal/agentcapabilities` manifest through `MCPErrorCodeInventoryMarkdown`.
Packaging may ship the generated prose, but it must not carry a
deployment-local error-code catalog.
The shared manifest declaration and wire type in `internal/agentcapabilities/`
follow the same split: deployment-installability may package `cmd/pulse-mcp`,
but it must not fork or reinterpret the capability schema, shared
`ProjectedTool`/`ProjectTools` projection, shared `FindCapability` /
`ResolveCapability` lookup contract, shared named capability HTTP execution,
shared structured tool schema, provider-projection helpers, schema-envelope
helper, typed action-mode, approval-policy, or stable error-code contract
locally.
The shared event vocabulary follows that same split. Deployment-installability
may document and package MCP notification support, but event names advertised
by `cmd/pulse-mcp`, the `subscribe_events` manifest description, and
transport-event filtering, SSE record parsing, SSE-to-MCP notification
bridging, and MCP notification method projection remain owned by
`internal/agentcapabilities` plus the API/AI
contracts; release/install artifacts must not carry a separate event registry
or stream parser. The same boundary owns the event-stream HTTP subscription
primitive, including the `Accept: text/event-stream` request convention and
subscribe status handling; packaging may launch `cmd/pulse-mcp` but must not
fork that transport or notification-bridge behavior into install scripts or
release artifacts.
The shared MCP JSON-RPC, request decoding, line-delimited stdio request
serving, notification response policy, stable JSON-RPC encoding,
manifest-backed tool-server semantics, tool-server method dispatch,
initialize instruction/tool-call/resource/prompt payloads, `tools/call` params decode, tool-call
parameter normalization/validation, tool-server initialize result construction,
capability lookup translation, named HTTP invocation, MCP resource URI
projection, context-backed `resources/list` / `resources/read` projection,
manifest-backed `prompts/list` / `prompts/get` workflow prompt projection, and
result envelopes follow the same boundary. Deployment-installability may
document, package, and launch
`cmd/pulse-mcp`, but protocol versions, JSON-RPC error codes,
event-notification projection, method payload JSON, initialize
operating-instruction projection, MCP content/result JSON,
request decoding, line-framing loops, JSON-RPC response serialization,
notification response policy, SSE-to-MCP notification bridging,
manifest-backed tool handlers, method dispatch, initialize response
construction, the MCP tools/call raw bridge, neutral capability tool HTTP
execution, resource URI construction, context-capability resource projection,
prompt catalog and rendering, prompt-argument validation, `HTTPCallResponse` to
shared tool-result wrapping, text/marker interpretation, and the shared rule
that trims/requires tool names while cloning/initializing argument maps must
remain owned by `internal/agentcapabilities` so the installed adapter cannot
drift from Assistant method, tool-call parameter, resource, prompt, or
tool-result execution.
The same split applies to governed Assistant tool markers: packaging may
document approval-required and policy-blocked outcomes, but marker prefixes,
payload `type` values, formatting, and parsing remain owned by
`internal/agentcapabilities`.
The shared agent HTTP substrate follows the same boundary:
deployment-installability may describe how to pass a token and base URL to the
installed adapter, but manifest fetch paths, API-token header spelling, request
content-type behavior, capability HTTP execution, request/response body-return
helpers, status-derived MCP `isError` behavior, and stable non-2xx
error-envelope formatting remain owned by
`internal/agentcapabilities`.
That same installer boundary now owns instance identity for side-by-side server
installs too: the root `install.sh`, generated update helper, and
`scripts/pulse-auto-update.sh` must preserve an explicitly selected service
identity across install, update, reset, uninstall, and timer/service wiring so
stable and preview Pulse runtimes can coexist on one host without drifting back
onto the default `pulse.service` paths.
The generated auto-update systemd wiring is itself contract surface: the root
`install.sh` writes the `pulse-update.service` / `pulse-update.timer` units
(or the service-scoped equivalents) through one shared
`install_auto_update_assets` helper, and the rendered units must contain no
unexpanded `$` reference — every variable is substituted at render time, and
in particular `$$` (which bash expands to the installer's PID inside the
unquoted heredoc) must never reach the unit, because a PID-corrupted
`ExecCondition` makes systemd silently skip every scheduled run. The rendered
`ExecCondition` must gate the run on the detected Pulse service identity
being active. Because updates and reinstalls only run the opt-in
`setup_auto_updates` flow when the operator asks for it, every install flow
over an existing box (update, reinstall, `--version`, `--source`, and the
fresh-install tail behind a leftover timer) must instead refresh
already-installed auto-update assets unconditionally via
`refresh_auto_updates` when the update timer already exists — replacing the
helper script and rewriting the units so a version-pinned helper from a
previous major (which never selects newer releases and reports "Already
running latest version" forever) cannot survive an upgrade — while leaving
`system.json` and the timer's enabled/started state untouched. The rendered
timer must schedule exactly one update attempt per day — a single
`OnCalendar` entry at 02:00 with the 4h randomized spread — because a second
`OnCalendar=daily` line silently doubled every box's daily update attempts
(issue #1643). The rendered service sandbox must keep the helper's directory
and the unit directory inside `ReadWritePaths`: unattended updates run
`install.sh` (and therefore `refresh_auto_updates`) under that very sandbox,
and a sandbox that excludes those paths freezes every installed helper and
unit at whatever a manual install last wrote (issue #1637 triage). Those two
`ReadWritePaths` entries are deliberately directory grants rather than the
four individual file paths: every write commits with a rename from a sibling
staging file, and rename needs write access on the containing directory. The
tradeoff — the update unit can write any file under `/etc/systemd/system` —
is accepted because the unit already runs the full installer as root, so the
grant does not widen what a compromised installer could reach; it only means
the sandbox no longer contains a *buggy* installer's unit writes. Because
the unattended path replaces the helper script that bash is currently
executing, `install_auto_update_assets` must stage the new helper in the
destination directory and swap it in with an atomic same-filesystem rename
only after repo configuration succeeds; no failure path may delete or
truncate a previously working helper (the old `rm -f` on configure failure
left the enabled timer with a dangling `ExecStart`). Every step that produces
one of those three files must be status-checked and must fail the function:
the staging copy of the bundled helper (both call sites invoke
`install_auto_update_assets` under `if !`, which suppresses errexit for its
whole body, so an unchecked `cp` fell through and
`configure_auto_update_script_repo`'s awk turned the empty file into a
plausible one-line shebang-less "helper" that silently disabled updates), and
both unit renders, which are staged to `${path}.tmp` and committed by rename
rather than written with a truncating `cat >` — the function's last statement
is `safe_systemctl daemon-reload`, which returns 0 by design, so an unchecked
write reported success over a truncated unit. The staged helper must also be
rejected before the swap unless it is non-empty and begins with `#!`.

Every update-shaped flow over an existing box (the `--version` path and the
interactive update action, like the reinstall action before them) must repair
a half-removed installation rather than assume the previous install's
environment survived: the flow runs `setup_directories` before anything
writes into the config dir, and recreates the systemd unit via
`ensure_systemd_service_installed` when
`/etc/systemd/system/<service>.service` is missing — while leaving an
existing unit untouched so operator customizations (e.g. a non-default
`FRONTEND_PORT`) survive normal updates. A box whose operator deleted
`/etc/pulse`, the unit file and the binary symlink but kept
`/opt/pulse/bin/pulse` takes exactly this path ("Reinstalling version ..."),
and previously crashed writing `system.json` into the missing config dir
when auto-updates were enabled, or — without them — printed a success
completion while `systemctl enable/start` had failed with "Unit
pulse.service could not be found" behind the unprivileged-container note
(issue #1663). `start_pulse` must never report success when the unit does
not exist at all: the installer always writes the unit file itself, even
where systemctl cannot run, so a missing unit is a broken installation
rather than an unprivileged-container quirk and must fail the run loudly.

The generated `pulse.service` unit also owns the local subscription-agent
execution identity. It pins `HOME` to the Pulse install directory and prepends
that identity's `.local/bin` plus the install `bin` directory to `PATH`, while
retaining `User=pulse` and `ProtectHome=true`. This makes a Claude or Codex CLI
installed and authenticated for the Pulse account discoverable without
exposing a root or interactive user's home and lets updates migrate the unit
contract onto existing systemd installations (#1742).

Changes to the generated units must be able to reach already-deployed boxes.
A box installed before the sandbox was widened runs the installer from a
`pulse-update.service` whose `ReadWritePaths` excludes the helper and unit
directories, so the very run that would install the corrected unit cannot
write it (EROFS) and auto-update alone would never migrate it — the
corrected unit would reach only manually reinstalled boxes. The in-app Go
update pipeline (`internal/updates` `ApplyUpdate`) cannot carry the migration
either: `pulse.service` runs as `User=pulse` under its own
`ProtectSystem=strict` with `ReadWritePaths` limited to the install and
config dirs. `install_auto_update_assets` therefore probes each destination
directory for writability up front and, when one is blocked, hands off to
`migrate_auto_update_assets_outside_sandbox`, which re-execs this same
already-signature-verified installer under `systemd-run` with the internal
`--repair-auto-update-units` entry point. PID 1 forks the transient unit, so
it starts in the host mount namespace instead of inheriting the update unit's
sandbox; the system bus stays reachable from inside that sandbox because
`ProtectSystem=` only remounts the hierarchy read-only and a read-only mount
does not block `connect()` on an `AF_UNIX` socket. The installer is copied
into the install dir before the escape because the calling unit's
`PrivateTmp=yes` hides the auto-update helper's `/tmp` copy of it from PID 1.
The escape must be inert unless it can work and must not recurse: it requires
root and a `systemd-run` on `PATH`, and the escaped run (marked by
`PULSE_AUTO_UPDATE_ASSET_REPAIR=1`) never escapes again. The generated units are
the only unit source — no checked-in reference copies of
`pulse-update.service` / `pulse-update.timer` may exist to drift from the
heredocs. The rendered-unit execution, schedule, sandbox-writability,
failure-preservation, staging-guard, atomic-unit-write, sandbox-escape
migration, refresh-behavior, and call-site wiring tests in
`scripts/installtests/root_install_sh_test.go` are the owned proof surface
for these invariants.
That same server-installer uninstall must also leave no legacy companion
footprint behind on the host: `install.sh --uninstall` removes the local
`pulse-sensor-proxy` artifacts a v5-era Proxmox host may still carry — the
binary, its systemd units, runtime/state directories, the dedicated service
user/group, and the managed `# pulse-managed-key` / `# pulse-proxy-key` entries
in root's `authorized_keys` — through one installer-owned
`cleanup_local_sensor_proxy` helper that is presence-gated (a silent no-op when
no proxy was installed). The aggressive cluster-wide authorized_keys removal and
`pulse-monitor@pam` API-user deletion stay behind the explicit standalone
`scripts/uninstall-sensor-proxy.sh`, which the installer only prints a pointer
to. The standalone helper's documented run-on-each-node path uses
`--local-only` and never invokes SSH. Its optional cluster-wide path must use
`StrictHostKeyChecking=yes` with OpenSSH's already-provisioned trust sources or
an explicit non-empty `--ssh-known-hosts` file isolated from global trust; it
must set `UpdateHostKeys=no` rather than mutate trust during uninstall, never
enroll an unknown key, and missing, unreadable, empty, or mismatched
trust must make the remote portion fail after local cleanup completes.
`scripts/installtests/root_install_sh_test.go` is the owned proof surface for
the root installer's local sensor-proxy cleanup;
`scripts/installtests/uninstall_sensor_proxy_test.go` and
`scripts/release_control/ssh_host_key_policy_test.py` own the standalone
helper's trust and behavior proof.
The agent installer's systemd path retires only the v4
`pulse-sensor-proxy-selfheal` timer, service and script, which otherwise keep
rerunning the old installer. If either unit is a symlink or an empty file,
leave the whole set alone, even if the other unit is missing. This preserves
administrator masks before any systemd call or file removal.
The installer must not stop an in-progress repair or change
`pulse-sensor-proxy.service`, the `pulse-sensor-cleanup` units, proxy
configuration, LXC configuration or SSH keys. Failure to retire the timer warns
without failing the agent install. The root `install.sh` does not do this: on a
Proxmox host it only creates a new container. Agent self-update does not run
the installer, so it does not retire the timer either.
`scripts/installtests/sensor_proxy_selfheal_test.go` is the owned proof.
That same server-installer boundary also owns release trust fail-closed: the
root `install.sh`, its generated update helper, and
`scripts/pulse-auto-update.sh` must verify downloaded release tarballs and
installer scripts against the pinned release `.sshsig` sidecars before
execution, rather than treating same-origin checksum files as a sufficient
trust anchor. The in-app updater binds to the same invariant: the only
place the Go updater fetches release artifacts is the apply pipeline in
`internal/updates/manager.go::ApplyUpdate` (the adapters in
`internal/updates/adapter_installsh.go` are plan providers only and download
nothing), and every artifact that pipeline fetches — community tarballs via
`downloadAndVerifyReleaseSignature`, Pro broker artifacts via their explicit
sidecar URL, saved before the archive because signed URLs expire — must verify
its `.sshsig` sidecar against the pinned `pulse-installer` ed25519 key
(identity `pulse-installer`, namespace `pulse-install`) and refuse to
proceed if the sidecar is missing, malformed, or fails verification. The
in-app and unattended paths must share the same trust root so the UI's
"Update now" button cannot run at a lower bar than the systemd timer.
The in-app updater checks the new server after extraction and before
backing up or replacing the installation. The download and data volumes
may prohibit execution. Under the installation lock, `ApplyUpdate` calls
`stageServerUpdate` to write and sync a private copy beside the installed
server. `selfTestNewBinaryWithOptions` runs that copy with `--version`
from the extracted release directory so the probe can read `VERSION`.
The copy must run on this host and identify the expected version and,
when required, the Pro edition. A valid signature alone cannot establish
those properties. A failed check or a cancelled installation discards the
copy and leaves the running server in place.

`TestServerInstallsTheFileItTested` and
`TestRejectedServerLeavesNoStagedExecutable` cover both package layouts,
the verification path and cleanup. The tests in
`internal/updates/selftest_test.go` and the corrupt binary case in
`internal/updates/manager_pro_update_test.go` cover the probe and the
signed download path.
The unattended auto-update path is also fail-closed on prerelease channel
crossing: `scripts/pulse-auto-update.sh` must refuse to act on any tag that
carries a semver prerelease suffix (`-rc.N`, `-beta.N`, `-alpha.N`,
`-nightly`, etc.) regardless of what GitHub's `/releases/latest` endpoint
returns, and must also honour the response's explicit `"prerelease": true`
flag. The release-selection, candidate-evaluation, and installer-invocation
layers of the script must each enforce that guard independently, so a single
miswritten upstream signal cannot cross a stable-channel install onto a
preview tag. Dedicated prerelease-refusal tests in
`scripts/installtests/pulse_auto_update_test.go` are the owned proof surface
for that guard.
Unattended release discovery must bind a stable-shaped tag to explicit JSON
`draft=false` and `prerelease=false` in the same complete top-level release
object. Whitespace, key ordering, nested/body data, sibling objects, truncated
or concatenated documents and partial failed HTTP output cannot establish
maturity. The list remains highest-version-first; its fallback must be a
complete independently confirmed `/releases/latest` object, never a redirect
alone. Missing `jq` stops before transport. Both HTTPS API reads ignore ambient
curl configuration and have five-second connect/twenty-second overall bounds.
`TestAutoUpdateReleaseMetadataAdmission` and
`TestAutoUpdateReleaseMetadataRequiresParserBeforeTransport` in
`scripts/installtests/pulse_auto_update_test.go` own this proof. Signature,
edition, consent, backup, service-restoration and installation gates remain
separate and unchanged.
### Manual update channel admission (7 October 2026)

The installed `update` helper selects a saved release channel only from one
complete `system.json` object and its top-level `updateChannel`. Missing, null
or empty channels retain the stable default; recognised strings are trimmed
and case-normalised. Nested or quoted settings cannot opt into RC. Malformed,
multiple, non-object or unknown-channel configuration, a non-regular path or
missing jq stops before downloading or executing the installer, with explicit
`--stable`/`--rc` recovery guidance and no configuration rewrite. A missing file
retains the default. Explicit existing selectors (including `--prerelease`)
and the existing source-build marker keep precedence over saved configuration.
The helper forwards both parsed channels explicitly, including the stable
default for an existing file, so the containing installer cannot reinterpret
that same configuration through its older saved-preference reader.

The helper fetches its installer and signature separately with ten-second
connection and sixty-second whole-request limits, without implicit retries.
Curl's first `-q` option disables ambient configuration, which otherwise could
introduce retries beyond those limits. Cleanup is armed before either temporary
input is allocated, so failure of the second allocation also removes the first.
A failed or partial download stops before signature verification or installer
execution; signature failure still forbids execution. Saved settings remain
untouched, and failed bootstrap cannot print the successful-update message.

`TestRootManualUpdateDownloadDeadlines` executes the emitted helper with a real
SSH verifier and modelled transport/allocation faults. Six controls cover both
partial-download timeouts, both allocation failures, invalid signatures and a
successful signed bootstrap. They require the deadline/config-isolation options,
no request replay, temporary-input cleanup and saved-configuration preservation.
They do not measure live network deadlines or establish installed/native recovery.
The native systemd proof's closed transport adapter separately admits this exact
manual-helper envelope alongside the existing unattended envelope. Its registered
portable control runs the actual emitted helper and real verifier through that
adapter, and rejects altered deadlines, retries or TLS options without online
fallback. This preserves the hosted manual-recovery consumer, not native acceptance.

Configuration-backup publication verification also uses the existing serial
per-control runner. All twelve current methods are required, all discovered
future methods run, and each retains the thirty-second execution bound. A
single cumulative suite budget must not cut off the final safety control.
The Python controls' own ten-second shell bounds and every backup assertion
remain unchanged; no host-contention diagnosis or production deadline change
follows from a cumulative harness timeout.

`TestManualUpdateChannelAdmission` generates and executes the actual helper
against local transport fixtures and genuinely signed installer/sidecar bytes.
It checks final arguments and the actual installer channel-selection functions,
pre-download refusal, configuration preservation, selector/marker precedence
and signature rejection. This is bounded source
acceptance, not installed upgrade, native service restoration or published
release acceptance. The installer, archive, signing, rollback and service gates
remain unchanged.

That same boundary also owns operator-facing management entry points for
existing self-hosted installs: the installer's printed update/reset/uninstall
commands and the active install or upgrade docs must route supported
systemd/LXC servers through the installed local update helper (`/bin/update`
or the service-scoped equivalent), rather than telling operators to pipe a
freshly downloaded installer into `bash`.
The local dev-runtime launcher and dependency manifest floor now sit on that
same installability boundary.
`scripts/hot-dev.sh` and `scripts/hot-dev-bg.sh` are the canonical owned entry
points for a coherent local Pulse runtime, so frontend shell health, proxy
health, backend health, and listener ownership diagnostics may not drift into
ad hoc shell snippets or undocumented operator lore outside those scripts.
The managed launcher must tolerate a canonical dev environment file that does
not yet contain `PULSE_MOCK_MODE`. Missing mock-mode configuration falls back
to the existing environment/default instead of terminating under `set -e`;
`scripts/tests/test-hot-dev-runtime.sh` pins this startup contract.
Root and frontend workspace dependency manifests, their lockfiles, the
frontend build config, and the Go module graph are canonical inputs to that
developer/runtime bootstrap. Changes to `package.json`, `package-lock.json`,
`frontend-modern/package.json`, `frontend-modern/package-lock.json`,
`frontend-modern/vite.config.ts`, `go.mod`, and `go.sum` must remain governed
with that entrypoint boundary rather than floating as unowned dependency or
build-runtime drift.
Security-driven lockfile bumps for packages shipped in the release frontend
are part of the same governed bootstrap input even when the package manifest
range already permits the newer version; the lockfile must identify the
resolved package version and integrity that the release build will actually
consume.
Build and Test and Core E2E must admit both pushes and pull requests for
`release/v*` trains as well as main. A release proposal must not appear
qualified merely because documentation and boundary checks passed while the
branch filters excluded build, dependency-security and applicable E2E checks.
Existing path filters and per-job requirements remain in force; branch admission
is not evidence that those jobs executed or passed.

Frontend dependency-security changes use their own proof route rather than
borrowing the local dev-runtime orchestration tests. The canonical
`.github/workflows/build-and-test.yml` frontend job must run the complete
`npm audit` after a clean install, through `scripts/npm-audit-retry.sh`. The
production-only `npm audit --omit=dev` is deliberately not on that
per-pull-request path: it audits a subset of the same packages, so it can only
report a subset of the same advisories under the same blocking rule, so a
production step could never block a change the complete audit lets through. The dev-versus-production split
is reported instead by the scheduled `npm-audit` job in
`.github/workflows/security-scan.yml`, which covers every npm workspace and
informs rather than blocks delivery. That runner exists because
`npm audit` exits non-zero both for a real advisory and for an unreachable
advisory endpoint: on 2026-09-03 registry.npmjs.org returned 503s and timeouts
for over an hour and no pull request could land, including changes that touch
no JavaScript. It separates the two, and decides whether a finding blocks the change by
whether the change moves the dependency graph. A conclusive result is
acted on immediately and any vulnerability at any severity is a finding, even
if the same response also carries a transport error, so a severity threshold
must never be introduced; only an unreachable endpoint is
retried. A nonempty package-finding map or any positive integer
summary count must fail immediately, even when the total is missing or
contradicts that evidence; a later response must not replace a known finding.
A clean verdict requires the same audit command to exit zero, all six known
summary counts to be integer zero, no endpoint error and an absent or empty
package-finding map. A zero summary written before a nonzero exit or signal
is unavailable evidence, not a clean audit. Positive findings still take
precedence even when the command exits zero or is stopped; they must not be
retried in search of a different verdict. Diagnostics retain the observed
command status without attributing an unknown signal initiator. Booleans,
strings, nulls, negative counts and partial summaries are not zero-finding
evidence. Without positive evidence, malformed reports retain the existing
bounded outage policy, never a clean verdict. Summary diagnostics may print
only validated nonnegative integer counts (or `unknown`) and the package-record
count, not raw metadata strings capable of emitting workflow commands.
Finding diagnostics must use that same captured JSON response, never
a second registry request: such a request could hang outside the watchdog or
describe a different verdict. Logs retain the affected package, severity,
range, locked paths, advisory source/title/link and fix availability through
allowlisted, JSON-escaped fields, not arbitrary registry text or transport-error
details. Missing package-level detail leaves the vulnerability failure intact;
it must not trigger another request. `scripts/tests/test_npm_audit_retry.py`
executes changed-second-response, missing-detail, escaping and single-request
fixtures, including production argument forwarding and findings accompanied by
transport errors, positive package/severity evidence with missing or zero
totals, malformed zero summaries under both outage modes, failed/signalled
zero summaries, zero and positive reports written before a real watchdog stop,
and metadata annotation injection. The stdlib-only audit supervisor and report
classifier run with Python isolated/no-site startup (`-I -S`): caller-local
modules, `PYTHONPATH`, `PYTHONHOME` and site hooks must not execute or replace
the captured report's interpretation. Synthetic startup-hook and local-JSON
shadow controls retain positive findings and unavailable evidence, while clean
reports and literal audit arguments remain usable under the same environments.
This does not isolate npm itself or change the selected Python executable,
severity policy, retries, deadlines or process-group cleanup.
The shell smoke provider models a clean
report with exit zero and findings with exit one, like npm's terminal contract.
Retrying is bounded by wall clock and not by attempt count alone,
because npm's own `fetch-timeout` defaults to five minutes and it retries
internally: on 2026-09-04 three attempts against a hanging endpoint ran for
10m56s and cancelled the Frontend job at its own timeout with every test
already passing, so a green run was reported as a failed required check. Each
attempt is therefore bounded, npm's internal retry loop is disabled in favour
of the runner's own, and the sequence stops at a total deadline. That budget
must stay well inside the job timeout; it may never be raised to the point
where an unreachable endpoint can consume the job. When retries are exhausted,
by attempt count or by budget, the run fails if the change touches
`frontend-modern/package.json`, `frontend-modern/package-lock.json`, or the
runner itself, because then the answer is genuinely unknown and the runner may
never be relaxed under cover of its own tolerant mode, and warns without
failing when it does not, because the dependency graph is then identical to its
base commit. The same split governs a finding. A change that moves the graph,
or edits the runner, fails on any finding. A change that leaves
`package.json` and `package-lock.json` untouched warns instead, still printing
every finding, because any advisory it sees is one its base commit already has
and only a dependency change can remove it. Only `NPM_AUDIT_REQUIRE_RESULT=false`
selects that mode; an empty or unrecognised value keeps the strict verdict. On
3 October 2026 the unpatched `braces` advisory `GHSA-vfj7-8cjw-p6xm`, reached
only through the dev-only `tailwindcss` 3 and `jscpd` 4 chains with a clean
`--omit=dev` audit, failed the required Frontend check on every open pull
request, Go-only ones included, which made nothing safer and blocked every
fix. Advisories against unchanged dependencies are owned by the jobs that audit
the graph as it stands: the scheduled `npm-audit` scan and the daily
`dependency-advisory-watch.yml`, which keep the strict default and fail on any
finding, and Dependabot security updates;
`scripts/tests/test_dependency_advisory_watch.py` runs the real runner with the
watch's own environment and proves an advisory that only warns a pull request
fails the watch.
`scripts/tests/test-npm-audit-retry.sh` and
`scripts/tests/test_npm_audit_retry.py` pin that split, including that a real
advisory fails whenever the graph moves or the mode value is not exactly
`false`, that an inherited advisory warns and is still named, that an
unparseable or unrecognised report is never read as
clean, and that neither a hung attempt nor an exhausted budget can outlive
its bound. Both fake-provider suites own their default timing controls rather
than inheriting a caller's shortened or exhausted budget. Python's hostile-env
controls exercise both exact single-request advisory verdicts and the real
shell fixture, including its explicit hung-attempt and total-deadline cases.
This fixture isolation does not change the production runner, retry budget or
audit verdict, and cannot establish the cause of an earlier extra invocation.
`frontend-modern/src/security/__tests__/dependencySecurity.test.ts`
pins the known safe floors for advisories remediated by commit `6ba85a185`,
including DOMPurify `GHSA-55q2-fjhq-7xh7`, brace-expansion
`GHSA-mh99-v99m-4gvg` and `GHSA-rgw5-rvv9-x895`, and nanoid
`GHSA-2v37-7h3g-55p8`. The same floor test requires every locked browserslist
copy to be at least `4.28.7`, closing the unbounded-query-cache
`GHSA-c83g-rgw3-j3cx` and untrusted-custom-stats
`GHSA-73wf-gq98-2v4g` advisories, while
`scripts/installtests/build_release_assets_test.go` prevents either CI audit
gate from being removed silently. A later advisory must advance these floors
and its sanitizer or dependency-specific regression proof together; audit
suppression is not a valid closure.
Security-driven Go module graph bumps follow the same rule: `go.mod` and
`go.sum` must move together when a reachable vulnerability is remediated, and
the slice must carry direct vulnerability or dependency-floor proof so the
release and local dev runtimes consume the intended module graph rather than a
stale transitive floor.
When the managed launcher reports runtime status, it must tell operators which
browser URL to use and whether the frontend shell, proxied API path, and
direct backend health endpoint all agree, instead of leaving `5173` versus
`7655` interpretation to manual inference from whichever process still happens
to be listening.
Changes to `scripts/hot-dev.sh` and `scripts/hot-dev-bg.sh` must therefore
stay on their own direct dev-runtime orchestration proof path instead of
piggybacking on installer proof coverage for unrelated deployment scripts.
That same dev-runtime helper boundary also owns trusted-host behavior for the
developer agent deploy wrapper: `scripts/dev-deploy-agent.sh` may TOFU new SSH
targets, but it must persist host keys in a known_hosts file and fail closed
on host-key changes instead of disabling verification with
`StrictHostKeyChecking=no`.
That same dev-runtime orchestration boundary also owns watcher stability for
the managed local stack: `scripts/hot-dev.sh` may only rebuild the backend for
runtime Go sources, not `*_test.go` churn, and it must suppress `pulse` binary
change events produced by its own successful managed rebuilds, managed backend
restarts, or startup build through shared watcher-state markers rather than
per-subshell timing alone. Parallel watcher streams must not start duplicate
managed rebuilds for the same backend artifact change.
That same boundary also owns backend-liveness recovery, not just process-
existence. The managed health monitor in `scripts/hot-dev.sh` must probe
`http://127.0.0.1:${PULSE_DEV_API_PORT}/api/health` in addition to checking
that a `./pulse` process exists, so an alive-but-unresponsive backend (hung
goroutine, panic-recovery loop, port-bind failure with the process still
running) is detected and restarted instead of leaving the dev frontend
talking to a dead listener. Two consecutive missed health probes must trigger
a managed kill and restart of the unresponsive process only after the managed
backend startup/restart grace has elapsed; the monitor must not kill a backend
merely because the server has bound its listener before the HTTP health route
is ready.
That same watcher boundary also owns backend-served demo coherence:
`internal/api/frontend-modern/dist` changes must trigger a managed backend
rebuild so the `go:embed` frontend on `:7655` cannot drift behind a freshly
synced embedded frontend bundle.
Otherwise unrelated parallel test edits or hot-dev's own binary output can
tear down `7655`, produce transient `5173` proxy failures, and undermine the
canonical browser-runtime proof path.
That same shared helper boundary now also owns browser-versus-API request
truth inside Playwright helpers. `tests/integration/tests/helpers.ts` may
offer request trackers for browser-shell contract proofs, but those helpers
must observe page-originated traffic only and must not blur browser runtime
requests together with `page.request` or other direct API helper calls.
Provider inventory fixtures must own every inventory input consumed by their
journey. `tests/integration/tests/vmware-workload-fixture.ts` serves its canonical
REST snapshot with a mocked empty socket so a live frame cannot replace its VM
identity during drawer inspection. Its resource-detail and exclusion-integrity
browser proofs exercise read-only context and retain provider-admin prohibitions.
This synthetic fixture does not establish live vCenter or websocket acceptance.

The shared authenticated browser fixture must not report the default mock
runtime ready from inventory alone while historical chart initialization is
still running. When Core E2E requests the default mock-readiness gate, the
helper must also prove that storage-pool and physical-disk history cover the
suite's deepest seven-day chart window. The compose harness must seed that
same seven-day window by default instead of forcing every parallel shard to
build unrelated 90-day preview history.
Core E2E must admit that same authenticated default fixture once, through
`tests/integration/fixture-readiness.config.ts` and its dedicated spec, after
container startup and before either test tier. An absent opt-in, incomplete
inventory or insufficient pool/disk history fails the shard before suite work;
it must not become repeated per-test setup failures. The policy lives in
`tests/integration/scripts/default-mock-readiness.mjs`, consumed by the existing
authenticated helper, with unchanged 120/180-second phase waits and history
depth. Admission has no retry or ignored failure and a separate bounded report;
it does not replace later fixture checks or any product/browser assertion.
Completed stable-tier failure reports and JUnit must be uploaded before the
observational probation pass, so a later probation cancellation cannot suppress
those completed receipts. The job deadline, stable/probation selection and verdict
gate stay unchanged. `scripts/tests/test-e2e-fixture-admission.sh` covers every
required platform identity, both history scopes and depth, actual admission-spec
error/cleanup behavior, the workflow's fail-fast command and receipt ordering.
These controls prove fixture/gate orchestration, not the cause of a hosted
runtime fault, provider transience or native monitoring recovery.
Managed runtime recovery and browser bootstrap proofs therefore need to keep
helper coverage that demonstrates browser-shell request tracking remains
trustworthy when the same test also performs direct health or security-status
API probes, and that authenticated bootstrap does not fall back to the retired
Dashboard route.
That proof pack must also cover first-session helper re-entry under the managed
runtime: after the dev reset route drives the live setup wizard to Add
infrastructure, the helper must persist the current primary API token into the
runtime-state file and use that token for a later authenticated browser entry
instead of depending on leftover session storage or a dashboard redirect.
`scripts/hot-dev-bg.sh` must also supervise `scripts/hot-dev.sh` in an isolated
child session so an unexpected owner-process death cannot leave orphaned
watchers or health monitors behind. When the supervisor replaces the managed
child, it must terminate the old child process group before starting the next
one.
`scripts/hot-dev-bg.sh verify` must also establish a managed verification lock
for the duration of the proof pack, pass that lock path into the integration
runner, and keep the lock owned by the actual browser-proof process lifetime
rather than dropping it as soon as the launcher command itself exits.
That same deployment boundary now owns hosted tenant canary rollouts too.
`cmd/pulse-control-plane/main.go`, `internal/cloudcp/docker/manager.go`, and
`internal/cloudcp/tenant_runtime_rollout.go` must replace tenant runtime
containers through the canonical Docker manager, snapshot tenant data before
swap, and reconcile the control-plane registry to the live container that
actually serves traffic instead of relying on ad hoc host-local scripts that
swap containers behind the control plane's back. That snapshot-and-restore path
must be self-contained inside the shipped control-plane command rather than
depending on undeclared host binaries such as `rsync`.
across pretest, Playwright, and posttest. `scripts/hot-dev.sh` must honor that
lock by suppressing source-triggered rebuilds and manual `pulse` binary restart
churn while the owning proof process is still alive. Stale verify locks must
clear themselves automatically once the owning process exits.
That deployment boundary also owns hosted storage admission: production
control-plane deployments must mount host root and Docker runtime storage
read-only for inspection, expose explicit root/data/Docker/build-cache
thresholds, and provide `pulse-control-plane cloud audit` as the operator proof
for tenant counts, unhealthy managed containers, disk pressure, stale proof
tenants/accounts, and orphan paid hosted entitlements before GA or rollout
evidence is accepted.
That same verification contract also applies before Playwright attaches: if a
managed hot-dev session is already running when the verify lock is active, the
integration launcher must restart that session instead of silently attaching to
an old frontend process, so browser proof reflects the current branch-tip
source rather than whatever Vite shell happened to be left alive.
That same launcher boundary also owns its CLI contract: managed commands such
as `start --takeover` and `restart --takeover` must preserve the takeover flag
through the actual script entrypoint instead of silently dropping second-arg
control flow and falling back to refusal behavior that contradicts the command
the operator just ran.
That takeover contract also has to reclaim the old dev runtime, not merely
launch another wrapper beside it. When takeover is requested, the launcher
must stop the prior port-owning hot-dev session or direct listeners before the
new managed session starts, otherwise stale watchers can immediately respawn
on `5173` or `7655` and leave split ownership behind.
On macOS that same takeover boundary also includes the optional
`com.pulse.hot-dev` LaunchAgent installed by the local dev launchd helper:
managed takeover must surface that competing job in diagnostics and boot it
out before starting a new managed session, otherwise launchd can immediately
recreate the legacy `0.0.0.0` dev runtime beside the managed `127.0.0.1`
session.
That same managed dev-runtime boundary now also owns operator-safe recovery
control and browser proof. `scripts/hot-dev-bg.sh` must provide a canonical
managed-backend restart command instead of forcing operators or tests to kill
listener PIDs ad hoc, and the integration harness must be able to attach
Playwright to the browser entrypoint on `5173` rather than only the backend
port on `7655`. Recovery proof for this surface must run through the managed
browser runtime, cover both stream-only reconnect degradation and full backend
loss, bounce the real backend through the launcher contract when needed, and
prove that the shell degrades and recovers through the proxy instead of
relying on backend-only API checks that miss browser/runtime drift.
That same managed browser proof pack must also keep the desktop Proxmox Backups
layout guard, `tests/integration/tests/17-proxmox-backups-layout.spec.ts`, on
the canonical entrypoint instead of leaving that check as a hidden one-off
Playwright command. It checks that selecting an activity day keeps the
operator on `/proxmox/backups` with an `N of M backups` count, and that a
one-year activity range keeps the page inside the horizontal viewport with the
PBS servers table's trailing column inside its wrapper. The guard reads the
mock-mode estate, so against a real-mode managed runtime it skips with a
`npm run mock:on` hint rather than switching modes in place, which would clear
the runtime's active alerts. Every spec the default proof command names must
exist under `tests/integration/`: Playwright treats each path as a filter and
runs whatever still matches, so a retired spec would drop out of `dev:verify`
without failing it. `scripts/tests/test-hot-dev-bg.sh` pins the spec name
and that existence check.
That same proof pack must also keep the Patrol blocked-runtime page contract on
the canonical entrypoint, so `dev:verify` catches stale healthy-summary
regressions where the real `/ai` route would otherwise look healthy even after
the backend reports `runtime_state=blocked`.
The managed-runtime proof helper that drives those browser checks must also
wait for stable recovered ownership after backend or owner-process restarts,
not just the first transient `200` health probe, otherwise later specs can hit
`ERR_CONNECTION_REFUSED` while the supervisor is still finishing a second
recovery cycle.
That same launcher boundary now also owns the one-command verification entry
point for that proof. `./scripts/hot-dev-bg.sh verify` must prepare a coherent
managed runtime, run the canonical browser recovery proof with the managed dev
credentials and browser entrypoint defaults, and fail with ownership or health
diagnostics instead of leaving operators to remember the exact Playwright
command and env combination by hand.
That same launcher boundary also owns the managed dev auth source of truth.
`scripts/hot-dev.sh` must seed the watched runtime auth `.env` from one
canonical managed-dev credential contract before it reloads runtime overrides,
so stale quick-setup changes under `tmp/dev-config/.env` cannot silently
change the default local login between launches. Repo-root developer docs,
verification wrappers, and integration helper defaults must therefore advertise
the same managed login and treat custom dev credentials as explicit
`HOT_DEV_AUTH_*` or `PULSE_E2E_*` overrides instead of inheriting leftover auth
state from a prior session.
That same runtime override boundary also owns agent reachability coherence:
when a managed dev runtime advertises a local-interface `PULSE_PUBLIC_URL` or
agent connect URL for installed agents, a stale loopback `BIND_ADDRESS` in
runtime `.env` must be reconciled before the backend starts or restarts so
remote agents can report host telemetry instead of buffering indefinitely.
That same takeover path must remain safe on the default macOS Bash runtime and
must not tear down the operator's current shell lineage while reclaiming a
foreground `hot-dev.sh` session. When the canonical ports are already owned by
that foreground session, the managed wrapper should reclaim the occupied
listener processes without relying on Bash-4-only shell features or killing
the terminal that invoked the takeover.
That same launcher boundary now also owns the canonical repo-root developer
entry surface. `package.json` must expose the managed runtime as the default
local dev path, including explicit status, log, stop, backend-restart, and
verification wrappers, instead of requiring developers to remember
lane-specific shell paths or continue discovering the runtime through a stale
unmanaged `5173` process by accident.
That same repo-root entry surface owns the mock-mode controls. The
`mock:on`, `mock:off`, `mock:status`, and `mock:edit` wrappers in
`package.json` must delegate to `scripts/toggle-mock.sh`, which is the single
authority for the canonical `PULSE_MOCK_MODE` flag in `tmp/dev-config/.env`.
They may not reimplement the flag write inline. An inline rewrite targets the
repo-root `.env`, which `scripts/hot-dev.sh` does not consult when choosing
the data directory, so the wrapper silently fails to switch modes while
leaving the operator believing it worked. Inline `sed -i` rewrites are also
GNU-only and fail on the default macOS BSD `sed`, and an appending fallback
then accumulates contradictory duplicate flag lines on every invocation.
Any mock control advertised by the `scripts/hot-dev.sh` startup banner must
exist as a wrapper in `package.json`.
That same canonical dev-entry boundary also includes the frontend workspace
package and developer health helper. `frontend-modern/package.json` may not
advertise raw `vite` as the default `dev` command, and `scripts/dev-check.sh`
must route operators back to the managed runtime entrypoint before falling back
to process-killing folklore, otherwise the repo keeps reintroducing the same
split-ownership `5173` versus `7655` confusion through secondary entry
surfaces.
That same `scripts/dev-check.sh` helper must treat `hot-dev-bg status` as the
canonical dev diagnosis surface instead of re-deriving its own competing
frontend-versus-backend health story from ad hoc curls and process scans. Any
secondary checks it adds should be clearly subordinate to the managed runtime
ownership and health report, and unhealthy runtime guidance must point back to
the repo-root managed controls such as `npm run dev` or `npm run dev:restart`.
When the frontend workspace exposes managed runtime wrappers, they must stay in
operational parity with the repo-root entry surface for the canonical controls:
start, status, logs, stop, restart, managed backend restart, verification, and
the explicit foreground escape hatch. The only intentionally narrower frontend
workspace exception is the named `dev:frontend-only` raw Vite escape hatch.
That parity may not be maintained by duplicating raw script paths in two
package manifests. `frontend-modern/package.json` must delegate those managed
commands back to the repo-root npm wrapper surface so the workspace-local entry
points cannot silently drift away from the one canonical operator contract.
That foreground escape hatch contract also applies to `scripts/hot-dev.sh`
itself: its self-description and usage guidance must point operators back to
the canonical managed `npm run dev` path for normal work and reserve
`hot-dev.sh` for explicit foreground/manual troubleshooting.
That same self-description rule applies to `scripts/hot-dev-bg.sh`: even
though it is the managed control surface underneath the wrappers, its usage
guidance must still point operators to the canonical repo-root `npm run dev`
entrypoint for routine startup and label raw subcommands as secondary
troubleshooting controls instead of teaching direct script invocation as the
primary habit.
That operator-guidance rule also applies to the managed launcher's recovery and
diagnostic messages: when `hot-dev-bg` tells users how to start, restart,
verify, supervise, or inspect the routine local dev runtime, it must route them
to the repo-root `npm run dev`, `npm run dev:verify`, and `npm run dev:logs`
wrappers instead of teaching direct raw script invocations for those day-to-day
flows.
That same wrapper rule also applies to the managed recovery-proof docs in
`tests/integration/README.md`: when those instructions tell operators how to
bounce or verify the local managed runtime, they must use the repo-root wrapper
surface such as `npm run dev:backend-restart` instead of documenting raw
launcher commands directly.
That same operator-clarity rule applies anywhere the repo names a local browser
target. Docs that refer to the backend-served standalone or docker UI on
`http://127.0.0.1:7655` or `http://localhost:7655` must label it explicitly as
the embedded frontend or test/standalone UI. They may not present `7655` as
the generic local Pulse browser target in a way that can be confused with the
managed hot-dev shell, whose canonical browser entrypoint remains
`http://127.0.0.1:5173`.
That same browser-target rule applies to the integration harness defaults.
`tests/integration/playwright.config.ts` and the shared integration browser/API
helpers may only fall back to `http://localhost:7655` after honoring an
explicit base URL, runtime-state file, and any active managed `hot-dev`
session. If `hot-dev-bg` is already running, ad hoc Playwright/browser helpers
must prefer the managed shell on `http://127.0.0.1:5173` instead of silently
teaching the backend port as the default local browser target.
When both `PLAYWRIGHT_BASE_URL` and `PULSE_BASE_URL` are set, the shared
browser helper must treat `PLAYWRIGHT_BASE_URL` as the browser truth and leave
`PULSE_BASE_URL` available for backend-oriented health checks and setup
traffic, so split browser/backend proof can target fresh frontend code without
rewiring the API-side contract.
The Playwright managed-local-backend harness is part of that same canonical
integration runtime boundary. `tests/integration/scripts/managed-local-backend.mjs`
must seed a per-run audit signing key for local proof startup, while honoring
explicit `PULSE_AUDIT_SIGNING_KEY` or deterministic `PULSE_E2E_AUDIT_SIGNING_KEY`
overrides, so the runtime audit logger can remain fail-closed without breaking
managed local backend tests.
That same integration-README ownership includes the retired local commercial
trial probe guidance. The snapshot-clean trial instructions for
`tests/integration/scripts/retired-trial-acquisition-contract.sh` must describe
`POST /api/license/trial/start` as retired in ordinary self-hosted v6 and must
expect `404` plus unchanged entitlements. The reused-instance browser-proof
entry in `tests/integration/README.md` must carry that same retired-route
posture, so the shared trial-start docs guard can auto-discover that README
alongside the rest of the governed trial-start surface instead of relying on
README-only fallback checks. That README must also keep the named Pulse Pro
browser proof, `tests/58-self-hosted-trial-rate-limit-ui.spec.ts`, on the
owned paid-prompt surface so the user-facing no-trial-CTA proof does not drift
into an orphaned integration spec. The eval-pack metadata in
`tests/integration/evals/scenarios.json` must carry those same anchors for the
`retired-trial-acquisition` scenario description, so deterministic and agentic trial runs
inherit the same canonical contract wording instead of teaching a drifted
summary path.
Playwright-driven public/commercial specs that support scenario-specific
endpoint overrides such as `PULSE_CLOUD_BASE_URL` or
`PULSE_COMMERCIAL_BASE_URL` must layer those values through that same shared
route helper instead of duplicating `PLAYWRIGHT_BASE_URL` versus
`PULSE_BASE_URL` precedence locally.
That defaulting rule must live in one shared integration helper rather than
being duplicated between config and helper files, so future browser-target
changes cannot leave Playwright navigation and browser/API helper calls
disagreeing about whether the managed shell or embedded frontend is canonical.
That runtime-guidance rule also applies to successful launcher startup output:
`hot-dev-bg` must identify `http://127.0.0.1:5173` as the browser entrypoint
and present `7655` as the managed backend dependency, rather than advertising
frontend and backend URLs as if they were equal browser targets.
The managed repo-root `npm run dev` path must also be self-healing at the
launcher layer: `hot-dev-bg` may not treat a detached `hot-dev.sh` child as
sufficient management. The default managed runtime must supervise that child
and restart it when the owner process exits unexpectedly, so a killed or wedged
foreground owner does not leave both `5173` and `7655` down until a human
notices.
That self-healing guarantee must be covered by the canonical managed browser
proof pack as well: `dev:verify` must prove backend-bounce recovery,
owner-process-death recovery, and the Patrol blocked-runtime page contract on
the browser entrypoint, rather than leaving supervision and Patrol-shell drift
to shell-only smoke tests.
The same wrapper-first rule applies to launcher help text: `hot-dev-bg` usage
output must present the repo-root npm entrypoints first and reserve raw
subcommands as secondary script-local controls for direct troubleshooting.
That same dev-runtime helper boundary also includes the auxiliary operator
controls that start, stop, restart, or recover local development. The repo-root
Makefile targets, `scripts/toggle-mock.sh`, and `scripts/clean-mock-alerts.sh` must
route through the managed runtime control plane when they are operating on the
local dev stack, instead of resurrecting lane-local `hot-dev.sh` or raw Vite
process management through separate shell folklore. For Makefile targets, that
means dispatching through the canonical repo-root npm wrappers (`npm run dev`,
`npm run dev:lab`, `npm run dev:status`, `npm run dev:status:lab`,
`npm run dev:restart`, `npm run dev:restart:lab`,
`npm run dev:backend-restart`, `npm run dev:verify`,
`npm run dev:verify:lab`, `npm run dev:stop`, `npm run dev:foreground`, and
`npm run dev:foreground:lab`) rather
than shelling directly into `scripts/hot-dev-bg.sh`.
When `scripts/clean-mock-alerts.sh` needs to quiesce a local dev runtime, it
must stop the managed session through `hot-dev-bg` before touching legacy
compatibility services, and its operator recovery guidance must point back to
the canonical repo-root `npm run dev` and `npm run dev:foreground` controls
instead of treating `pulse-hot-dev` service management as the primary dev path.
That same rule now extends to the macOS auto-start surface. The launchd helper
may not boot a separate legacy foreground runtime beside the managed dev stack:
`scripts/dev-launchd-wrapper.sh`, `scripts/dev-launchd-setup.sh`, and the
generated `com.pulse.hot-dev` LaunchAgent template must supervise the same
managed `hot-dev-bg` control plane, so login-time auto-start, crash restart,
and takeover diagnostics all operate on one runtime model.
That same launchd helper must also advertise the canonical managed runtime
controls as its primary operator surface. After installation it should point
developers back to the browser entrypoint on `http://127.0.0.1:5173` and the
repo-root `npm run dev`, `npm run dev:restart`, `npm run dev:status`, and
`npm run dev:logs` commands for daily use, while keeping raw `launchctl`
commands clearly secondary as LaunchAgent maintenance operations.
When Git has already supplied an executable `scripts/dev-launchd-wrapper.sh`,
the setup helper must leave its mode untouched so installation works from
shared checkouts where the developer can write content but cannot change file
modes. It may add the executable bit only when the wrapper is not executable.
That shared `scripts/install.sh` boundary must also keep one canonical service
argument builder for the runtime flags it persists. Token-bearing install
paths, token-file systemd paths, wrapper-script launches, and later service
materialization must all derive their flag set from the same installer-owned
argument item list instead of rebuilding overlapping `--url`, `--token`,
feature toggles, identity flags, and disk-exclude transport in separate shell
blocks.
That shared `scripts/install.sh` boundary must also stay aligned with the
canonical auto-register contract: when the installer performs Proxmox
auto-registration after creating a local token, it must submit that token
completion on the canonical /api/auto-register contract using the canonical
`tokenId`/`tokenValue` payload shape and the explicit `source="script"`
marker, that marker must stay exactly `script` rather than a lane-local alias,
the node `type` must stay on the supported `pve` or `pbs` set,
the `tokenId` must stay on the canonical Pulse-managed
`pulse-monitor@{pve|pbs}!pulse-<canonical-scope-slug>` identity matching the
selected node type, and the locally created Proxmox token name must stay on the same
deterministic Pulse-managed `pulse-<canonical-scope-slug>` contract used by the
other v6 registration callers instead of appending timestamp or rerun-local
entropy,
and it must fail closed unless the response comes back on the canonical
`status="success"` plus `action="use_token"` completion shape. That same
installer response handling must also use the returned canonical
`nodeId`/`nodeName` identity instead of continuing to report the caller's local
hostname after Pulse stores a disambiguated node record.
When Proxmox is only auto-detected rather than explicitly profile-pinned, that
same installer-owned boundary must enable Proxmox without persisting a forced
`--proxmox-type` service argument. Auto mode must stay unpinned so the runtime
can detect and register every supported local Proxmox service it finds; only
an operator-selected install profile may lock the persisted runtime to one
specific `pve` or `pbs` type.
That same installer-owned bootstrap step against `/api/setup-script-url` must
also validate the returned canonical `type`, normalized `host`, and live
`expires` metadata before using the one-time setup token, so install-time
registration cannot drift onto a stale or mismatched bootstrap response.
Install-time PVE auto-registration must also create privilege-separated
Pulse-managed monitor tokens and mirror effective ACLs to the concrete token id
rather than relying on user-only grants or shared-token inheritance. Its
`PulseMonitor` role setup must prefer `VM.GuestAgent.Audit` when that PVE 9+
privilege is available (omitting `VM.GuestAgent.FileRead`, which Proxmox cannot
path-restrict), and fall back to legacy `VM.Monitor` only when the guest-agent
privilege probe is unavailable. That same install-time token creation must extract the token
secret deterministically: it must request the machine-readable
`pveum ... --output-format json` form first and parse the `value` field,
falling back to the legacy box-drawing table layout only when an older pveum
rejects the JSON flag — matching the hardened web-setup render path
(`internal/api/configapi/setup_script_render.go`) so token capture does not silently fail
or mis-parse when pveum's table formatting drifts across versions/locales.
`scripts/installtests/root_install_sh_test.go` is the owned proof surface for
that install-time extraction, and it must run the installer's token block as
`auto_register_pve_node` calls it: a function whose local variable shadowed the
caller's result name left every install with an empty token while text checks
passed. Re-running the installer regenerates an existing token in place and
falls back to remove-and-add only for a `pveum` without `--regenerate` or a
token that already expired. When Proxmox refuses, the installer prints
Proxmox's own reason, bounded and without control characters, and names Manual
Token Setup. A
non-empty `expires` field alone is not sufficient; the installer must reject
bootstrap responses whose expiry is already in the past. That same bootstrap
consumer must also fail closed unless the runtime-owned setup metadata is
present and coherent: installer-side Proxmox auto-register must reject missing
or mismatched `url`, `scriptFileName`, `command`, `commandWithEnv`, or
`commandWithoutEnv` fields instead of treating `/api/setup-script-url` as a
setup-token-only side channel. It must also require the canonical
token-bearing `downloadURL` and masked `tokenHint` fields, so the installer is
validating the same full bootstrap artifact contract as the governed settings
surface instead of accepting an older reduced response shape. Those installer
checks must also validate command transport coherence, not just field presence:
the returned token-bearing commands must reference the canonical setup-script
URL and carry the setup token through the governed root-or-sudo wrapper, while
the preview `commandWithoutEnv` transport must stay on the same canonical URL
without leaking the setup token back into the non-secret path. That bootstrap
request itself must stay on the real setup-script-url auth boundary too:
install-time Proxmox auto-register must not model `/api/setup-script-url` as a
setup-token-authenticated endpoint or depend on scraping a plaintext
`.bootstrap_token` file just to call it. The supported operator retrieval path
for first-session bootstrap is `pulse bootstrap-token`, and runtime bootstrap
token persistence must stay encrypted at rest.
Root installer completion output, LXC post-install guidance, and copied
first-session setup instructions must also route operators through
`pulse bootstrap-token` with the correct runtime data directory instead of
printing or instructing users to `cat` `.bootstrap_token`, because the file is
an encrypted persistence artifact rather than the raw setup token.
Any such instruction that an operator runs through `pct exec` must additionally
name the binary by absolute path. `pct exec` runs with
`PATH=/sbin:/bin:/usr/sbin:/usr/bin`, which excludes the `/usr/local/bin` link
the installer creates, so a bare command name fails with exit 127 at the
operator's very first step. Routing an operator to a correct but unresolvable
command does not satisfy this contract.
That same bootstrap artifact contract must now be backend-owned as one
canonical install artifact model rather than a handler-local bootstrap struct
plus a second response envelope. Shell downloads, setup-script-url responses,
and rerun guidance must all read from that same backend artifact shape.
Generated PVE and PBS setup-script bodies must also render through shared
backend install helpers instead of a handler-local shell template engine in
`config_setup_handlers.go`, so installability ownership stays at the shared
artifact/render boundary rather than inside one route handler.
That same post-install discovery refresh path must treat discovery string
errors as compatibility-only output derived from canonical structured runtime
errors, so setup/install handlers do not become a second owner of legacy
discovery payload state.
That shared `scripts/install.ps1` boundary must also stay under explicit proof
routing on both sides instead of relying only on broad installer-script
coverage: Windows installer changes must continue to carry the direct
`windows-agent-installer-runtime` lifecycle proof together with the direct
`deployment-script-runtime` installability proof.
That same installability proof rule also applies to
`scripts/install-container-agent.sh`: changes to the container-agent installer
must stay on the direct `deployment-script-runtime` proof path instead of
relying only on broad script ownership.
That same rule also applies to `scripts/pulse-auto-update.sh`: changes to the
unattended auto-update script must stay on the direct
`deployment-script-runtime` proof path instead of relying only on broad script
ownership.
That Windows installer boundary must also stay aligned with token-optional
Pulse deployments: when the server does not require API tokens, the installer
must accept a missing token and persist service arguments without `--token`
instead of advertising an optional-auth install path that still fails local
parameter validation.
The same Windows installer boundary must also preserve profile-target parity
with the governed settings surface: when PowerShell install transport sets
`PULSE_ENABLE_PROXMOX` and `PULSE_PROXMOX_TYPE`, `scripts/install.ps1` must
validate and persist those Proxmox flags into the service command line rather
than discarding the selected profile at install time.
That same Windows installer boundary must also preserve governed transport and
runtime toggles from the settings surface: when PowerShell install transport
sets `PULSE_INSECURE_SKIP_VERIFY` or `PULSE_ENABLE_COMMANDS`,
`scripts/install.ps1` must persist those settings into the service command line
instead of dropping TLS-mode or command-execution intent on Windows installs.
`PULSE_ENABLE_FAILURE_LOGS` (or `-EnableFailureLogs`) follows the same rule
and persists `--enable-failure-logs`. An update that names neither keeps the
flag when the existing service command line has it.
The same insecure-TLS boundary must also affect installer-owned network calls:
when `PULSE_INSECURE_SKIP_VERIFY` is enabled, `scripts/install.ps1` must use
that relaxed certificate policy for its own agent download and uninstall
deregistration requests so self-signed deployments do not fail before the
persisted Windows service ever starts.
Windows installability proof must also verify the installed service's local
readiness endpoint, not just SCM `Running` state: the Windows service runtime
must start the shared Pulse Agent health/readiness server so `/readyz` can prove
the agent modules initialized after install. That proof must also require the
installer-advertised ProgramData log to exist and contain startup evidence,
exercise configured SCM crash recovery, replace one real agent version with a
second, and prove uninstall removes the service, binary, state, token/log
artifacts, and readiness listener. OS-reboot-capable labs use the harness's
split install/update and post-reboot/uninstall phases; hosted CI uses its full
service-lifecycle phase without rebooting the ephemeral runner.
Copied PowerShell uninstall commands must preserve that same
`PULSE_INSECURE_SKIP_VERIFY` setting so the governed deregistration request can
still reach self-signed Pulse deployments during removal.
Copied per-agent uninstall commands must also preserve the canonical agent
identity when the settings surface already knows it, so `scripts/install.sh`
and `scripts/install.ps1` do not have to fall back to local state-file recovery
or hostname lookup just to deregister the selected agent.
Those copied uninstall commands must also preserve the canonical hostname as
the fallback identity and the installer runtimes must honor it first during
lookup recovery, so removal stays bound to the selected Pulse inventory row
instead of drifting to the local machine name.
That same identity continuity must persist across later shell-managed removal:
the saved `connection.env` state must retain explicit agent and hostname
identity when install or upgrade supplied them, so offline uninstall does not
lose the selected node identity just because the runtime state file is absent.
That same saved shell artifact must now stay installer-owned as one canonical
writer/reader path: `scripts/install.sh` may not keep a heredoc writer plus a
second inline field parser for the same `connection.env` contract, because
offline uninstall must consume the same persisted install-state artifact the
installer wrote instead of reconstructing it ad hoc.
For a least-privilege service, installer ownership is physical as well as
logical: `connection.env`, the mode-0700 saved installer, and its mode-0600
SHA-256 record must be atomic root-owned files outside the collector-writable
state tree. The saved installer verifies that integrity record before loading
state. Connection recovery rejects symlinks, unexpected owners or modes, and
group/other-writable parents. Canonical `agent-id` recovery from mutable runtime
state must use the single-open, no-follow, nonblocking, bounded lifecycle
reader and reject FIFOs, devices, symlinks, and oversized content. Safe-profile
rollback snapshots and restores the root lifecycle artifacts, while successful
migration removes their stale collector-state copies.

The unsafe-identity installer probe prepares extracted shell functions before
starting its unchanged two-second execution deadline. That deadline still
covers process startup, the recovery shell and all children, and output
collection; a timed-out or over-budget result still fails. Preparation,
process-start and wait times are separate observations. A private descriptor
records only fixed shell/helper/trust/content-read phase names and the shell's
exit status, never command text or state contents, so an empty-output timeout
does not become an unsupported claim that a FIFO read blocked. These are
confined fixture observations, not historical incident or installed recovery.
`TestAgentIDRecoveryBudgetStartsAfterFixturePreparation` supplies a preparation
longer than that deadline; `TestAgentIDRecoveryReportsBlockedHelperAndStopsItsChild`
requires a real blocked helper child to be killed at the same deadline and
its last phase to be retained. The existing valid, corrupt, symlink, FIFO and
descriptor-versus-legacy controls remain gating.

For stdin installs, the saved installer source must come through the
root-trusted lifecycle binary's system-CA/custom-CA/exact-fingerprint transport
with proxies and redirects disabled, then pass the embedded-key SSH signature
check before it is installed. A curl `-k` response and a checksum generated from
that same response do not authenticate source bytes; absent authenticated bytes
means no offline copy is saved. Mutable-state token recovery uses the same
descriptor-safe reader. If only a collector-owned legacy binary exists, a
tokenless least-privilege upgrade fails closed and requests a fresh credential
instead of executing that binary as root.
That same shell-agent update recovery path must fail closed on partial
legacy process or service-unit state: a recovered URL without a recovered token
is not usable connection state and must not be logged or treated as recovered.
Fallback recovery may merge URL and token across process args, environment, and
systemd unit data, but it may report success only once both values are present;
otherwise the update command must fall through to the explicit missing-state
error instead of implying recovery succeeded. Explicit update arguments that
provide only the URL must still run legacy process/service recovery before this
decision so v5 agents without `connection.env` can recover their token and
identity.

An update can recover one token of up to 4096 printable ASCII bytes.
Internal spaces are preserved. HTTP header padding is not part of the
credential. Both the private file reader and the installer reject NUL
bytes before shell command substitution can change a token. The
private curl configuration must send that value unaltered. New tokens
supplied to the Unix installer still require hexadecimal digits.
`TestInstallSHManualUpdatePreservesSelectedProxmoxSetup` exercises the
complete selection and service rendering path with a custom v5 token.
`TestInstallSHValidatesRecoveredTokensWithoutChangingNewEnrollment` and
`TestInstallSHLegacyTokenFileMustContainOneValue` cover invalid input.
`TestInstallSHSavedTokenIsLiteral` checks the header and log redaction.

That same installer ownership now also applies to service lifecycle control:
upgrade, reinstall, and platform-specific start/restart flows may not each
carry their own stop/start command sequence for the same agent runtime.
`scripts/install.sh` must route systemd, OpenRC, SysV, and service-command
control through explicit installer-owned helpers so service behavior does not
drift by platform block.
The same canonical ownership must cover teardown and removal too: uninstall,
reinstall cleanup, and platform-specific disable/remove flows may not each
re-author stop, disable, remove, and daemon-reload sequences inline.
`scripts/install.sh` must route service teardown through shared installer
helpers so removal semantics stay consistent across systemd, OpenRC, SysV,
and service-command runtimes.
The shared recursive state remover must fail closed unless its target exactly
matches the path authorized by explicit input, platform selection, or protected
lifecycle recovery. A process-derived or collector-writable path may help find
a running service but cannot authorize root deletion; uncertain state is
retained with a repair warning.
When a collector credential remains locally, uninstall must also receive an
authenticated exact-agent success response from the canonical no-proxy,
redirect-denying CA/fingerprint lifecycle client before deleting services,
credentials, or recovery state. An unreachable or untrusted server is a
repair-required uninstall, not permission for local-only credential loss.
Once server removal is confirmed, full shell uninstall must also remove the
fixed root-owned privileged-helper activation/staging state and safe-profile
transaction archive. Those recursive cleanups require exact
installer-established helper and profile lifecycle authorities; uncertain or
mismatched paths remain intact for explicit repair.
TrueNAS boot recovery must follow the same rule: SCALE and CORE bootstrap
scripts may differ only in their service-manager adapter, while binary sync,
service-link recreation, and boot-time start flow stay on one installer-owned
renderer instead of two separate heredocs.
That same ownership rule applies to persisted service definitions: DSM, Linux,
TrueNAS, and FreeBSD service/unit files may not keep re-authoring the same
runtime contract in separate heredocs. `scripts/install.sh` must route shared
systemd and FreeBSD rc.d rendering through canonical installer-owned helpers,
with platform branches only supplying the adapter-specific inputs.
That same installer ownership must also cover completion reporting: platform
branches may not each rebuild their own health-verification result handling,
`json_event` completion payloads, or uninstall guidance. `scripts/install.sh`
must route final save-state, healthy/unhealthy status output, and completion
event emission through one canonical installer-owned helper.
FreeBSD enablement must follow the same rule: direct rc.d installs and
TrueNAS CORE bootstrap may not keep separate inline `pulse_agent_enable`
mutation logic. `scripts/install.sh` must own one canonical rc.conf enablement
snippet/helper and reuse it across runtime and boot-recovery paths. That helper
must execute the shared snippet in-process before applying it, rather than
defining the function in a throwaway subshell that leaves the enable step
silently undone.
SysV enable-on-boot registration must follow the same rule: install-time
`update-rc.d`, `chkconfig`, and manual rc.d symlink fallback may not live as a
separate inline block when teardown already has a canonical owner. The
installer must route SysV registration through one shared helper so service
registration semantics do not drift between install and removal paths.
Windows installability must follow the same rule: installer-owned state under
ProgramData must retain explicit connection identity from install or upgrade so
later PowerShell uninstall can still deregister the intended agent record when
runtime-local state is missing or stale.
The same uninstall lookup transport rule applies across both canonical
installers: when fallback identity recovery calls `/api/agents/agent/lookup`,
the resolved hostname must be percent-encoded before it is placed in the query
string.
The same copied uninstall commands must also fail closed on token-required
deployments: when auth is required, command builders must preserve the required
token contract instead of silently emitting tokenless removal transport.
The same copied Unix lifecycle commands must also preserve shell-safe argument
transport, so canonical URL, token, agent ID, and hostname values survive copy
and paste without being re-tokenized by the local shell.
The same copied Windows lifecycle commands must preserve PowerShell-safe
argument transport, so canonical URL, token, agent ID, and hostname values do
not get reinterpreted by PowerShell during uninstall or upgrade. That same
Windows upgrade transport must also quote the resolved `install.ps1` URL, so
custom canonical URLs with spaces still survive copied PowerShell reruns.
The same uninstall transport must quote that resolved script URL as well, so
Windows removal on custom canonical URLs does not regress back to unquoted
PowerShell invocation.
The same copied install commands must preserve shell-safe and PowerShell-safe
transport for canonical URL/token values, so copy-paste install flows do not
reinterpret those inputs before the installer even starts.
That same Windows interactive install transport must preserve the selected
canonical server URL in `PULSE_URL`, so a copied PowerShell install command
cannot drift back to a different prompted target after downloading the script.
When the settings surface already has a selected token, that same interactive
Windows install transport must preserve it in `PULSE_TOKEN` as well, so copied
PowerShell installs do not regress to a second credential prompt after the user
already generated the governed token.
Before a real token exists, the same interactive Windows transport must stay
prompt-based instead of exporting a placeholder token value into `PULSE_TOKEN`.
On token-optional Pulse instances, that same governed install surface must
support both valid paths: no-token transport after explicit confirmation, and
credentialed transport when the operator still generates a real token. Optional
auth may not silently downgrade the settings surface to tokenless-only mode.
For Unix-family copied host installs, the deployment-owned shell installer must
support preflight before privilege escalation: `--preflight-only` may run
without root, must check both `/api/health` and the exact
`/download/pulse-agent?arch=...` artifact for checksum metadata, and must fail
before installation if the server cannot provide that binary. Both checks must
follow redirects to the operator's final Pulse origin before deciding
reachability or inspecting checksum metadata; an HTTP redirect accepted as a
successful transport response is not the agent artifact contract.
A server may only hand out an agent binary that carries its own agent version.
Local agent artifacts are build outputs that nothing refreshes on their own, so
they go stale silently, and staleness is not cosmetic: the installer renders its
service wrapper from this server's current template, so a binary predating a
flag that template now passes fails to start and crash-loops under its
supervisor. The download path therefore refuses a binary that does not carry the
expected version, alongside the existing report-contract and signature checks.
The expected version resolves from the same source the agent build stamps in,
never from a compiled-in placeholder, because development builds carry
placeholders that no version parser accepts and those are exactly the builds
whose artifacts go stale. Refusal is loud rather than silent: a development
server answers 404 naming the stale path and the build command, and a published
release falls through to the release-asset proxy and fetches the matching
version.
The installer's own version diagnostics answer to the same identity. When it
compares the agent it downloaded against the server that served it, it compares
release identity, stripping a leading `v` and semver build metadata while
keeping the prerelease suffix, because a server built from a working tree
reports metadata the agent never carries. Comparing raw strings made the
mismatch warning fire on every correct development install, and a warning that
fires when nothing is wrong is worse than no warning: it is the only
client-side signal that a stale agent was downloaded, and one that cries wolf
gets skipped the time it is real. Token-bearing
copy-paste commands must pass credentials through ephemeral `--token-file`
transport and leave the installed service configured with the persistent
runtime token file, never a raw `--token` process argument.
The same rule governs credential repair after a server restore, token
revocation, or expiry: the Unix repair handoff must run the normal installer
preflight, pass the fresh scoped credential through a temporary mode-0600 token
file, and invoke update mode without exposing the token in the agent service
arguments. Installer completion is authenticated completion, not merely local
process health. When the post-start registration lookup returns 401 or 403,
`scripts/install.sh` must emit the structured `auth_rejected` completion and
exit 18; it must not print the normal install/upgrade success message or report
the Proxmox registration outcome as though the agent were enrolled.
That Windows installer-owned state must also be cleared after successful
PowerShell uninstall, so a removed installation does not leave stale ProgramData
identity or transport continuity behind for later lifecycle commands.
The same saved uninstall state must preserve insecure/self-signed transport
mode for both canonical installers, so an offline uninstall on a self-signed
Pulse deployment does not regress from the original operator-approved transport
policy back to strict TLS.
For the shell installer, saved uninstall state must also preserve custom CA
bundle transport so offline removal can still reach Pulse when trust depends on
an explicit `--cacert` path instead of insecure mode.
The Windows installer must preserve the same installer-owned custom CA
transport continuity: when install or upgrade ran with `PULSE_CACERT`,
`scripts/install.ps1` must validate that certificate file, use it for its own
download and uninstall-time API transport, and persist the path so later
offline uninstall can recover governed trust without falling back to insecure
mode or strict default trust.
That same installer-owned custom-CA continuity must also reach the Windows
service it provisions: `scripts/install.ps1` must persist `--cacert` into the
created `pulse-agent` service command line so the installed agent keeps using
the same governed trust chain for runtime update, remote-config, and reporting
transport instead of narrowing `PULSE_CACERT` to installer-only HTTPS.
That offline shell uninstall recovery must trigger on partial operator-supplied
context, not only when URL or token are absent, so persisted identity and
transport continuity still reload when a later uninstall command provides only
part of the canonical connection tuple.
The same copied-upgrade path must preserve canonical agent and hostname
identity when the settings surface already knows them, so rerunning the
installer for an outdated node does not reset service/runtime identity back to
ambient local machine defaults.
The same Windows installer boundary must keep uninstall deregistration aligned
with token-optional deployments: when URL and agent identity are known, the
PowerShell uninstall path must still call the canonical agent-uninstall API
without requiring an API token, adding `X-API-Token` only when a real token is
available.

`internal/api/updates.go` and `frontend-modern/src/api/updates.ts` are shared
boundaries with `api-contracts`: they are the product-facing update transport
surface while canonical payload-shape governance remains explicit in the API
contract boundary.
That shared update transport boundary must also stay under explicit proof
routing on both sides instead of relying only on generic API fallback
coverage: update transport changes must continue to carry the direct
`updates-api-surface` installability proof together with a direct
API-contract proof path.
That same governed release-promotion boundary now also owns detached agent and
installer signatures. `scripts/build-release.sh`,
`scripts/release_asset_common.sh`, `scripts/backfill-release-assets.sh`,
`scripts/release_update_key.go`, `scripts/render_installers.go`,
`scripts/release_ldflags.sh`, `Dockerfile`,
`.github/workflows/backfill-release-assets.yml`,
`.github/workflows/create-release.yml`, `.github/workflows/publish-docker.yml`,
`scripts/validate-release.sh`, and `scripts/validate-published-release.sh`
must derive the embedded update trust root and installer SSH trust root from
the governed release signing key, invoke release signing helpers from the
module-root package path so Go `internal/` boundaries stay valid in local and
CI release builds, render release installers with that pinned SSH verifier,
emit both `.sig` and `.sshsig` sidecars for shipped agent
binaries and installer assets, emit a standalone SPDX JSON SBOM for the
assembled release packet, upload those security artifacts with the matching
release packet, and make post-publication validation authenticate
`checksums.txt` and every listed artifact's `.sshsig` against the configured
`PULSE_UPDATE_SIGNING_PUBLIC_KEY`, not merely test that sidecars are present.
Validation must fail if the trust root is unavailable, if any signature is
invalid, if any published installer is absent from the authenticated checksum
manifest, if any published artifact or `checksums.txt` is missing its
`.sshsig` sidecar, if the authenticated checksum manifest contains duplicate
asset filenames or trailing fields, or if the canonical
release-packet SBOM is absent so published RC/stable downloads can keep the
updater and installer trust chain fail-closed instead of downgrading to
checksum-only trust and can publish a shareable non-image software inventory
alongside the signed binaries.
The immutable candidate builder must model macOS Developer ID/notarization and
Windows Authenticode as independent native-signing requirements rather than one
all-or-nothing platform switch. Governed RC publication may require signed and
notarized macOS agent binaries while Windows Authenticode approval is still an
externally owned bounded residual, but only when the RC packet explicitly
discloses the unsigned Windows publisher state and the Windows binaries retain
the exact-SHA candidate, checksum, detached-signature, and post-publication
digest controls. Stable publication and the stable-path dry-run must skip the
Windows native-signing lane from `v6.3.2` onward while the standing
SignPath-unavailable owner policy is active. New stable versions inherit that
state without per-version allowlist changes. Authenticode returns only through
an explicit reviewed policy/code change after the release owner confirms
production credentials and certificate authorization are ready.
`scripts/build-release.sh` must replace
only the native targets required by those independent inputs and must fail
closed when a required native-binary directory or target is absent.
Historical published-release repair must flow through
`scripts/backfill-release-assets.sh` and
`.github/workflows/backfill-release-assets.yml` or the canonical
`.github/workflows/create-release.yml` historical backfill mode, which download
the already-published packet and regenerate only the derived integrity assets
(`checksums.txt`, `.sha256`, `.sig`, `.sshsig`, and the canonical
release-packet SBOM`) from those shipped bytes instead of rebuilding binaries
from the current branch tip.
The shell-installer boundary now also owns the QNAP boot bootstrap and
teardown contract end to end: `scripts/install.sh` must persist the wrapper on
the writable data volume, write a flash-backed `autorun.sh` block that waits
for that volume before launching the wrapper, recover the same state during
uninstall, and keep the persisted boot copy aligned with updater-owned runtime
binary replacements instead of assuming `/usr/local/bin` survives reboot on
QTS/QuTS hero. Because that root is a small RAM-backed volume that can lack
the headroom to stage or hold the agent at all, the installer must stage,
install, and run the agent binary from the data volume itself, defaulting the
staging `TMPDIR` there when the operator has not chosen one, reclaiming any
pre-relocation runtime copy left under `/usr/local/bin`, and keeping the
boot-time runtime copy only for split layouts where an operator-supplied
state directory separates the stored and runtime binaries.
Before any agent artifact download or replacement, that boundary must also
prove adequate space on the effective temporary and install filesystems,
deduplicating the requirement when both paths share a filesystem and honoring
an operator-supplied `TMPDIR`. `--preflight-only` must exercise the same
storage check and report an actionable alternate-temporary-directory hint.
Generated QNAP and Unraid watchdogs must use the agent's rotating `--log-file`
path rather than an unbounded stdout append, while keeping watchdog-owned
messages independently size-bounded. Because QNAP may launch the same
persistent wrapper from both flash-backed `autorun.sh` and an installer or
upgrader, that wrapper must acquire one portable atomic singleton lock before
killing or starting an agent, track its owned child, recover stale lock state,
and remove only its own PID and lock artifacts on shutdown. Installer
verification must exercise concurrent wrapper launches and prove that they
produce one watchdog/agent pair with no orphan after termination.

The in-app updater's apply pipeline now owns a downgrade guard on the normal
apply path. A syntactically valid release asset URL can name a release older
than the running binary, so `internal/updates/manager.go` `ApplyUpdate` must
reject any resolved target version at or below the running version, on both
the community release-asset path and the Pro broker path, before any history
entry is written or byte is downloaded. Sanctioned downgrades are an explicit
opt-in through the `AllowDowngrade` request flag carried by
`POST /api/updates/apply`, never a silent side effect of a stale download
URL. The guard fails open only for versions that do not parse as semver
(development builds), which stay covered by the existing URL and channel
validation. `internal/updates/manager_rollback_test.go` and the apply handler
tests in `internal/api/updates_test.go` are the direct proof surface for this
rule.

That same updater boundary now also owns the sanctioned rollback path from
retained update backups. `RollbackToBackup` in `internal/updates/manager.go`
restores the backup directory recorded on an update history entry after
re-validating that the path still names a managed update backup on disk,
shares the single update-in-flight slot with `ApplyUpdate`, records the
rollback as its own history entry with `Action` `rollback` and a
`RelatedEventID` back to the rolled-back update, marks that source entry
`rolled_back`, streams progress through the existing update status and SSE
machinery as the `restoring` stage, and restarts through the same
exit-for-systemd path as a normal update. The transport surface is
`POST /api/updates/rollback`, admin plus `settings:write` gated exactly like
apply, and the Settings update history table in
`frontend-modern/src/components/Settings/UpdateHistorySection.tsx` is the
user-facing rollback surface. Rollback is a purely local restore: it must not
touch the Pro download broker or any edition gate, so it behaves identically
on community and Pro binaries. The rollback tests in
`internal/updates/manager_rollback_test.go`, the rollback handler tests in
`internal/api/updates_test.go`, and the route inventory pin for
`/api/updates/rollback` are the proof surface for this path.

### In-app updates install each file whole and the server binary last

`applyUpdateFiles` writes and syncs each script, agent executable and
signature beside its destination and renames it into place. Only then
does it publish the server copy that passed the pre-install check. It
never reopens the extracted server for a second copy. A failure before
the final rename leaves the previous server installed and able to retry
without restoring a snapshot. The tests in
`internal/updates/install_files_test.go` cover failed writes, publication
and startup cleanup under the installation lock.

The installation lock, snapshots, restore targets, version markers and
agent files must all belong to the running service. `utils.ResolveInstallDir`
uses an explicit `PULSE_INSTALL_DIR` first. For units that predate this
setting, it accepts the parent of `bin/pulse` only if it is the same
directory as the service working directory. Other layouts keep the
default lookup. A service can have a valid `.env` without being a legacy
Node.js installation. Check for the legacy runtime in the selected
installation. A directory error while installing bundled assets stops
the update before it replaces the server.

`TestInstallDirFollowsTheService`, `TestLegacyCheckOnlyUsesNodeFilesAtTheActiveRoot`
and `TestBlockedDownloadDirectoryKeepsTheOldServerInstalled` cover the
selection and these failure cases.

### Update snapshots never contain or replace the runtime data directory

`createBackup` and `restoreBackup` skip the install directory's `data/` or
`config/` when it holds the runtime data directory, including in snapshots
written by earlier versions. The snapshot is stored in that data directory, so
replacing it would delete live state and the snapshot itself. A bind mount of
that directory and a directory holding `PULSE_METRICS_DB_PATH` count too, and a
separately mounted directory fails the restore with its files kept. Proof:
`TestRestoreBackupKeepsLiveDataInsideInstallDir` in
`internal/updates/manager_rollback_test.go`.

### A rollback backup is complete and runnable, or it is not used

`CheckDataCompatibility` rejects a pre-v6 server before downloading it
or restoring an installation snapshot. That server cannot read the
migrated tokens and host metrics. Neither a retained executable nor
`allowDowngrade` supplies matching state. Both history reads explain the
restriction without editing the stored event. The UI links to the
recovery instructions in place of the unsafe action.
`TestRollbackRejectsAnEarlierDataFormatBeforeChangingTheInstallation` and
`TestExplicitDowngradeCannotInstallPreV6OnMigratedData` verify the two
entry points. Compatible v6 downgrades retain their original checks.

`createBackup` assembles a snapshot under a `pulse-update-` staging name, fails
the update if the server binary cannot be saved, and renames the snapshot to its
managed `backup-` name only when complete. `RollbackToBackup` refuses a backup
without that binary (HTTP `409`) and runs the `--version` check on a copy beside
the installed server, because the data directory can be mounted noexec,
before it changes an installed file. Proof: `internal/updates/manager_rollback_test.go`.

### Rollbacks restart through the same graceful shutdown as updates

`RollbackToBackup` and `ApplyUpdate` both restart through the `SetRestartHook`
trigger and keep operation admission and the installation-directory lock closed
until the process ends. The progress streams are closed before the trigger, so
an open stream cannot hold the server in its 30-second shutdown limit. Proof:
`TestRollbackRestartsGracefullyAndStaysClosedUntilThen`.

### Startup removes the staging files of an interrupted update

A process start removes `pulse-update-*` directories older than itself from the
data and working directories, which one server owns, and staged file copies beside
the installed binaries while it can hold the installation-directory lock. The
shared `/tmp` keeps the one-hour age limit. `NewManager` finishes the locked part
before it returns, so Pulse's own start-up never refuses an update or rollback as
another transaction; only the directories are removed in the background. Proof:
`TestStartupRemovesWhatAnInterruptedUpdateLeft` and
`TestNewManagerIsDoneWithTheInstallLockWhenItReturns`.

### An overnight Pro update is attempted once a night even if it kills Pulse

`runProAutoUpdateOnce` saves the attempt date before it calls `ApplyUpdate`, so a
process killed during the update does not repeat it until the window closes. Only
failures that concern the release suppress its version; a file that cannot be
written does not. Proof: `TestProAutoUpdate_AttemptIsRecordedBeforeItStarts`.

### Update history reports attempts left by a stopped process as interrupted

`ApplyUpdate` and `RollbackToBackup` are the only writers of `in_progress`
update-history entries. Both finish through `settleAndRestart`, which writes the
successful result to the journal before it announces or schedules the restart, so
a slow disk cannot let the restart overtake that write and turn a finished update
into an interrupted one. `internal/updates/history.go` loads the history once per
Pulse process, before that process can start an attempt of its own. Any entry
still `in_progress` at load time was therefore left by an earlier process that
stopped mid-attempt: an out-of-memory kill during extraction, a forced container
restart, or a host reboot (#5422). The loaded cache must report such an entry as
`failed` with error code `interrupted` and a message saying that Pulse stopped
before the update (or rollback) finished, so no result was recorded. An error
the entry already carries is kept. Update History must not show a stale
`In progress` row beside the later attempt that finished. Loading only reads: the
journal is not rewritten at startup, and the next history rewrite persists the
settled status. The interrupted message names no update stage, so update
telemetry counts the attempt as a failure of category `interrupted` rather than
attributing it to a step it cannot prove.

One kind of unfinished update is reported as `success` instead. Updaters before
v6.12.0 scheduled the restart before recording the result, so an installed
update could be left `in_progress`, and v6.12.0 then reported it as failed and
withheld its rollback. An update entry with no result, or with the `interrupted`
code, is successful only when it recorded a backup, changes the version, and its
target is the version that ran next: the following entry's `version_from`, or
the running version for the newest entry. A rollback, a retry from the old
version and a same-version runtime switch stay interrupted. Proof:
`TestUpdateHistoryReportsAnInstalledUpdateWithoutAResultAsSuccessful`.

Running two Pulse servers against
one data directory is unsupported and outside this rule. The proof surface is
`internal/updates/history_interrupted_test.go` and
`TestHandleListUpdateHistoryReportsAttemptStoppedByRestartAsInterrupted` in
`internal/api/updates_test.go`.

### Observer destination installation continuity

Unix and Windows installers accept `--observers-file` and preserve the absolute
path in the installed service command. Unix installation rejects relative,
missing, and symlink configuration paths before service mutation. The runtime
remains the final schema, permission, token-file, URL, and TLS-policy validator.
Updates recover the observer-file argument from the existing service command so
an in-place binary refresh does not silently collapse a multi-destination
installation back to primary-only reporting.

### OpenShift Helm installation is SCC-owned and socket-free

`openShift.enabled` is the chart-owned compatibility switch for installing the
Pulse server under OpenShift Security Context Constraints. It suppresses the
chart's fixed UID, GID, and fsGroup defaults while retaining non-root,
no-privilege-escalation container posture, so the namespace SCC assigns valid
runtime identities.

When `openShift.kubernetesAgent.enabled` is also true, the chart deploys one
cluster-level Kubernetes collector as a `Deployment`, creates its service
account plus a read-only ClusterRole/Binding, assigns a stable cluster agent
ID, enables Kubernetes collection, disables host collection, and omits the
Docker socket. Normal chart behavior is unchanged when the OpenShift switch is
false. The default role does not grant Secrets or `nodes/proxy`; the metrics
API is the supported OpenShift node/pod usage path, and unsupported
OpenShift-native Routes and DeploymentConfigs remain outside this slice.

`.github/workflows/helm-ci.yml` must render the profile and fail if the output
contains a Docker socket mount or fixed `runAsUser`, `runAsGroup`, or `fsGroup`
values. `scripts/installtests/build_release_assets_test.go` pins the packaged
values, templates, RBAC, render assertions, and operator documentation.

The provider MSP bundle must be installable without a prior exchange with
Pulse. `deploy/provider-msp/setup.sh` treats a blank
`CP_PROVIDER_MSP_LICENSE_FILE` as evaluation and proceeds, reporting the
two-workspace cap and printing the lease signing public key for a later licence
request. A non-empty licence path that does not resolve to a file remains a
hard failure, because that is a misconfiguration rather than a choice.

`setup.sh` resolves any blank or placeholder image variable
(`TRAEFIK_IMAGE`, `DOCKER_SOCKET_PROXY_IMAGE`, `CONTROL_PLANE_IMAGE`,
`CP_PULSE_IMAGE`) to an immutable digest from its published tag using
`docker buildx imagetools inspect`, and writes the resolved digest back to
`.env`. Operator-supplied values are left untouched. The shipped
`.env.example` must therefore carry blank image variables rather than
unfillable `@sha256:<pin>` placeholders, and a blank
`CP_PROVIDER_MSP_LICENSE_FILE`, so the default install path requires no
credentials and no correspondence. All four images are publicly readable, so
digest resolution must not assume registry authentication.

When no licence path is set, `setup.sh` self-issues a capped evaluation licence
from the Pulse licence server (`POST /v1/provider-msp/eval-license`) bound to
the lease signing public key derived from the locally generated private key,
which never leaves the host. Without this the evaluation is hollow: an
unlicensed control plane starts, but release-build client runtimes reject its
unchained entitlement leases and the client workspaces run without the
capabilities being evaluated.

Current setup code issues an evaluation only after validating the operator
configuration and confirming that every immutable provider image is reachable,
and records the fixed `setup_stage=images_ready` value. That combination makes
the stored `msp_eval` row an activation signal rather than a download-intent
signal created before the install can succeed. Setup may
include an optional evaluator email and a fixed signup-source label so support
can match an assisted paid upgrade to the deployment. Those fields must remain
optional and bounded; the request must never contain client inventory,
credentials, private keys, or free-form runtime telemetry. The returned public
evaluation licence ID may be carried in the upgrade URL as a non-secret
correlation key.

That ordering and attribution contract applies only when the request carries
the fixed `setup_stage=images_ready` marker. The immutable v6.2.1 provider
bundle predates the marker and requests its evaluation earlier, so its stored
`msp_eval` row proves issuance only, not install readiness, and remains
anonymous. Public v6.2.1 guidance must state that exact behavior. It must not
claim automatic contact correlation or post-image-ready activation until a
newer signed bundle containing the contract is published.

Self-issue must degrade rather than block. A missing signing key, an
unreachable licence server, or a response carrying no licence leaves the
install unlicensed with an explicit warning, and `PULSE_PROVIDER_MSP_SKIP_EVAL_LICENSE`
skips the request outright for air-gapped hosts. An existing evaluation licence
on disk is reused rather than re-requested. The install must never abort
because an evaluation licence could not be obtained.

### Least-privilege agent install profile

The unified agent installer (`scripts/install.sh`) offers
`--least-privilege` on standard Linux systemd hosts: a dedicated nologin
`pulse-agent` system user owns the service and state directory while the
binary stays root-owned because later installer runs execute it as root.
Docker-group membership covers socket reads, and the optional
`--grant-smart` / `--grant-pct` flags install visudo-validated,
exact-command sudoers rules with root-owned wrapper helpers wired through
`PULSE_SMARTCTL_PATH` / `PULSE_PCT_PATH`. Installability boundaries: the
flag is refused (never silently downgraded to root) on appliance platforms
and non-systemd init systems, is mutually exclusive with
`--enable-commands`, and `--update` preserves an installed profile and its
grants by reading the existing unit. A unit with an active grant sets
`NoNewPrivileges=false` because NNP blocks sudo (proven on a live systemd
host); a grantless profile keeps `NoNewPrivileges=true`. Uninstall removes
the sudoers file and helper directory. `scripts/installtests/install_sh_test.go`
(`TestInstallSHLeastPrivilegeProfile`) pins these invariants.

### Publication locks the complete release packet

GitHub release immutability is a mandatory activation control. The release
workflow must create and validate a draft, stage `release-activation.json`, and
compare GitHub's stored SHA-256 digest for that marker with the local bytes
before publication. Publication, not a later asset upload, is the irreversible
boundary. Immediately before both normal and recovery publication, an
authenticated Administration-read request to GitHub's repository immutable
releases endpoint must prove that the setting is enabled. An unavailable,
unauthorized, malformed, or disabled response fails closed while the release is
still a draft. GitHub must also return `immutable: true` after publication;
otherwise the workflow must fail and compensate the still-mutable publication
back to a marker-free draft.

`scripts/verify-github-release-integrity.sh` is the shared post-publication
check. It binds the release database ID, tag, exact source SHA, immutable state,
and single digest-bearing activation marker. Uniqueness counts every asset named
`release-activation.json`, including pending, empty, or malformed entries,
before validating the marker's metadata. Duplicate names must fail before
attestation or download; filtering out invalid entries must not make an
ambiguous inventory acceptable. The regression cases in
`scripts/release_control/verify_github_release_integrity_test.py` cover both
valid duplicates and a valid marker accompanied by a malformed duplicate.
The check then requires `gh release verify`
to validate GitHub's signed release attestation. It must then download the
activation marker from that release and require `gh release verify-asset` to
bind the exact consumed bytes to the signed release attestation. Filename,
stored digest presence, and marker JSON identity are not substitutes for this
asset proof. The source release verdict, activation-only recovery, and
`release-convergence.yml` must all use that check. Convergence must not acquire
the customer-promotion lease or mutate a floating image tag, Helm index,
paid-runtime pointer, or live environment until the check passes. Repository
release immutability must therefore be enabled before merging or running this
activation path.

Attestation policy decisions require GitHub CLI 2.97.0 or newer so signer
repository and workflow names are matched literally. The shared verifier must
also bind the downloaded `checksums.txt` bytes to the immutable release and to
SLSA v1 provenance from the exact expected source SHA while rejecting
self-hosted provenance. A manifest-bound
`release-build-provenance.sigstore.json` must itself pass the immutable release
asset proof and must verify `checksums.txt` from the exact
`build-release-candidate.yml` signer using that local bundle. Immutable
historical releases without a portable candidate bundle retain verification
against their original `create-release.yml` publication provenance. Multi-asset
download retries clear the activation marker, checksum manifest, and portable
bundle first so a partial attempt cannot poison every later retry.

### Stable v6.4.2 patch cutoff

The stable v6.4.2 packet remains centered on the infrastructure-action and SSO
administrator-boundary fixes. Its final mainline cutoff also names every
customer-visible change that landed after the initial packet preparation:
bounded security setup request decoding, accurate PBS running and incomplete
backup state, Overview-level notification retry and dismissal, canonical
Assistant command-help dialog behavior, and agent server-address migration
guidance. The cutoff also explains the Preview channel's distinct beta and
release-candidate maturity and records native systemd journal severity for the
generated Pulse service. It also records provider-scoped Proxmox identity-pin
recovery that keeps same-name estates distinct after restart, per-node Proxmox
cluster agent coverage that cannot hide uncovered members, and bounded Agent
Doctor reporting for typed privilege-helper degradation. Release-integrity
detail records authenticated Unified Agent download validation, exact-step
candidate version binding, separate GHCR authentication for Helm chart upload
and OCI provenance attestation, and the protected checkout baseline across
release automation. Packet proof must retain those outcomes before v6.4.2 can
be dispatched for publication.

### Systemd journal output preserves Pulse severity

The generated Pulse server unit keeps stdout and stderr attached to the journal,
enables `SyslogLevelPrefix`, and opts the process into the logging package's
level-aware stream writer. That writer maps zerolog warning, error, fatal,
panic, info, debug, and trace records to systemd priorities before the message
crosses the journal stream. systemd consumes the prefix, so `MESSAGE` remains
the original structured log record and `journalctl -p` plus downstream syslog
forwarding can use `PRIORITY` without a shell wrapper.

The opt-in belongs only to the generated systemd service. Container and
terminal output remain unprefixed, and the logger tees the unmodified record to
the rotating file sink and authenticated live-log broadcaster. Installer and
logging tests pin the unit directives, level mapping, and sink isolation.

### Release automation preserves protected checkout semantics

Every repository checkout in build, packaging, publication, qualification,
recovery, and deployment automation uses the reviewed immutable
`actions/checkout` v7.0.1 pin. That baseline refuses fork pull-request checkout
on privileged events unless a workflow explicitly opts out; Pulse prohibits
that opt-out and the `pull_request_target` trigger. Dependency refreshes must
update the central workflow-trust allowlist and its regression proof together,
so a routine pin change cannot silently remove this release-automation trust
boundary. `scripts/check_workflow_trust.py`,
`scripts/tests/test_workflow_trust.py`, and
`scripts/installtests/build_release_assets_test.go` pin the policy and the
release-workflow integration. The prohibition has no exception: the
closed-PR capacity cleanup runs on `pull_request` closed events, acts only for
unmerged same-repository PRs, loads its helper from the default branch, and
never cancels its own run or a merged PR's post-merge verdict runs.

### Stable promotion ships the soaked candidate, not the branch tip

The promotion resolver now compares the promoted release candidate's commit
with the dispatch head. A stable promotion may differ from its candidate only
in release metadata: `VERSION`, the Helm chart version and README, the compose
default image, `docs/RELEASE_NOTES.md`, `docs/UPGRADE_v6.md` and its shipped
docs mirror, `docs/releases/`, release-control records, this contract, and
`status.json`. Any other path refuses the promotion unless `hotfix_exception`
names active customer harm, because that content was never soaked. Since
the founder direction of 28 September 2026 minor releases (`X.Y.0`) and
patches both require a 24 hour soak (`MIN_STABLE_SOAK_HOURS` and
`MIN_MINOR_STABLE_SOAK_HOURS`); it was seven days and 72 hours. The workflow
and trigger prompts describe the hotfix exception against the same 24 hours.
A release line cut earlier keeps its own resolver's longer minimum.
`docs/release-control/control_plane.json` resolves the v6 profile's prerelease
and stable branches to `main` for the release train, and binds only the legacy
6.3.2 and 6.4.3 to 6.4.6 versions to their release lines, so the workflow
refuses a dispatch of those versions from any other branch. `scripts/release_control/resolve_release_promotion_test.py` pins the
allowlist, the drift refusal, the hotfix path, and the 24 hour minor and
patch soak;
`release_promotion_policy_test.py` pins the policy's Release Train section.

### Provider docs name the Patrol weekly summary schedule kind

`docs/MSP.md` documents that a report schedule's `kind` is `resources` or
`patrol_digest`, and that digest schedules are weekly, email-only, fleet-wide
summaries whose scope, format, and attachments the server fixes. The delivery
surface (`/api/admin/reports/schedules`) and tenant-local storage are
unchanged.

### Provider docs name POST for single-resource reports

`docs/MSP.md` and its shipped copy now give `POST /api/admin/reports/generate`
for per-client single-resource reports and say a `GET` with query parameters
still returns the report without the Pulse Assistant narrative, matching the
server, which lets only `POST` narrate. Install, upgrade and provider bundle
delivery are unchanged.
The same per-client report help distinguishes generation's `settings:read`
scope from narration's additional `ai:execute` permission for API tokens, for
single-resource and fleet PDFs alike. A token without spending authority still
gets a deterministic report, not a generation failure or an instruction to
broaden monitoring permissions. GET/CSV never narrate, while browser sessions,
server-run schedules and budgets keep their existing rules. Canonical and
shipped MSP copy must match; `docsLinks.test.ts` checks the rendered permission,
fallback and unchanged-surface guidance. The production Docs/router browser
fixture checks both API and MSP report sections on desktop and touch phone
without API requests, mutations or provider calls.

### Convergence log-reader compatibility (5 September 2026)

Scheduled reconciliation run 33939926237 failed when `gh api` refused terminal
escape sequences in an Actions job log. Credential-containment evidence now
uses `gh run view --repo … --job … --log`, whose dedicated log reader neutralises
terminal controls. It does not enable `--allow-escape-sequences`. Private logs
remain captured for marker inspection, not printed; authentication and log-read
failures retain the existing fail-closed behaviour. This changes evidence
transport only, not containment, retry budgets or promotion authority.

Verification: 27 reconciliation tests and 46 release-promotion-policy tests
passed. A read-only probe of job 101235205647 retained the expected failure text
without ESC bytes. Private containment classification and successful scheduled
reconciliation still require post-integration evidence; this is not customer
convergence or release qualification.

### 2026-09-05 — Bind hosted chart application version to release version

The hosted Helm publisher rejects a supplied application version that differs
from the chart version before emitting version outputs or packaging. Both server
and agent image defaults use Chart.AppVersion, so an exact source SHA and chart
digest alone do not prevent an override from selecting another release's images.
The normal release caller already supplies equal versions; default and release
event paths remain unchanged. This does not remove users' image value overrides.

Verification: helm_publish_version_test.py executes the actual version-resolution
shell. Four mismatches failed assertions before the fix and are rejected after it;
stable/alpha/beta/RC equal and default versions and release-event defaults pass.
All 4 tests, 7 Helm Pages retry tests and 47 promotion-policy tests pass locally.
No hosted publication or installed-image qualification is claimed.
External reference retrieved 2026-09-05: https://helm.sh/docs/topics/charts/#the-appversion-field
explains that application version is separate from chart version.

### Rehearsal event timing

`scripts/release-go-test-events.py` renders streamed Go JSON Output verbatim and
adds bounded lifecycle/resource records for the API concurrent stress test.
The worker uses pipefail; source failures remain failures and malformed event
input fails closed after draining. Event, receipt and resource collection times
are distinct. Cached events and collection overhead limit timing inference.
`scripts/release_control/internal/release_go_test_events_test.py` covers real
synthetic Go pass/skip/fail output, producer exit retention, malformed input,
allowlisted targeting and unavailable resource evidence. This is not product
qualification; see `docs/RELEASE_RESOURCE_EVIDENCE.md`.

### Rehearsal backend package timeout

The accelerated rehearsal profile runs the backend as one serial
`go test -json -p 1` process so its events stay streamed for
`scripts/release-go-test-events.py`. Go's default per-package timeout is 10m,
which the shared preflight worker exceeded on `internal/api` under ordinary
concurrent load, failing an otherwise green package with `panic: test timed
out` and no failing assertion. The worker must therefore pass an explicit
package timeout no lower than the release profile's 30m budget, overridable
through `PULSE_RELEASE_PREFLIGHT_REHEARSAL_TIMEOUT` for a deliberately
different host. Host contention must not turn a healthy candidate into a
release-gate failure, and the explicit budget must not raise any test threshold
or mask a real source failure.
`scripts/release_control/internal/release_preflight_test.py` pins the rehearsal
command and its timeout. This is a harness reliability control, not product
qualification.

### Offline signed Organization provisioning

The isolated Community browser harness may provision signed entitlements only
against its run-local loopback issuer and freshly source-built non-release
backend. The managed backend must preserve the supplied public trust root and
issuer URL while keeping license signature bypass and mock mode disabled.
The issuer retains its private key in memory, binds status/refresh credentials
to each installation fingerprint, and remains available until backend cleanup.
A new issuer requires a fresh activation context; production fallback and
legacy-token exchange are not part of this fixture contract.

The shared Organization helper activates default and every created organisation
through the authenticated, explicitly scoped API, not by writing billing state
or copying activation persistence. It asserts advertised multi-tenancy, absent
Community private RBAC and non-demo security state. Without an offline fixture
key, existing activation behaviour is unchanged. The separate provisioning CI
job does not promote quarantined tests or establish private-runtime acceptance.

Verification: `tests/integration/scripts/managed-local-backend.test.mjs` checks
that the actual managed environment preserves the ephemeral issuer's trust and
strict-validation settings and uses the source-built Community target. Issuer
binding and lifecycle regressions are in `offline-license-issuer.test.mjs` and
`with-offline-entitlements.test.mjs`; the two scoped Chromium provisioning
scenarios verify the authenticated API/browser path. These are fixture proofs,
not release qualification or evidence that other Organization failures cleared.

### Kubernetes dependency cohort

The native agent's `k8s.io/api`, `k8s.io/apimachinery` and `k8s.io/client-go`
modules move together at the same release version. Local orchestration checks
resolve the selected graph read-only and reject incomplete or mixed cohorts;
future aligned upgrades need not retain a fixed minor-version pin. Dependency
updates must also run the native Kubernetes agent tests, including real discovery
REST transport coverage of metrics/summary merging and backend unavailability.
The test transport remains in-memory and does not contact a cluster. Version
0.37 compatibility is not installed-cluster acceptance or qualification of other
libraries in a grouped dependency proposal.

On 1 January 2027 the three modules moved from 0.37.2 to 0.37.4. `go.sum` gains
their six checksum records. No other module, compiler, image or install path
changes.

### Node setup and artifact action refresh (14 October 2026)

Workflow consumers pin `actions/setup-node` to
`8fccf151e3ba8038c300f83b40c8fd1e94f9c5ce` (v7.2.0, refreshed 18 December 2026
from v7.1.0 together with `actions/setup-go`
`d8cbb8045d7f43706b9177cceb36c1f91a6644d5` (v7.1.0, from v7.0.0)), `actions/upload-artifact`
to `cf430e030ddbb5b0abf93d22962f4752f3646cd9` (v7.0.2), and
`actions/download-artifact` to `9000827ccba6bdab643e8b6fd33ac0654aef8333`
(v8.0.2). The download action remains an exact reviewed trust baseline, not
an arbitrary full-SHA or mutable-version admission. The refresh does not change
the requested Node 24 application toolchain. Consumers do not supply
`registry-url` or depend on the
removed dummy `NODE_AUTH_TOKEN` export. Explicit npm lockfile caching for test
jobs and disabled automatic package-manager caching for privileged release jobs
remain unchanged, including the newer pre-token issue-label job. No permission,
dispatch input, artifact name/path/retention, checksum, signing backend or
recovery transaction changes.

`test_setup_node_upgrade_preserves_consumer_contract` in the existing workflow
trust suite verifies every consumer pin, absence of the affected auth assumptions,
workflow trust controls and the retained native Windows command/lifecycle proof
steps. Native Windows execution remains a hosted check, not a local Linux claim.
`test_artifact_refresh_does_not_admit_a_previous_or_mutable_pin` preserves
fail-closed download admission. Container-log and signing-policy tests retain
always-run evidence upload, bounded retention and no-publication controls.
Source checks do not establish hosted action execution or installed recovery.
This refresh is independent of the grouped signing/Docker/Tailscale updates.

### Native agent API-linked test assets

Every native agent runtime matrix job prepares the locked frontend dependencies
and runs the real embedded-asset build before Go tests. Connected Docker-agent
tests import the API package, whose embed is a compile-time prerequisite; an
empty directory or placeholder page is not a substitute. Windows reuses that
same dependency installation for its generated PowerShell command proof.
The embedded build invokes the installed Vite CLI with the current Node
executable, rather than spawning a Windows `.cmd` shim or resolving via npx.
`TestNativeAgentWorkflowBuildsRealFrontendBeforeRuntime` checks ordering and
all-platform coverage, with missing, conditional, late and stub-build controls.
Linux source checks and Windows cross-compilation do not establish hosted
Windows runtime or service-lifecycle acceptance.

### Published MSP evaluation bundle guidance

The MSP guide and its shipped mirror select the signed v6.7.0 provider archive,
not a moving source archive. v6.7.0 is the first release in which a fresh
client workspace accepts an agent token minted in that client's own UI
(#3268); on v6.6.0 the first client's agent was refused before auth was
configured, so new evaluations must not start from it. Its portal sells every MSP plan from Plan, so the
guide describes self-serve purchase, plan change and cancellation through
Manage billing, the 14-day paid-period margin plus the 7-day lapse grace, and
upgrading by running `upgrade.sh` from a newly verified bundle, with client
runtimes moving only under `--rollout-tenants`. It no longer routes paid
licences through an assisted request, a setup-help form or a custom licence:
no plan above 40 clients exists. A v6.4.x control plane stops client runtimes
and blocks the upgrade gate; the guide gives the verified stop-and-start
recovery. Host commands run as root because setup writes a root-only `.env`.
The archive receipt below belongs to the earlier v6.4.1 selection. Verification of the pinned SSH identity/namespace
and checksum precedes extraction and privileged setup. The licence request
contains the generated public key, setup-stage and signup-source fields, plus
email only when explicitly supplied. Describe that request rather than asserting
anonymous setup or absence of all outbound credentials/network traffic.

`TestProviderMSPEvaluationDocsUsePublishedSignedBundle` checks the synchronized
guides, exact version, verification commands and bounded payload disclosure.
Retained provider delivery verification establishes archive SHA256
`a2f3f6df98385e7dbc47e5df9ca014046b8d81eba353420d8f22a668de621b88`,
a valid pinned SSH signature and the extracted request expression with absent
and synthetic email. It does not establish installed onboarding, server acceptance
or legal identity. See the qualification evidence below.

### Governed Node 24, Go 1.26.12 and Alpine 3.24 digest parity

The canonical Pulse release Dockerfile and provider-MSP control-plane Dockerfile
pin the same immutable amd64 Node 24 Alpine frontend-builder image. The
`TestNode24FrontendBuilderDigestIsAligned` installability test binds both
build inputs to the current dependency digest. The canonical release-build
metadata proof `TestDockerBuildUsesCanonicalReleaseLdflags` and hosted
provider-MSP control proof `TestProviderMSPControlPlaneDockerfileBuildsReleaseLicenseBinary`
also require that exact digest while retaining their release metadata and
license-build assertions. The selected Node 24 digest is
`8a32c8cf649a49915a66e81e7a609223c708d0adabf288ee3f4077d765542f85`.
The server, provider-MSP and integration mock Go builders share the
Go 1.26.12 Alpine digest
`d8fb4fff81351d1107e8cf6e1e542e556dcb78bb55e70631c65813e4a4e685dd`.
The development container retains the same compiler patch on its distinct
Debian-based image, digest
`5f240956f965ebed294243ca174e775f8357e25d3a7bce8923d69c0909b08f7f`, and the
OSS scanner retains the same compiler patch on `golang:1.26.12-bookworm`, digest
`3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff`.
`TestGoContainerBuildersUseGovernedToolchain` binds all five full image
references and the `go.mod` toolchain, rejecting a partial refresh, changed
compiler patch or duplicate stage. The release metadata and hosted runtime
proofs also bind the server and control-plane Go stages to that exact digest.
All four Alpine source/prebuilt server, agent and Apprise foundation stages use
`be2656061b536c1883c4034790e21d0a09c5aaaf51968b89368a3c0371ea2c9a`;
the provider-MSP runtime and integration mock use that same Alpine 3.24 image.
`TestDockerBuildUsesCanonicalReleaseLdflags` binds every production foundation,
and `TestProviderMSPAlpineRuntimeMatchesIntegrationMock` rejects partial runtime
refreshes across the hosted control plane and mock. The integration bootstrap
seed's local compose default and same-run bundle now use that same Alpine
digest too. `TestIntegrationContainersUseGovernedImmutableBases` binds the
default to the shared runtime pin before native frontend preparation.
`test_seed_digest_refresh_keeps_exact_producer_consumer_binding` exercises
production and admission with real archive/hash operations and a Docker double:
an old but well-formed seed pin in a rehashed manifest, or a changed consumer
default, refuses before Docker load; the matching bundle loads without a pull
or rebuild. The seed command, token permissions, image override and isolated
same-run/run-attempt/source binding stay unchanged. These source controls do
not establish a registry pull, hosted image transfer or journey result.
Tag lines, compiler choices,
release metadata, keys and exact-candidate consumption remain unchanged.
These are source-contract checks, not an image build or registry verification.
The hosted release build must verify the landed exact source, and provider-MSP
rollout and installed acceptance must be observed separately before this refresh
is considered operationally complete.

### Pinned release action consumer compatibility

The grouped release actions use immutable revisions recorded in
`scripts/release_control/action_consumer_manifests.json`: Attest 4.2.2,
Helm setup 5.0.1, Docker build/push 7.3.0, login 4.6.0, Buildx/QEMU
setup 4.3.0, SignPath v2 and Tailscale 4.1.3. The snapshot records the
upstream action manifest hash, accepted inputs/outputs and Node 24 entry points.
It is reviewed input, not runtime attestation or permission to publish.

`test_reviewed_action_manifests_cover_all_release_consumers` checks every
workflow consumer against those upstream inputs and immutable revisions.
Helm remains 3.15.2; attestation keeps checksum subjects; signing keeps the
existing organisation/token interface. Existing signing, checksum, Docker
promotion and exact-dispatch contract tests remain required. Action upgrades
must not alter permissions, environments, source identity, rollback, signing
backend selection or release qualification. Local contract success does not
establish hosted action execution, signature acceptance, image publication or
production deployment.

### Quarantined release identity after tag deletion

Draft preparation retains the existing release's target_commitish. A historical
published_at is evidence that the version was exposed even if its Git tag is
now absent. Before PATCH, such a draft must retain an exact target equal to the
admitted checkout SHA; changed, absent and branch-name targets fail closed.
Same-SHA quarantined recovery remains available unless the activation marker
has committed the packet. Never-published private drafts remain replaceable.
This guard complements, rather than replaces, PR2056's immutable public-tag
check and qualification-first Git, Docker and Helm writers.

The executable release policy regression runs the actual absent-tag check and
draft shell with recording fake APIs. It must reject changed/unknown/branch
historical targets before any API mutation, admit same-identity recovery and
private replacement, and preserve activated/published refusals. This is local
workflow proof, not publication or installed acceptance.

### Qualified publication after optional skipped checks

The public tag writer must use an explicit status function and require both
preparation and candidate qualification to succeed. Beta policy can intentionally
skip integration tests upstream of qualification; GitHub's implicit `success()`
must not suppress tag publication after the qualification join accepts that
skip. Failure, cancellation or skipping of either direct prerequisite must still
block publication. This changes no qualification requirement or immutable identity.

Regression: `CandidatePublicationBoundaryTest.test_qualified_beta_tag_survives_intentionally_skipped_ancestor`
in `scripts/release_control/release_promotion_policy_test.py` models the skipped
ancestor and all adverse direct-prerequisite outcomes. Existing writer tests retain
the candidate-failure and draft barriers. Source validation is not hosted recovery
or evidence that a previously frozen workflow has changed.

### Workflow cancellation at the public writer boundary

Explicit status guards for tag, Docker and Helm publication, readiness, convergence
dispatch and activation use `!cancelled()`, not `always()`. A cancelled workflow
must not start or retain these jobs merely because its prerequisites already
succeeded. Successful beta qualification still admits intentionally skipped
ancestors; every existing prerequisite and immutable-identity check is retained.
Cancellation cannot undo an external write already completed; exact-output
reconciliation remains required before recovery.

`CandidatePublicationBoundaryTest.test_workflow_cancellation_blocks_completed_prerequisite_writers`
models workflow cancellation independently of successful needs, covers all six
boundaries and retains the final `always()` evidence/verdict join. Evidence
uploads and cleanup remain unchanged. This is source-policy regression proof,
not hosted cancellation acceptance or authorization to retry a frozen workflow.

### Unattended update resilience on successful installs and low-space aborts

The unattended updater and the installer it downloads must leave the host in a
consistent state on every exit path, including failure.

`scripts/pulse-auto-update.sh`'s `perform_update` installs a shell-global
`trap ... RETURN` that references its own local installer temp-file names. A
RETURN trap is not function-scoped: after `perform_update` returned it fired
again when a later function returned, expanding the now out-of-scope locals
under `set -u` and exiting non-zero. A completed, version-verified install was
therefore reported by `pulse-update.service` as failed with
`installer_tmp: unbound variable`. The trap now clears itself (`trap - RETURN`)
as it runs, so only the returning `perform_update` triggers it.

`install.sh backup_existing` snapshots the configuration before the update
reaches its staging disk-headroom check. When that check failed, the freshly
created snapshot remained under the backup parent (or the hardened-unit
fallback `$INSTALL_DIR/config-backups`), so every automatic retry added another
full copy and a low-space root filesystem became progressively worse. The
installer now records the snapshot it created and removes it when
`download_pulse` aborts at the headroom check, because nothing was staged or
replaced.

Neither change alters the update channel, signature verification, disk-headroom
thresholds, snapshot retention (`CONFIG_BACKUP_KEEP_COUNT`), rollback or
service-restart guarantees. No release or installed-host acceptance is claimed.

Verification: `scripts/tests/test-pulse-auto-update.sh` gains a case that fails
without the trap fix with `installer_tmp: unbound variable` and passes with it.
`scripts/installtests/pulse_auto_update_test.go` executes the extracted
`perform_update` and then a later function return, asserting no
unbound-variable error, and `scripts/installtests/root_install_sh_test.go`
covers the recorded snapshot and its removal. Local shell suites
(`test-pulse-auto-update.sh`, `test-install-update-resilience.sh`,
`test-script-reference-integrity.sh`) pass; hosted Go installtest execution
remains required and is not claimed here.

### Verified unattended-update backup and owned rollback

The unattended updater's service-state and running-PID reads require a successful
bounded manager command and exactly one complete allowlisted property tuple.
Both output streams belong to that observation; diagnostic text, blank records
(including trailing stdout or stderr blanks), duplicates, extra properties and
an unterminated final property are not update, start, rollback or success consent.
A completion marker preserves those records through Bash command substitution
and cannot appear twice or precede another record. Raw manager diagnostics are
not echoed by the updater. The existing five-second read and one-second kill
bounds, property-order independence and loaded/masked admission stay unchanged.

An unknown initial observation stops before backup/download/installer mutation.
An unknown post-installer or post-stop observation retains the saved executable
and requires explicit service reconciliation, without an automatic second read,
restart, restore or claimed success. Running identity needs complete reads on
both sides of the unchanged `/proc` executable-byte comparison; a plausible
first PID cannot compensate for an incomplete second observation.

The registered `scripts/installtests/pulse_auto_update_test.go` verification
requires the three manager-diagnostic caller controls in `UpdateServiceState`
and the diagnostic-bearing first/second identity control in `RunningExecutable`
from `test_auto_update_service_state.py`. They cover stderr text, a blank stderr
record, a trailing stdout blank and an unterminated last property through the
real conditional update/restart/rollback callers, preserving files, identity
and recovery. Identity controls use a real private ordinary-user child and
confirm its cleanup, not a live Pulse service. Existing signatures, actual file
recovery, service deadlines and all original adverse controls remain mandatory.
This source proof neither attributes #2785 nor establishes native/installed
recovery; the original supplied-log and signed forward/reverse jobs remain.

`scripts/pulse-auto-update.sh` runs `perform_update` as a conditional, so Bash
`errexit` is not a substitute for explicit snapshot and restore checks. Before
executing the signed installer it must have a private unique rollback directory
and successful, byte-compared copies of every existing regular binary at both
supported install paths and the optional `VERSION` file. Missing binaries,
symlinks/non-regular snapshot sources, allocation/copy/comparison failures and
failed download/signature verification stop before installer mutation. An
unneeded pre-mutation snapshot and verification files are removed on return.

Both versioned installer and signature transfers ignore ambient curl settings,
allow only HTTPS (including redirects), and have a five-second connection and
sixty-second whole-transfer limit. Partial data after connection, HTTP or timeout
failure cannot reach signature verification or installer execution; there is no
download retry or alternate source. These per-transfer bounds leave time inside
the unchanged ten-minute systemd transaction for installation and recovery.
They do not extend a stop/restart deadline or relax the pinned SSH verifier.

Installer failure, mismatched version and failure to restore a previously active
service share one rollback path. It stops the service, stages and compares all
saved files before any replacement, and renames each into its recorded original
path without following a new symlink or treating a directory as a destination.
Every restored destination must itself be regular and byte-equal to its saved
copy before recovery may activate the service or discard the backup.
Files absent before the attempt remain absent after recovery, including the
legacy/current binary alternative and `VERSION`. Archive copies preserve modes,
ownership, timestamps and extended attributes supported by the filesystem; a
content-only copy is not the metadata recovery contract. A
partial restore must not invoke the RETURN restart backstop. The backup remains
with a manual-recovery diagnostic if stop, staging, replacement, absence restore
or prior-active service recovery fails. It is discarded only after complete
recovery, or after the replacement version and required liveness are verified.
Previously inactive services are not started by rollback. The RETURN trap still
disarms itself and cannot leak locals into a later caller's return.

After recovery the helper names the restored server version. The installer
may already have replaced the agent downloads. The helper tells the owner
to check them against the signed checksums for the restored version.

This strengthens the existing binary/version recovery guarantee, not full
configuration, database, power-loss or authenticated/native acceptance. Stable
selection, Pro exclusion, signature identity/key/namespace, opt-in policy and
the installer's own configuration backup remain unchanged.

Verification: `scripts/installtests/pulse_auto_update_test.go`
`TestAutoUpdateBackupTransaction` executes the complete updater under the real
conditional caller with locally signed installers, real executable version reads
and file operations, and bounded fake download/systemd boundaries. It covers
snapshot admission, all three original failure paths, both binary layouts and
absence, retained recovery failures, symlink/directory/non-regular replacement,
file modes and an explicit extended-attribute fixture (unavailability is a skip),
prior-active-only restoration, configuration/identity preservation and trap
cleanup. Exact-parent negative controls must reject ignored snapshot failures
and loss of the backup after a failed restore. Synthetic proof is not a deployed
update, native systemd migration or reporter confirmation.

`TestAutoUpdateAssetTransport` uses real curl and disposable trusted HTTPS
servers to check complete/redirected bytes, certificate refusal, HTTPS-to-HTTP
refusal and an actual stalled-transfer deadline. `TestAutoUpdateDownloadFailures`
runs the complete conditional updater with partial connection/HTTP/timeout
failures for either asset and both prior-active states, requiring unchanged
binary/version/configuration/identity, no installer/manager mutation, exact
requests, and removal of all temporary files. These controls do not establish
published-installer or installed-host recovery.

### Go dependency proposal isolation

Dependabot's minor/patch version proposals keep the `modernc.org/*` storage
driver/runtime family together in `go-storage-runtime` and exclude that family
from `go-minor-patch`. An unrelated exporter or transport patch can therefore
be reviewed without repeatedly importing a storage update that needs separate
qualification. The storage group preserves the driver's matching runtime and
transitive update scope rather than splitting its modules into competing PRs.
This is review isolation, not a version pin, ignored dependency or acceptance
of any storage update. Major updates stay individual; `go-security` still
covers every module, with no new ignore entries or advisory suppression.

`github.com/crewjam/saml` minor/patch proposals likewise sit alone in `go-saml`
and are excluded from `go-minor-patch`. Dependabot PR #6974 bundled crewjam/saml
v0.5.2 -> v0.6.3 with 17 unrelated module updates. In its exact-head CI run
49915729722, v0.6.3 refused the fixture IdP's signed LogoutResponse, did not
call the artifact-resolution endpoint within the tests' 10-second bound and
rejected a Response whose unconfirmed assertion precedes the bound one, so all
four `internal/api` shards failed their SSO contract tests and held every other
update with them. Each failure is a stricter v0.6.3 check: `LogoutResponse.Redirect`
no longer carries a signature (the binding takes a query string signature),
artifact resolution needs a well-formed artifact and an https endpoint, and an
unsigned Response may carry only one assertion. The library decides which SAML
login and logout messages Pulse accepts, so its minor line moves only with a
reviewed `internal/api` migration and its own proof. This is review isolation,
not a pin or ignore: the `internal/api` migration to v0.6.3 (Dependabot
PR #7187's module update with `ParseLogoutResponse`, the SSO outbound client
for SOAP and the stricter IdP-initiated binding described in
`api-contracts.md`) moved it, and the subsequent v0.6.5 migration (superseding
Dependabot PR #7757, adding indirect `code.dny.dev/ssrf v0.3.0` while keeping
Pulse's explicit SSO outbound HTTP client on `ServiceProvider.HTTPClient`)
enforces `ArtifactResponse` `<Issuer>` in test fixtures and preserves Pulse's
non-blank `NameID` requirement before spending `AuthnRequest`s; `go-security`
still proposes any advisory fix.

`github.com/russellhaering/goxmldsig` checks the signatures on those SAML
messages, so its minor/patch proposals also belong to `go-saml` and are excluded
from `go-minor-patch`. Dependabot PR #8053 bundled v1.6.1 -> v1.6.2 with a
gopsutil metrics patch under a title that named neither, so a sign-in change
could have been reviewed as a routine update and the metrics patch had to wait
for sign-in review.

`k8s.io/*` minor/patch proposals (`k8s.io/api`, `k8s.io/apimachinery`,
`k8s.io/client-go`) likewise sit together in `go-kubernetes` and are excluded
from `go-minor-patch`. Dependabot PR #7182 (head `a66e176fd5`) bundled
`k8s.io/*` v0.37.2 -> v0.38.0 with 14 Go 1.26.12-compatible module updates;
because Kubernetes v0.38.0 requires `go 1.27.0`, Dependabot rewrote `go.mod`
from `go 1.26.0` / `toolchain go1.26.12` to `go 1.27.0`, failing governed
toolchain checks (`TestGoContainerBuildersUseGovernedToolchain`,
`TestReleaseScriptsRequireGovernedToolchain`, script smoke tests) and Go 1.27
stdlib JSON tests (`TestBroadcastDirectJSONEncodersMatchStdlib`,
`TestClient_GetNodeStatus_PreservesTypeError`) and stalling the other 14
updates. Keeping `k8s.io/*` in `go-kubernetes` lets those coupled modules move
with a governed Go toolchain upgrade when `GO_BUILD_INPUTS` advances, while
leaving `go-minor-patch` free to land Go 1.26.12-compatible updates.

Isolation alone left Dependabot PR #7194 proposing v0.38.0 again after changes
to `go.mod` or `.github/dependabot.yml` on `main`. Its seven revisions from 26
December to 1 January all failed, and each ran the full native agent suite. Kubernetes minor version updates are
therefore ignored while `go.mod` is below Go 1.27. Patch updates stay in
`go-kubernetes`, and `go-security` still covers `k8s.io/*`. The change that moves
`go.mod` to Go 1.27 must remove the ignore; the configuration test fails until it
does.

`scripts/tests/test_dependabot_config.py`, run by `scripts/tests/run.sh`, checks
the disjoint groups against the SQLite/libc and Prometheus combination seen in
PR #3178, the crewjam/saml split from PR #6974 (with go-oidc still in
`go-minor-patch`), the goxmldsig split from PR #8053 (with gopsutil still in
`go-minor-patch`), the `k8s.io/*` split from PR #7182 (with `moby/moby/client`
still in `go-minor-patch`), the remaining modernc runtime family and other Go
patches. It also checks unchanged security coverage and individual major
updates. This static configuration proof does not establish that GitHub has
regenerated an existing proposal or that any dependency graph has passed runtime
qualification.

### Frontend Solid dependency proposal isolation

Dependabot's `/frontend-modern` minor/patch version proposals keep `solid-js`
and `vite-plugin-solid` together in `npm-ui-solid` and exclude them from
`npm-ui-minor-patch`. `/frontend-modern`'s `open-pull-requests-limit` is `3`, one
for each version-update group, so the groups do not block each other. Dependabot PR
#7026 (head `e934cdc361`) bundled `solid-js` 1.9.17 -> 1.9.21 and
`vite-plugin-solid` 2.11.14 -> 2.11.17 with 16 unrelated UI updates
(`dompurify`, `marked`, `tailwindcss`, `eslint`, `@typescript-eslint/*`,
`prettier`, `vite-plugin-sri-gen`, and others). Because `solid-js` 1.9.18+
raises its declared `seroval` range from `~1.6.8` to `~1.6.11`, PR #7026 failed
the pinned `seroval` 1.7.3 serialization contract (`scripts/check-frontend-serialization.mjs`
and `dependencySecurity.test.ts`) across `Frontend build and audit`,
`Frontend unit tests`, `Script smoke tests`, `Backend tests (rest-0)`, and all
six `Unified Agent Native Verification` jobs; the coupled `solid-js` /
`vite-plugin-solid` update also triggered 63 unit test failures across nine
Vitest files (`You appear to have multiple instances of Solid`), stalling all
16 unrelated UI updates.

Keeping `solid-js` and `vite-plugin-solid` in `npm-ui-solid` lets the coupled
Solid runtime/compiler pair move only with a reviewed serialization and Vitest
compatibility migration, while leaving `npm-ui-minor-patch` free to land
unrelated UI updates. This is review isolation, not a version pin or ignore:
`npm-ui-security` still covers every package in `/frontend-modern`, and
`solid-js` major-version ignore policy is unchanged. `scripts/tests/test_dependabot_config.py`
verifies the disjoint `npm-ui-solid` and `npm-ui-minor-patch` routing, the
unchanged `npm-ui-security` coverage, and the bounded `open-pull-requests-limit`.
This static configuration proof does not establish that GitHub has regenerated
PR #7026 or that any regenerated dependency graph has passed runtime CI.

`marked` minor/patch proposals sit alone in `npm-ui-markdown`. `marked` and
`dompurify` make up the `vendor-ai` bundle. In Dependabot PR #8043, `marked`
18.4.5 was the only shipped package that changed; it took that bundle to
36.72 kB against its 34.82 kB limit and held the development-only
`typescript-eslint` 8.79.0 and `jscpd` 5.5.0 updates. Those two updates are
taken with `marked` still locked at 18.4.4, so the shipped libraries and the size
limit are unchanged. A later `marked` update needs its own size decision and a
check of sanitised Assistant and release-note rendering. `npm-ui-security` still
covers `marked`.

`@testing-library/jest-dom` majors are ignored for version updates, like the
Vitest pair: 8.0.0 (PR #8044) requires Vitest 5, and the repository uses
Vitest 4. Choose the next jest-dom major as part of a Vitest change.

### Governed dependency floors for the go-minor-patch group

The managed `go-minor-patch` group advances three direct modules together with
their required transitives: `golang.org/x/crypto` 0.56.0 -> 0.57.0,
`golang.org/x/term` 0.45.0 -> 0.46.0 and `modernc.org/sqlite` 1.53.0 -> 1.59.0
(which pins `modernc.org/libc` 1.75.7, `modernc.org/memory` 1.12.1 and
`golang.org/x/text` 0.42.0). No other direct version changes. The pure-Go SQLite
driver is the storage engine for the metrics, alert and audit stores, so the
1.59.0 release carries the upstream journal-rollback data-corruption fix and the
native-libc re-vendor that changes query CPU cost; the `modernc.org/libc` floor
must move with it because the driver requires the same pinned version.

This is routine managed dependency maintenance and is independent of the
6 September 2026 SQLite SIGSEGV investigation exclusion: no crash is reproduced,
no database or executable is inspected, and no adverse evidence from that
investigation is cleared or relied upon here.

The dev-runtime dependency-manifest floor proof now covers these modules.
`scripts/tests/test-hot-dev-runtime.sh` raises the `golang.org/x/crypto` floor to
v0.57.0, adds a `golang.org/x/term` floor of v0.46.0 and adds a
`test_go_storage_dependency_integrity_floor` case asserting
`modernc.org/sqlite` >= v1.59.0 and `modernc.org/libc` >= v1.75.7. These are
floors, not pins, so a later safe upgrade keeps passing while a downgrade below
the qualified release fails. The managed-backend manifest-invalidation fixtures
in `tests/integration/scripts/managed-local-backend.test.mjs` already prove that a
`go.mod`- or `go.sum`-only change rebuilds a stale backend binary.

The Build and Test benchmark job reports a `NormalizeSegment` sec/op delta for
this batch. That is a code-layout/measurement artifact, not a product
regression: `normalizeSegment` is a pure function with no dependency calls, and
its caller-level benchmarks do not corroborate it (`NormalizeRoute` improved and
`FullMiddlewarePath` changed within its variance). The benchmark gate is
advisory for source landing; no threshold was changed and the failed advisory
result is preserved.

Verification status: the exact-source Go build and package tests require the
offline dependency snapshot for the updated lockfile, which is not present in
the current assignment; a host dependency acquisition on the next launch is
required before this contract's Go evidence can be produced. No passing Go
suite, installed build or release acceptance is claimed here.

### Published-release lifecycle rehearsal (shadow)

`.github/workflows/release-lifecycle-rehearsal.yml` rehearses the systemd
install, upgrade and rollback journey between two published releases. It is
the shadow first step toward making install, upgrade and rollback a publication
gate. It runs daily and on manual dispatch, holds only `contents: read`, runs
on the hosted `ubuntu-24.04` image, uses no secrets and uploads no artifacts.
No release workflow calls it or waits on it, so it reports without gating.

`scripts/release_lifecycle_rehearsal_versions.py` chooses the pair from
published, non-draft release tags under SemVer precedence. The default FROM is
the release GitHub advertises as latest and must be stable. The default TO is
the newest published release or prerelease newer than FROM. When FROM was
defaulted and nothing newer is published, the pair is the previous stable to
the latest stable. An explicit pair must be published and move forward, so a
same-version or missing-target run fails instead of passing.

Live discovery uses that resolver's `--repository` mode. Each fixed metadata
GET has a 60-second deadline. Only exit 1 with the complete diagnostic
`stream error: stream ID <number>; CANCEL; received from peer` permits two
retries of the identical GET, after two and four seconds. Each failed
attempt's diagnostic remains visible and its partial output is discarded.
Paginated inventory must be complete array pages; malformed JSON/shape, access
refusals, mixed or unknown errors, timeouts and process cancellation stop
discovery without pair outputs or installation. An advertised latest-tag
override is unavailable in live mode. No installer, updater, rollback or
release action is retried by this policy.

`scripts/release_lifecycle_rehearsal.sh` defaults to running every phase inside the same
digest-pinned `jrei/systemd-debian:12` container as the install smoke.

1. Install FROM with that release's own `install.sh --version`, after the
   asset verifies against the README-pinned `pulse-installer` key and passes
   the server-installer identity checks.
2. Assert `/api/version` and `/opt/pulse/bin/pulse --version` both report
   FROM, `/api/health` reports `healthy`, and `pulse.service` is active and
   enabled with no newly failed unit. Before and after the health, version
   and (for the hosted browser path) archive digest reads, require an active
   `pulse.service` with the same main PID and start timestamp. Its
   `/proc/<MainPID>/exe` must resolve to the installed file's device and inode
   at both observations. A missing or changed identity fails the phase even
   when the version and health still agree.
3. Seed state through the real API. First-run security setup uses the
   bootstrap token from `pulse bootstrap-token`, then a disabled webhook with
   a secret header and a PVE node with fake token credentials are created. The
   read-back must show that auth is required, that an unauthenticated request
   gets 401, and that the API token and password both get 200. The webhook must
   keep its id, URL, method, service, disabled state and header key. The node
   must keep its host, token name, stored token secret (`hasToken`), no
   password and `verifySSL=false`. The `/etc/pulse` file list and checksums
   become the baseline.
4. Upgrade with the installed helper, `/bin/update --version TO`, after
   checking that the helper is the Pulse server installer's. The helper
   downloads the latest published `install.sh`, verifies it with its embedded
   key and runs it.
5. After the upgrade, and again after the documented rollback
   `/bin/update --version FROM`, assert the expected identity, health and unit
   state. The settings read-back must equal the baseline and meet the fixed
   expectations. No baseline file may be missing from `/etc/pulse`.
   `.encryption.key`, `nodes.enc` and `webhooks.enc` must be byte-identical.
   The API reports only `hasToken` and redacted header values, so byte
   identity under an unchanged key is what proves the exact seeded secrets
   survived. A release that legitimately rewrites those stores fails the
   rehearsal instead of passing unproven. The API token and password checks
   prove those exact credentials directly.

Rollback still runs when the upgrade phase fails. A phase also fails if
`pulse-update.service` started during the run, because an unattended update
would make the version assertions unattributable. Three D-Bus-activated host
services that cannot run in the container (`systemd-hostnamed`,
`systemd-timedated` and `systemd-localed`) are reported as warnings rather
than failures. A unit drop-in sets `PULSE_TELEMETRY=false` so daily CI installs
stay out of usage telemetry. It lives outside the installer's files and the
data dir.

Scope: only published assets and the amd64 systemd path are exercised. Docker,
Helm, Proxmox LXC creation, the in-app updater and a prerelease's own
`install.sh` (the helper always fetches the latest published installer) are
not covered. A passing run is not release admission.

Verification: `scripts/tests/test_release_lifecycle_rehearsal.py` covers pair
resolution (SemVer ordering, draft exclusion, forward-only and published-only
pairs, the previous-stable fallback), the fixed settings expectations (each lost
or altered seeded field fails `--check-snapshot`, and a deleted file or a
rewritten secret store fails `--compare-datadir`), the harness contract (the real updater
invocation without bypass flags, the signed installer, the shared image digest,
and per-phase identity, settings and data-dir checks) and the workflow trust
shape. The runtime fixture exercises the actual phase check with a matching
executable, detached or inaccessible files, a missing PID, and a restart during
the version read. Discovery tests execute the actual workflow resolution shell
and CLI against a synthetic `gh`, proving recovered complete-page pair outputs and
no outputs on refusal or malformed data. Process controls cover exhaustion,
mixed errors, signals, deadlines and unchanged GET identity; these are not
installed-recovery or live-provider acceptance. A local podman run (amd64 emulation) of `v6.4.1 -> v6.4.5 -> v6.4.1`
passed all four phases. An earlier run correctly failed phase 1 on a new failed
unit (`systemd-hostnamed`), which led to the container-only list above. The
hosted Docker run is not yet claimed.

### Exact published-RC Tailscale browser acceptance

`qualify-browser-update-release.yml` uses the lifecycle harness's separate
`--hosted-browser` mode on a **fresh public hosted Ubuntu 24.04 VM**. The shadow
container mode above remains unchanged in purpose. A real native install is
required for browser updates: Docker detection stays truthful, with no marker
removal, mock updater, TLS bypass or `PULSE_ALLOW_DOCKER_UPDATES` override.

Control is reviewed `main`, bound to `expected_workflow_sha`, its checkout and
`GITHUB_WORKFLOW_SHA`. Product inputs are only the latest published immutable
stable and the requested published immutable RC. Peeled commit, release/asset
IDs, sizes and SHA-256 digests are checked by `release_browser_packet.py`; SSH
signatures verify before execution. Archives are bounded to512MiB (current
stable/RC archives are about265MiB), signatures to16KiB, the fixed regular
server binary to1GiB and expanded inventory to2GiB/4096 entries. Streaming
hashes avoid allocating an entire archive; anonymous downloads have the same
archive-size ceiling. Setup-action caches are explicitly disabled in this
CI-credential-bearing job, and derived command-file outputs use the reviewed
collision-safe writer. Each installed binary hash must match its
signed archive, rather than just a reported version. No rebuilt main binary,
frozen-product insertion, candidate re-cut or stable promotion is performed.

A pinned Tailscale action registers an ephemeral project CI node using only
`tag:ci-deploy` and the dedicated `TS_CI_DEPLOY_OAUTH_CLIENT_ID` /
`TS_CI_DEPLOY_OAUTH_SECRET` binding. Its OAuth client has only Auth Keys write,
restricted to that tag; it must not alias the retired `tag:infra` or a
full-access administrative identity. The credential owner verifies that configured scope;
source and Self observations are not proof of OAuth/ACL authority. Missing
dedicated registration configuration stops before join, with no credential,
auth-key or caller-input fallback. `release_browser_tailnet.py` rejects anything
except a running, online Self node with exactly that one tag and its own valid
business DNS name before Serve or origin output. No peers or raw status enter
receipts. Serve exposes only its own loopback Pulse install through that derived
`tawny-powan.ts.net` HTTPS identity; no private-service ACL expansion is needed.
No caller-selected endpoint, peer or previous stopped target is used. Only the
fixed prerequisite/registration steps receive the dedicated OAuth pair; acceptance
commands receive a scrubbed environment with no provider, production or
publishing credential. State is synthetic, disabled resources and throwaway
admin/API authentication, with the existing telemetry opt-out.

The governed demo update and recovery workflows register through the same
`TS_CI_DEPLOY_OAUTH_CLIENT_ID` / `TS_CI_DEPLOY_OAUTH_SECRET` binding and only
`tag:ci-deploy`. The tailnet policy grants that tag TCP 22 to the `pulse-relay`
demo host, which is the only path those workflows use before SSH. Their former
`TS_OAUTH_CLIENT_ID` / `TS_OAUTH_SECRET` pair named the July 2026 `tag:infra`
client. That client was revoked on 30 September 2026, when the private
repositories moved to narrow clients, so every demo convergence step since then
failed with an OAuth 401. Neither repository secret name may hold the retired
`tag:infra` client or a full-access administrative client.

The real Chromium UI signs in once, chooses Preview, checks the actual feed's
exact RC/archive, and confirms one Install Update. The observer requires real
EventSource open/progress, exact served version, healthy status, authenticated
readiness and progress-modal completion; wrong selection, silent progress,
rejected apply or a stuck modal fails. API interception and fabricated version
or progress are not acceptance. HTTP401/403 on main-frame navigation, login,
or any same-origin API/SSE request started after successful login stops browser
access immediately and closes the context to prevent UI/SSE reconnects. The
receipt records only bounded endpoint classes, numeric status and the fixed
journey step, never the URL, response body or credentials. Anonymous pre-login
auth probes are not authenticated refusals; their request-start identity remains
anonymous even if a response arrives after login. Version/health denial is not
a restart transport gap and is never polled again. Recovery requires a readable
terminal upgrade receipt explicitly recording `access_refused:false`; missing,
malformed or incomplete evidence also stops before another auth file or browser
process. No alternate identity, recovery login after refusal or apply replay is
used.

The same harness checks systemd, the seeded settings/encrypted stores and the
original auto-update/timer intent after forward update and documented CLI
`/bin/update --version FROM` recovery. Browser authentication/health readback
then checks the restored baseline. This is CLI recovery plus browser readback,
**not** the separate history-based UI rollback action. Cleanup stops the
throwaway service/timer, records its result and fails the process on failure;
the workflow resets the new Serve route after any successful join, including
partial route setup failure, and its hosted VM is disposed of.

Bounded control, signed packet, installer/binary, phase, browser, cleanup and
redacted settings receipts are retained for seven days. Successful screenshots
contain only synthetic state. Auth files, bootstrap/API/node tokens, encrypted
file manifests and raw installer/updater/service logs are not artifacts.
Delivery must reconcile terminal logs and all receipts with the exact RC;
a workflow conclusion alone is insufficient. Existing qualification, soak
and publication boundaries remain unchanged, and the release train's
`release-blocker` rule decides promotion. The
previous target's undiagnosed HTTP401 is not diagnosed or cleared by this mode.

Verification: `scripts/tests/test_release_browser_packet.py` executes immutable
release/asset/binary identity rejection, worker-mode exclusion, scrubbed command
environment and cleanup exit controls. `test_release_lifecycle_rehearsal.py`
executes the recovery-access stop before another browser process can start.
`scripts/tests/test_release_browser_tailnet.py` executes the actual prerequisite
and Serve shell with fixed offline node observations: absent dedicated
configuration cannot borrow the demo credential, broad/extra/missing tags and
foreign/unsafe Self identities cannot start Serve or write an origin. Its binding
controls reject broad demo secret reuse and caller-selected registration inputs.
`tests/integration/scripts/release-browser-journey.test.cjs` exercises the real
observer against offline Chromium success/recovery, anonymous auth probes,
restart transport gaps, wrong-target, silent-SSE and stuck-modal fixtures, plus
navigation (before/after login), login, initial/readiness version, health,
authenticated API, check/apply, SSE and protected-read HTTP401/403. Each browser
upgrade receipt is then passed to the actual shell recovery guard with a fixed
local process sentinel, proving denied access prevents later auth preparation
and browser launch while non-refused recovery remains available. These are observer
and tooling proofs, **not native Tailscale/update/recovery acceptance**. That
requires reviewed publication, infrastructure activation and a terminal hosted
collection through the fixed Delivery dispatcher.

### Main dependency advisory watch (10 October 2026)

The daily watch was built on 1 October for separately maintained release lines.
Since 4 October all releases carry main, and those branches are retained history,
not repair or delivery targets. In run 38027619322 on 10 October, main's complete
audit passed but the workflow failed only on release/v6.5 and release/v6.6. Its
summary incorrectly claimed those findings blocked every PR and release and
recommended landing repairs on the retired lines. The old vulnerability findings
remain evidence about those old graphs; this scope correction does not clear them
or prove that shipped software is unaffected or has received main's repairs.

`.github/workflows/dependency-advisory-watch.yml` runs daily and on manual
dispatch with only `contents: read` on hosted `ubuntu-24.04`. Its sole audit job
fetches the fixed main ref and reads only `frontend-modern/package.json` and
`package-lock.json` as data, recording `AUDITED_MAIN_SHA`. It does not discover
release branches, query release metadata, check out or execute fetched code,
install packages, persist checkout credentials, use secrets or upload artifacts.
The runner comes from the workflow's own checkout. Node.js 24 and the setup-node
pin still match build-and-test; `package-manager-cache: false` preserves the
cache-free watch, including setup-node's automatic npm caching behaviour.

The watch still runs `scripts/npm-audit-retry.sh all` with
`NPM_AUDIT_REQUIRE_RESULT=true`: every finding at any severity fails the job,
as do unavailable or malformed audit results. It does not weaken the required
build-and-test dependency audit, source-security floors or qualification.
The summary names the packages and GHSA identifiers, directs compatibility and
security proof plus repair to main, and distinguishes source landing from a
containing release. It accurately distinguishes the strict watch from unchanged-
graph PRs that only warn. Missing lockfiles/tooling and an unavailable endpoint
are failures without an invented advisory. Only the fixed main name, validated
package names and GHSA identifiers reach annotations; registry text is escaped.
The summary CLI refuses retired release branches and arbitrary branch names.

Verification: `scripts/tests/test_dependency_advisory_watch.py` checks the sole
fixed-main job, no release discovery, executes its actual input recipe with a
closed Git stand-in and an adverse branch environment, and verifies the exact
main identity marker and two manifest reads. It covers main-only repair guidance,
retired-branch refusal, advisory/clean/unavailable/tooling outcomes, hostile-text
escaping, hosted/read-only/no-install/cache-free shape and unchanged action pins.
The real audit runner still fails the same finding the unchanged-graph PR mode
only warns on. `scripts/check_workflow_trust.py` and actionlint remain validation
requirements. This is product dependency monitoring, not release preparation,
qualification, promotion or a claim of an operationally completed watch repair.

### Backend test compilation before CI fan-out

Build and Test links every Linux Go test binary with the same race instrumentation
as its backend shards before those shards start runtime work. The compile-only
job uses the declared Go toolchain, credential-free checkout and a test embed
stub. `scripts/compile-go-tests.sh` replaces binary execution with `/bin/true`;
it must not run package initialisers, TestMain, tests or examples. Its success
is compilation evidence only, never a runtime, vet, real-frontend or installed
acceptance verdict. Full required race-test shards retain those responsibilities.

The diff classifier reserves this admission for Go source/manifests, backend
embedded files and its own workflow/scripts. Unavailable diffs fail open into
full compilation. Frontend-only changes skip this Go-only preflight.
`scripts/go-test-compile-required.sh` consumes the complete file list.

On pull requests targeting main, `scripts/ci_component_only.py` checks the
complete diff from the PR base to the tested merge tree. The event base must
match the tested commit's first parent for scoped validation. A regular component
under components or features, accompanied only by other components, their
test files or browser receipts, qualifies for scoped Go validation. The two
rest jobs run the unifiedresources and telemetry packages, whose tests read
frontend source. One API worker runs the agent capabilities contract that reads
the integration panel. New cross-language test dependencies belong here too.
Frontend build, lint, type checking, the full unit suite, real-embed runtime,
script smoke and browser evidence retain their usual checks. Dependency,
shared TypeScript, installer and CI edits take their existing validation paths.
Full Go runtime coverage still runs on the main push. Symmetrically, on pull
requests targeting main where `go_compile == 'true'`, `scripts/ci_backend_only.py`
checks the complete first-parent-verified diff from the PR base to the tested
merge tree: when every change is a regular Go file under `internal/`, `cmd/`,
`pkg/`, or `tests/` (excluding Go files referenced by `frontend-modern` tests,
enforced repo-wide by `scripts/tests/test_ci_backend_only.py`) plus optional
companion subsystem contract docs (excluding `unified-resources.md`),
`frontend-unit` Vitest shards are skipped while `frontend-build`,
`frontend-checks`, `script-smoke`, `test-compile`, and all backend Go shards
still run, and the `Frontend` verdict fails closed on every inconsistent tuple.
Benchmarks run wherever Go test compilation does, on pull requests and on the
main push: a change with no Go, module, benchmark-script or Build and Test
input cannot move a Go benchmark, so both benchmark jobs are skipped together.

Both backend matrices admit only three explicit classifier/compiler tuples:
code=true/compile=true/success, code=true/compile=false/skipped, or
code=false/compile=false/skipped. Missing, invalid or inconsistent outputs and
failed, cancelled, skipped or unknown required compilation fail the unchanged
required backend check names before checkout/runtime work. Missing output must
not be interpreted as an intentional false flag. Documentation-, receipt- and
triage-only changes still expand those named checks and accept the deliberately
skipped compiler. Frontend and independent secret-scan work do not wait for
compilation; their existing audit rules remain unchanged.

Post-merge pushes to `main` run at most three of the five API shards
concurrently. GitHub schedules the remaining shards as slots free up. This
limits competition with open PRs on the shared hosted runners. Pull requests
and pushes to `main` partition the full stable browser inventory across four
runners so fewer jobs repeat browser setup, and unit-test-only changes do not
start the browsers. Playwright uses the expanded matrix size as its shard
count. Release branch pushes, release PRs, manual runs and the twice-daily
scheduled run on `main` use eight browser partitions, at most four at once for
the scheduled run, and also exercise the probation tier, which gates nothing. The five slots in the API matrix can run
concurrently on full-suite PRs, including the `rest-2` and `rest-3` workers on
`main` runs (capped at three parallel API-matrix slots on `push` to `main`).

The API aggregate also requires successful classification and every expanded
shard. It reports runtime success only for code=true; code=false explicitly
reports that no API tests ran because runtime checks are inapplicable. An
unknown classifier or skipped/failed/cancelled shard never reports success.

`scripts/tests/test_go_test_compilation.py` exercises the actual compiler on
inert multi-package fixtures, rejects a test-only removed API and a normal-source
compile defect, and proves init/TestMain/test/example code is never executed.
It executes both actual matrix prerequisite scripts and the API aggregate over
successful, missing, invalid, inconsistent, failed, cancelled and deliberately
skipped results, including the distinct no-tests message.
`TestCITestCompilationPreservesChecks` executes these admission/verdict controls
as well as retaining the required names, full race execution and separate
dependency audit.
These proofs establish CI source admission, not hosted queue-time relief.


### Source-aware backend race build cache (31 October 2026)

The compile-only gate and both backend matrices restore Go build objects after
setup-go's module cache. The primary key binds the source SHA, Ubuntu 24 runner
OS/architecture, declared Go version and both module manifests. A fallback is
limited to that same runner/toolchain/module graph; Go's own content identities
still decide which objects are reusable. Only `go env GOCACHE` is shared, not
source, credentials, module downloads or an application/test-binary artifact.

The successful compile gate saves its source key before dependent jobs start.
An existing setup-go module-key hit must not suppress this save: that immutable
key can otherwise restore old objects on every source change. Backend runtime
jobs are readers, not competing writers. GitHub's existing branch-scoped cache
access remains unchanged; there is no cross-ref or credential override.

Cache misses, evictions and transport failures degrade to normal compilation.
Only the pinned restore/save actions may continue after a cache failure; all
source/compile/runtime admissions, required names, race commands, inventory,
vet, deadlines and frontend/native checks remain mandatory. The compiler still
uses `-count=1 -exec /bin/true`: its cache is not a passing runtime result.
`scripts/tests/test_backend_build_cache.py` checks the actual workflow keys,
paths, producer/consumer order, optional-cache-only boundary and path command;
`test_go_test_compilation.py` retains the executable fail-closed admission and
no-runtime controls. Hosted cache transfer cost and overall throughput are
post-landing observations, not established by these contract tests.


### Exhaustive native Unix installer process budgets (18 October 2026)

`scripts/installtests/run_unix_contracts.py` belongs to deployment installability.
It compiles the native installer test binary once per workflow phase and discovers
that exact binary's tests, examples and fuzz seeds. The NAS boot-owner preflight
and remaining inventory are disjoint and exhaustive, retaining binary discovery
order within each phase. Every root check executes in its own process with the
existing ten-minute Go alarm, uncached execution and panic-on-exit-zero behavior;
a successful exit without that root's PASS or explicit SKIP is rejected.
Inventory growth therefore cannot exhaust a later check's process budget.
Fixture, installer, transport, cleanup and overall native CI job deadlines do
not change, nor do the platform-specific reasons for existing explicit skips.

The 18 October Intel run at `6bf9e818e8c261012902da79ac2fc2e4a5b57acc`
passed the 23 NAS controls, then exhausted the general-1 aggregate ten-minute
alarm while its active log-sink recovery control had run only 17 seconds. This
runner change removes the aggregate coupling; native CI remains required to
prove the complete inventory on Intel. It does not establish installed NAS or
customer recovery, release qualification, or closure of the reliability target.

`TestNativeUnixContractRunnerPartitionsWithoutDroppingChecks` runs the Python
controls against a growing synthetic inventory and real compiled Go tests.
They prove phase coverage, build/discovery/check failure propagation, passing
tests, explicit skips, examples and fuzz seeds; actual failure, exit zero,
timeout and unmatched test names must fail.

`highlight.js` left the `frontend-modern` dependencies on 2026-10-22. Its only
importer was the retired Assistant chat code-block highlighter, so the
production build already shipped no `vendor-highlight` chunk; the reviewed
dependency floor in `dependencySecurity.test.ts` drops with it. The lockfile
loses only that package entry. Installer, artifact, signing, promotion and
rollback boundaries are unchanged.

Browser OS packages for the E2E jobs are cached between runs (23 October
2026). Each of the `offline-org-provisioning`, `e2e`, and `agent-registration`
jobs in `.github/workflows/test-e2e.yml` installs about 120 MB of Ubuntu
packages for Chromium and WebKit from the runner's Azure mirror. From
22 October some GitHub-hosted runners received them at tens of kB/s
(actions/runner-images#14823 and #15040), so installs that had taken under a
minute ran past their 10 and 30 minute budgets before any test started. The
jobs now restore the newest saved package set with `actions/cache/restore`
(v6.1.0, pinned by SHA) and admit it through `scripts/browser_os_packages.py`:
after a bounded `apt-get update` scoped to the runner's existing Ubuntu
Deb822 source definition, a cached `.deb` reaches apt's archive
directory only when the SHA256 of the private copy it installs equals a signed
index value for the package, version, and architecture named by its filename.
The original Ubuntu mirror and `Signed-By` settings remain authoritative.
An absent, unreadable or empty distribution definition fails acquisition.
Unrelated vendor feeds do not participate in browser OS acquisition. Failed
Ubuntu index updates still fail, and TLS, signature and archive-hash validation
remain enforced. This policy changes no host repository definition files.
That check is ours, because apt reuses an archive-directory file after
checking only its size.
After a successful install, and before any journey runs, the helper rebuilds
the cache from what apt holds and the job saves it under a run-unique key only
when the verified set changed, so new Ubuntu versions refresh the cache and an
empty or unchanged set is never saved. The `scripts/playwright-apt.conf`
transport bounds and install budgets are unchanged, and these jobs hold no
secrets or write tokens, which the workflow trust contract requires for any
cache. Proof: `scripts/tests/test_browser_os_packages.py`,
`scripts/tests/test_playwright_acquisition.py`, and
`scripts/tests/test_e2e_test_images.py`, which also pins that this cache can
never carry the E2E test images.

### Configuration snapshot publication preserves earlier recovery copies

The root installer's pre-update configuration snapshot must not reuse a
second-resolution destination. Each attempt reserves a private, unique hidden
sibling, copies the configuration contents with metadata and nested links
preserved, and publishes it by a same-directory non-overwriting rename. A file,
directory or dangling link at the final path stops the update, even when GNU
`mv -n` returns zero after skipping. Copy/allocation/publication failure removes
only the invocation's incomplete stage and never rotates earlier snapshots.

The incomplete copy stays inside an installer-owned mode-0700 outer enclosure.
`cp -a` may adopt the source directory's owner and permissions, including a
legacy broadly traversable mode, only on the enclosed payload. Before that
payload can be published, its root must have mode 0700. Source ownership,
including the root directory's owner/group, stays preserved for direct recovery;
so do nested modes, hidden entries, empty directories and links. The live
configuration is not changed. Failure to set the private mode removes only the
incomplete copy, leaves the recorded
completed-snapshot path empty and never rotates previous recovery copies. The
completed snapshot retains the existing flat recovery layout and private root.

Incomplete hidden stages are not retention candidates. After publication,
rotation still keeps the configured number of snapshots (five by default),
including the current invocation's completed copy for positive retention counts
after same-second retries or a backwards clock step. Zero still disables
completed-snapshot retention for recognised copies. Legacy timestamp-only copies
without ownership receipts stay unchanged and outside the retention count; names
alone do not establish deletion ownership. The existing
read-only-parent fallback and disk-headroom admission remain. Discard after a
pre-mutation staging failure names only this invocation's completed snapshot.
All three existing-install update/reinstall entries explicitly stop if the
backup fails, including when their caller suppresses implicit shell `errexit`.

Snapshot construction and rotation must also preserve trailing newline bytes in
the configuration name and parent. Capturing `dirname` or `basename` output must
remove only the utility's output delimiter, not any pathname bytes: otherwise a
distinct instance's snapshots can be rotated and the new recovery copy published
in that peer's namespace. Option-shaped relative names are data, and ordinary
trailing directory slashes retain their existing path meaning. Failure to resolve
either component stops before allocating, copying or rotating any snapshot, also
under a conditional caller.

`scripts/tests/test_server_config_backups.py` exercises real fixture files,
copy/rename/retention, metadata and links; injected failures cover allocation,
copy, privacy admission and publication, including exit-zero late collisions.
It observes the real copy before publication with mode-0755 source configuration
and requires a private installer-owned ancestor, then checks the completed root
and unchanged ownership/nested metadata/source permissions. Mode-setting failure
also runs under a conditional caller so implicit shell `errexit` cannot admit it.
Trailing-newline controls cover one and two newline bytes in the final name,
parent and both, at zero, one and five retained snapshots; the selected namespace,
peer recovery copies and both live configurations are checked independently.
Relative option-shaped names, trailing slashes and both component-resolution
failures run through the same registered fixture suite.
It checks rapid
retries, clock reversal, another invocation's retention, fallback, owned discard
and the actual three update entries. The discovered Go installer suite executes
it on the existing repository test routes. These are disposable filesystem
and caller controls, not application-consistent backup, power-loss durability,
installed upgrade/rollback acceptance or the original guest-thaw recovery.

Provider-hosted clients locked with `402 subscription_required` when their one-day
entitlement lease could not renew, with or without a licence, although `/msp` and
`docs/MSP.md` promise a fall back to Community behaviour. The hosted gate treated
them as Pulse Cloud subscribers, and on an isolated client network the renewal URL
resolved only through the host's public path, which private-address DNS, the
runtime's refusal of private addresses, a missing NAT hairpin or a filtering firewall
can all defeat. Lab clients from 25 October showed exactly this on 4 November. 
From the next bundle, a provider's clients fall back to Community behaviour instead
of locking, `DOMAIN` may point at a private address, and `docs/MSP.md` describes
renewal, including that client runtimes on v6.7.0 or earlier still lock and need a
public address until `upgrade.sh --rollout-tenants` moves them on.

GO-2026-6909 moved `github.com/crewjam/saml` to v0.5.2 on 7 November 2026, with its
`github.com/beevik/etree` v1.8.1 and `github.com/russellhaering/goxmldsig` v1.6.1
requirements explicit in `go.mod`. `go.sum` adds their exact checksum records. No
toolchain, image or install path changes.

Since 7 November 2026 `stage_private_pro_runtime` in `create-release.yml` waits
up to 180 minutes for the private Pro build, inside a 190-minute job. Healthy
builds took 80 to 114 minutes from v6.7.0-beta.2 to v6.8.0-beta.1, about a third
of it queued behind other private CI, so the earlier two-hour limit could fail a
release whose Pro build later succeeded. A frozen `pulse-ci` still fails the
release. `TestCreateReleasePublishesPrivateProRuntime` pins both limits.

Since 7 November 2026 `create-release.yml` passes its run id to the private
Pro build as `public_release_run_id`. The Pro build then tests only the
Enterprise suite against the exact pair, and its signing job waits until this
run's `backend_tests` passes on the same commit, instead of rerunning the whole
public suite itself (39 of its 41 test minutes on v6.8.0-beta.1). The release
gate's `internal/api` shards now list `Fuzz` and `Example` names as well as
`Test`, as pull-request CI does, so those seed corpora and examples still run
at release time. `TestCreateReleasePublishesPrivateProRuntime` pins the run id.

### In-app Docker ephemeral data directory warning (21 November 2026)

`internal/updates/ephemeral_data.go` mirrors the `/proc/self/mountinfo` check
in `docker-entrypoint.sh`. Both honor `PULSE_SUPPRESS_EPHEMERAL_DATA_WARNING=true`.
The check skips non-Docker hosts and unreadable mount information. Both
community (`CheckForUpdatesWithChannel`) and Pro (`checkForProUpdatesWithChannel`)
update checks append the persistence warning to `UpdateInfo.Warning` when an
update is available (surfaced in `UpdateBanner`), and `attachUpdateReadiness`
attaches a `container-data-persistence` blocking check to `UpdatePlan.Readiness`
(surfaced in `UpdateInstallGuide`).

A blocked storage check replaces installation instructions with data
recovery steps. For a supported Docker pull, only the first step is a
command. The remaining instructions describe the operator's saved
deployment. Preserve an unmounted data directory before container
replacement, including installations that Docker removes on exit.
The update banner and Settings withhold replacement steps while the
container data warning is present and link to the shipped recovery
procedure. Neither surface may construct a container removal command or
run an unscoped Compose project update on behalf of a saved deployment.
For systemd and Proxmox installations, prefer in-app installation when
supported. A manual installation follows the signed instructions for
the same edition and architecture, with verification before shutdown.
`DockerDataDirRisk` and the entrypoint check the filesystem type of the
closest covering mount. For tmpfs or ramfs, keep the mount live until a
complete copy has been preserved and verified. A nested persistent volume
takes precedence over an enclosing temporary mount.

`TestIsDockerDataDirEphemeral`, `TestFormatDockerEphemeralDataWarningAndCombine`
in `internal/updates/ephemeral_data_test.go`, and
`TestBuildUpdateReadiness_BlocksEphemeralDockerReplacement` in
`internal/api/update_readiness_test.go` verify mountpoint matching, parent-mount
coverage, suppression, fail-safe handling, and readiness payload output.

### Native DNS resolution availability checks (24 November 2026)

`go.mod` and `go.sum` add pure-Go `github.com/miekg/dns v1.1.73` for native DNS
resolution checks (`A`, `AAAA`, `CNAME`, `TXT`, `MX`, `NS`, `SRV`, `PTR` over
UDP or TCP) with `CGO_ENABLED=0` static build compatibility preserved.

### Server installer completion and failure output (24 December 2026)

systemd reports a `Type=simple` service active as soon as its process exists.
After the active readback, `start_pulse` therefore compares `NRestarts` and
`MainPID` across five seconds, looks once more if they changed, and fails when
Pulse is still being restarted, before any completion marker or success message. An unreadable counter is not a failure. When the journal
shows the port is taken, the output names the effective port and the drop-in
that changes it. `current_frontend_port` reads the data directory's `.env`,
then the unit's effective environment, so drop-ins are honoured.

After an upgrade or reinstall, show the server port and tell the owner to
keep using their usual address. The first host IP can be unreachable when
Pulse listens only on loopback behind a proxy. Fresh installs still show a URL.

`install_dependencies` leaves apt alone when every tool is present, does not
stop on a failed index refresh, and prints apt's own error when the packages
cannot be installed. `build_printed_management_command` never repeats an
install-time `--version`; a prerelease version prints `--rc`.

### Container data folder errors (24 December 2026)

`docker-entrypoint.sh` prints the change that fixes it when the data directory
is mounted read-only, or when a container started with `--user` cannot write to
it. It never refuses to run: one-off commands work without writing, and a
server that cannot start still exits by itself. Root's permission error is
ignored, because a root-squashed network share can be writable by the pulse user.
`TestDockerEntrypointExplainsAnUnwritableDataDir` covers the messages.

### Release notes can open Summary (24 December 2026)

`whatsNewModel.ts` accepts `/summary` as the page a release note or its picture opens, with
the label "Open Summary", only in builds that show Summary, as it already does for
`/software-updates`. Elsewhere the link is left out. Proof:
`frontend-modern/src/components/__tests__/whatsNewModel.test.ts`.

### Release note for the Map inside Summary (25 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` tells people on alpha and beta builds that the
Map is part of Summary, how to switch to it, and that links to `/map` still work. Installers,
updates and release artifacts are unchanged. Proof: `whatsNewModel.test.ts`.

### New alpha and beta installs start with one question (28 December 2026)

A new install of an alpha or beta build opens on `/start` and asks what Pulse should look after
first. Release candidates, stable builds and installs already in use start as before.
`docs/releases/RELEASE_NOTES_UNRELEASED.md` and `docs/INSTALL.md` say so. The bootstrap token,
installers, updates and release artifacts are unchanged. `tests/integration/tests/helpers.ts`
accepts either first page. Proof: `internal/featurerelease/policy_test.go`,
`scripts/release_control/render_release_body_test.py`.

### Reverse proxy note limited to Pulse Pro (25 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` now says that the limit on reverse proxy users without
the admin role only affects Pulse Pro. Community refused those people before, because
`RequirePermission` rejects them while the default authorizer is active. Release promotion,
artifacts and installers are unchanged.

### Agent files when going back a version (25 December 2026)

A backup made by an update from inside Pulse includes the agent installers and their signatures.
Going back restores them once the server itself is restored. It then removes agents, helpers and
runners of the version being left, so the server fetches its own version when one is needed. They
stay when both versions are equal, as after switching between Community and Pro. A backup from v6.11.0 or earlier has no
installers. Then the installed ones stay, without signatures that do not match them.

Agents of other versions in `bin/` are not deleted by an update. When there is not enough space,
the update screen and the server installer name them and the space they take.
Proof: `install_files_test.go`, `root_install_sh_test.go`.

### Release notes for the two sign-in limits (25 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` tells users that a session ends 90 days after sign-in
and that an OIDC sign-in finishes only in the browser that started it, and who will notice. Agents
and API tokens are unaffected, so installers and updates need no change.

### Release note for export tokens (25 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` tells people whose scripts export the configuration with
a read-only token how to replace it, and says which alert addresses such a token no longer sees. Installers, updates and the backups they take do not use an
API token for this, so they need no change.

### v6.13.0 upgrade notes (27 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` tells people with scripts, under a heading that names v6.13.0,
that a partial alert settings update keeps what it leaves out and that unknown setting names are refused. Installers
and updates are unchanged.

### Upgrade note for worn SSD alerts (27 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` says, under a heading that names v6.13.0, why an alert for a worn
SSD on a Proxmox node may appear after the update. Installers and updates are unchanged.

### Installer copies (27 December 2026)

`install.sh` publishes the TrueNAS runtime copy as a new file and refuses a path that is not a
regular file. `install.ps1` runs only the prepared copy, never the download.
Proof: `TestInstallSHPublishesTheTrueNASRuntimeCopyAsANewFile`,
`TestInstallPS1AgentDownloadIsServerVersionAware`.

### Token error checks read their whole input (27 December 2026)

The Proxmox token error checks in `install.sh` give `grep -q` a here-string, never a
pipe. With `pipefail`, a match on the first of several lines could count as a miss, and the
installer then skipped adding the node. Proof: `TestRootInstallTokenErrorChecksFindEarlyMatches`.

### Release note for provider control planes (28 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` asks providers who run their own control plane to
update it to v6.13.0 soon. The steps in `docs/MSP.md` don't change. The note links to the v6.12.0
copy of them, because relative links break in a release body. Proof: `docsLinks.test.ts` and
`render_release_body_test.py`.

### Release notes for agent limits and TrueNAS over http (27 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` says that TrueNAS connections without HTTPS now show
a warning and keep working, and that agents behind a trusted proxy are limited by their own
address. Both notes sit under a heading that names v6.13.0, because a section is published only
with the version it names. Installers and updates need no change. Proof: `docsLinks.test.ts`.

### Release note for organization address limits (27 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` says which Proxmox and email connections now follow an
organization's address limits, that these use no web proxy, and that existing connections keep
working. Installers and updates need no change. Proof: `docsLinks.test.ts`. The note sits under a heading that names v6.13.0.

### Release note for hosted suspensions (27 December 2026)

`docs/releases/RELEASE_NOTES_UNRELEASED.md` tells people who host Pulse for other organizations that
only the service's administrator can suspend one or lift a suspension, and that scripts must sign in
instead of using a token. Installers and updates need no change. It tells people who run the control
plane to update that first and check `suspension list`, and `docs/MSP.md` gives the commands and says
that pages already open stop updating soon after a suspension.
Proof: `docsLinks.test.ts`.

### What's New names the new pages (27 December 2026)

After an update to the first version where somebody can open a new page, the notice in
`WhatsNewCard.tsx` names it, unless it already introduced itself in this browser.
`WhatsNewContent.tsx` lists the new pages with a button to each, after Breaking changes and
before the release's own highlights. A page the build does not show is never named. The list is
`utils/newFeatures.ts`, not the release notes, so it cannot be left out of a release.
`stores/featureIntroductions.ts` keeps the version that announced each page under
`pulse-announced-<feature>`, so a later version does not call it new again.

The notice still yields the session to another low-priority notice. The version then stays
unseen, so the notice comes in the next session. It used to be marked as seen and never came.
Proof: `WhatsNewCard.test.tsx`, `featureIntroductions.test.ts` and `newFeatures.test.ts`.

### Update backup retention only touches its own folders (30 December 2026)

Retention considers a folder only when its name is the managed prefix followed by the
updater's own timestamp. Other `backup-…` folders in the data directory belong to the user.
Proof: `TestPruneRetainedUpdateBackupsLeavesUserFoldersAlone`.

Retention prunes after an update is installed, not after its snapshot is made. An update
that fails while installing puts its agent scripts back and removes its own snapshot, so
repeated failures cannot delete snapshots of earlier versions. The snapshot stays when the
scripts cannot be put back. Proof: `TestApplyUpdateThatCannotInstallKeepsEarlierBackups`.

## Release-body updater ownership (30 September 2026)

Each executable `/bin/update --version` example in a published body must carry
its own nearby condition: only use it when that helper was installed by the
Pulse server installer. A warning in a distant highlight does not scope an
unqualified install, rollback or authored Before-you-upgrade command. The
existing generated sections retain their signed, version-pinned installer
fallback for community-scripts installations or an unknown helper owner.

`validate_release_body_shape` applies `validate_server_updater_guidance` to
the complete body before accepting it; it rejects unsafe examples rather than
rewriting the author's instructions or selecting another rollback version.
`render_release_body_test.py` exercises all three unsafe published contexts,
distant-scope rejection, and valid generated and inline ownership conditions.
This changes publication validation, not installer behaviour, immutable release
contents or proof of an installed upgrade/rollback.

## Rootful qualification source closure (1 October 2026)

The rootful source manifest includes `internal/filesystemprobe` and
`pkg/agents/filesystem`: both are compiled dependencies of the current collector
and qualification harness. Omitting them would leave the attested packet
unbound to filesystem-observation code that it actually executes. The closure
test enumerates all repository-local dependencies of the install-test binary,
collector and helper and reports every missing package together. No qualification
gate, source exclusion or production permission is relaxed by this correction.


### Aligned Go patch graph (5 October 2026)

`go.mod` and `go.sum` move only `github.com/klauspost/compress` to 1.20.1
and Kubernetes `api`, `apimachinery` and `client-go` together to 0.37.1.
Other dependencies, compiler pin, installer inputs and managed runtime
orchestration stay unchanged; retained older checksums are not pruned.
The dev-runtime proof rejects missing checksum pairs, a downgrade below these
reviewed floors and a split Kubernetes trio. These structural controls do not
establish compatibility or package availability. Exact committed-graph
acquisition must verify the new Go module/checksum content before a fresh
worker selects it. Acceptance additionally requires the existing actual
metrics wire/decompression and Kubernetes agent controls, managed-runtime
smoke tests, read-only graph tests/vet and real server/agent builds at the same
source. No install, release or native Kubernetes acceptance is implied by a
manifest edit or acquisition receipt.

### Non-storage Go dependency refresh (24 October 2026)

The next managed graph advances compress to 1.20.3, Moby API/client to
1.56.1/0.6.2, Prometheus client/common to 1.25.0/0.72.0, gopsutil to 4.26.9,
and x/crypto, x/sync, x/sys and x/term to 0.58.0, 0.24.0, 0.49.0 and 0.47.0.
Their seven indirect module updates are explicit in `go.mod`; dependency
classification (direct versus indirect) and unrelated pins are preserved.
The Go 1.26.10 toolchain, x/net 0.60.0, aligned Kubernetes 0.37.1 trio,
SQLite 1.59.0 and libc 1.75.7 stay unchanged. This is not the storage update
from the wider managed proposal.

`go.sum` adds exact module and go.mod checksum pairs without pruning the
previous records. The managed graph check in `scripts/tests/test-hot-dev-bg.sh`
enforces all ten selected direct floors, their checksum pairs and the existing
Kubernetes alignment. These checks establish graph structure, not official
module integrity or runtime compatibility. Acceptance still needs verified
exact-graph acquisition, read-only module resolution, the affected Docker,
metrics wire/decompression, host-agent and authentication tests, managed-runtime
smokes, vet and real server/agent builds. No advisory clearance, installed
recovery or delivery is inferred from a manifest change or acquisition alone.

### Separated metrics and HTTP patch graph (24 October 2026)

The separated non-storage proposal advances `github.com/prometheus/common` to
0.72.1 and `golang.org/x/net` to 0.61.0. Existing direct/indirect classifications,
the compiler, all other explicit pins and the complete modernc runtime stay
unchanged; this does not admit the deferred SQLite/libc update. `go.sum` retains
previous records and adds the six exact module/go.mod records from the managed
proposal, including x/tools 0.51.0 selected by the new graph. Those proposed
checksums still require official exact-graph verification.

`scripts/tests/test-hot-dev-bg.sh` now enforces both reviewed floors and their
checksum pairs, whether a required module is direct or indirect. Structure alone
is not compatibility: acceptance requires completed exact-graph acquisition, a
fresh matching worker, read-only graph resolution, module verification, the
existing actual metrics-wire/decompression and HTTP/IDNA compatibility tests,
affected authentication/agent tests, managed-runtime smokes, vet and real
server/agent builds. No rendered field or frontend state is intentionally
changed. Acquisition or a passing source check is not installed recovery,
release acceptance, or permission to resume the excluded crash investigation.

### Complete CI dependency-change classification (6 October 2026)

Build and Test consumes the complete changed-file list before choosing the
existing strict frontend audit. An early manifest, lock or audit-runner match
must remain `frontend_deps=true` even when later files exceed the shell pipe
buffer; a producer SIGPIPE must never select inherited-advisory warning mode.
Exact strict paths, unknown-base fail-wide behaviour and unchanged-graph warning
policy stay the same. A failed Git diff produces no successful classification.

`TestFrontendChangeClassificationPreservesStrictAudit` executes the actual YAML
shell with bounded offline Git-result fixtures, including large early/late
matches, documentation/code controls, lookalikes and unavailable bases. Its
downstream controls run the real audit script: the same critical fixture blocks
a changed graph and warns only for an unchanged graph. It makes no registry
request and does not clear an existing advisory or establish hosted acceptance.

### Native Windows command verdicts (6 October 2026)

The native agent and service-lifecycle workflow checks each build, version,
self-test and lifecycle command immediately. PowerShell's final exit handling
alone can hide an earlier native failure behind a later successful command.
The service harness also checks captured version and service-query exits before
accepting their text. Exit regressions cover all twelve boundaries (seven
workflow commands and five harness commands) and reject tolerant steps;
Windows CI also executes the actual guards against failed and successful native
processes, including the unguarded masking control. An unavailable local
PowerShell is an explicit skip, not native acceptance. Installer behaviour,
service-state exclusions and the existing lifecycle checks are unchanged.

### Native frontend graph admission (7 October 2026)

The existing native-agent jobs install the locked frontend graph and build real
API-linked assets on every platform. Windows additionally executes generated
installation commands using that graph's test runtime in PowerShell 5.1. Both
PR and main path filters therefore include the frontend manifest and lockfile,
even when no Go or command-generator file changes. Ordinary UI-only edits do
not gain a new full native matrix trigger.

`TestNativeAgentWorkflowAdmitsFrontendGraphChanges` decodes each event and rejects
either omitted graph input or a later exclusion. Existing real-build ordering,
Linux helper, Windows exit/service and installer checks remain unchanged. This
is admission coverage, not a local Windows/macOS verdict or installed recovery.

### Native server-upgrade source admission (11 October 2026)

The native Unix installer inventory already exercises the root `install.sh`,
`scripts/pulse-auto-update.sh`, and their service-state/log-sink, systemd-oracle
and service-discovery Python fixtures. Both push-to-main and PR path filters
now admit those five exact inputs, so changing one alone cannot bypass the
existing native matrix. Agent install triggers, jobs, tools, assertions and
deadlines are unchanged; no unrelated script or UI path is added.

`TestNativeInstallerWorkflowAdmitsServerUpgradeSource` decodes each event and
rejects deletion or exclusion of each input independently. Existing installer
tool/partition and frontend-preparation controls still require the complete
Unix inventory. This fixes check admission, not a macOS verdict, published-key
installation, LXC restoration or the cause of a customer's stopped update.

The macOS Linux-server fixture tool directory also supplies verified GNU `cp`.
The server's script-bundle publisher uses `cp --remove-destination` so replacing
a staged symlink cannot overwrite its unrelated target; native BSD `cp` cannot
execute that call. Keep this dependency local to both installer-test phases,
not on the native agent/runtime path. Missing or non-GNU copies must fail tool
preparation before exporting the fixture path. The registered
`TestNativeInstallerFixtureToolsAreRealAndStepLocal` executes both phase shells
with an unusable native `cp`, checks the selected executable, and exercises the
actual replacement flag with file bytes and an unchanged symlink target. The
signature-sidecar fixture also supplies the publisher's error logger, so a
failed copy reports its real diagnostic rather than a missing shell function.
This supplies Linux fixture semantics, not a macOS or installed-upgrade verdict.

The same step-local directory supplies verified GNU `sha256sum`. The registered
frontend transfer fixture executes Linux CI's `--check --strict` recipe; the
native macOS utility does not accept those options. Both installer phases must
resolve the verified tool without changing native agent/runtime PATH. Missing
or non-GNU hashing fails before fixture-path export. The registered fixture-tool
test exercises strict valid, corrupt and malformed checksum inputs plus the
actual eight frontend packet/identity/retry controls with an unusable native
hash tool behind the staged directory. Production digest, archive admission,
artifact identity and full required checks remain unchanged; containing hosted
macOS results remain separate from this offline recipe proof.

### Bounded Docker module-proxy recovery (7 October 2026)

The Docker backend builder uses `scripts/go-mod-download.sh` with the same
`go.mod`, `go.sum`, Go toolchain, proxy/sum database and module/build caches.
Only a failed download whose every diagnostic matches the observed HTTPS
HTTP/2 `stream error ... INTERNAL_ERROR; received from peer` may run again.
There are at most three attempts, each terminated at 180 seconds with a
five-second KILL backstop, with two- and four-second delays. Every failed attempt's output remains visible. Access
refusals, checksum/integrity errors, unknown or mixed diagnostics, missing tools,
timeouts and signals stop with the observed nonzero exit; an exhausted transport
failure never becomes a success. No alternate endpoint or graph rewrite exists.

`test_go_mod_download.py` executes the actual Docker RUN command and POSIX shell
helper with controlled Go outcomes, including recovery, exhaustion and refusal
precedence. Script smoke discovers it automatically. The existing Docker build
contract checks the helper staging, unchanged cache/graph inputs and bounded
command. These are offline command proofs, not a hosted Docker build, public
proxy recovery, E2E acceptance or installed customer result. The hosted checks
still have to build the image and execute the unchanged suites.

### Windows installer acceptance engine and absence (8 October 2026)

Native installer parsing, service-removal failure controls and actual lifecycle
execution use Windows PowerShell 5.1, never a PowerShell 7 substitute. A missing
or mismatched engine on Windows fails rather than skips. The dedicated runner
rejects pre-existing or unknown service/state instead of deleting it before the
proof. Both first and repeated uninstall require independent SCM, binary, state
and listener absence; only the exact SCM not-found identity/category proves
absence. Failed listener enumeration remains a failure. This changes validation,
not installer authority, transport, enrolment or host containment.

`TestWindowsAgentLifecycleRequiresExactEngineAndIndependentAbsence` rejects the
complete supplied parent and fourteen removed/changed controls. Native
`TestWindowsAgentLifecycleObservationRuntime` executes the actual harness
functions with fourteen no-mutation absence/failure/repeated-uninstall/owned-cleanup controls;
the existing real lifecycle job then uses real SCM. Linux skips are explicit and
do not establish a Windows parser, native runtime, reboot or installed result.

Clean-runner admission checks service, binary, state and listener absence before
machine-environment mutation. A rejected admission cannot clear a pre-existing
machine setting. Cleanup restores only the captured prior setting, even when
owned server teardown fails; an unconfirmed stop fails and retains the handle
rather than reporting clean teardown. Real Windows execution and full terminal
cleanup evidence still have to be returned by the existing native CI job.

The same native job now runs the saved-removal invoker controls and its
loopback-only peer tests. Its real installed lifecycle checks four adverse
unregistration responses before confirmation/repeated cleanup, authenticates
with the saved synthetic token and exact ID, and compares every recovery
file's bytes/ACL and state-directory ACL after each refusal. Removal children
have no supplied or inherited connection selectors and must return within a
bounded deadline. A `-NonInteractive` installer error prints but opens no modal
dialogue; interactive behaviour is unchanged. The agent-lifecycle contract
owns these exact-ID/retention boundaries. Source/HTTP tests and Linux skips
do not substitute for the containing Windows PowerShell 5.1/SCM job, saved-CA
transport or installed customer acceptance.

### Server-only installer release discovery (9 October 2026)

The server installer uses one selector for its installer-script URL and server
archive target. Automatic discovery admits only published Pulse server tags:
three numeric version components, optionally followed by `-beta.N` or `-rc.N`.
Chart-only and unrelated tags never become a server version. Stable additionally
requires a false prerelease flag and a stable-shaped tag; preview keeps the
existing published-list order and admits stable releases as well as previews.

Selection consumes one complete top-level JSON array with each selected tag's
own boolean draft/prerelease fields. Truncated, concatenated or failed transport
output cannot contribute a tag. Missing or failed jq no longer permits text
extraction that loses those fields. The existing public-redirect fallback checks
the same server/channel tag scope; if neither route yields a candidate, discovery
stops with connectivity/parser and exact-version guidance. Explicit pins and
cached targets, automatic-downgrade refusal, signature verification, architecture
admission and service/persistent-state boundaries remain unchanged.

`TestRootInstallReleaseSelectionRejectsChartAndUnknownMetadata` executes the real
sourced selectors with offline transport doubles through the tag, installer URL
and archive-target consumers. Controls cover chart-before-preview ordering,
drafts, stable/beta/RC channels, compact/pretty and malformed metadata, missing
or failed parsers, failed transport with a plausible body, redirects, pins and
downgrade refusal. Existing extracted-function tests include the shared selector.
These are source-level selection controls, not native installation, published
release acceptance or a repair to a third-party community helper.


### Combined-batch native fixture reconciliation (11 October 2026)

The real provider-MSP startup fixture is Linux-only at compile time, matching
its existing Linux transport admission. Its cloud-control-plane import must not
pull Unix filesystem types into Windows installer test compilation. Windows
installer and lifecycle tests remain enabled; the startup fixture still runs in
the Linux process proof and hosted Compose job.

Successful command stdout alone supplies container identities, published ports
and bootstrap facts. Stderr warnings remain logged evidence, never arguments to
the next Docker command. Failure diagnostics retain both streams and the original
nonzero exit. `TestProviderMSPStartupCommandSeparatesDiagnostics` checks three
consumer shapes with controlled successful stderr; it is not Docker acceptance.
Hosted mounted-secret/readiness/persistence/refusal/cleanup checks remain required.
Frontend fixture reformatting retains all assertions and changes no runtime UI.


### Current v6 migration guidance: preserved-state upgrade and recovery

The existing `docs/UPGRADE_v6.md` and byte-identical shipped guide are migration
entry points, not independent generic update or downgrade recipes. Historical
release and rollback packets remain historical; they grant no compatibility
claim for an older binary against current migrated data. This active guidance
supersedes the early-cutover shortcut wording above, not retained release facts.

Preparation distinguishes a configuration export from a consistent full-state
backup, with matching keys and deployment settings. Existing service/data paths,
credentials, agent identity and runtime edition survive. The guide routes CLI,
Docker and Helm users to existing deployment-owned procedures; it does not
execute an unknown helper, recreate unrelated services, discard configured
values/volumes or replace private Pro with public Community. Old signing-root
continuity warnings retain verified trust migration without prescribing a
reinstall or weakening signatures.

Post-upgrade observations distinguish running version, edition, ordinary
collector/notification recovery and agent convergence from download/signature
success. They do not induce notifications or active diagnostic traffic. An
uncertain attempt retains original stop evidence and backups, uses timer-only
containment when appropriate, and restores matching data/keys only through the
stopped-service recovery path. Historical v5 testing requires an isolated,
disconnected recovery copy; a generic binary downgrade is not data rollback.
Relay is not offered for new purchases; existing subscribers preserve their
current-price Pro entitlements and private runtime while subscribed.

Verification: `scripts/tests/test_upgrade_v6_docs.py` checks the complete
preparation/routes/recovery/compatibility chain and actual local link targets;
`release_promotion_policy_test.py` preserves the trust warning and current
procedure routes without forcing the retired shortcuts. Consuming Docs/router
browser proof at desktop and phone must inspect the rendered safety boundaries,
keyboard/touch linked recovery navigation and direct/reload fragments. These
are help qualification, not installed upgrade, native recovery, paid deployment
or release acceptance.

### Canonical Markdown and router graph maintenance (3 November 2026)

The shared frontend manifest and lock are one graph. A managed proposal's
package records must not replace newer canonical serializer, sanitizer, glob
or lint-tooling security repairs. Marked 18.1.1 and Solid Router 1.0.0 retain
every other canonical lock record and every override; Vite remains on the
reviewed 6.4.5 line. The separate Vite 8 bundler migration is not implied by
those runtime updates, and neither chunk budgets nor SRI/preload requirements
are relaxed to admit it.

Kubernetes Overview reads its selected cluster query value once before
narrowing it to a string. Its selected-row state and toggle use that same
accessor, preserving ordinary bookmark restoration, namespace clearing and
shared-search state without passing a possible query array into the table.
This does not grant access to resources or change server-side filtering.

Completion requires the exact committed graph's clean install, registered
security/serializer/Markdown/router consumers, full types and lint, embedded
build and unchanged bundle/preload/SRI checks. The installed-package assertions
in `dependencyTooling.test.ts` include Marked and Router so a stale local tree
cannot stand in for those consumers. `KubernetesPageSurfaceUrlFilters.test.tsx`
exercises bookmarked selection, deselection and replacement through the real
router and containing tables. Required desktop/narrow browser interactions and
native pixel inspection, the complete dependency audit and independent review
remain distinct proofs; a lock acquisition or metadata read establishes none
of them.
