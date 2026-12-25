# Issue Triage and Topic Integrity

Pulse issue triage must preserve every actionable topic a reporter contributes.
Resolving the primary defect does not dispose of secondary bugs, feature requests,
documentation gaps, or operator workflows described in the same report.

## Intake contract

Issue forms ask for one primary outcome and provide an **Additional actionable
topics** field. Declaring a topic when opening an issue, or adding or revising
actionable content in this field, applies the `needs-decomposition` label
automatically, including after an earlier topic was dispositioned. Whitespace
or hidden-comment changes alone do not reopen that review. This is a
queue-integrity signal, not a statement that every topic will be built.
The synchronizer never removes this label, nor restores it after a maintainer
has cleared it when an unrelated edit or reopen occurs. A later `None` in the
form does not prove that topics raised in comments were dispositioned; triage
removes the label only after the linked dispositions below are complete.

Reporters may still write free-form issues, edit form output, or discover a
second topic during discussion. Triage owns decomposition in those cases; it
must not require the reporter to refile information they already supplied.

Automatic metadata uses top-level rendered Markdown fields, not declarations
inside quoted logs, nested lists, raw HTML or code examples. A legacy bullet
whose first line explicitly names **Pulse version** remains a declaration;
a copied continuation does not. Hidden comments do not supply a value, and
an upgrade title's **from** version is not a fallback for the failing version.
These labels support intake only: they do not establish a cause, resolution or
reason to contact the reporter. Existing reports need no refile.

The bug form asks for the version on the failing running
instance, not merely the version before an upgrade. If installation failed
before Pulse started, the attempted version or release asset is the relevant
version evidence; "unknown" is more honest than claiming a running version.
For failed installs, retain the public installer/helper source when supplied,
and distinguish a third-party helper failure from an official Pulse installer
failure. Never request a command line containing a token or other secret. A
running image reference applies only to container installs; bare-metal and LXC
reporters must not have to attest to one. Ask for evidence relevant to the
symptom: logs or sanitized diagnostics for connection and data failures, and
screenshots or exact error text for visual failures. Do not make a reporter
invent logs where none apply.

For upgrades and regressions, keep the affected Pulse server version, agent
version and monitored platform release separate. The bug form covers
betas and release candidates too. Its optional **Last known
working Pulse version** is a baseline only when the reporter observed the same
behaviour working; an upgrade's starting version alone does not establish that.
An API-only connection can have no agent. Accept "unknown" or an omitted optional
field, and use existing evidence; do not ask for a downgrade, restart, reinstall
or re-enrolment to obtain version context. Existing reports need no refile.

The bug form is short on purpose. It does not ask the specialist questions in
this guide. Read the whole report first, then ask in the thread for the one
missing fact that would change what happens next, if there is one.

An interrupted upgrade needs a timeline, not one inferred version. Look for the
starting version, intended version or asset, route, original time and timezone,
last recorded updater or installer result, what stopped, and recovery already
performed. The form asks for the main parts under its steps. Keep the version
running at failure separate from the version observed after recovery; accept
unknowns and use evidence already supplied anywhere in the thread.

A verified download signature establishes artifact authenticity, not completed
installation, successful rollback or a healthy running service. `Broken pipe`
alone does not establish why a service or its host stopped. A later boot marks
a new run, not the stop's time or cause. Distinguish Pulse stopping from its
whole LXC, VM or host stopping, using an existing host stop record only when
available and consequential. Ask for only the missing distinction, not full
journals or another version already supplied. Do not rerun the update, reboot,
restore, run Diagnostics or delete rollback backups just to complete a report;
keep backups private and preserve the original evidence. Version labels are
intake metadata, not proof of the failing executable or installed recovery.

The optional **OS / environment** field in the bug form also distinguishes
where readings come from: the platform API, a Pulse agent, or both. Retain the
affected platform release, including TrueNAS SCALE versus CORE, separately from
the Pulse and agent versions and the server OS. Different collection paths can
supply different readings for the same target; a working agent view does not
prove that the API view recovered. Use existing settings and observations;
blank or "unknown" is valid. Do not request diagnostics, a probe, restart or
connection change just to fill this context. Existing reports need no refile.

Keep the Pulse server's installation separate from the affected target. A
Docker-hosted Pulse server can monitor a VM, LXC or NAS; its installation type
does not make Docker commands relevant to that target. Read later comments as
well as the original title and screenshots before choosing diagnostics. When a
report shifts to a different target, retain both topics rather than assuming
the new symptom is the original defect or a duplicate.

For reports involving several hosts or clusters, preserve which nodes share a
cluster, which belong to independent installations, whether node names or guest
IDs (VMIDs) repeat, and whether they share a backup destination. Display names
and VMIDs are not globally unique; a distinct Pulse display name alone does not
prove that every reading is isolated. Use consistent aliases for private names
and addresses across the description, screenshots and logs, preserving which
values repeat: cluster A/node 1 and standalone B/node 1 are distinct targets with
the same native node name. Do not infer that a backup or agent belongs to one
installation from a matching name or VMID alone, or classify a new report as a
duplicate just because those identifiers overlap.

Use relationships already supplied in the full thread and attachments. Unknown
relationships remain unknown; do not ask for public hostnames, addresses or a
configuration dump, or add, rename, remove or re-enrol anything to obtain this
context. Existing reports need no refile. Retain every affected surface (for
example, node errors, backup status and Docker monitoring); recovery in one does
not establish recovery in the others.

Keep the connection Host/URL, Pulse display name, native node/guest name and
agent-reported hostname separate. A full connection hostname does not establish
that guest or agent names are fully qualified. If the supplied evidence leaves
that distinction consequential, ask only for the remembered short/full form
and whether full domain suffixes differ, not the literal names; unknown is valid.
Retain which guest has an agent and whether it remained connected when its
Docker inventory disappeared. Only one guest having an agent does not make a
shared guest name unique across the platform inventory. An ambiguous automatic
link is not proof that agent reporting stopped. Do not install another agent,
change a link or recreate the addition just to diagnose it; a repair for distinct
full hostnames alone does not establish a fix for repeated short names.

Missing readings and an unresponsive workload need different investigation and
recovery paths. Use the reporter's existing observations of the workload's usual
UI, not Pulse's displayed connection status, to distinguish them where possible.
Responsiveness is not proof that every filesystem is writable or the workload
is healthy. Accept "unknown" when it cannot safely be determined; do not ask for
another update, backup or guest-agent probe to fill the gap. Existing reports
need no refile: ask only for a consequential distinction not already supplied.

Some failures cannot safely be reproduced: an update may have changed a
container despite a failed banner, an alert storm may send more notifications,
or another run may bring down a host. Accept the original sequence, observed
result, time and sanitized evidence; do not require a second attempt before
triage. Where the installed state is uncertain, check it before suggesting
another action. A diagnostics export is useful only when Pulse is running and
collecting it is safe.

## Monitoring stops while Pulse still answers

Keep the last fresh readings and the first missed updates on one timeline.
Separate a dashboard stuck on **Connecting to Pulse** from an open dashboard
showing old readings. An HTTP 200 from `/api/health` shows that Pulse answered.
It does not establish that individual connections are polling or alerts are
being evaluated. A responsive Proxmox or PBS web UI is also not a successful
poll by Pulse.

For a report that spans several paths, check each one against the original
failure and the evidence already supplied:

- **Polling:** look for fresh readings or successful polls for each affected
  source. A scheduler cycle starting is not a successful poll.
- **Agent reports and registration:** distinguish a report sent by the agent
  from a report applied by Pulse. An advancing **Last seen** is evidence for
  that agent, not for other agents or the separate registration check.
- **Alerts:** use an alert that was expected under the saved rules, when the
  original evidence includes one. No alerts by itself is not evidence that
  evaluation stopped. A notification received or missed is a separate delivery
  observation.

Evidence of recovery should cover the affected paths in the same ordinary
observation window. Use existing backlog, memory and socket readings to check
whether reports stopped piling up, where those readings exist. A server
restart followed by fresh readings shows recovery after restart, not that the
stall cannot recur. A fix for a misleading status or a passing in-process test
is useful evidence but is not installed recovery.

If more evidence is needed, look first for passive observations already
available. Do not ask the reporter to induce the stall, force registrations
or alerts, restart, or share a process dump just to verify the fix. Record
which path remains unmeasured rather than asking for another generic retest.

## Performance reports

For performance reports, retain what a reading measures before comparing it:
Pulse process, container or whole host; units, measurement window and uptime;
and the relevant CPU allocation or memory limit, fleet, polling and open
dashboards. A process-start CPU average is not a recent window, and database
size is not a write rate. Accept these distinctions
where known, without making new collection a condition of reporting. Existing
screenshots or an unavailable reading are valid evidence. Do not request raw
profiles, heap dumps, databases or full process command lines in a public
thread; use locally reviewed counter summaries, without restarting, creating
load or changing polling or retention just to measure.

For Pulse memory reports, a higher steady baseline and continuing growth are
different problems. A plateau does not dismiss an increased memory requirement;
do not require a leak or a rising series before retaining a baseline regression.
Compare already supplied process scope, units, versions, uptime, workload and
enabled collectors/features. A week-old run and a ten-minute new process are
not comparable steady-state evidence, and a startup CPU saving does not prove
lower RSS. Preserve those limits instead of claiming recovery or asking for
another restart, downgrade, profile or unchanged sample. If the reporter
clarifies that the problem is the baseline, carry that goal to the engineering
owner; growth-rate evidence alone does not answer it. Unknown context is valid.

For VM or LXC memory disagreements, retain where each existing reading appears
(overview, History, alert, Patrol or another tool), whether the comparison was
measured inside the affected guest or on its hypervisor node, and the original
times, units and selected memory source or sample age if already known. Use
consistent private aliases; unknown is valid, and existing reports need no
refile. Compare the same target and episode before inferring a discrepancy.
Available memory, buff/cache and a process's RSS measure different things:
RSS alone is not total guest usage, and a cache-inclusive hypervisor footprint
does not establish guest pressure. A Proxmox VM API connection may still obtain QEMU guest-agent (QGA) readings
without a Pulse agent.

Keep the displayed number, its qualification and the resulting finding separate.
An unexplained or retained reading is not measured zero or verified recovery.
Today's live memory source cannot establish the source of a historical sample;
do not reattribute History or a past warning from the current view. Reconcile
the full thread before asking only for a consequential remaining distinction.
Do not request commands, Diagnostics or guest-agent probes, an agent install,
memory or workload changes, or another backup just to fill this context.

For notification reports, distinguish an already-observed **Test** result from
ordinary alert delivery: single, grouped/digest or resolved. A successful Test
does not establish ordinary delivery or correct identity. Retain the destination
type, built-in or custom template, original time and redacted error or missing
host/resource context where already known; consistent private aliases preserve
which hosts or resources repeat. Keep an alert appearing in Pulse, its queued
attempt and the recipient's actual message as separate observations. Delivery
can succeed while the subject or body still identifies the wrong resource.

Use existing messages and queue details, including earlier comments, rather
than asking for the same facts again. Queued messages can retain older settings;
a current configuration screenshot does not establish the settings of an older
attempt. Unknown evidence stays unknown, and existing reports need no refile.
Do not request another Test, induced alert, queue retry/replay, queue clearing or
notification-setting changes just to complete a report. Keep destination
addresses, webhook URLs, chat IDs, tokens and full notification settings or
payloads private, even when an error or screenshot contains them. A missing
notification alone does not prove that alert evaluation failed; retain both
symptoms when the thread supplies evidence for each.

Treat webhook `response body withheld` or `details withheld` messages as
intentional privacy boundaries, not missing evidence to request from a reporter.
Use the supplied HTTP status, failure class and time; a response-read failure
does not prove the receiver rejected the request. A Test's bounded response byte
count is not the sent payload size or proof of receipt. If a provider-specific
distinction matters, use an existing, locally reviewed error code or redacted
explanation, never a raw response, Debug capture or replay. Historical errors
and other exports are not retroactively scrubbed; the full entry remains private.

## Saved access and plan reports

For membership, invitation, role or plan problems, keep these distinctions from
the evidence already supplied:

- **Which reader and workspace:** use consistent aliases for the signed-in
  account and intended organisation or client workspace, not real names, email
  addresses or account IDs. A role in one workspace does not establish access
  to another. Preserve any working administrator session.
- **Which operation:** distinguish loading saved access from an intentional
  change. Retain the original action, time, request path without query strings,
  HTTP status and relevant redacted error where known. A lost change response
  may follow a committed write; do not repeat an invitation, role change,
  ownership transfer or activation to find out.
- **What should be allowed:** retain the intended role, affected page or action
  and expected permitted or denied result separately from what Pulse displayed.
  A working sign-in, saved role and active plan are not interchangeable proofs.
  An unavailable read is not an empty membership list or a revoked licence.

Use the whole thread before asking for a consequential missing distinction.
Unknown is valid and existing reports need no refile. Do not request new
Diagnostics, a password reset, wider permissions, a workspace change or key
reapplication just to complete the report. Maintainers investigate the read and
write paths independently before asking the reporter to do more.

Keep cookies, tokens, keys, full configuration and account evidence private.
Use the [private vulnerability route](../SECURITY.md#reporting-a-vulnerability)
for suspected exposure or access to another workspace's private data, not a
public reproduction. Purchase, payment and licence-ownership disputes belong
in the existing private account/support conversation, not a public issue.

## Sign-in and backup reports

For single sign-on, find out which step failed: saving the provider, its
**Test** button, signing in at the provider, returning to Pulse, or getting the
expected access afterwards. A passing **Test** or a session that was already
open does not show that a new sign-in works. Never ask for a client secret, a
full return URL or a SAML response, or for a working administrator to sign out.

For Proxmox backups, find out where the readings disagree: **Backup jobs**,
**By date**, **Coverage** or a backup-age alert. An **OK** task does not prove
the guest recovered afterwards. Do not ask for another backup, verify or restore.

## Reports on older releases

Before asking for more information from someone still running an older release,
compare it with the latest published stable. Start with the `affects-` label,
then read the whole thread for a later running version. An old version mentioned
earlier in the thread is not necessarily what they use now.

Read the release notes since that version and the commits touching the reported
symptom. Check the actual released source before claiming a change is included.
If a change could help, link its release, explain what changed for the user and
suggest an update and a result from ordinary use. Say when it has not been
confirmed to fix their case. If nothing looks relevant, still name the latest
stable once and explain that no change aimed at this problem was found. Do not
send a bare "try the latest" or make updating a condition of investigating.

Before recommending an update, check that release's known issues, open
`stable-regression` and `release-blocker` reports, and recent upgrade reports.
Mention any that affect this installation. Tell the user to back up their Pulse
data first, give the exact versioned image tag for Docker, and say whether a
separately installed agent needs updating too. Preserve existing safety stops
and recovery evidence rather than asking them to repeat a failed upgrade.

Keep investigating after the suggestion. It is not a verified fix or the start
of a retest timeout. Read earlier replies before posting, so the same release
advice is not repeated and an already-answered question is not asked again.
This is whole-thread maintainer judgment, not an automatic version-only reply.

## Required disposition

Before removing `needs-decomposition` or declaring a mixed report triaged:

1. Enumerate each independently actionable topic in the issue body and comments.
2. Keep the original issue focused on its primary reproducible problem.
3. Give every other topic one linked disposition:
   - a new or existing issue for a distinct defect or independently actionable
     product request;
   - a demand-ledger entry for evidence that is useful but not yet build-ready;
   - a Discussion or support path when there is no reproducible defect or
     product decision to track;
   - an explicit decline, with the reason, when the topic conflicts with Pulse's
     product or safety boundaries.
4. Use GitHub sub-issue relationships when separate issues share the same source
   report and the authenticated mutation path supports them. A plain backlink
   remains in each child body so the evidence survives clients that do not
   render sub-issues and remains the fallback for bounded bot identities.
5. Post a concise topic-to-disposition summary on the source issue. Never say a
   topic is “recorded” without naming where it is recoverable.

Decomposition does not multiply demand. Every child points to the same reporter
and source thread, and the demand ledger counts that as one signal per capability.
Do not copy credentials, private diagnostics, or personal data into a child
issue; summarize only the minimum sanitized evidence needed to preserve the
operator problem.

## Automation boundary

The label synchronizer detects the structured form field deterministically and
fails quietly for legacy forms. It does not use keyword heuristics to invent
topics or create issues automatically. A maintainer or triage agent reviews the
source context, chooses the correct destination, creates links, and is
accountable for the disposition.

Classification reads the complete declared field, including later paragraphs
and topic subheadings, not only its first line. An initial "None" followed by an
actionable topic is not an empty declaration. Hidden HTML template comments
cannot supply a field or feedback type, and the next form field's contents are
not secondary topics. These labels surface review work; they do not establish
that a defect is reproduced or a request will be built.

Headings and inline fields inside backtick or tilde code blocks and indented
logs are evidence, not form declarations or field boundaries. A real field can
still contain a fenced version or topic; do not discard that evidence. Version
and single-choice feedback fields use their first visible value, so an explicit
unknown or incomplete version cannot borrow a later example's agent version.

Before changing metadata, the synchronizer reads the current issue body and
labels, rather than classifying a queued event's older report. A failed read
stops the job without a stale-data fallback; closed issues and pull requests are
not changed. It applies only individual label additions and removals, preserving
unrelated and community-owned retest labels. Only a still-current declaration
event can add `needs-decomposition`; a delayed event cannot restore a task that
the maintainer has since cleared. Comments and superseded declarations still
need whole-thread triage, not an automatic disposition.

Version classification does not need the latest release and cannot establish
relevant-fix availability. The synchronizer makes no release lookup, public
comment, retest request or closure.

An explicit **Pulse version** field is authoritative even in a legacy inline
or standalone report. An unknown or incomplete value must not be replaced by
an upgrade's starting version in the title, a nearby agent/platform version or
a hidden template example. A standalone legacy field uses only its first
visible value, not later fields, logs or prose. A `needs-version-info` label is
not proof that the full thread lacks the version; read existing evidence before
asking only for a consequential remaining distinction. No refile or new
diagnostics are required by version classification.

This boundary is deliberate: preserving an explicit reporter declaration is
safe to automate, while deciding whether two observations are one root cause is
a product and technical judgment.
