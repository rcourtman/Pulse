# Releases and update channels

Use **Stable** for production and **Preview** when you want to help test upcoming
changes. Preview releases state what is ready to test, what remains uncertain,
and how to return to the previous stable version.

Pulse's earlier releases did not consistently give testers enough time between
candidates. From October 2026, releases run on a fixed train: a release candidate is
cut on a regular schedule, tested as published, and promoted to stable unchanged.
Since 28 December 2026 a new stable version comes about every three weeks, and its
final candidate is tested for a full week with no changes.
These are the commitments for releases going forward, not a claim that earlier
releases met them.

## Choose your update channel

| Channel | Who it is for | What to expect |
| --- | --- | --- |
| **Stable** | Normal use, including production | A release qualified for general use after release-candidate testing. This is the default and recommended channel. |
| **Preview** | People willing to test and report problems | Opt-in prereleases. Read the version's maturity, known issues, test instructions, and rollback guidance before installing. |

Preview contains different maturity stages, rather than a separate update channel
for each stage:

- **Alpha** is incomplete or experimental and intended for tightly controlled testing.
- **Beta** is the normal public testing stage. Its scope should be useful to test,
  but known gaps and further product changes are expected.
- **Release candidate (RC)** means the build is believed capable of becoming stable
  without further product changes. It is still a prerelease.

**Preview-stage features** (features tagged **Preview**) are shown only in
packaged **alpha** and **beta** builds. Although a release candidate is
delivered on the Preview update channel so testers can soak it before
promotion, an RC carries the stable feature set with Preview-stage features
turned off, matching the stable release it will become. Switching your update
channel to **Preview** on a stable or RC build does not enable Preview-stage
features: eligibility comes from the installed build itself, not the channel
setting.

A beta does not become stable directly. It must be followed by a qualified RC.
Choosing Preview does not make a beta production-qualified. Unattended
updates install Stable releases unless you select the Preview channel and then
turn on **Automatic Updates** for it. See [Automatic updates](AUTO_UPDATE.md) for
deployment-specific update behaviour.

### Scheduled betas

Until the first RC, a beta is cut from `main` every **two days** when
there are changes since the previous beta. Each carries everything on `main`
at its cut, not just the fixes named in an issue reply. Once a beta for the
next minor exists, no new beta is cut within 24 hours of the release candidate
being due, so the latest beta has a full day of public testing before the
candidate cuts from it. A beta is never promoted directly to stable, and a
failed beta does not hold the stable release.

You do not need to install every beta. A fix merged after a beta was cut is
not in that beta, even if it is now on `main`. Use the containing version
named in the issue reply and its published release notes, rather than assuming
that the newest preview fixes your problem. Stable users receive the change
only when a stable release containing it ships.

## Software releases and Helm charts

The releases list contains both Pulse software and Helm charts. Software tags
use `vX.Y.Z` for stable releases, with a prerelease suffix for previews. Tags
starting with `helm-chart-` contain chart packaging for Kubernetes; they are not
Pulse server archives and cannot update a systemd or Proxmox LXC server.

List order does not establish the latest software release: a chart can be
published after its corresponding server release. Choose the published software
tag and its server assets for a server update, or use Pulse's **Settings → System
→ Updates** selector. If a third-party helper chooses a chart tag, do not work
around the failure by disabling signature verification or replacing the server
with a chart asset. Follow the existing installation's
[signed update route and helper ownership checks](AUTO_UPDATE.md#proxmoxve-lxc-manual).

## How minor releases are prepared

Releases follow a fixed schedule rather than individual judgment.

1. **Cut a candidate from a 24-hour-old beta.** Minor stable publication is targeted
   **21 days after the last minor stable release**, provided `main` has changed
   since that release. The next release candidate becomes eligible **seven days
   earlier**, reserving the full seven-day soak. Preparation and qualification can
   move publication later. Nothing brings that cut forward: an important fix ships
   in the next beta. The first candidate is cut unchanged (apart from release metadata)
   from the latest published beta of that minor that has been public for at least
   24 hours, never directly from `main`. If no qualifying beta exists yet, a beta
   is cut from `main` first and observed for 24 hours before the candidate cuts
   from it.
2. **Qualify and publish it.** Required checks include targeted tests, installation
   smoke checks, release-pipeline validation, and recorded rollback instructions.
   RCs also run the integration checks required for stable releases. Release notes
   explain the changes, known issues, what testers should exercise, and the rollback
   target. A tag or successful build alone is not a published release.
3. **Soak it on Preview.** The published candidate soaks for **seven days** on the
   Preview channel with no changes.
4. **Promote it unchanged.** After a clean soak, the same candidate is promoted to
   stable. Release metadata may change, but product content cannot.

## Minor cadence and stable promotion

- The regular release is the next minor version: after `6.6.0` comes `6.7.0`.
  A stable patch does not restart this clock.
- Betas for the next minor start only once the current one is stable.
- Once an RC is published, that version never goes back to beta. If you
  installed an RC, your next update for that version is a higher RC or stable.
- A confirmed regression in the candidate or a problem that prevents release
  can block promotion. A delivery failure is retried with the same source.
  If a source change is necessary, the replacement starts from the published
  RC and includes only reviewed fixes for those blockers.
- Successive candidates for the same version are published at least **24 hours**
  apart. Time spent on a beta does not count towards an RC's soak.
- A defect that the current stable release already has is fixed on `main` and ships
  in a containing minor release, or an eligible [stable patch](#limited-stable-patches).

Work merged during a candidate's soak waits for the next cycle's betas and
candidate. Only a `release-blocker` requires a fresh candidate, and an important fix
alone does not replace a soaking candidate or bring stable publication forward.
Every replacement goes through the same required checks and a new full
seven-day soak.

### Limited stable patches

**Security fixes and other urgent repairs for the current stable do not wait for
the next minor release.** They ship as a stable patch, such as `6.11.1`, which was the
first. An issue label or a fix on `main` is not an available update. Check the
[published releases](https://github.com/rcourtman/Pulse/releases) and the containing version named in the issue reply.

The patch policy is narrower than the regular minor cycle:

- **Current stable regressions only.** The maintainer applies `stable-regression`
  when a report establishes that the current stable broke behaviour working in
  the previous stable, has a security vulnerability or loses data. It is not a
  fast track for other bugs or feature requests. A regression in a release
  candidate instead uses `release-blocker`, not `stable-regression`.
- **Limited contents.** A patch starts from the current stable and adds only
  eligible repairs already merged to `main`, plus release metadata and
  publication support. It does not carry every unrelated change on `main`.
  A repair that cannot be included still reaches users through a containing
  minor; patch delivery is not guaranteed for every labelled issue.
- **Separate timing.** For example, a patch after `6.6.0` would be `6.6.1`,
  first published as an opt-in `6.6.1-rc.1`, then promoted unchanged after its
  required soak of 24 hours. It can ship while the next minor's candidate soaks. It
  never delays or replaces the minor candidate or its soak, and does not move the
  next minor's date. Only the current stable can be patched. A newer stable ends an unfinished patch for the older one.

You do not need to install a preview to report a stable regression. Describe the
original failure and any already-observed working version in the existing issue;
unknown details are valid. Do not downgrade, repeat an unsafe operation or change
update channels just to establish a baseline.

## Taking part in Preview testing

Start with the [published release notes](https://github.com/rcourtman/Pulse/releases).
Keep a consistent [full-state backup](MIGRATION.md#full-state-recovery) and the
documented rollback version available before an update. Follow the
[update preparation and recovery limits](DEPLOYMENT_MODELS.md#updates-by-model)
for your existing deployment; a backup of Pulse is not a backup of its monitored
workloads. You do not need to install every preview.

Retest a relevant correction through the next ordinary, safe use of the
affected view or workflow. Do not repeat a guest freeze, backup failure,
outage, uncertain update or queued notification just to confirm a fix. A
successful Test or a source test is not confirmation of the original job;
unavailable observations remain unknown. Preserve the existing state and
evidence when recovery is uncertain.

When [reporting a problem](https://github.com/rcourtman/Pulse/issues/new/choose),
include the exact version already observed, deployment method, expected and
observed behaviour, and original sequence; unknown details are valid. Use
[locally reviewed, redacted evidence](TROUBLESHOOTING.md#collect-diagnostics-safely),
not a new diagnostic run merely to fill a report. Confirmation of ordinary
recovery is useful too; if the problem persists, reply on the original issue
rather than filing it again.
