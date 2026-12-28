# Development and Automation Transparency

I maintain Pulse and build it with AI coding agents, which write most of the
code. I set direction, decide what reaches users, and answer for everything
that ships.

## Who does what

- Unattended agents fix bugs, build features, write documentation and triage
  issues. Their commits and replies come from `pulse-triage[bot]`. Each problem
  in a mixed report gets its own answer under the
  [triage contract](ISSUE_TRIAGE.md).
- Agents I work with directly commit under my account.
- I answer support email, with help from AI tools. Keep credentials and private
  diagnostics out of public threads.

## How changes land and ship

Every change reaches `main` through a pull request and must pass the
repository's required checks before merging. Nobody can bypass this, me
included.

Releases follow a fixed three-week train: betas every two days, then a release
candidate cut from a published beta after at least 24 hours of public testing
that soaks for seven days and is promoted unchanged to stable unless a
`release-blocker` issue stops it. Urgent fixes for the current stable can ship
sooner as a stable patch. Other fixes reach stable in the next minor release. See [limited stable patches](RELEASE_PROCESS.md#limited-stable-patches).
Full rules: [Releases and update channels](RELEASE_PROCESS.md).

A fix merged to `main` is not yet a published fix. Replies name a version only
after checking its released source.

## Issue resolution and retesting

An issue is resolved when the reporter confirms the fix, or the fix is
reproduced with no reported symptom left unresolved. A merged fix or a
workaround alone is not enough.

Once the fix ships in a stable release, the issue gets a reply naming that
version and asking for a retest. After 14 days with no reply, and nobody else
reporting the same problem, the issue may be closed with the
`closed-needs-retest-timeout` label. That is **not confirmed resolution**, and
it can be reopened. Feature requests, `needs-human` issues and unexplained
symptoms are never closed this way.

Still broken? Comment on the original issue rather than filing it again. Say
which symptom remains and which version you're on; add
[redacted diagnostics](TROUBLESHOOTING.md#collect-diagnostics-safely) if you
have them. Don't repeat an outage, update or backup just to retest.

## Authority and responsibility

The release train ships `main` on a fixed schedule, without per-release
approval. New features stay switched off in stable releases until I turn them
on. If something automated is wrong, it's my bug to fix.

## How the work should be judged

By the software: is it correct, secure, tested and maintainable? The source,
issues, tests and releases are all public.

Older activity may predate this policy. For Pulse's own AI features, such as
Patrol and MCP, see [AI.md](AI.md).
