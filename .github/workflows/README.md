# GitHub Actions Workflows

## Trust contract

`scripts/check_workflow_trust.py` validates every workflow during the script
smoke suite. Remote actions and reusable workflows must use full commit SHAs,
container actions must use SHA-256 digests, and GitHub-hosted runners must use
dated image labels rather than moving `-latest` aliases.

The audit also requires trust-bearing workflow structure to remain directly
visible in canonical block YAML. Escaped or explicit mapping keys,
anchors/aliases/tags, non-empty flow mappings, inline `jobs` or `steps`, and
noncanonical job declarations are rejected because YAML expansion can
otherwise hide permissions, runner identity, dependencies, or executable
steps from lexical policy checks.

Checkout pins additionally belong to a reviewed allowlist whose current floor
includes GitHub's fail-closed fork-PR protection for privileged events. The
audit rejects `pull_request_target` except for the exact, metadata-only closed-PR
capacity reclaimer, and rejects checkout's `allow-unsafe-pr-checkout` opt-out.
That exception can only run the protected default-branch helper, has no shell,
cache, artifact, container, secret, or pull-request checkout ingress, and is
machine-checked down to its permissions, dependencies, and generated program.

Release, signing and registry credentials (update signing, Apple, SignPath,
Windows signing, Docker Hub and `WORKFLOW_PAT`) may be read only by a job that
declares the literal `environment: release`. That environment admits `main`
and post-merge `release-dispatch/*` branches, which only the release
dispatcher App can create, so a run on an unmerged branch never receives them.
Demo-host and CI-tailnet credentials likewise need a deployment environment
(`demo-stable`, `demo-preview-v6`, `infra`, or the demo workflow's resolved
choice). The audit matches secret expressions across lines and comments,
rejects dynamic `secrets[...]` access and workflow-level secret env, and
requires any push workflow that reads a secret to admit exactly
`branches: [main]`, because a pushed branch runs before any review. The public
license verification key is not a credential and stays repository-wide.

JavaScript action pins that previously selected Node 20 also belong to a
reviewed Node 24 allowlist. Release-candidate artifact downloads use
`actions/download-artifact` v8.0.1 and issue automation uses
`actions/github-script` v8.0.0; the audit rejects a return to their Node 20
pins before GitHub removes that runtime from hosted runners on 23 September
2026.

`workflow_run` is also a privileged trigger. Every handler must filter its
upstream workflow to the literal canonical branch `main`, and checkout steps
must not select code through triggering-run head metadata. These handlers also
cannot download upstream workflow artifacts or reacquire repository code with
command-line Git/GitHub clients or Actions artifact APIs. Upstream artifacts
remain untrusted data; move any future artifact consumer behind an independently
authenticated, non-`workflow_run` handoff before privileged use.

Every `actions/checkout` step must also set `persist-credentials` explicitly.
Use `false` unless a later command in the same job performs an authenticated
Git write. The small number of write-path exceptions use `true` with the
machine-checked `# required: authenticated git writes` rationale.

Every job that executes on a runner declares one literal `timeout-minutes`
budget. Reusable-workflow caller jobs cannot set a timeout and delegate that
responsibility to each runner job in the called workflow. The trust check
rejects omitted, dynamic, duplicate, zero, or platform-invalid budgets so a
stalled check or publisher cannot silently occupy a runner for GitHub's
six-hour default.

Each workflow declares its default `GITHUB_TOKEN` permissions explicitly, and
both workflow defaults and job-level overrides enumerate scopes instead of
using `read-all`, `write-all`, or dynamic grants. Workflow inputs, secrets,
`github.token`, step and job outputs, and attacker-controlled GitHub event
metadata are passed to `run` steps through `env`; they are data and must never
be interpolated into the generated shell program. Outputs remain data even
when an intermediate step parsed or validated them, because later substitution
would turn their value back into shell source.

The same boundary applies to action inputs that are themselves executable
source. The audit recognizes the script inputs of `actions/github-script`,
`azure/cli`, and `azure/powershell` and rejects workflow or event data embedded
in those programs. Pass the value through step `env` and read it from the
script's process environment instead.

Jobs that receive repository secrets or a write-capable
`GITHUB_TOKEN` do not restore or save caches. This includes setup-action
dependency caches, direct Actions caches, and external BuildKit cache imports:
cache contents are unsigned mutable build input, while provenance only records
what the workflow produced. Read-only jobs may still cache locked dependencies.

Those privileged jobs also run only on a reviewed, literal GitHub-hosted image.
Persistent self-hosted runners can retain executable state from an earlier job,
and dynamic runner expressions can silently move a credential boundary. Local
self-hosted acceleration therefore remains free of repository secrets and
read-only.

Passing data through `env` does not make it safe to append to the runner's
`GITHUB_OUTPUT`, `GITHUB_ENV`, `GITHUB_PATH`, or `GITHUB_STATE` command files.
The audit follows workflow data and values read from the event payload through
local Bash and PowerShell assignments before rejecting command-file writes, so
renaming a value is not mistaken for validation. Use
`scripts/write_github_output.py` for output data: it validates the output name
and chooses a random multiline delimiter that cannot collide with the value.
This prevents embedded newlines from creating additional outputs or
environment entries.

Workflows triggered by `pull_request` cannot reference repository
secrets. Canonical governance therefore keeps its pull-request checks local to
the public checkout. `canonical-private-governance.yml` performs cross-repo
status, control-plane, subsystem-registry, subsystem-contract, mobile
compatibility, and repo-governance checks only after a push to `main`, so
unmerged pull-request code cannot replace the instructions that receive
`WORKFLOW_PAT`. The public job still audits contract structure and every public
path; only private path existence is deferred to that credential-isolated job.
Public configuration is not exempt: pull-request workflows must use repository
variables or checked-in values rather than the secret context.

## Release Continuity

The `security-scan.yml` backstop checks the latest stable release lock and
activation identity every six hours. Once a day it also runs only its
dependency advisory scans (`govulncheck` for every Go module and the npm audits
for every workspace) against main, so a newly published advisory, including a
Go standard-library fix that needs a toolchain move, fails a scheduled run the
day it appears instead of first failing a release build. Its weekly run and an immediate read-back
after every stable release convergence perform the full verification from the
public surfaces customers use. They bind the immutable
GitHub release and activation marker to one source commit, authenticate every
checksummed release asset and SSH signature, re-verify release and build
attestations, and require the exact Docker Hub, GHCR, and OCI Helm identities
to remain equal to the digests committed at activation. Stable Docker Hub and
GHCR discovery aliases (`latest`, major, and major-minor) must also retain
those identities. Every run requests 90-day retention for a machine-readable
evidence packet, including partial outcomes when a check fails; GitHub applies
the repository's configured retention maximum and reports any clamp in the
workflow warning. Six-hour lock-watch evidence explicitly records its narrower
`release_lock` mode and skipped full-surface checks. The job is read-only and
requires the public `PULSE_UPDATE_SIGNING_PUBLIC_KEY` repository variable. A
failed release-trust check still permits activation-marker inspection when the
tag, numeric release ID, and exact source SHA are structurally valid. This
exposes independent marker damage in the same evidence packet; it never admits
the release or enables later delivery checks unless both trust checks pass.
Scheduled and push-time npm audits classify JSON results, use one-minute
registry attempts, and retry an unavailable audit endpoint. Advisory findings
are conclusive immediately, even if the same response contains a transport error. The
scheduled security scan, the dependency advisory watch and dependency-changing
builds fail on any finding and when three attempts produce no result. A build
with an unchanged dependency graph warns on both instead and names every
finding, because its graph is the base commit's, so any advisory it sees is one
the base already has and that only a dependency change can remove. Audit steps defer their aggregate verdict so
an unavailable endpoint cannot suppress independent frontend checks or the
production bundle build; the preceding clean install disables npm's duplicate
best-effort audit request.
Activation inspection also requires exactly one uploaded marker and compares
the downloaded byte count and SHA-256 value with GitHub's release-asset
metadata, so a valid-looking JSON response cannot silently replace or truncate
the packet that the release advertises.

`stable-install-continuity.yml` complements those byte-identity checks with a
weekly reinstall of the advertised stable release from its public assets, with a
second Saturday slot in case Wednesday's run is missed or precedes publication. It
admits only the immutable stable identity accepted by the same continuity
validator, calls the release install-and-boot smoke under a read-only token,
and verifies the live service health and exact version. The privileged systemd
smoke environment is digest-pinned because a floating container image would
otherwise be an unreviewed code path inside the release gate.

`release-lifecycle-rehearsal.yml` is a daily shadow rehearsal of the systemd
lifecycle between two published releases, in the same digest-pinned systemd
container. It installs the older release with its signature-verified
`install.sh --version`, seeds real settings through the API, upgrades with the
installed `/bin/update --version <to>` helper and rolls back with the documented
`/bin/update --version <from>`, checking version, health, unit state, settings
and data-dir survival after each step. It verifies that the same `pulse.service`
start is running the installed executable before and after the runtime reads.
It is read-only, uploads nothing and gates nothing; results are in the job log
and step summary. Run
`scripts/release_lifecycle_rehearsal.sh --from <tag> --to <tag>` to reproduce
it locally (`PULSE_REHEARSAL_ENGINE=podman` on hosts without Docker).

`release-signing-preflight.yml` checks that the macOS release signing path
would work, without building or publishing anything. It runs every six hours
at 23 minutes past the hour and on manual dispatch from `main`. The schedule replaces the nightly
release rehearsal that dispatched it until that rehearsal was switched off with
the release steward on 4 October 2026. A failed scheduled run opens an issue
titled "Release signing preflight is failing", or comments on the open one, and
the next passing scheduled run closes it. On a `macos-15` runner it imports
the Developer ID certificate into a throwaway keychain, requires the configured
identity to be valid for code signing and at least 30 days from expiry, signs
and verifies a probe binary with a secure timestamp, and reads the Apple notary
submission history with the release notary key. The notary service refuses
every request while a required Apple developer agreement is unsigned or
expired, so that read catches the failure that stopped v6.4.6-rc.1 without a
submission. It shows the credentials are accepted, not that a submission would
be Accepted. The certificate and notary checks run independently, and each of
its four checks (Developer ID signing, identity, certificate and Apple notary
access) reports one outcome under its own title, an error annotation or a
`passed` notice, so a check that was never reached is distinguishable from
one that passed. It uploads nothing and gates nothing.

`memory-regression.yml` compares Pulse's memory with the latest stable release,
daily at 04:41 UTC and on manual dispatch, both on `rcourtman/Pulse` `main`
only. It requires an immutable published stable release and pins its tag's
commit once before the estate jobs start. All four comparisons check out the
workflow event's exact candidate commit, configure Go without caching, and
fetch the pinned stable release tag from `rcourtman/Pulse` into `baseline`
after verifying that the fetched tag resolves to the pinned commit. Their
summaries and `result.json` retain both commits and the stable tag, even when
sampling is incomplete. Each job builds
that pair from source with a placeholder frontend and runs both for 15 minutes
at once against the same small mock estate (2 nodes, 24 guests, a Docker host, telemetry off, no
licence server), and splits steady-state resident memory into the Go heap, memory
outside Go (where the SQLite driver allocates) and file pages
(`scripts/memory/compare_release_memory.sh`). Each instance binds its own
kernel-assigned loopback metrics port instead of racing for the default port.
The watch does not scrape these endpoints. It fails when `main` uses more than
15% and 16 MiB more resident memory than the release. Both builds use the same
planned final third. An unavailable sample file, fewer than three RSS samples
in that window, or a gap of more than two sampling intervals leaves the
measurement incomplete, not a pass or a memory regression. Even a complete
sample window does not count if a Pulse process exits before the watch can
request its stop, returns a wait status other than 0 or 143 after that request,
or its load driver fails. The incomplete summary and `result.json` retain the
affected side, sample coverage and observed wait statuses. If the last RSS
sample for a side includes a usable process high-water mark, they also retain
that reading and its elapsed time. Partial peaks have no delta and are not a
comparison or a cgroup measurement. Wait statuses do
not identify the cause of a stop or establish a cgroup OOM kill. All four
estate artifacts also retain `worker-waits.json`, which binds the parent's two
worker wait statuses to the checked source pair, and the raw `run-*-wait.json`
files for observations from inside each worker. The parent writes its record
before profiling and summary generation. A missing or empty child record
does not establish how Pulse or its load driver stopped, even when the parent
observed that worker exit. Neither record is a memory verdict. A cancelled job
may not upload evidence. The optional
heap profile request is limited to five seconds; partial downloads are not
uploaded as profiles. A local run must use a new output directory so a missing
observation cannot be replaced by a prior run's profile or traffic data.
If Linux cannot supply the mapping breakdown for every sample in a run's
comparison window, the affected columns are unavailable rather than zero.
A complete, valid `VmRSS` window still supplies the verdict; misaligned sample
rows cannot supply one.
Over the same steady-state window it also reports CPU as a percentage of one
core and extrapolates disk writes and write calls to MiB per day, from
`/proc/<pid>/stat` and `/proc/<pid>/io`. CPU and write calls are reported, not
gated. Disk writes have a budget on every estate: a job fails when `main` writes
both 50% and 1,000 MiB/day more than the release. Over seven nights
in December 2026 no estate grew by more than 27% and 292 MiB/day, apart from
one sixfold rise that nothing flagged. Without I/O accounting the summary says the budget was not checked.
With the ordinary heap profile it reads each build's
`runtime.MemStats` once and reports the GC heap goal, heap allocated at the
read, idle heap spans not returned to the OS, bytes allocated since start and
completed GC cycles. A larger Go heap mapping with an unchanged heap goal is
allocation churn or retained idle spans, not more live data. This is one end
read, not a median, and an unusable read is shown as unavailable. The step summary has the tables, and the `memory-regression` artifact holds the samples, both heap profiles
and `heap-growth.txt`, which lists what grew by function. Mock fixtures live in
the heap, so a growth list led by `internal/mock` is not production memory. A
failed scheduled mock comparison opens its own marked CI watch issue or records
a transition on the untouched watch issue. A passing scheduled comparison can
record recovery of the check; it does not close the issue or resolve a user's
report. SQLite page caches only fill on large databases, which this short run
never builds; `pkg/db/pagecache_test.go` guards those on every pull request.
It gates nothing.

Its `compare-agents` job runs the same comparison on a second estate: a real,
non-mock Pulse with authentication on, fed by `scripts/memory/agent_load.py`.
That driver mints one install token per synthetic Unified Agent, posts gzip
host reports from 30 agents every 30 seconds (6 of them also send Docker
reports with 40 containers each), and keeps one dashboard WebSocket connected.
It records each report's latency and counts a report as failed after the
agent's own 15-second timeout.
Mock mode drops pushed agent reports, so only this estate reaches the
per-report registry refresh and state broadcast that #2199 measured. The
driver still checks report failures across the whole run. A memory comparison
also requires both drivers to reach the end of the planned final third,
with at least two accepted HTTP responses per configured host and Docker
report stream and a nonempty dashboard state update in that window. The
update must follow an initial state on the same connection. An initial
state before the window is valid for that connection; a handshake, welcome,
heartbeat or warmup-only update does not count. Missing traffic leaves
the observation incomplete; the summary and artifact keep same-window
counts separate from whole-run counts, including on failure. Older receipts
without these counts show `n/a`.
HTTP acceptance is not proof that Pulse applied any individual report, and
these counts do not establish uninterrupted delivery or recovery on a real
estate. The job reports memory and CPU without gating, applies the disk write
budget, and uploads `memory-regression-agents`. The scheduled issue reporter
reads only the mock job.

Its `compare-agent-modules` job repeats the agent estate with one change: the
candidate binary is the pinned stable release source built with `main`'s
`go.mod` and `go.sum` (`PULSE_MEMORY_CANDIDATE_BUILD=modules`). The script
copies those two files into the output directory and passes them to
`go build -modfile`, so neither checkout changes and the source pair binding
still holds. Both builds run the same Pulse code, so a difference comes from
dependency and toolchain requirements rather than Pulse changes. Comparing this
result with `compare-agents` separates the two for #1803. When the module files
are identical, the job measures run-to-run variation between two builds of
the same source. The summary, `result.json` and the `candidate-build` file in
`memory-regression-agent-modules` record which case ran. The job does not gate
memory and the scheduled issue reporter does not read it.

Its `compare-proxmox` job runs the same comparison on a third estate, gating
disk writes but not memory: a real, non-mock Pulse polling a synthetic 3-node Proxmox VE cluster (35 guests),
2 Proxmox Backup Server instances (5,200 fixture snapshots), and one connected
dashboard WebSocket (`scripts/memory/proxmox_load.py`). Neither mock mode nor
the agent estate exercises PVE/PBS polling, `recovery.db` ingestion, protection
posture refreshes, or PBS backup cloning. It requires node registration,
PVE/PBS polling, and dashboard state updates with all expected PVE guests. Each
guest must have a poll sighting within 60 seconds of the end of RSS sampling;
a roster retained since startup or an unrelated dashboard update is not enough.
For the final third used for RSS, the job separately reports the longest gap
and the guests with a gap over 60 seconds, including the window edges. Only
advancing poll timestamps seen by the dashboard within that window count.
This is diagnostic evidence, not a new gate or proof of where a gap occurred.
The job also requires a completed, nonempty snapshot response for each configured
PBS backup group on each datastore; registration, status requests and repeat
reads of one group cannot stand in for snapshot traffic. The per-build
`proxmox-*.json` in `memory-regression-proxmox` records PVE sightings, including
which synthetic guests exceeded the gap limit, and PBS group coverage by
instance and datastore. It also counts completed PBS datastore status responses
in the steady RSS window, with the longest gap per datastore including both
edges. A single status response or a gap longer than half that window limits
the comparison even when every datastore responded. This describes the
coverage of the observation, not a required poll cadence or a backup alarm.
The same window shows per-datastore distinct snapshot groups and completed
nonempty snapshot responses separately. Repeat listings count as traffic, not
as new groups, so equal coverage can still hide different work. Coverage from
warmup or a current status response cannot stand in for a current listing.
A zero does not mean a backup failure or require cached snapshots to be
requested again; an older report without response counts shows `n/a`.
An unfinished window has no steady observation. If sampling or a worker fails,
the summary and `result.json` still retain available Proxmox traffic separately
from the failed RSS comparison. A recorded zero stays distinct from unavailable
evidence; each side says whether its driver reached the planned sampling end.
Status responses do not establish backup reads; served snapshot groups do not
prove Pulse accepted, retained or displayed them. A completed comparison shows
RSS beside gaps, differing snapshot-listing work or missing coverage. A smaller
RSS reading alone does not establish lower memory use under equivalent polling.
The post-sample Backups API readback separates PVE and PBS row counts. It runs
after heap profiling but before the synthetic servers stop, so it measures
the live fixture rather than its teardown. The
PBS comparison checks counts by instance and datastore: equal totals with a
different breakdown, or no complete breakdown, limit the comparison. These
counts do not prove fresh reads or identify individual snapshots.
The first synthetic LXC holds memory between 91% and 94%, above Pulse's
default 85% guest memory trigger, so the same estate keeps a threshold alert
open while PVE and PBS polling run. In the steady RSS window, that alert's live
`metricStatus` on the dashboard must advance at least twice, with changing
values, no evaluation stamped after the frame that carried it, and no gap
over 60 seconds including both edges; otherwise the driver fails. An alert
opened before sampling and re-sent unchanged does not count. This shows
threshold evaluation in the polling estate, not notification delivery or
agent registration.
This does not change the watch's thresholds or gate this estate's memory. The
observations are synthetic, not an installed LXC memory test.

Its `compare-release-candidate` jobs measure what is about to ship. When a
published, immutable `-rc.N` release has a higher version than the latest
stable, they build that tag and stable from source and run the mock, agent and
Proxmox estates with `main`'s harness, so every candidate meets the same setup.
Neither memory nor disk writes fail these jobs.
With several such candidates, the most recently published one is measured. Each
summary names both releases and reports memory, CPU and disk writes. The
evidence is kept as `memory-release-candidate-<estate>`. They run only inside
this watch, never on a pull request. No release job waits for them, and the
scheduled issue reporter does not read them, so they cannot hold a release. A
candidate promoted before the next daily run is not measured, and betas are
covered only by the `main` comparison. Without a newer candidate the jobs skip.

`dependency-advisory-watch.yml` strictly audits the product frontend on
`main` every day. A newly disclosed advisory can affect an unchanged lockfile;
it may only warn on an unrelated pull request, but it fails this watch.
The job records `AUDITED_MAIN_SHA` and reads only that commit's
`frontend-modern/package.json` and `package-lock.json` for the audit. Repair
the smallest compatible graph on `main` and update the corresponding floors
in `frontend-modern/src/security/__tests__/dependencySecurity.test.ts`.
Confirm a patched version before acting on npm's suggestions; do not force an
upgrade or downgrade. There is no backport to a retained release branch.

The separate account frontend has its own daily strict audit in
`account-portal.yml`. It records `AUDITED_MAIN_SHA` and audits the two
`internal/cloudcp/portal/frontend` manifests from that scheduled main commit.
The scheduled job does not replace or run the portal's PR/main build, tests
and committed-embed checks. Both watches include development dependencies,
use the same bounded npm audit runner, and fail when a usable answer is
missing. They use hosted, read-only jobs without dependency installs, secrets,
persisted checkout credentials or artifact uploads. The weekly Security Scan still checks the
full npm workspace inventory and separates complete and production verdicts.

The shared `install-sh-smoke-body.yml` inherits its caller's token permissions;
keep it free of workflow- or job-level permission overrides. Continuity calls
that body directly with `contents: read`. The existing `install-sh-smoke.yml`
manual/release entry point retains `contents: write` for unpublished draft asset
GETs and forwards the same inputs to the body. Calling that draft-capable entry
point from read-only continuity prevents workflow admission before any job runs.

### When advertised stable is mutable

Treat a failed `immutable == true` check as release-integrity debt, not proof
that a downloaded binary is compromised or that the customer runtime is down.
Record the advertised tag, release ID, source identity and failed check separately
from installed health. A successful unrelated workflow does not clear it.

The repository setting checked by `scripts/check-github-release-immutability.sh`
applies to **future** publications only; it does not repair an already published
mutable release. GitHub documents this boundary in
[Preventing changes to your releases](https://docs.github.com/en/code-security/how-tos/secure-your-supply-chain/establish-provenance-and-integrity/prevent-release-changes).
Do not disable the continuity assertion, reset incident state, replace historical
assets, or delete/recreate a published release to obtain a passing result.

Recovery belongs to the governed release path: the release train cuts a fresh
candidate from `main`, which retains its exact source and artifact identities,
completes the 24-hour soak, and is promoted unchanged under the
[Release Train policy](../../docs/release-control/v6/internal/RELEASE_PROMOTION_POLICY.md#release-train).
An immutable prerelease alone does not satisfy those gates. After authorised
stable activation, require the continuity read-back for the newly advertised
identity; enabling the setting or changing a pointer is not verification.
Installed customer journeys, scheduled health outcomes and notification
receipt/recovery evidence remain separate checks. This procedure grants no
publication or deployment authority.

### When mutable stable and newer orphan tags coexist

Retain the continuity run's release, frontier and activation diagnostics together.
A mutable advertised release, a newer source tag without a release packet, and
missing activation digests are independent failures. Fixing one does not clear
the others. Record the exact orphan versions and registry names, not just the
latest RC; an immutable RC does not replace the advertised stable identity.

Use this decision sequence within the existing release authority:

1. Inspect the failed publication and convergence owners before proposing a
   retry. Retry convergence only for an already verified immutable activation
   packet with its original identities. It cannot supply missing assets or
   digests to a published packet, or turn an orphan tag into a qualified release.
2. For a replacement, choose an unused stable version newer than the exposed
   orphan stable versions, with its own qualified candidate. Preserve the old
   evidence; do not delete or retag the orphan merely to turn the scan green.
   Frontier validation compares versions against advertised stable: after a
   later replacement, older orphan tags no longer fail that specific check.
   This is supersession, not evidence that the old publication was successful
   or that customers pinned to its container version have migrated.
3. Repairs ship in a fresh candidate the release train cuts from `main`; the
   train schedules no patch releases. A fresh candidate restarts the 24-hour
   soak, and an older immutable RC or green main cannot lend its qualification
   to changed bytes. Promotion is mechanical: the train promotes the exact
   soaked candidate unless an open `release-blocker` issue stops it, with no
   per-release founder approval. This does not waive qualification, soak or
   delivery verification.
4. After authorised publication and convergence, require all release, frontier,
   activation and provenance checks for the newly advertised identity. A
   passing frontier alone can coexist with a mutable release and is not
   admission. Retain exact digest/alias readbacks and installed upgrade,
   rollback, health and receiver evidence separately; neither source tests nor
   tag supersession prove those journeys.

If a previously qualified stable target is available, any authorised pointer
rollback is containment only: newer orphan tags can still fail frontier
validation. If no qualified fallback exists, record that dependency rather
than presenting the old mutable release as trusted. Do not bypass the check
to unblock unrelated security results; skipped checks remain unproved.

Future release candidates also carry
`release-build-provenance.sigstore.json`, produced by the hosted
`build-release-candidate.yml` job after complete candidate validation. The
bundle is covered by the immutable candidate manifest and lets consumers
verify downloaded files offline against the candidate-builder identity.

## Issue Triage Automation

**File**: `issue-version-label-sync.yml`

- The silent metadata path runs on `opened`, `edited`, and `reopened` issue events. The shared helper at `.github/scripts/issue-version-triage.cjs` maintains version labels, `needs-version-info`, feedback classification and `needs-decomposition`.
- Its Node 24 job installs the exact locked Markdown lexer with lifecycle scripts disabled, then tests the helper before writing labels. Labels are written with the run's own `GITHUB_TOKEN`, granted only `contents: read` and `issues: write`, so the workflow reads no repository secret. Top-level fields count; quoted, nested, HTML and inline-code examples remain evidence rather than declarations.
- It reads the current report and labels before classifying; failed reads stop without an event-snapshot fallback, and closed issues or pull requests are skipped. A superseded declaration event cannot restore a cleared decomposition task. No release lookup is needed for metadata classification.
- Version-only retest posting and marked-request timeout closure workflows are retired. An older reported version or silence is not evidence of resolution.
- Community owns public follow-up and closure after whole-thread review, relevant-fix verification and confirmed released-source inclusion. The synchronizer neither adds nor removes the community-owned `needs-retest-on-latest` label. Classification uses individual label additions/removals rather than replacing the event snapshot, preserving concurrent Community label decisions. Existing labels and comments are context, not proof that a reporter has or has not replied.
- `needs-decomposition` is driven only by the structured **Additional actionable topics** form field. The [triage contract](../../docs/ISSUE_TRIAGE.md) requires human or agent judgment to create linked dispositions; the workflow does not infer or auto-create issues from free text.

## Tool credit

**Files**: `strip-tool-credit.yml`, `canonical-governance.yml`

- `strip-tool-credit.yml` removes coding-tool signatures, such as generated-by footers and private session links, from pull requests, issues, reviews and comments when they are opened or edited. It changes only text written by the maintainer or the maintainer's bot. The helper always comes from the default branch, the job reads no repository secret, and fork pull requests are skipped.
- The required `governance` job runs `scripts/check_commit_credit.py` over the commits a pull request adds and fails with the command that fixes them. The `commit-msg` hook runs the same check locally.
- Merge commits on `main` carry the pull request title only. Keep the repository's default merge commit message set to blank, so a description cannot reach the history.
- [Development and Automation Transparency](../../docs/AI_TRANSPARENCY.md) remains the disclosure of how Pulse is developed.

## Update Demo Server

**File**: `update-demo-server.yml`

Automatically updates the governed demo target after a release is published.
Stable releases update the public demo. Prerelease tags no longer update a
separate v6 preview demo after GA.

### Configuration Required

Create one GitHub Environment:

1. `demo-stable`

The environment must define the secret names used by the governed demo target.

Required environment secrets:

1. **DEMO_SERVER_SSH_KEY**
   - The private SSH key for accessing the demo server
   - Generate with: `cat ~/.ssh/id_ed25519` (or your key file)
   - Should be the full private key including `-----BEGIN` and `-----END` lines

2. **DEMO_SERVER_HOST**
   - The hostname or IP of the demo server

3. **DEMO_SERVER_USER**
   - The SSH username for the demo server (e.g. `root` or a deploy user with sudo access)

Required shared secret:

1. **TS_CI_DEPLOY_OAUTH_CLIENT_ID** and **TS_CI_DEPLOY_OAUTH_SECRET**
   - Tailscale OAuth client (business tailnet `tawny-powan.ts.net`, scope Auth Keys write only, restricted to `tag:ci-deploy`) used by the governed demo deploy/update workflows before SSH
   - The action mints an ephemeral, pre-authorized, tagged node key per run, so runners join and garbage-collect themselves; unlike the retired static `TS_AUTHKEY`, the OAuth secret does not expire every 90 days
   - The tailnet policy grants `tag:ci-deploy` TCP 22 to the stable `pulse-relay` demo host, which is all these workflows need
   - The former `TS_OAUTH_CLIENT_ID` / `TS_OAUTH_SECRET` pair named the July 2026 `tag:infra` client, which was revoked on 30 September 2026; demo updates failed with an OAuth 401 until this move
   - May be stored as repository secrets or repeated in the selected environment if desired

Required environment variables:

1. **DEMO_EXPECTED_HOSTNAME**
   - The remote `hostname` value the stable demo environment is expected to report
   - Stable example: `pulse-relay`
   - This is a host-identity guard: the workflow fails closed if the SSH secret points at the wrong machine

2. **DEMO_LOCAL_BASE_URL**
   - Local URL used on the target host for version and mock-mode verification
   - Example stable value: `http://localhost:7655`

3. **DEMO_PUBLIC_HEALTH_URL**
   - Public health endpoint for the stable demo target
   - Example stable value: `https://demo.pulserelay.pro/api/health`

Optional environment variables:

1. **DEMO_SERVICE_NAME**
   - Stable default: `pulse`
   - When set, the server installer derives the instance-specific install dir,
     config dir, update helper, and update timer from this service identity.

2. **DEMO_AUTH_USER** / **DEMO_AUTH_PASS**
   - Demo credentials used for post-update mock verification
   - Defaults to `demo` / `demo` when omitted

### How It Works

1. **Trigger**: Runs from the lease-owning Release Convergence workflow after an exact activation marker is committed
2. **Target serialization**: Enters the bounded FIFO queue for the shared `stable-demo-runtime` concurrency lock also used by emergency recovery; GitHub environment admission alone does not serialize work on the host, and the default single-pending concurrency mode would discard superseded pending operations
3. **Target selection**: Stable tags deploy to `demo-stable`; prerelease tags are skipped because the public v6 preview target is retired after GA
4. **Service identity**: Stable runs default to the `pulse` service identity
5. **Governance check**: Validates the selected tag is reachable from the governed release branch for that version
6. **Latest check**: Refuses to update the public demo unless the published tag is the latest stable release
7. **Network attach**: Joins Tailscale before any SSH step so governed demo targets can stay on private hostnames or Tailscale IPs
8. **Update**: SSHs to the selected demo host and runs the tag-matched root installer from that exact git tag
9. **Host identity check**: Verifies the SSH target reports the governed expected hostname before running installer or deploy steps
10. **Verify**: Checks that the new version is running, mock mode is active, and the public demo HTML serves the same frontend entry asset as the target service
11. **Browser smoke**: Uses the governed Playwright helper to prove the public demo still renders the login shell in a real browser
12. **Cleanup**: Removes SSH key from runner

### Testing

Use `Release Dry Run` for the governed no-mutation demo-path preflight, or run
`Verify Demo Server` to verify the current committed stable target manually.

### Benefits

- ✅ The public demo follows the stable v6 release line after GA
- ✅ Prereleases no longer require a second public v6 preview surface
- ✅ Validates the real server installer path on the selected target
- ✅ Removes release-operator guesswork about which demo should move

## Verify Demo Server

**File**: `deploy-demo-server.yml`

The former branch-build deploy path is retired because it could replace the
stable public demo with unreleased `main`. Its manual dispatch is now a
non-mutating wrapper that verifies the current committed stable target. All
stable demo writes require an exact stable tag and activation marker and run
from `release-convergence.yml` under the global customer-promotion lease.

## Published-RC browser qualification registration

`qualify-browser-update-release.yml` uses the same repository secrets
**TS_CI_DEPLOY_OAUTH_CLIENT_ID** and **TS_CI_DEPLOY_OAUTH_SECRET** as the demo
workflows: a dedicated business-tailnet OAuth client with only **Auth Keys
write**, restricted to **tag:ci-deploy**. These names must never hold the
retired `tag:infra` client or a full-access administrative client.
The Tailnet/credential owner verifies that client scope and tag restriction when
configuring the pair; source inspection and the node's observed tag do not prove
OAuth scope. No secret value belongs in source, logs or receipts.

The workflow fails before joining when either dedicated secret is unavailable;
there is no demo-credential, auth-key or caller-input fallback. It checks the
actual running node's **Self.Tags == ["tag:ci-deploy"]** and its own business
DNS name before starting Serve. Only its own `127.0.0.1:7655` is served over
HTTPS, with no peer selection, SSH, routes or private demo/production target.
This journey needs no expansion of CI access to private services. Cleanup resets
that new Serve route even if route setup fails after the successful join; the
pinned Tailscale action and fresh hosted VM own node teardown. A configured
binding, source tests or a joined node is not native update/recovery acceptance.


## Helm CI

**File**: `helm-ci.yml`

Runs `helm lint --strict` and renders the chart with common configuration combinations on every pull request that touches Helm content (and on pushes to `main` that change the chart or this workflow). This prevents regressions before they land.

- Triggered by PRs touching `deploy/helm/**`, `docs/KUBERNETES.md`, `README.md`, or the workflow itself; by pushes to `main` touching `deploy/helm/**` or the workflow; and by manual dispatch
- Uses Helm v3.15.2
- Renders both the default deployment and an agent-enabled configuration to catch template issues

## Publish Helm Chart

**File**: `publish-helm-chart.yml`

Packages the Helm chart and pushes it to the GitHub Container Registry (OCI) whenever a GitHub Release is published. Also makes the packaged `.tgz` available as both an Actions artifact and a release asset. The same behaviour can be triggered locally via `./scripts/package-helm-chart.sh <version> [--push]`.

- Triggered automatically on `release: published`, or manually via workflow dispatch (requires `chart_version` input)
- Chart and app versions mirror the Pulse release tag (e.g., `v4.24.0` → `4.24.0`)
- Publishes to `oci://ghcr.io/<owner>/pulse-chart`
- Verifies the pushed OCI chart can be read from GHCR without registry credentials
- Requires no additional secrets—uses the built-in `GITHUB_TOKEN` with `packages: write` permission
