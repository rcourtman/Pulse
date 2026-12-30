# How Pulse is built and tested

I'm Richard Courtman. I maintain Pulse and take responsibility for what ships.
I use AI coding agents to write most of the code.

Every change to `main` goes through a public pull request and must pass the
repository's required checks before merging. I can't bypass those checks.
Once they pass, a change can merge automatically without line-by-line human
review.

To see what ran for a particular change, open a
[merged pull request](https://github.com/rcourtman/Pulse/pulls?q=is%3Apr+is%3Amerged)
and select **Checks**. Depending on the change, you can see server tests,
browser tests for the dashboard or checks that the guides in Pulse match
those on GitHub.

## Authority and responsibility

I decide what to build and when a feature is ready for general use.
New features stay switched off in stable releases until I turn them on.
For example, a feature marked **Preview** can appear in a beta and still
be absent from the release candidate and the stable release.

## How changes land and ship

Releases follow a fixed weekly train, without per-release approval.

1. When there are changes, Pulse publishes betas every two days until the
   first release candidate is due.
2. The next step is a release candidate cut from a published beta after at
   least 24 hours of public testing.
3. The candidate soaks for 24 hours and is promoted unchanged to stable
   unless a `release-blocker` issue stops it. Each replacement candidate
   gets its own 24 hours of testing.

Urgent fixes for the current stable can ship sooner as a stable patch.
See [limited stable patches](RELEASE_PROCESS.md#limited-stable-patches) in
[Releases and update channels](RELEASE_PROCESS.md).

A fix merged to `main` is not yet a published fix. Replies name a version
only after checking its released source. Look for that version in the
[published releases](https://github.com/rcourtman/Pulse/releases).

## Who does what

When I work directly with coding agents, commits appear under my account.
Agents also work unattended on fixes, features, documentation and issue
reports. Their commits and replies appear as `pulse-triage[bot]`. Older
activity may predate this policy.

Each problem in a report gets its own answer under the
[triage contract](ISSUE_TRIAGE.md). I answer support email, with help from
AI tools. Keep credentials and private
diagnostics out of public threads. Please
[report suspected vulnerabilities privately](../SECURITY.md#reporting-a-vulnerability).

## Issue resolution and retesting

An issue is resolved when the reporter confirms the fix or testing reproduces
the problem and verifies the fix with no reported symptom left unresolved.
A merged fix or a workaround alone is not enough.

Once the fix ships in a stable release, the issue gets a reply naming that
version and asking for a retest. After 14 days with no reply, and nobody else
reporting the same problem, the issue may be closed with the
`closed-needs-retest-timeout` label. That is **not confirmed resolution**, and
it can be reopened. Feature requests, `needs-human` issues and unexplained
symptoms are never closed this way.

Still broken? Comment on the original issue rather than filing it again.
Say which symptom remains and which version you're running. Include
[redacted diagnostics](TROUBLESHOOTING.md#collect-diagnostics-safely) if you
have them. Don't repeat an outage, update or backup just to retest.

## Do I need AI to run Pulse?

No. Monitoring and alerts work without an AI provider. See
[Pulse Patrol and MCP](AI.md) for the optional features you can enable.
