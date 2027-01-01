# Notifications Contract

## Contract Metadata

```json
{
  "subsystem_id": "notifications",
  "lane": "L6",
  "contract_file": "docs/release-control/v6/internal/subsystems/notifications.md",
  "status_file": "docs/release-control/v6/internal/status.json",
  "registry_file": "docs/release-control/v6/internal/subsystems/registry.json",
  "dependency_subsystem_ids": [
    "security-privacy"
  ]
}
```

## Purpose

### SMTP attachment encoding works in complete line segments

The existing report-email path wraps base64 at 76 characters using whole
content segments and a writer-owned CRLF buffer, not a write and allocation
for every encoded byte. It retains exact encoded bytes across arbitrary input
chunks, padding, empty input and a final full line: a line separator is emitted
only when the next byte arrives. Multipart headers, text/HTML alternatives,
attachment order/content, empty-attachment omission and the report attachment
size limit are unchanged. MIME construction still buffers the complete message;
this is not an unbounded streaming or attachment-limit change.

A refused or short destination write stops immediately and counts only the
accepted input bytes, excluding inserted separators. It does not retry the
write or alter SMTP authentication, TLS, envelopes, rate limits, acceptance,
transport retries, scheduled-report persistence or visible delivery states.

`email_attachment_stream_test.go` compares encoding against an independent
base64-and-line-join oracle, checks chunk and final-line boundaries, propagates
short/error writes, bounds the one-MiB path's allocations/write calls, and
parses both raw and decoded multipart content. Its real plain/TLS/STARTTLS
receivers inspect every nonempty attachment and both message alternatives,
with one accepted send. Existing report-delivery and notification suites retain
provider-verdict/retry/uncertainty and saved-state coverage. Benchmarks measure
source-local formatter cost; they do not establish fleet CPU/RSS relief or
inbox receipt.

### Telegram treats alert values as literal text

The built-in Telegram firing and resolved templates use Telegram's HTML mode.
Only fixed headings and the Pulse link are markup. Every dynamic text
value and the link attribute pass through Go's existing `html` template escaper
before `jsonString`; chat routing remains JSON-only. Underscores, asterisks,
brackets, backticks, angle brackets, ampersands and quotes in messages or names
cannot become Telegram formatting. Grouped messages keep every member's details,
and headings, metric units, preview policy and link targets are preserved.
Without a configured public or full instance URL, the firing dashboard pointer
remains plain text rather than an invalid empty HTML link. The resolved stock
body links to the singleton's Alert History or the grouped page (or the Patrol
destination where applicable) only when there is an absolute HTTP(S) Pulse
base with no user info, query or fragment. Otherwise its link-free body is
unchanged; it does not fall back to the monitored instance. URL routing and
custom templates keep their existing input and preview policy is unchanged.
Recovery rendering, link validation and routing inputs share a single snapshot
of the Pulse base; a concurrent settings update only applies to a later send.

`telegram_literal_text_test.go` exercises the built-in renderer, single/grouped
firing and recovery sends, enhanced sends and the Test button through real local
HTTP. Its persistent-queue control retains the reported four-alert batch across
settlement/reopen and checks one attempt and one audit. An independent HTML-subset
parser verifies literal content and link decoding; it is not the Telegram service.
A non-payload 4xx control (HTTP 404) still dead-letters once without splitting,
replaying or fabricating acceptance, while a grouped HTTP 400 control follows
the bounded payload-rejection isolation contract below and still settles every
rejected alert terminally in DLQ with zero fabricated acceptance. User-owned
templates retain their own parse mode and text.
This formatting repair did not establish installed-provider acceptance or
reporter recovery.

### Bound built-in Telegram messages before sending

The built-in Telegram destination plans firing and recovery group sizes against
the provider's 4,096-character post-entity-parsing limit, conservatively
counting UTF-16 units and reserving space for the built-in heading and details.
Small groups keep their existing formatting. Each occurrence stays in exactly
one part, with the original destination, firing/recovery identity, retry budget
and operational links. A singleton that cannot fit abbreviates its presentation
before HTML/JSON escaping; its stored fields and dashboard pointer are not cut.

The active queue partitions only unattempted pending rows, after quiet-hours
and cancellation checks and before claim. It atomically retains all parts, with
no audit, acceptance or spent attempt for partitioning. Each part settles only
its own provider outcome. If cancellation removes the leader of an unattempted
part, sizing can run again; any new child gets a fresh ID without modifying a
retained sibling or its audit evidence, and split recovery work does not rejoin
an open grouping window. Attempted rows and existing dead letters are not
automatically retried or repartitioned. Body overrides and destinations which
derive their URL from the full group keep their existing routing and grouping;
the transport does not reinterpret an arbitrary provider rejection as a size
error. Local rate-slot exhaustion leaves normal built-in Telegram rows due
after the current rate window, without spending an attempt; provider replies
retain their existing classification, retry and settlement rules.

`telegram_text_budget_test.go` exercises an independent receiver's parsed-text
budget, occurrence links and attempts, oversize singleton abbreviation,
recovery grouping, persistent reopening and the local-rate boundary. This is
source validation, not a Telegram-server or reporter-host acceptance result.
`telegram_queue_replan_test.go` checks that reopening the lead occurrence during
a local rate hold delivers only the surviving recoveries, with their own
pointers, attempts, operational links and receipts, leaving a settled sibling
untouched.

### Fit Discord payloads to the provider's embed limits

Discord rejects a whole message with HTTP 400 when one embed breaks a limit,
and the queue settles that as a terminal `rejected` failure that retries cannot
fix. Before sending, every Discord body (live, grouped, resolved, enhanced and
Test, built-in or custom template) passes through `renderWebhookPayloadJSON`,
which applies `fitDiscordPayload`. That function:

- Drops embed fields whose name or value is empty or whitespace. Pulse's own
  system alerts (stalled monitoring, the watchdog, notification delivery and
  metrics persistence) have no node, so the built-in Node field renders empty.
- Truncates oversized text with an ellipsis, never splitting a UTF-8 sequence.
  The limits are content 2,000, title 256, description 4,096, field name 256,
  field value 1,024, footer 2,048 and author 256 characters.
- Keeps at most 10 embeds and 25 fields.
- Holds the combined embed text to 6,000 characters: descriptions shrink
  first, then trailing fields, then trailing embeds.

A body already within limits, or one that is not a JSON object, is sent byte
for byte as rendered, so an accepted custom template keeps its exact layout.

A grouped Discord description that fits keeps its `<message> | N more alerts:` list
unchanged. When the list would exceed the description limit,
`discordGroupedMessage` lists whole alert lines while they fit and ends with
`… and K more not shown`. Every alert is then either named or counted. The
named and counted alerts all remain in the alert list. Unlike built-in
Telegram, Discord groups are not yet split into several queued messages, so
an oversized Discord group names only part of the batch. Queue-level
partitioning (as Telegram does) is still to do.

Built-in Discord recovery groups use `fitGroupedResolvedEntries` with the
escaped description length. This keeps whole entries and counts any it
leaves out. Previously the final embed limit could cut through a name,
leaving no count of missing recoveries. `TestDiscordGroupedRecoveryCountsWholeEntries`
checks a short group and a long group with multibyte names at the receiver.

`discord_payload_budget_test.go` sends system alerts with no node (firing and
resolved), a 200-alert group and a custom template to a local receiver. That
receiver applies the documented limits and returns Discord's 400 on any
breach. The file also checks byte-identical pass-through and every limit
directly. This is source validation against documented limits, not a
Discord-server acceptance result.

### Fit Pushover payloads and built-in templates to the Messages API

Pushover rejects a whole Messages API request with HTTP 400 when `device` is
invalid or unknown for the user, `timestamp` is not a Unix integer, `message`
is blank or longer than 1,024 characters, `title`/`url`/`url_title` exceed
their limits, or emergency `priority: 2` omits `retry` (>= 30s) and `expire`
(1..10,800s). The queue settles HTTP 400 as a terminal `rejected` failure that
retries cannot fix.

- The built-in Pushover firing and resolved templates emit `"device"` only when
  `CustomFields.device` is set (instead of falling back to `ResourceName` on
  firing alerts and omitting configured devices on resolved alerts), omit the
  empty `• Node:` bullet for node-less system alerts, and pass optional
  `CustomFields.retry` and `CustomFields.expire` on firing alerts.
- Before sending, every Pushover body (live, grouped, resolved, enhanced and
  Test, built-in or custom template) passes through `renderWebhookPayloadJSON`,
  which applies `fitPushoverPayload`. That function omits blank `device`
  values, converts RFC3339 or numeric-string `timestamp` values to Unix
  integers (dropping unparseable strings so Pushover uses receive time), bounds
  `message` (1,024), `title` (250) and `url_title` (100) code points without
  splitting UTF-8, drops `url` over 512 characters together with `url_title`
  rather than truncating a link, replaces a blank `message` with the title or
  `"Pulse Alert"`, and supplies or clamps integer `retry` (default 60s, min
  30s) and `expire` (default 3,600s, max 10,800s) whenever `priority` is `2`.
  A JSON body already within Pushover's rules (or a non-object body) is
  returned byte for byte unchanged.
- Grouped Pushover firing and resolved notifications that fit keep their
  existing multi-line / semicolon-separated format unchanged. When a built-in
  grouped body plus its details footer would exceed 1,024 characters,
  `pushoverGroupedMessage` and `pushoverGroupedResolvedMessage` list whole
  entries while they fit and end with `… and K more not shown`, keeping the
  details footer intact. Queue-level partitioning (as Telegram does) is not
  implemented for Pushover.

`pushover_payload_budget_test.go` exercises default firing alerts whose
resource names contain spaces and dots, node-less system alerts (firing and
resolved), configured `device` on both firing and resolved paths, emergency
`priority: 2` defaults and bounds, 50-alert grouped firing and resolved
batches, Test sends, byte-identical pass-through, and UTF-8 limit handling
against a local receiver that enforces Pushover's documented rules and returns
HTTP 400 on any violation. This is source validation against documented limits,
not a Pushover-server acceptance result.

### Fit Slack and PagerDuty payloads and built-in templates to provider limits

Slack Incoming Webhooks reject a whole Block Kit payload with HTTP 400
(`invalid_blocks` / `no_text`) when block, field, or context counts exceed
their limits, when any `header` (150), `section.text` (3,000), `section.fields`
(2,000), or `context` (3,000) text object is blank or oversized, or when a
section has neither text nor fields. PagerDuty Events API v2 rejects
`POST /v2/enqueue` with HTTP 400 when `payload.summary` is blank or exceeds
1,024 characters, `payload.source` is blank (affecting node-less system or
availability alerts), `dedup_key` exceeds 255 characters, `payload.severity` is
invalid, or `client_url` / `links[].href` is empty or not an HTTP(S) URL. The
queue settles HTTP 400 as a terminal `rejected` failure that retries cannot
fix.

- The built-in Slack firing template emits the `View in <URL|Pulse> | ` link
  prefix only when `AlertURL` is non-empty instead of rendering a broken
  `View in <|Pulse>` link.
- The built-in PagerDuty firing template falls back from `Node` to
  `ResourceName` to `"pulse-monitoring"` for `payload.source`, and emits
  `client_url` and `links` only when `AlertURL` is non-empty.
- Before sending, every Slack body (live, grouped, resolved, enhanced and Test,
  built-in or custom template) passes through `renderWebhookPayloadJSON`, which
  applies `fitSlackPayload`. It bounds top-level `text` (40,000), caps `blocks`
  and `attachments[].blocks` at 50, truncates text objects without splitting
  UTF-8, caps `section.fields` and `context.elements` at 10, drops blank text
  objects and emptied blocks, and supplies `"Pulse Alert"` in top-level `text`
  if fitting removes all blocks without attachments. Already-valid JSON bodies
  and non-object bodies are returned byte for byte unchanged.
- Before sending, every PagerDuty body passes through `renderWebhookPayloadJSON`,
  which applies `fitPagerDutyPayload`. It deterministically shortens any
  `dedup_key` over 255 code points with a 16-hex SHA-256 suffix so `trigger`
  and `resolve` events still correlate, omits invalid or blank `client_url`,
  `links`, `images`, and `payload.timestamp` values, fills blank `payload.source`
  and `payload.summary`, truncates `payload.summary` to 1,024 code points, and
  normalizes `payload.severity` to `critical`, `error`, `warning`, or `info`.
  Already-valid JSON bodies and non-object bodies are returned byte for byte
  unchanged.
- Grouped Slack firing and resolved notifications (`slackGroupedMessage`,
  `slackGroupedResolvedMessage`) and grouped PagerDuty firing notifications
  (`pagerDutyGroupedSummary`) keep their existing format unchanged when they
  fit, and otherwise keep whole entries and end with `… and K more not shown`.
  Queue-level partitioning (as Telegram does) is not implemented for Slack.
  New built-in PagerDuty firing jobs carry one alert each, so the grouped
  PagerDuty summary only serves groups queued before that split.

`slack_payload_budget_test.go` and `pagerduty_payload_budget_test.go` verify
byte-identical pass-through, UTF-8 truncation, blank/oversized fields,
deterministic `dedup_key` correlation across `trigger` and `resolve`, oversized
grouped batches, node-less alerts without a public URL, and `SendTestWebhook`
against strict local receivers enforcing Slack Block Kit and PagerDuty Events
API v2 validation rules. This is source validation against documented limits,
not a live Slack or PagerDuty acceptance result.

### Fit ntfy bodies to the message size limit

ntfy publishes a body as a message only when it is valid UTF-8 and at most the
server's `message-size-limit`, 4,096 bytes by default. Anything else becomes an
attachment: ntfy.sh shows "You received a file: attachment.txt" instead of the
alert. A server without an attachment cache answers HTTP 400, which the queue
settles as a terminal `rejected` failure. ntfy is the recommended phone route,
so a large grouped batch must still arrive as a readable alert.

- Every templated ntfy body (live, grouped, enhanced and Test, built-in or
  custom template) passes through `renderWebhookPayloadJSON`, which applies
  `fitNtfyBody`. A body that is already valid UTF-8 within 4,096 bytes is
  returned byte for byte unchanged. Otherwise invalid sequences are replaced
  with U+FFFD and an oversized body is cut at a rune boundary ending in `…`.
  Budgets are counted in bytes, the unit ntfy measures, not code points.
- For built-in grouped firing bodies, `ntfyBuiltInFiringMessage` measures the
  exact bytes the built-in template adds by rendering it with an empty message.
  `ntfyGroupedMessage` then lists whole alert lines in the remaining budget and
  ends with `… and K more not shown`, keeping the heading, `Alert Details` and
  `View in Pulse` link. A single over-long message is shortened with `…`
  rather than losing the details block.
- `sendResolvedWebhookNtfy` builds grouped recoveries with `ntfyResolvedList`,
  which keeps whole `- entry` lines, and applies `fitNtfyBody` before
  `setWebhookIntegrityHeaders`, so the signature covers the exact fitted bytes.
- Queue-level partitioning (as Telegram does) is not implemented for ntfy.

`ntfy_payload_budget_test.go` sends 200-alert grouped firing and resolved
batches, a single alert with an 8 KB multi-byte message, and a custom template
that renders invalid UTF-8 past the limit. It also checks byte-identical
pass-through for small bodies, rune-boundary cuts, and that signatures cover the
fitted body. The receiver is local and returns HTTP 400 for any body over 4,096
bytes or not valid UTF-8, as an ntfy server without an attachment cache does.
This is source validation against ntfy's documented behaviour, not a live ntfy
acceptance result.

### Request-owned HTTP transports release completed connections

HTTP Apprise creates a client for each delivery. A webhook request also owns
its client when the manager has no shared client or the request needs a different
timeout. These clients close their idle connections after the response body is
read and closed, on success and failure. No later delivery can reuse these
private transports, so completed sockets must not wait for the 90-second idle
timeout. The manager's ordinary webhook pool stays reusable until shutdown.

`http_client_lifecycle_test.go` observes real receiver-side connection closure
for repeated Apprise, fallback and timeout-override webhook requests, retaining
complete response metadata, HTTP verdicts and one request per send. Its mixed
shared/override/shared control proves that cleanup leaves ordinary connection
reuse intact. Payloads, retries, deadlines, DNS/IP admission, TLS, redirects,
queue receipts and frontend state are unchanged. This is source resource-lifetime
proof, not installed-provider recovery or a measured fleet CPU/RSS improvement.

### Removing a webhook revokes its identified queued work

Before queued firing or recovery delivery, a saved webhook ID must still name
an enabled current destination. A missing ID match cancels that retained work;
another destination at the same URL cannot authorise its old payload or
credentials. This applies to pending work and operator-retried terminal failures,
including after reopening the persistent queue. Policy cancellation is not a
provider attempt, success receipt or new delivery audit. Existing failed audits
and retained configuration/occurrence links are preserved.

Only legacy queued configuration with no webhook ID may use the existing exact
URL fallback. Editing the same enabled ID still delivers its previously admitted
configuration snapshot; this repair does not retarget old work, cancel requests
already in flight, or change global pause, disabled-destination, retry or retention
policy. New alerts for a different enabled destination at that URL still deliver.

`queue_destination_revocation_test.go` checks identity/URL/disabled/legacy controls
and real generic/ntfy firing/recovery delivery across deletion, queue reopen,
operator retry, cancellation, audit/receipt readback and new-alert delivery.
This is synthetic source proof, not evidence of prior exposure, installed-provider
recovery or resolution of a reported notification outage.

The DELETE acknowledgement includes `success: true` only after durable and live
removal complete, retaining the legacy `status: "success"` field. The existing
editor requires that explicit boolean before removing the visible destination;
a successful mutation must not be displayed as failed or encourage a blind retry.
Persistence/live-publication failures retain their existing refusal/rollback
behaviour. `TestNotificationHandlers/DeleteWebhook` pins both success fields;
its failure controls still prove that a rejected save never removes live state.

### Approved addresses share a bounded connection budget

Webhook and HTTP Apprise transports pass their validated numeric destinations
to `pkg/securityutil/pinned_dial.go`. A stalled first address must leave time
for a healthy later address, including another address of the same family.
The shared primitive staggers at most two connect workers, prefers the other
address family for fallback, and shares one ten-second connection budget among
all candidates. A winner cancels other attempts and closes late successful
connections. Only the winning connection carries the HTTP request.

Webhook admission and dialing use the same context-aware DNS lookup with a
five-second ceiling. Redirect validation retains the request context. Empty
DNS results fail closed. Private-address admission, DNS pinning, TLS identity,
same-origin redirects and queue retry policy retain their existing owners.

`pinned_connectivity_linux_test.go` saturates a real owned loopback TCP accept
queue while a second address on the same port accepts HTTP. Both secure clients
must reach that receiver exactly once. The queued control reopens the persisted
sent status, audit and telemetry with one attempt, one delivery and no failure.
`webhook_dns_context_test.go` exercises cancellation through the production
resolver path and verifies bounded admission and private-address refusal.
These are source controls, not attribution of fleet connectivity counters or
proof of installed-destination recovery.

### Destination saves use one submitted snapshot without replacing newer input

The existing email, Apprise, watchdog and entitled push writes preserve their
payload fields, endpoint order and server-side policy. The editor captures
them before the preceding alert-policy request yields, rather than reading
later edits between writes. Apprise response normalisation and masking apply
only to its untouched submitted draft in the same loaded context. Newer input
and unsaved status survive old acknowledgements; context invalidation stops
remaining unsent calls, without cancelling or undoing an issued request.
Failed multi-endpoint saves can have earlier persisted writes and are not
represented as atomic rollback or provider delivery.

The aggregate editor refuses all policy/destination writes until it has loaded
the saved policy for its current context. A rejected policy GET is not permission
to save empty or disabled destination defaults. Explicit reload restores normal
admission only after saved policy and destination loading finish; existing
destination-load errors still block saves. The acknowledgement controls require
no downstream writes after initial or replacement policy-read failures, without
changing provider, queue or retry semantics.

`useAlertDestinationsState.test.tsx` and
`alertSettingsSave.acknowledgement.test.tsx` use deferred and rejected replies
to prove the snapshot, draft, retry and context boundaries. The genuine browser
fixture runs the existing surface, state owners and API adapters against local
synthetic endpoints, not SMTP/Apprise providers. Credentials, TLS verification,
entitlement, activation, ordinary delivery, queue and retry policy are unchanged.


### Notification redirects keep the configured receiver's origin

Webhook and HTTP Apprise firing, recovery, Test and admitted queued delivery
follow redirects only within the initial HTTP origin: scheme, normalised host
and effective port. An SSRF-permitted host, subdomain, DNS alias or another port
is not permission to receive private alert bodies, custom authentication headers
or signed requests. HTTP/HTTPS changes are also refused. Same-origin paths and
queries remain supported, including default-port and equivalent IPv6 spellings;
only redirects that keep the request method are followed. A 301, 302 or 303 turns
the POST into an empty GET, and a login page then answered 200 for an alert that
nobody received, so that redirect is a configuration failure as well;
the existing redirect limit, DNS pinning, URL validation and TLS checks remain.
Foreign redirects stop before target DNS resolution, validation logging or any
request to that receiver. Origin refusal precedes the redirect-count error, so
an exhausted same-origin chain cannot expose its final foreign Location or
change that refusal into an unknown/retryable error. A fixed configuration failure advises the operator to configure
the final destination URL, without copying the receiver-controlled Location.

That typed failure stops both enhanced transport retries and the queue's retry
budget. It remains an undelivered dead letter and audit, never a successful
firing/recovery receipt; admitted private configuration is not rewritten.
Apprise retains the same safe guidance and existing opaque diagnostic policy.

`notification_redirect_test.go` supplies real loopback controls for all five
redirect statuses, foreign ports/hostname aliases, authenticated HTTPS downgrade
with and without the existing TLS override, every sender path and the real
queue's firing/recovery dead-letter, audit and receipt lifecycle. Same-origin
controls verify unchanged methods, payloads, credentials and signatures. Capped
chains exercise direct, enhanced-retry and HTTP Apprise paths; the unchanged
same-origin redirect-count controls remain.
`notification_redirect_origin_test.go` covers origin equivalence and separation.
Existing redirect-chain controls now exercise paths on one receiver, not three
different receivers. This is source privacy/compatibility proof, not installed
destination acceptance, evidence of prior exposure or resolution of a report.

### Webhook diagnostics withhold receiver-controlled text

Ordinary and enhanced firing/recovery senders, including ntfy's plain-text
recovery path, drain at most the existing 1 MiB response cap without retaining
body bytes. Logs, delivery errors/history and the existing Test response carry
structured status, bounded byte counts and incomplete/limit-reached facts, not
arbitrary receiver text. Test keeps its status/string/error shape; a nonempty
response string now explains that the body was withheld. ResponseLogging
enables metadata only. Invalid Retry-After hints retain the fixed fallback
diagnostic without copying the receiver's arbitrary header value. Valid hints
still report their parsed bounded duration. Reaching the read cap does not
claim the body exceeded it.

HTTP status still owns rejection classification and retry decisions, Retry-After
and actual attempt/final-status accounting survive. Incomplete 2xx replies
remain failures unless the configured service has confirmed the post as
described under interrupted HTTP response bodies. A failed read retains
its cause for errors.Is/As and classification without exposing private
prose. Requests,
credentials, payload/occurrence identity, TLS/SSRF, destination scope, queue
policy/persistence and existing operator retry authority are unchanged. Existing
historical diagnostics are not rewritten or claimed to be scrubbed.

`webhook_response_confidentiality_test.go` exercises the real ordinary/enhanced/
ntfy/retry senders with in-memory HTTP responses: echoed credentials/alert text,
successful/rejected responses, error-prose disclosure, final delivery history,
unchanged requests and response closure. `webhook_response_metadata_test.go`
checks empty/incomplete/at-cap/over-cap bodies and the Test summary.
`webhook_response_retry_hint_test.go` preserves actual retry/fallback behaviour
without disclosing invalid hint text. Existing
Test/Gotify and ntfy HTTP-error controls retain status and request expectations
with the new withheld response. These are synthetic source controls, not native
provider acceptance or a cause/fix claim for reported notification failures.

### Saved webhook identity is consistent for editing and Test

Create, Update and Test share one resolver for masked header/custom-field and
signing-secret values. Reject missing or ambiguous saved placeholders before
persisting, changing live destinations or sending a test request. HTTP header
identity is case-insensitive across the complete saved map, even where an exact
spelling is present; conflicting submitted aliases cannot depend on map order.
Custom fields retain exact, case-sensitive identity. A saved signing secret
must be non-empty and not itself a placeholder to satisfy a signing mask.

The replacement map still honours explicit add/change/delete and omitted keys;
cleared headers are normalized away so the sender's JSON default survives.
List/create/update responses remain masked. Create and unsaved Test reject masks
instead of silently dropping credentials; a valid literal create still returns
masked values. Saved-form Test uses the same resolved edit as Update but does
not change live configuration or encrypted persistence. Persist-before-publish,
SSRF/TLS policy, routing/scopes, notification pause honesty and already-admitted
queue snapshots remain unchanged. Source controls
`TestWebhookPlaceholderBoundaryAgreement` and
`TestWebhookSavedFormTestMatchesEncryptedEdit` complement the existing real
ordinary-delivery/restart/grouping controls; none proves native #2540 relief.

### One worker per destination, and nothing waits for a receiver

A receiver can accept a connection and hold it until the 30-second timeout.
`internal/notifications/delivery_flights.go` gives every destination its own
worker and its own share of due rows, so a receiver that hangs or has a long
backlog delays only its own messages. A worker sends one message at a time, new
ones in queue order and then retries, so a new alert does not wait behind repeats
to a slow receiver. A recovery still goes ahead of a newer firing of the same
alert. Webhooks were already limited to ten
requests a minute for each URL, so parallel sends to one destination gained
nothing.

Resolving an alert never waits for a send either, because the caller is the
agent's own report. Pending, failed and dead-letter rows are cancelled at once. A
row that is being sent keeps the status `sending`, so a kill at that moment
leaves the unconfirmed send for the next start. The cancellation is noted with
the send and applied when it returns: a failed attempt is not repeated, a
delivered one has its receipt closed, and an alert that is active again by then
keeps its message. `SendResolvedAlert` waits only for the destination that is
still being sent the firing, because the receipt that decides whether a recovery
is owed does not exist earlier.

Check for a recovery already queued or sending before admitting another
clear for the same destination generation, alert ID and start time. A
scheduled retry owns the next attempt. Reserve direct sends before
returning from admission. Never hold admission open over a network call.

On restart, a waiting group may overlap an earlier accepted recovery.
Check the latest successful event for each member. Keep a newer firing,
even one sent directly, and keep other occurrences in the group.
See `TestRecoveryRepeatedWhileWaitingForReply` and
`TestRecoveryAcceptedBeforeAnotherGroupIsClaimed`. Keep receipt eligibility
separate from admission. Verify upgraded addresses and mixed groups with
`TestEmailReceiptUpgradesWithoutChangingEarlierDelivery` and
`TestRepeatedRecoveryInTheSameBatchKeepsItsNeighbors`.

When two resolutions are already waiting, prefer the one admitted later.
Use the delivery destination and generation for both checks. The stored
settings can omit a default such as the minimum severity, and the wall
clock can move backwards. See `TestPendingRecoveryKeepsNewestResolutionAcrossDefaults`
and `TestNotificationReopenCannotCancelANewerResolution`.

Proof: `internal/notifications/delivery_flights_test.go` and
`TestCancelByAlertIdentifiersDoesNotWaitForInFlightDelivery`.

### Delivery health reconciliation follows the complete send transition

The queue's automatic send worker records the retry/dead-letter outcome and
its per-attempt audit before giving up the row and
announcing the health change. The monitoring callback can therefore inspect
the complete attempt or cancel the same alert's queued work. Configuration failures remain immediate
dead letters; transient failures keep their existing budget and backoff.
Skipped policy delivery remains a cancellation with no invented provider audit.
Explicit operator status/retry/dismiss actions still reconcile immediately
following their own committed transitions.

`queue_delivery_callback_test.go` checks configuration, transient and exhausted
failures through the real delivery processor, exact committed status, attempt
counts/classes, operational links, one callback and released row
ownership. Existing disabled-delivery, restart/resolution/retry and queue
health tests retain policy cancellation and operator action coverage; the
monitor startup test retains saved-destination restoration and its audit check.
This changes callback sequencing only: no SQLite driver, schema/SQL, provider
policy, credential, SSRF boundary or notification payload is changed.

### SMTP authentication and envelopes belong to each delivery

SMTP mechanism negotiation matches complete advertised names, prefers PLAIN
over LOGIN and classifies an unsupported nonempty mechanism list as a local
configuration failure. It must not select PLAIN from PLAIN-CLIENTTOKEN or LOGIN
from XLOGIN, nor spend retry budgets on an unsupported mechanism. The existing
PLAIN probe for a missing/empty AUTH advertisement remains available to legacy
servers, retaining the underlying EHLO/connection error if that probe fails.

LOGIN sends username followed by password according to exchange order. Server
challenges are opaque display text, including empty or localised prompts, and
must neither select a credential nor enter diagnostics. A fresh exchange resets
its progress. Premature success or a third challenge fails closed without DATA
and without another credential response. Genuine SMTP 535 rejection remains an
authentication failure, while 454 retains transient retries and its typed reply.

Connection tests and delivery share the implicit-TLS rule: an explicit TLS flag
or port 465 selects TLS before SMTP begins. A configured STARTTLS flag must not
request another TLS upgrade inside that established TLS session. Saved flags
remain the submitted configuration, and certificate verification still applies.
An instance with no saved email configuration starts at port 587 with STARTTLS,
not implicit TLS. Saved configurations are not rewritten.

`email_authentication_wire_test.go` uses real plain/TLS/STARTTLS receivers to
check connection tests, ordinary/threaded/attachment delivery, exact mechanism
selection, legacy probing, malformed exchanges, certificate refusal and server
verdicts. Its persistent queue control reopens accepted and bad-password verdicts
with one attempt, retaining the authentication dead letter for bad credentials.
The port-465 control maps only the destination to an owned ephemeral listener
and retains the real TLS handshake and SMTP session. Protocol-level controls
in `email_authentication_test.go` cover opaque challenges and exchange bounds.
These are synthetic source proofs, not native provider acceptance or attribution
of the fleet's aggregate authentication counters.

SMTP managers resolve the provider identity and any supported default username
before deciding whether credentials require authentication. Explicit usernames
take precedence. Validation, connection tests and real sends use the same
resolved credentials without replacing the saved username. Invalid credentials
retain the existing authentication failure and immediate dead-letter policy.
The actual SMTP attempt reports `hasAuth` from that resolved manager. Queue
admission does not infer authentication from the unexpanded saved username.

Each email delivery owns its configuration snapshot, including its sender and
recipients. Preparing a concurrent alert or report cannot change an in-flight
delivery's envelope or retry policy. Deliveries using the cached SMTP transport
share its rate-limit state without mutating its configuration. Saved settings
and already-admitted queue snapshots remain independent. This does not refresh
retained destinations or credentials after an edit, or add automatic replay.

Plain, implicit-TLS and STARTTLS email delivery and `TestConnection` explicitly
introduce the client with `client.Hello(...)` using a valid ASCII FQDN rather
than `net/smtp`'s default `EHLO localhost`: preferring a valid FQDN OS hostname,
then the configured `From` address domain (for Docker/LXC containers whose OS
hostname is bare), and finally `pulse.local`. STARTTLS reuses that same client
name on the post-upgrade `EHLO`. `buildMultipartEmailMessage` and
`buildMultipartEmailMessageWithAttachments` emit a unique per-send RFC 5322
`Message-ID` combining `now.UnixNano()` with 8 random hex bytes (atomic
sequence fallback) and the sender's valid FQDN domain (falling back to the
resolved EHLO FQDN, never `@pulse-monitoring`), while keeping
`alertThreadMessageID` unchanged for `In-Reply-To`/`References`.
`negotiateAuth` also recognises legacy `AUTH=LOGIN` and `AUTH=PLAIN` EHLO
advertisements alongside standard `AUTH <mechanisms>` while preserving `PLAIN`
preference, unsupported-mechanism refusal, and the legacy empty-AUTH probe.
`email_smtp_identity_test.go` verifies FQDN validation, strict-MTA wire sessions
(refusing non-FQDN `EHLO` with 504 and non-FQDN `Message-ID` with 550 across
plain/TLS/STARTTLS and `TestConnection`), same-timestamp `Message-ID`
uniqueness, EHLO error classification, and legacy `AUTH=` negotiation; this is
synthetic wire proof, not attribution of fleet SMTP rejection counters.

### Delivery verdicts survive session cleanup and interrupted diagnostics

A successful final SMTP DATA reply establishes server acceptance. Plain SMTP,
TLS and STARTTLS report that result without waiting for a reply to QUIT.
Waiting for session cleanup used to hold fresh mail behind a completed send
and leave that send eligible for replay after a restart. Pulse still sends
QUIT. Only a bounded number of sessions wait for a courtesy reply, with a
short deadline. No cleanup response reaches the audit, logs or retry policy.
Missing acknowledgement, certificate failures and rejected
DATA replies remain errors with their existing retry policy. A connection test
without a completed DATA transaction still reports QUIT failure. Server
acceptance is not proof of arrival in a recipient's inbox or exactly-once
recovery after a process crash.

The ntfy plain-text recovery path, like the shared firing sender, retains the
HTTP rejection class when reading the diagnostic response body fails. It
preserves the wrapped read error, existing retry budgets and bounded body read;
401/403/422 remain permanent failures, while transient HTTP verdicts remain
retryable. An interrupted HTTP 200 needs a complete ntfy message receipt
to count as a send. Historical audit rows are not rewritten and operator
retry stays explicit.

ntfy recovery checks its rendered URL, not the saved template, with the shared
webhook URL validation, then builds the request through the same validated
request constructor as the shared sender and sends it with the shared client.
`ntfy_url_template_recovery_test.go` proves a template that renders to a blocked
address is refused before any request is made.

Verification: `email_acceptance_test.go` uses actual guest-local plain/TLS/
STARTTLS SMTP sessions for clean, delayed, missing and rejected QUIT, permanent and
transient DATA rejection, missing acknowledgement, threaded/attachment sends,
connection-only tests and certificate refusal. Its connected persistent queue
control retains one accepted send and zero terminal failures after reopen.
`ntfy_response_verdict_test.go` exercises real interrupted HTTP bodies, then
queue/audit/telemetry readback after reopen and an explicit repaired-destination
retry without erasing the original rejection. These are synthetic source
controls, not a cause attribution for aggregate fleet counters, installed
provider acceptance or a reporter's confirmation.


### Pending firing groups count occurrences, not callbacks

A resolution can reach the buffer before its first firing does. At restore
and before a send, Pulse drops a firing if the alert owner has recorded a
resolution for the same ID and start time, even without a delivery receipt.
The worker removes all ineligible members in one cancellation pass, then
reloads the pending row before spending an attempt. The surviving members
keep their operational links and can go out on the same pass, without
waiting one queue tick per resolved member. Without a processor the row
must stay pending and spend no attempt. A newer start, a live
refire and an alert that belongs to another producer remain eligible. Missing
history alone never proves recovery. This check leaves recoveries and accepted
deliveries alone. See `TestQueueChecksResolutionBeforeTheFirstFiring` and
`TestDirectFiringChecksResolutionWithoutAQueue`.

Before a grouping window expires, repeated firing callbacks with the same full
alert ID and start instant occupy one slot. The newest observed snapshot owns
the whole payload and operational linkage, including a genuine later severity
downgrade. Equal observation times prefer higher severity; an unknown time
cannot replace a known later observation. Missing ID/start identity remains
separate, as do different occurrences of a reusable ID. The index is scoped to
the pending window and discarded on flush, disable, cancellation or stop; callbacks
do not extend the original timer or establish delivery.

`firing_grouping_occurrence_test.go` verifies timestamp/severity ordering,
instant equality across time-zone/monotonic representations, cloned payloads,
concurrent callbacks, occurrence-qualified cancellation, all-destination and
webhook-only disable/zero-window flushes, and notification disable/re-enable.
Stopping the manager cancels its firing timer and checkpoints its accepted
snapshots as ordinary delayed queue work after workers quiesce. It preserves
batch membership, current destination snapshots and the first admission's
original deadline (rounded up to queue precision). At that deadline the worker
applies current quiet hours and destination policy. Without a schedule provider
the queue retains the later of the original deadline and the saved replay time.
A new occurrence after restart starts its own window. A reminder can refresh
the same occurrence that is still waiting. A checkpoint error cannot trigger
an early direct send or create a delivery receipt.
`firing_group_checkpoint_test.go` verifies exact occurrence/link snapshots,
original deadlines after config edits, cancellation, pause/channel selection,
tenant-directory isolation, concurrent timer/stop ownership and storage-error
silence. Queue schema, drivers and event types are unchanged.

A killed process runs no checkpoint. `internal/notifications/pending_firing_store.go`
therefore saves each alert in the queue database before it joins the buffer and
drops the copy once the group is queued, checkpointed or cancelled. Turning
delivery off queues the open group at once, where it waits with the rest.
Processor activation puts leftover copies back in the buffer, except those whose
occurrence is known to have resolved. Their original deadline is kept between ten
seconds, so that a recovery can cancel them first, and one grouping window.
Delivery receipts still decide what each destination has already been sent. A
kill between queueing a group and dropping its copies can repeat that group.
`pending_firing_store_test.go` covers each of these ends.
`TestPendingFiringGroupStopCancelsTimer` checks actual timer/HTTP silence after stop.
The connected `TestPendingFiringGroupHTTPAcrossRestart` uses actual timer expiry,
persistent queue reopen, the autonomous sender and two loopback receivers: one
snapshot per occurrence/destination, truthful counts/latest content, ordinary
cooldown and independent firing/recovery receipts. Ungrouped admissions,
scheduled escalation, retry budgets, queue schema and delivery policy are
unchanged. This is source acceptance, not a native destination, natural schedule
cycle or a reproduced cause of the existing flood reports.

### Completion order cannot replace a newer occurrence's cooldown

Firing completions still record an independent delivery receipt for their own
occurrence and destination. The reusable-ID cooldown, however, belongs to the
newest known occurrence: a late older completion or unknown legacy start cannot
evict it. Within the same occurrence, successful completion times and delivered
severity only advance. A genuinely newer occurrence begins its own severity
history. No queue schema, retry budget, recovery selection or schedule changes.

`TestNotificationCooldownReceiptOrdering` verifies older, unknown and equal-start
completion ordering, including legacy zero starts. The connected
`TestLateFiringHTTPReceiptPreservesCurrentCooldown` holds an older HTTP response
at one receiver while the newer firing completes at another through the
persistent sender. It verifies that
the ordinary repeat adds no queue row, a current severity increase still reaches
the receiver, and both occurrence/destination receipts survive queue reopen.
This is loopback source acceptance, not native delivery, restart cooldown
persistence, a natural schedule cycle or resolution of the original flood reports.

### Queue recovery handler ownership after reload

Router monitor replacement must refresh the existing queue/DLQ handler as well
as the normal notification handler. A stopped manager intentionally clears its
queue; retaining that manager after reload must not leave Retry, Dismiss or
queue reads permanently returning `Notification queue not initialized` while
the replacement manager is available. Handler monitor reads and replacement
are synchronised; missing monitors/managers remain an explicit 503, not a panic.
This changes neither queue state semantics nor notification delivery transport.
Requests already in flight during shutdown may still fail and can be retried.

Verification: `TestRouterSetMonitorRefreshesNotificationQueue` stops the old
notifier, replaces the router monitor, and exercises stats, Retry and Dismiss;
`TestNotificationQueueHandlers_MonitorReplacementConcurrent` covers concurrent
replacement and unavailable-manager reads with the race detector. This is
lifecycle regression proof, not installed SMTP receipt or reporter confirmation.

### Manager shutdown is a restart boundary, not a delivery verdict

`NotificationManager.Stop` first refuses new alerts and stops the firing timer
in one critical section, retaining its buffered snapshots for checkpointing.
Queue-less recovery buffers keep their existing volatile semantics; persistent
recovery grouping is already durable. Work that reads the queue outside the
manager lock holds a
lease taken in the critical section that reads it. An admitted alert, recovery
or timer group is written to the open queue. Cancellation, operator pause and
channel disable still run while Stop drains. Direct delivery started by
admitted work is owned until it finishes and records its receipt. An attempt
made after Stop begins is refused, neither queued nor sent directly, and no
direct delivery starts once Stop has finished.

Stop then quiesces the queue. A worker that observes the stop begins no
quiet-hours hold, partition or claim: its job stays `pending` with no attempt,
audit or receipt, and the next start delivers it. Work a worker began before
that observation finishes while delivery is still permitted, recording its
status, audit and durable firing receipt. Only after every worker and lease
has ended does Stop withdraw delivery, detach the queue and close storage.
Between quiescing workers and closing admission leases, Stop checkpoints the
remaining firing group under the manager lock: resolution/pause either removes
its buffered snapshot first or cancels its committed row afterwards, never
falling between those states. Grouping edits during draining leave this
checkpoint intact. Storage failures are logged, not called durable or routed
to direct delivery. A recovery after restart still reaches each destination that received
the firing. Shutdown must never cancel queued work as "delivery disabled";
that verdict belongs to the pause and destination controls. Resolution
cancellation and at-least-once replay of interrupted sends are unchanged.
Delivery attempts retain their existing provider timeouts. The durable queue
owns retries for queued SMTP work. Stop waits for active writers to finish
before closing storage. There is no separate aggregate drain deadline. The
queue logs the processing stop after refusing new attempts and before waiting,
so process-signal proofs can release held provider responses at that boundary.

`TestManagerStopKeepsQueuedDeliveryForRestart` holds a real HTTP send while a
second admitted job waits for the same destination, stops the manager,
reopens the persistent queue, and checks the kept job, the in-flight outcomes,
their durable receipts and a recovery delivered after restart.
`manager_lifecycle_test.go` holds an admitted alert, recovery or timer group at
queue serialisation while two concurrent Stop calls run. It checks the write
after reopen, the refusal of a later attempt, and pause and channel disable
during the drain. It also checks a never-started queue, the discarded buffered
group, and direct delivery that Stop waits for and refuses afterwards. These
are loopback source proofs, not process-signal, reload or installed-provider
acceptance.

Monitor bootstrap also restores the shared installation webhook policy before
activating persistent work, including tenant queues. A later router refresh is
too late for a due private-webhook job. Missing settings retain default denial;
unreadable settings or invalid CIDRs hold delivery and queue activation while
monitoring and alert detection continue. Queue storage preserves admitted work.
The monitor startup tests cover delivery with no router, installation revocation
against tenant-local grants, and invalid-policy admission. This boundary keeps
shutdown-preserved rows from becoming terminal failures during reconstruction.


Own notification delivery transport, provider configuration, queueing, and
notification-management API surfaces.
The alert schedule selects firing, grouped, and matching recovery delivery
through one normalized target (`all`, `email`, `webhook`, or `apprise`).
Escalation delivery remains independently targetable per level, allowing an
Apprise/ntfy first notification to escalate through email, or the reverse.
Unknown and absent persisted targets preserve historical all-destination
behavior, and destination tag filters still apply after target selection.
Grouping is an explicit runtime policy: `grouping.enabled=false` or a zero
window delivers each alert independently, and disabling grouping flushes any
in-memory pending firing alerts as individual deliveries. Already admitted
persistent recovery groups retain their original deadline across a policy edit.
Grouped provider payloads must retain
every alert, while live ntfy firing deliveries and webhook tests share the same
severity-derived title, priority, and tags.
For a single ntfy firing the title carries the severity. Both direct and
test sends prepare that header with the same helper as queued delivery.
`TestPrepareEnhancedWebhookExecution_NtfyRendersBuiltinPresetTemplate` checks
the request at a local receiver. `TestGetWebhookTemplates_PayloadTemplatesHaveRequiredFields`
checks the rendered level, resource, type and a distinct host across presets.
Email rendering treats `patrol_finding` as a finding rather than a numeric
threshold alert. Single and grouped HTML/text bodies show the finding message
and optional category, omit meaningless zero-value metrics, preserve mixed
group headings, and HTML-escape every resource, message, and category field.
The alerts-owned append-only event log may record notification dispatch,
quiet-hours deferral, and suppression decisions at the alert manager's policy
seams. Those events explain why delivery was or was not attempted, but they do
not replace the notifications-owned queue, delivery log, retry/DLQ state, or
provider receipts and must not be treated as proof that a destination accepted
or displayed a notification.

## Canonical Files

1. `internal/notifications/notifications.go`
2. `internal/notifications/queue.go`
3. `internal/notifications/email_enhanced.go`
4. `internal/notifications/webhook_enhanced.go`
5. `internal/api/alerting/notifications.go`
6. `frontend-modern/src/api/notifications.ts`
7. `internal/operationaltrust/contracts.go`
8. `internal/api/alerting/notification_queue.go`
9. `internal/notifications/tag_routing.go`
10. `internal/notifications/delivery_health.go`
11. `internal/notifications/deadman_config.go`
12. `internal/notifications/failure_class.go`
13. `internal/notifications/quiet_hours_queue.go`
14. `internal/notifications/apprise_diagnostics.go`
15. `pkg/securityutil/pinned_dial.go`
16. `internal/notifications/delivery_continuity.go`

## Shared Boundaries

1. `frontend-modern/src/api/notifications.ts` shared with `api-contracts`: the notifications frontend client is both a notification delivery control surface and a canonical API payload contract boundary.
2. `internal/api/alerting/notification_queue.go` shared with `api-contracts`: the notification queue and DLQ handler is both a notification delivery consequence surface and a canonical API payload boundary for operational transition links.
3. `internal/api/alerting/notifications.go` shared with `api-contracts`: notification handlers are both a notification delivery control surface and a canonical API payload contract boundary.
4. `internal/operationaltrust/contracts.go` shared with `alerts`: the operational trust contract is jointly consumed by canonical alert lifecycle ownership and notification delivery linkage without making delivery state operational truth.

## Extension Points

1. Add or change provider delivery, queue processing, or retry behavior through `internal/notifications/`
2. Add or change notification-management request or response handling through `internal/api/alerting/notifications.go`
3. Add or change notification-management frontend transport through `frontend-modern/src/api/notifications.ts`
4. Add or change the delivery-health verdict through
   `internal/notifications/delivery_health.go`. `ClassifyQueueHealth` is the
   single rule for whether configured destinations are reaching anyone, and it
   lives beside the queue that produces the counts so consumers cannot each
   carry their own copy. Failed and dead-letter outcomes count as unhealthy,
   and so does a delivery still being retried after `retryingAttentionAttempts`
   (four) failed attempts, at least 36 seconds in. Earlier retries do not, unless
   messages waiting for one destination have failed four times between them and
   the first failure is two minutes old: a hanging receiver gets one message at a
   time, so no single one would get there soon. A queue that cannot be read
   reports `unavailable` and never `healthy`, because an unreadable queue must
   not be mistaken for successful delivery. The same holds when a message could
   not be queued, for example on a full disk: alerts then go out directly, and
   the verdict stays `unavailable` with `notification_storage_unsettled` until
   `canSave` proves a general write and saving the outstanding direct
   receipts succeeds. A failed receipt must not block the other writes.
   `unsaved_receipts.go` keeps those receipts in memory. An accepted recovery
   consumes its receipt even if the queue handled only the recovery. Otherwise
   Pulse stores the receipt once writes work. An earlier restart loses it.
   `internal/api/alerting/notifications.go`
   delegates to this rule rather than reimplementing it, and `monitoring`
   consumes it to raise the notification-delivery system alert. The queue also
   emits one process-local health-changed callback after a relevant transition
   has committed and after its database lock is released. Monitoring installs
   that callback and owns the alert projection; notification code must not
   raise or clear alerts directly. Retry and dismissal reconcile even when no
   row changed, because an already-repaired queue may still have a persisted
   stale warning from an earlier process.
5. Change approved-address connection scheduling through
   `pkg/securityutil/pinned_dial.go`, owned by `security-privacy`. Keep webhook
   allowlisting and provider-specific destination policy in this subsystem.

## Forbidden Paths

1. Reintroducing notification delivery behavior as implicit side effects under `alerts` or generic monitoring ownership
2. Duplicating webhook or email delivery safety checks outside `internal/notifications/`
3. Letting notification queue, DLQ, or provider test paths drift away from the explicit proof routes in `registry.json`

## Completion Obligations

Before delivering a package warning, verify the exact occurrence against
the alert owner. A retired warning has no recovery receipt. Exclude it
from queued retries and direct delivery without cancelling unrelated
members of a grouped notification. Release builds must also suppress
delivery of pending development package notifications. A verified package
recovery uses the original occurrence ID and start time, with the current
pending count and minimum in both structured and human-readable delivery.
Crossing the minimum does not establish that the machine is healthy or
that every package is up to date.

1. Update this contract when canonical notification entry points move
2. Keep notification API transport and backend delivery proofs aligned in `registry.json`
3. Preserve explicit queue, webhook-security, and provider-delivery coverage when notification behavior changes

The persistent queue and audit log carry typed `NotificationLink` entries for
every linked alert in a grouped delivery. A link keeps one notification id,
operational record id, lifecycle transition id, cause key, destination id, and
delivery state across queue retries. Queue state is delivery evidence only:
it must never create, resolve, acknowledge, suppress, or count operational
records. Resolution notifications link to the recovery-evidence transition.
Partial cancellation of a grouped firing delivery removes only the links for
the resolved alerts, while retry, failure, cancellation, and dead-letter state
remain inspectable in the queue and audit records. Destination identities are
stable opaque routing identities and must not expose credentials.

Diagnostic views (delivery log, dead-letter list and links, rehearsal reports,
and receipt errors) use an opaque per-queue alias when the internal destination
ID comes from delivery configuration. The alias key stays with the private
queue; if that key cannot be persisted, a temporary key keeps diagnostics from
exposing the internal ID without interrupting delivery. Named webhook IDs
remain linkable to saved webhook names. Aliases are not accepted as delivery
authority. Retained queue, audit and rehearsal joins, old retry/dismiss handles,
and delivery receipts are not rewritten. New linked queue handles use the
opaque alias when their destination ID is derived from configuration.

4. Webhook URLs are credential-bearing (Gotify, ntfy and Telegram all
   carry tokens in the path or query), so every surface that emits one
   must pass it through `RedactWebhookURLSecrets` first, and logs and
   transport errors through the stricter `RedactWebhookURLForLogs`, which
   keeps only the scheme, host and a known provider's own path. An address
   that cannot be parsed is described, never quoted. This covers
   logs and returned errors alike, including the rate-limit drop paths in
   `checkWebhookRateLimit` and the enhanced sender, which are the sites
   most likely to fire repeatedly for a misconfigured destination.
   Redaction is proven by capturing log output rather than by reading the
   call sites, because a missed site is invisible to a source scan.
   Regression coverage: `TestWebhookRateLimitLogsRedactURLSecrets` and
   `TestRedactWebhookTransportErrorPreservesBehaviorWithoutToken` in
   `internal/notifications/webhook_url_redaction_test.go`.


### Delivery checks with local receivers

Run `tests/integration/notification-delivery/run.sh` with a production
Pulse executable and an unused output directory. The adjacent README covers
the Linux prerequisites, named cases and the full run. The server, its
resolver and all receivers stay inside a loopback-only network namespace.
No provider account or connection to an existing installation is required.

Compare receiver acceptances in `wire.json` with Pulse's successful sends,
group membership, delivery history and the visible guidance in Alerts.
An independent webhook checks progress while another destination is slow
or refusing a message. The long outage uses elapsed time and checks both
an open incident and one that clears before delivery.

The `actions` case tests a saved webhook during a delivery failure.
Check one warning and one all-clear per destination after Retry and again
after Dismiss. Both warnings use the same ID. Pair each all-clear with its
warning by start time in the saved webhook's requests. Matching totals in
the queue and at the receiver alone cannot detect a missing recovery.

The receiver browser checks compare each current failure with its action.
Require one visible instruction for each distinct next step in the filtered
list. Keep repeats in each row's details even across successful recoveries.
Exercise the destination select, combined
filters, queue details, original settings warning and expanded system alert.
Open the matching Overview row by keyboard. Compare its visible reason and
deadline with the server diagnosis for quiet hours and flapping. Check
the flapping indicator on the collapsed row as well.
In the combined policy cases, check all four quiet hours events in the
activity list, one shared explanation and a separate next step for flapping.
In `warning` and `actions`, check the review link inside the expanded row.
When the banner already gives the current counts, open Warning details
for the original message and its own dispatch status. Check both touch
targets and keyboard focus after closing the details. Keep the banner
link available when the row is closed.
Follow the Overview link with the queue status response held back.
Check the focus target while waiting and again after status arrives.
Verify the first instruction is visible without scrolling the page in
the test. Capturing a manually centred log can hide a broken link.
Run `node --test __tests__/browser.test.cjs` in the receiver directory to
check the browser assertions against missing, repeated and stale guidance.

In `actions`, test the repaired saved webhook. Check for one acceptance at
that receiver, no change to recorded alert attempts and one persistent
result on the matching card. Keyboard focus returns to Test. Reject a second
result in the card or a popup repeating the test.

The Telegram receiver parses the balanced HTML tags used by the built-in
templates and measures decoded text. It rejects declarations, comments
and malformed tags. The HTTP and mail certificate tests use TLS 1.2 or
later so the untrusted certificate causes the refusal.

Keep the receiver's copy count independent of the queue's success count.
`close-before-accept` needs a retry to arrive. In `lost-ack` the receiver
acted before the same disconnect. An incomplete reply or a process exit
before durable acknowledgement can also leave the first copy invisible
to Pulse. In `truncated`, require one request and one first-attempt
success for each of the five services that returned a complete receipt.
Only the three unconfirmed posts should appear under Failures & retries.
The full run reports a failure for every extra copy, including those
three. An audit entry alone cannot prove exactly-once delivery.
In `kill` and `kill-accepted`, confirm the successful retry still shows
two attempts in Recent delivery activity. Filter to a single destination
and reload. The control and recovery must show no retry count. Compare
the results to `graceful`, where the receiver confirms the first send.

## Current State

### Masked destination edits preserve each submitted value independently

Webhook editing restores each submitted `***REDACTED***` header/custom-field
value from that destination, rather than replacing the entire submitted map.
Explicit changes, additions, empty values and removals beside another masked
credential survive live publication and encrypted reload. Header names match
case-insensitively; custom fields retain exact, canonical service-specific names.
An unknown, already-masked or ambiguous saved value fails with HTTP 400 before
any save or live mutation. Omitted maps retain their existing replacement
semantics. A response must not disclose a stored custom-field value restored
from a mask; it echoes the canonical submitted value instead.

`TestWebhookEditPreservesOnlyMaskedValues` and
`TestWebhookEditRejectsUnrecoverableMasks` pin editing, deletion, blank values,
case matching, no-mutation rejection and confidentiality.
`TestWebhookMaskedEditPersistsAndDelivers` connects masked form reads/edits,
encrypted save/reopen, ordinary grouped firing/recovery and disabling an active
group to individual deliveries through the persistent sender. Built-in Telegram
and custom Generic bodies retain all members, exact headers/fields and ordinary
per-occurrence recovery receipts. This is loopback source proof, not native
Telegram acceptance or a reproduction of the reporter's actual stored settings.
Already admitted queue jobs keep their configuration snapshots and current
pause/disable/removal checks; editing does not rewrite or replay them. The
built-in template-header correction remains separate and unchanged.

### Apprise diagnostic confidentiality

Apprise CLI targets may carry credentials in arbitrary provider schemes. CLI
output and HTTP response/error text may echo target credentials, API keys,
configuration keys or private alert content. Firing, recovery, test and queued
delivery must not copy those bytes into logs, returned errors, attempt audits,
dead letters or delivery-log projections. Configuration-update logs use only
normalised mode, counts, presence flags, timeout and TLS-policy flags. Authorised
configuration reads/edits and private admitted queue configuration are unchanged.

`apprise_diagnostics.go` retains structured failure classes and typed causes for
`errors.Is`/`errors.As`, but formats only fixed safe reasons or a numeric CLI exit.
HTTP status remains the authoritative retry verdict; response bodies are drained
only to the existing size limit and discarded. CLI stdout and stderr stream
into a count-only sink, with no output-sized buffer or retained private bytes.
The command still drains to its original exit or configured context cancellation;
there is no output limit, early cutoff or new retry. CLI diagnostics retain exact
byte and target counts, not output or target values. Shared URL validation and redirect
checks use an opaque Apprise diagnostic label, including allowlist debug logs;
ordinary webhook diagnostics retain their existing redaction. Endpoint, mounted
path, escaped configuration key, target arguments, authentication headers,
payloads, TLS verification, SSRF checks, retry budget and delivery state do not
change. Existing historical logs/audits are not rewritten or claimed cleared.

Verification: `apprise_confidentiality_test.go` captures actual CLI/loopback HTTP
logs and errors across firing, recovery and test sends; verifies unchanged
arguments/requests; exercises malformed URLs, permitted and refused redirects,
typed transport failures and the real queue's retry/DLQ/audit/log projection.
`internal/api/alerting/notifications_test.go` covers configuration logging and
the real sender's test-error HTTP response. All secrets are synthetic; these
controls do not establish installed Apprise acceptance or prior user exposure.

If Pulse stops the command at its deadline, the executor returns the deadline
and the native process error together. A timeout is a connection failure.
The diagnostic names the command timeout and points to the targets and the
timeout setting. A normal nonzero exit keeps its exit code. Neither path
shows command output. `TestAppriseCommandTimeoutKeepsTheCause` exercises the
deadline with a real child process.

`apprise_exec_test.go` exercises the default executor with owned subprocesses:
mixed large stdout/stderr, silent success, native failure, missing executable,
and cancellation before start and after output. Firing, recovery and Test keep
their exact diagnostic counts and native error causes without output content;
the count-only sink allocates nothing per write and admits concurrent writers.
These controls do not establish provider receipt or change descendant cleanup.

### Current-policy quiet-hours replay

`alerts.Alert.QuietHoursReplayAfter` reads the original deferral timestamp
for both the alert diagnosis and the queue. An active hold can therefore
explain why a message is still waiting even after dispatch started a reminder
cooldown. `TestQuietHoursClockDispatchAndDiagnosis` checks both sides of
dispatch. `TestQuietHoursDiagnosisDistinguishesHeldDispatchFromReminder`
also covers a changed end time, an expired hold and a disabled schedule.

The persistent queue checks every due provider attempt against an immutable
snapshot from `alerts.Manager.QuietHoursNotificationPolicy`, installed by
`NotificationManager.SetQuietHoursPolicyProvider` before saved work is activated
in the monitor constructor. The snapshot is obtained before queue/database
locks; its evaluator does not call back into the alert owner.
Stored replay timestamps are wake conditions, not evidence that the current
schedule permits delivery. Full-day schedules recheck at the retained daily
boundary, and late replay into another quiet interval remains held.

`quiet_hours_queue.go` reloads the pending row before claiming it,
preserving cancellations that rewrote a grouped row after worker discovery.
An all-held batch moves only its wake time. A mixed batch atomically retains the
held original and creates one ready child with the admitted destination bytes,
occurrence/transition links, creation time and remaining attempt budget. Child
IDs bind the parent and exact ready payload; held work does not gain an attempt,
audit entry, firing receipt or false success. Prior attempt audits remain on the
original batch, while actual child attempts carry their own linked receipts.
Already-due recovery groups cannot reopen their grouping window while held.
Partition persistence or ambiguous linkage failure leaves the original intact
and makes no provider attempt. Due-time refresh prevents stale worker snapshots
from repeatedly postponing or claiming a now-held row. Actual retries retain
the existing claim and cancellation rules and provider enabled checks.

Saving the schedule makes held rows due (`RecheckHeldNotifications`), so quiet
hours that were turned off or moved let go of them within seconds. The queue
applies the current rule and holds again what is still quiet. Only rows with the
`quiet-hours-replay` method are woken, so retries and rate holds keep their time.

The alert owner can hold a row as well (`SetAlertHoldProvider`). A firing waits
while its alert is acknowledged or snoozed, and a recovery that a maintenance
window caused waits for that window. The queue asks before it takes any lock.
It asks again in a minute or at the end of the hold, whichever comes first.
The same rule applies while confirming a recovery. The delivery worker checks
every hold again before sending. If the alert clears first, the firing is
cancelled as usual. Turning recovery messages off cancels waiting recoveries.
The five minutes to confirm a maintenance recovery start at the first
eligible check after maintenance. Time while the alert is open, the resource
is offline or an operator policy still applies cannot count towards that
wait. All destinations for the same occurrence share the clock.
A firing from quiet hours also waits after a start until a check sees the problem
again, for at most five minutes. The problem may have ended while Pulse was off.
The queue checks for a confirmed reading or a change to a snooze or
acknowledgement on its ordinary five-second tick. Resume never overrides
quiet hours. See `TestQuietHoursResumeRechecksSchedule`.
Only the rows still waiting on the same deadline can become due. The worker
applies the current schedule and all other holds again. A second restart
rechecks untried quiet firings after the schedule and hold providers load.
See `notification_hold_test.go` and `quiet_hours_queue_test.go`.

A firing takes the destination's receipt generation at its first attempt. A
destination that was switched off and on while the firing waited has a new one,
and its recovery used to be lost. An edited address still gets no recovery for a
firing that went to the old one.
`internal/monitoring/monitor_waiting_delivery_test.go` drives all of these through
a real webhook.

This does not change initial
target selection, mutable recovery tag admission, acknowledgement semantics,
operator retry budgets or at-least-once delivery after an interrupted send.

`quiet_hours_queue_test.go` proves continuous/late/DST replay holds, mixed
immediate/held delivery, exact admitted destination and operational linkage,
budget retention, transaction rollback, durable reopen, cancellation and stale
concurrent snapshots, grouped recoveries and all six provider/event families.
`internal/monitoring/monitor_notification_startup_test.go` exercises the actual
constructor with due persisted work across two startups. These are local source
and HTTP-receipt proofs, not installed provider or natural-day acceptance.

An occurrence waits for the end of quiet hours once per destination. A reminder,
escalation or restart that comes due while it is held refreshes the waiting
alert snapshot in place (`enqueueHeldFiring`) and adds no queue row, so the end
of quiet hours delivers one message with the latest reading. Only untried rows
with the same type, destination configuration and receipt generation are
refreshed. Other occurrences keep their own rows.
`TestQuietHoursDeliverOneMessagePerAlertWhenTheyEnd` in
`internal/notifications/quiet_hours_reminder_test.go` pins it.

A recovery for a firing that was delivered waits for the end of quiet hours in
the same way. When a destination's worker finds a recovery and a newer firing of the
same alert for one destination, the recovery is sent first. When the newer
firing was already delivered there, such as a critical alert that quiet hours
let through, `dropSupersededRecoveries` cancels the older recovery, so
"resolved" does not close a problem that is back
(`internal/monitoring/monitor_recovery_delivery_test.go`). The same goes for
a recovery that is being retried. One that a later waiting message repeats is
dropped too. New messages go before those that quiet hours held.
A schedule edit wakes messages waiting for quiet hours, including older rows
whose only hint is the replay time in their alerts. Grouping deadlines and
the pause for a fresh replacement (`resumedMethod`) stay in force. A firing
that enters the queue after a schedule edit uses the current rule for the
whole batch. If a save overlaps admission, the writer rechecks held messages.
A worker with an outdated snapshot leaves the row due for a fresh check.
After a failed attempt, `scheduleRetryAt` removes the quiet hours marker.
Saving the schedule cannot shorten the wait requested by a destination.
When a retry comes due it can enter quiet hours again. It then has the
marker and a schedule edit can release it, even after an earlier failure.
`TestQuietHoursScheduleEditsKeepProviderRetryDeadline` checks both waits.
See `waiting_recovery_test.go`, `quiet_hours_reminder_test.go`,
`quiet_hours_queue_test.go` and `firing_group_checkpoint_test.go`.
`TestGuestRecoveryAfterQuietHoursReachesEveryDestinationType` there checks email,
Apprise and every built-in webhook type.

### Persistent resolved-alert grouping

`SendResolvedAlert` applies the configured grouping window to recoveries as
well as firings. Event types are never mixed. With the persistent queue available,
`internal/notifications/resolved_grouping.go` persists the first recovery's
window and coalesces only untouched pending jobs within that window for the
same notification type, destination configuration and receipt generation.
With a live schedule the worker separates held recoveries from ready ones
at the deadline. Otherwise the queue groups by saved replay time as well.
Deadlines round up to queue timestamp precision, never shorten the grouping
window, and do not slide with each added occurrence. Retry batches are immutable.
No schema or driver modification is needed. Pending groups survive manager
shutdown/reopen. The queue-unavailable fallback uses a separate in-memory buffer
and does not promise restart durability.

Admission retains destination-specific successful firing receipts. A destination
that never received an occurrence, or an unannounced alert, must not receive its
recovery. Group extension deduplicates by alert ID and occurrence start time,
retains each resolution timestamp and regenerates the group's operational links.
Delivery consumes only receipts for the occurrences in the delivered job.
One exception to the receipt gate: a built-in PagerDuty firing that ended in a
response timeout may have opened an incident, so `unansweredFiringEpoch` admits
its recovery from the retained failed attempt, also after a restart. Resolving an
unknown `dedup_key` does nothing at PagerDuty. Other receivers still get a
recovery only after a confirmed firing.

Grouping disabled or a zero window keeps new recoveries individual; changing
that policy does not rewrite already-admitted persistent jobs.

Generic payloads and built-in/custom recovery summary data retain all grouped
alerts and the count, rather than rendering only the first alert. PagerDuty's
built-in Events v2 resolve path remains one deduplication key per request;
it is explicitly excluded from coalescing to avoid consuming other incidents'
receipts. Built-in PagerDuty firing alerts are also one job per alert: a
shared trigger opened one incident under the first alert's key, and that
alert's recovery closed it while the others were still firing. Their reminders
refresh a firing that still waits for a send slot (`enqueueHeldFiring`) instead
of adding a row. A firing that quiet hours let through never joins a row they
hold back. `enqueueFiring` queues it and drops the same occurrence from those
rows, for every destination type. A critical firing also drops its warning from
a row that waits for a send slot, because quiet hours could otherwise hold that
row until morning. A reminder leaves such a row alone. Existing rate
limits, retry budgets, destination security checks and other destinations'
firing grouping are unchanged.

Verification: `resolved_grouping_contract_test.go` establishes ordinary firing
receipts then resolves fifteen alerts in one process, after manager restart,
and across restart with pending recoveries. Receiver timestamps must respect
one second from the first admitted occurrence in each group. An emission burst
completed within that window must stay one group; emission/restart work spanning
the window is not itself evidence of early delivery. A deliberate late-arrival
case checks that an expired first group is not extended. Across groups every
occurrence must appear once, in order within its group, with its start time and
resolution timestamp intact. The fixture does not change production deadlines,
rate limits, or retries. It checks unseen-destination and
unannounced-alert suppression, per-occurrence resolution metadata, eleven
recovery renderers, individual PagerDuty keys, and the six individual deliveries
queued for retry when the ungrouped burst exceeds the destination rate limit. The HTTP adapter is in-process; queue and
receipt persistence are real. Focused and race runs establish this synthetic
boundary, not a full notification-suite result, installed monitor recovery,
provider acceptance, reporter confirmation or release qualification. The existing
singleton delivery test explicitly disables grouping.

### Webhook retry delay conversion

`parseRetryAfterBackoff` bounds parsed integer seconds before multiplying by
`time.Second`, so large provider values cannot overflow into an immediate
retry. Signed 64-bit integer parsing makes this independent of native integer
width. Positive parsed seconds above the existing `WebhookMaxBackoff` cap
return that cap (30 seconds); non-positive parsed values retain the existing
immediate fallback. HTTP-date parsing and invalid-value fallback are unchanged;
integers outside signed 64-bit range remain invalid. Negative-value acceptance
is compatibility behaviour, not the non-negative delay-seconds grammar of
[RFC 9110 section 10.2.3](https://www.rfc-editor.org/rfc/rfc9110.html#section-10.2.3).

`TestParseRetryAfterBackoff` in
`internal/notifications/webhook_enhanced_test.go` pins both large positive and
negative overflow cases alongside ordinary seconds, dates, whitespace and
invalid inputs. This is pure parser proof: it does not establish elapsed HTTP
retry timing, queue persistence, provider acceptance or recipient receipt.

Pushover's Messages API requires at least five seconds between attempts
for the same message after a lost reply, failed connection or server error.
Keep this minimum on the queue row when claiming an attempt so an abrupt
restart cannot cause an immediate repeat. The direct transport observes
the same minimum. Longer backoffs and retry hints still apply. New alerts
do not inherit a previous message's delay. The rate limit for the whole
destination remains separate. See the Pushover interval cases in
`rate_limit_pacing_test.go` and the receiver's recorded request times.

For HTTP 429 and 503 transport retries, a valid `Retry-After` overrides only the wait
following that response. It must not replace the independent exponential
backoff schedule. In particular, a zero-delay response cannot cause later
headerless 429 or 503 failures to exhaust their remaining retries immediately.
The schedule continues doubling up to `WebhookMaxBackoff`; retry budgets,
classification, parsing and the existing header-delay cap remain unchanged.
503 recovery hints use the same bounded parser as 429 rate-limit hints, as
described by RFC 9110 section 10.2.3. Invalid or absent hints retain exponential
backoff; other status codes do not gain header-based delay handling.

`TestSendWebhookWithRetry_ServiceUnavailableRetryAfter` in
`internal/notifications/webhook_enhanced_test.go` verifies that a 503 carrying
`Retry-After: 2` delays the next HTTP request by at least two seconds, rather
than the initial one-second backoff, and that a malformed hint retains that
initial backoff. It uses an owned loopback destination, not a live provider.

`TestSendWebhookWithRetry_ZeroRetryAfterPreservesLaterBackoff` in
`internal/notifications/webhook_enhanced_test.go` sends a zero-delay 429 or 503,
then a headerless 429 or 503, then success through a local HTTP fixture. It
verifies three requests and the two-second exponential wait before the final
request. This is transport timing proof, not durable queue retry, installed
provider acceptance or recipient receipt.

### Webhook transport retry exhaustion

The enhanced retry sender makes one initial HTTP attempt plus `RetryCount`
retries; non-positive counts select `WebhookDefaultRetries`. Repeated valid
zero-delay 429 hints do not reset that budget. When all attempts fail, the
sender returns the total attempt count and records one failed webhook history
entry with the final status and the number of retries, not one entry per HTTP
attempt. Every attempt retains the event ID and payload. A queue delivery that
uses this sender has a transport ceiling of effective retry count plus one;
layering up to `MaxAttempts` queue deliveries multiplies that ceiling, but does
not guarantee destination receipt. Permanent errors may stop retries earlier.

`TestSendWebhookWithRetry_RateLimitExhaustion` in
`internal/notifications/webhook_enhanced_test.go` verifies configured counts
1 and 2 and default selection for 0 and -1 against an owned HTTP fixture that
always returns 429 with `Retry-After: 0`. It checks request identity and body,
attempt exhaustion, and the single failed history record's status, retry
count, payload size and error text. This is transport-budget and local history
proof only, not queue persistence, provider receipt or installed qualification.

Notification-management HTTP production and its unit/contract proof now live
together under `internal/api/alerting/`. Router-level scope and integration
tests remain in `internal/api`, while the compatibility aliases there keep the
existing extension surface stable. This gives notification qualification a
native Go package scheduling boundary without changing routes or payloads.

This subsystem now makes email, webhook, Apprise, queueing, and delivery
safety explicit inside the current architecture lane instead of leaving them
implied by the broader alerts surface. A later lane split can still promote
alerts and notification delivery into their own product lane once the governed
floor is ready.

`internal/notifications/` is the live delivery engine. It owns provider
selection, secure webhook transport, Apprise delivery, queue persistence, DLQ
handling, retry policy, and delivery observability for alert-driven
notifications. Queue dequeue, direct-delivery fallback, and enqueue-failure
recovery now run through one owned notification-delivery executor instead of
keeping separate primary send paths. Single-alert, grouped, and resolved
webhook delivery now also share one owned rendering path for URL rendering,
service-specific enrichment, and template selection. When persistent queue
bootstrap fails, the runtime now falls back to an in-memory queue owner
instead of dropping into a separate nil-queue direct-send mode. Service-specific
	webhook compatibility like Pushover `app_token` / `user_token` legacy fields is
now canonicalized at webhook-config ownership boundaries, so runtime delivery
only handles canonical `token` / `user` fields instead of injecting aliases
mid-flight. That boundary includes config persistence plus API/UI ingress for
create, update, and ad hoc test requests; `internal/notifications/` may not
silently rewrite those legacy keys once webhook state is already live in the
runtime.

The webhook template registry is also the canonical source of truth for the
alert webhook service set and the metadata the frontend uses to build its
service chooser. Frontend presentation may format the options, but it must
derive the available services, labels, and descriptions from the backend
template registry instead of keeping a second hardcoded service list. Mention
field visibility plus mention-placeholder/help copy for supported services
must also come from the same backend registry so the editor does not carry a
second service-specific presentation map. A template offers the field only when
its payload sends the mention, so Teams Adaptive Cards have none.
That same template-registry boundary owns JSON-safe string rendering for the
built-in webhook providers. Canonical JSON templates must render runtime
strings through the shared notification template helper that JSON-escapes
quoted, multi-line, and path-like alert content before validation, instead of
injecting raw alert fields directly into JSON bodies. Custom user templates
may still choose their own formatting, but the shipped provider templates may
not rely on callers to pre-sanitize alert text or resource names just to keep
their JSON payloads valid.
Teams Adaptive Card templates are part of that same built-in provider boundary:
resolved alert titles and resource-name text must pass through the JSON string
helper before entering Adaptive `TextBlock.text`, so a resource name containing
quotes or backslashes cannot invalidate the webhook payload.
Email single-alert, grouped, resolved, and HTML send paths must follow that
same ownership rule: they may expose different calling surfaces, but they must
all route through one canonical enhanced email executor instead of rebuilding
separate manager/config setup paths.
That enhanced email executor owns the production-manager reuse boundary as
well as the transport send itself. A test or ad hoc send whose SMTP host, port,
username, password, TLS, STARTTLS, or provider differs from the shared manager
must build an isolated delivery manager and leave the production manager
untouched, so unsaved relay-mode tests cannot inherit stale saved SMTP auth.
Check this in the forms with a local mail relay and Apprise server. Change
the destination, check that the saved value hint disappears and restore
the address. Each requested test should reach only its original receiver
with the saved login or key. A blocked test must send nothing.
When the transport identity matches, the shared manager may still update
From/To and rate-limit presentation state so grouped and resolved sends keep
their persistent limiter continuity.
Notification test APIs must follow that same truthfulness rule: test email and
webhook paths may keep dedicated top-level entry points, but they must route
through canonical error-returning single-delivery executors instead of
fire-and-forget wrappers that can report false success.
Webhook test service/template synthesis must also stay inside
`internal/notifications/`: API handlers may decode the request and delegate,
but service-template selection, safe header copying, and generic test-template
fallback may not live as a parallel owner path under `internal/api/`.
Saved-webhook test actions, generic webhook test actions, and ad hoc webhook
test actions must also share the same enhanced webhook test executor so
service-template ownership, header normalization, and validation cannot drift
by entry point.
Enhanced webhook test/live delivery must follow that same ownership model:
`webhook_enhanced.go` may expose a richer config shape, but it must bridge back
into the canonical webhook render and transport path instead of maintaining a
parallel URL-rendering, enrichment, Telegram URL sanitization, or single-send
HTTP stack.
That same webhook payload boundary also owns tenant identity stamping. Webhook
payload data carries the tenant ID and display name of the runtime or
organization that fired the alert: environment-provided identity
(`PULSE_TENANT_ID` / `PULSE_TENANT_NAME`) is the construction-time default for
isolated client runtimes, the display name falls back to the ID, and
shared-process multi-tenant deployments override it through an org-backed
resolver installed by the monitoring subsystem. Templates consume it as
`{{.TenantID}}` / `{{.TenantName}}`, and the canonical generic template emits
its tenant block only when an identity is present so single-tenant payloads
keep their existing shape. PSA/ticket-bridge receivers must get tenant routing
identity from this payload boundary, not by inferring it from webhook endpoint
configuration.
That payload boundary also owns the language-neutral `MessageKey` exposed to
custom templates. Canonical alerts derive it from `canonicalAlertKind` and the
alert type (for example `metric-threshold.disk`); legacy alert paths use the
alert type directly. The generic JSON templates must emit the message key,
event, resource type, node display name and formatted metric values explicitly
so external receivers can translate or reconstruct notifications without
parsing English message text or reaching into the metadata map.
That same transport boundary also owns outbound delivery integrity. A webhook
config may carry an optional signing secret; when present, every JSON delivery
through the canonical webhook transport must send `X-Pulse-Timestamp` and
`X-Pulse-Signature` (`v1=` + hex HMAC-SHA256 over `timestamp + "." + body`),
computed at the single request-construction choke point and set after custom
headers so user-provided header maps cannot shadow them. Alert deliveries also
send `X-Pulse-Event-ID` (`alertID:event`) as a legacy correlation token; it must be
stable across both transport-layer and queue-layer retries of the same alert
occurrence. It omits occurrence start, severity and grouped membership and is
not a unique incident or delivery identity; it is not covered by the HMAC.
Receiver guidance must not prescribe permanent header-only deduplication.
Normal queued templates expose every member through `.Alerts`, whose full-
precision `StartTime` can distinguish later occurrences even when the primary
RFC3339 start string has the same whole second. Correlate recovery with that
occurrence and preserve severity updates and changed members. The existing
wire format and retry stability remain unchanged. `webhook_guide_test.go`
exercises copied templates through the actual signed sender over loopback for
retry, escalation, recovery, recurrence, group changes and JSON escaping; it
does not establish durable ticket actions or installed notification delivery.
The management API must mask a configured signing secret on read
and preserve the stored secret when an update echoes the masked placeholder,
the same ownership rule it applies to header and custom-field secrets.
That same transport boundary also owns webhook request normalization. Rendered
webhook URLs must reject userinfo during validation, and request construction
must route through a validated absolute URL object instead of reparsing raw URL
strings at send time. The same SSRF guard must reject unspecified direct
targets such as `0.0.0.0` and `::` before delivery and must not allow webhook
private-CIDR allowlists to include networks that contain those unspecified
addresses.
The DNS-rebinding pin in the secure webhook dialer is part of that same guard:
hostname dials may connect only to resolver-validated IPs. The shared pinned
dialer uses bounded staggered fallback rather than letting a stalled first
connect consume the request deadline. Resolver family preference and order
within each family survive, while alternate families and later same-family
addresses get connection budget. DNS lookups retain cancellation and their
five-second ceiling for admission, redirects and the transport itself.
That same ownership includes webhook retry classification. The canonical
retry gate in `webhook_enhanced.go` must parse provider failures from both
`status 429`-style and `HTTP 429`-style error strings before it decides
whether to retry, so a non-retryable `HTTP 400` result cannot be retried just
because the transport changed its error wording. Explicit HTTP status also
wins over network-like diagnostic text in the response body: a terminal 403
mentioning "authentication timeout" must stop transport retries, retain the
403 in delivery history, and record zero retries when rejected on the first
attempt. The existing transient HTTP exceptions and retryable fallback for
network or unclassified failures remain unchanged.
`TestIsRetryableWebhookError_StatusOverridesBody` and
`TestWebhookRetryRejectsForbiddenTimeoutBody` in
`internal/notifications/webhook_retry_test.go` pin this precedence with a
status/body matrix and a queue-free loopback receiver that checks request
count and delivery history. These are synthetic transport proofs, not installed
recipient receipts or a change to persistent-queue retry policy.
That same notification transport boundary also owns outbound Apprise HTTP URL
normalization. Server URLs must be validated as absolute HTTP(S) endpoints
without userinfo before request construction, and the `/notify` plus optional
config-key path must append to the canonical server base instead of being
rebuilt through raw string concatenation in local delivery code.
That same Apprise boundary also treats `ServerURL` as a canonical base URL,
not a request URL template. The owned runtime must reject query or fragment
state on that base, preserve any mounted base path, and resolve `/notify`
plus the optional config-key segment through shared URL helpers so delivery
cannot silently drop subpaths or reinterpret appended path segments.
That same delivery boundary also owns SMTP mailbox normalization. `From`,
recipient, and `Reply-To` inputs must be parsed as canonical mailboxes before
headers or SMTP envelope commands are constructed, so notification delivery
cannot treat raw config strings as header fragments or `RCPT TO` input.
Compare the parsed recipient addresses using the case rule for saved
mail settings. Keep the first name and order in both the SMTP envelope
and the To header. Distinct addresses with the same display name stay
separate. See `TestEmailRecipientIdentityUsesTheParsedAddress` and
`TestEmailRefusalListsEachMailboxOnce`.
When the server permanently refuses some recipients, the message still goes to
the ones it accepted. An alert or recovery then settles as delivered and the
refusal is logged, while a Test send reports the refused address. A temporary
refusal ends the attempt before `DATA`, so its retry cannot duplicate mail.
Keep the typed `EmailRecipientsRefusedError` through dispatch. Persist
the rejection on the successful audit without response text or addresses.
This is still one accepted send for receipts, retries and queue totals.
An earlier attempt is retried, never marked fully sent by a partial one.
The mail tests cover both address orders, acknowledgement write failure,
restart and the resulting rehearsal recovery.

Some mail servers refuse a recipient and immediately disconnect. If
the next recipient command or the request to start the message finds
the connection closed, no message body has gone out. Keep the remaining
mailboxes with the scheduled retry, including those offered before the
refusal. The next attempt opens one connection. Preserve partial delivery
when it succeeds. Never treat a lost reply after the body this way.
Manual tests still stop at the first refusal.
See `TestEmailRefusalDisconnectKeepsRemainingRecipientsAcrossRestart`
and `TestEmailRefusalDisconnectAfterBodyRemainsUnconfirmed`.

Retain which mailboxes accepted each firing or reminder. Apply their
union to both the recovery envelope and its To header. Never group
recoveries with different accepted recipients. The destination key and
admitted configuration still describe the whole saved list.
See `TestEmailReceiptCombinesRemindersWithinOneOccurrence` and
`TestEmailReceiptKeepsGroupedRecoveriesSeparateAfterRestart`.
Attach the rejected step when a permanent SMTP refusal ends the send.
MAIL, RCPT and DATA mean sender, recipient and message respectively.
Only a refusal after the terminating dot warrants splitting a group.
Check `TestGetDeliveryLogKeepsTheEmailRefusalAfterRestart` including
conflicting response text, authentication and transient failures.

Retire a direct firing's unsaved receipt when its recovery is accepted,
including a recovery sent from the queue. Match the incident, destination
and admitted generation. Failed sends must leave the firing eligible.
See `TestEmailReceiptClosesOnceAfterDirectDelivery` and
`TestDirectRecoveryLeavesOtherReceiptsAlone`. Check independent writes in
`TestDirectRecoveryPersistsOtherReceiptsWhenOneWriteFails`.

The reverse is possible too. A direct recovery can reach the destination
while the store refuses to delete an earlier firing receipt. Stop using
that receipt immediately. Retry the local removal when writes resume,
without sending the recovery again. Keep newer firings. See
`TestDirectRecoveryRemembersAcceptanceUntilWritesResume` and
`TestDirectRecoveryPreservesLaterSuccessOnStorageRepair`.
That same SMTP boundary also owns MIME-safe body construction. Text and HTML
payloads must be emitted through canonical multipart writers with encoded body
parts instead of being concatenated directly into handcrafted message bodies.
That same SMTP boundary also owns email threading identity. An email that
covers exactly one alert occurrence must carry In-Reply-To and References
headers set to a deterministic incident thread ID derived from the alert ID
plus firing start time, so mail clients thread the firing, re-notification,
and resolved messages of one incident together. Each of those messages
needs its own Message-ID, separate from the incident thread. Retransmitting
one queued email after a lost reply or restart must preserve its Message-ID.
Use the queue identity, event and current group members, including occurrence
and severity. A changed group must not lose a message to duplicate filtering.
Direct sends, tests and reports keep independent IDs.

A receiving system can use the ID to recognise another copy. Never count
a repeated ID as proof of delivery or suppress an unconfirmed retry on
that basis. `TestQueuedEmailMessageIDFollowsTheDeliveryAcrossAttempts`
and the disconnect and restart receiver cases check both sides of this rule.

Do not assign one thread to a grouped email. A recovery can cover a
different set of alerts, so a shared reference could attach messages to
the wrong thread.
Scheduled report delivery uses that same enhanced email boundary. Report
attachments must be emitted as MIME attachment parts by
`internal/notifications/email_enhanced.go`. The scheduler owns report-size
validation and the operator's attachment choice. SMTP transport, recipient parsing,
headers, body encoding, and attachment encoding remain notification-owned.
`EnhancedEmailManager.ValidateConfiguration` checks the same sender/recipient
and provider credential inputs without sending mail. A connection failure while
awaiting the completed-message reply is a typed `EmailAcceptanceUnconfirmedError`.
The sender stops its inner retry loop because the server may already have the
message. Explicit SMTP replies still use the canonical failure classifier.
`internal/notifications/email_delivery_test.go` checks configuration and a dropped
completed-message response with an attachment. Report scheduling consumes that
typed uncertainty rather than inferring rejection from a generic connection
error. This does not assert inbox receipt or change the persistent alert queue's
state vocabulary.
That same queue ownership also governs persistent queue storage roots. The
notifications queue database must normalize its owned data directory and
resolve the fixed `notification_queue.db` leaf through the shared storage-path
helper instead of joining raw caller-provided directory strings.
The queue database takes its SQLite page cache from `pdb.PageCachePragma` in
`pkg/db/pagecache.go` rather than a private `cache_size`. The modernc driver holds that cache outside the Go heap at about twice its size, where neither the garbage collector nor `GOMEMLIMIT` reaches it (#1803).
`TestNotificationQueueUsesSharedPageCacheBound` pins the effective value.
That same queue owner also governs alert-resolution cancellation policy.
Cancelling queued work by alert identifier must remove outstanding firing
deliveries for that alert, but it must preserve already-queued resolved
notifications so recovery deliveries cannot be dropped just because the alert
was resolved before the queue drained. Cancellation must run even when there is
no in-memory grouped notification pending, because the persistent queue and the
delivery cooldown map are also notification-owned state for the alert
occurrence.
That same queue boundary also owns processor attachment semantics. The
canonical queue may persist pending notifications before a delivery processor is
configured, but it must not mark those entries sending, failed, or sent until a
processor exists. An explicit processor attachment must wake the pending backlog
through the same canonical batch path instead of relying on a separate
direct-send shortcut or waiting for an unrelated timer tick.

The monitor constructs its manager before applying saved destinations (webhooks,
email, Apprise). It must defer processor installation until those load attempts
finish: suppressing only the initial wake would still let the five-second queue
tick consume an already-due job against a still-empty destination list and
terminally cancel it as `ErrNotificationDeliverySkipped`. Explicit activation
then wakes the pending backlog through the canonical queue path. Ordinary
manager constructors retain autonomous processing for callers without a saved
configuration bootstrap. `TestRestartKeepsDueDeliveryPendingUntilConfigured`
in `resolved_grouping_contract_test.go` forces a pre-configuration batch,
proves the due row stays `pending`, then installs the webhook and proves that
activation delivers it. This preserves disabled-destination policy at
processing time without letting startup timing decide it.
Alert delivery cooldown is also owned at this boundary. Normal alert delivery
must suppress duplicate sends for the same active alert occurrence when
cooldown is disabled or still active. The alert manager counts the cooldown
from its request, this boundary from the delivery, which comes up to a grouping
window or a slow send later. A snapshot marked `Alert.Reminder` has already
waited a cooldown at the manager, so it passes. Otherwise every second reminder
is dropped. A manager-admitted increase above the
highest delivered severity for that occurrence is new information and must pass
this gate, while retaining normal destination selection and grouping. Late
lower-severity delivery receipts must not lower that high-water mark and permit
repeat critical sends. A new occurrence has its own severity history. A snapshot
marked `Alert.BackToCritical` passes too: the alert eased, a reminder said so,
and it rose again, so the level is news although the receiver got it before.
`toldAbout` never calls such a message a reminder. The mark is saved with a
waiting or queued message.
`TestReturnToCriticalIsSentAndNotCalledAReminder` covers it. This
exception does not bypass manager acknowledgement, snooze, flapping or hourly
budget admission, nor destination routing or rate limits. Scheduled escalation
retains its dedicated send path so the alert schedule, not transport cooldown,
controls escalation cadence and channel targeting.
`TestMonitorSeverityDelivery` covers observation-to-HTTP delivery and the
persisted delivery log for custom sensors, CPU metrics and ZFS health; callback
success alone is not delivery evidence.
The grouping timer is also notification-owned delivery state. Live alert
configuration must apply enabled, window, node, and guest grouping fields as
one policy update. Turning grouping off must stop the timer and deliver every
already-pending alert separately; service templates must be rendered only
after the grouped summary contains every alert, so provider-specific payloads
cannot silently collapse to the first alert.

`internal/api/alerting/notifications.go` and
`frontend-modern/src/api/notifications.ts` are shared boundaries with
`api-contracts`: they are the product-facing control surface for
notification-management transport, while canonical payload-shape governance
still remains explicit in the shared API contract boundary.

### Operational Trust delivery observability

Notification queue rows retain the exact operational record and lifecycle
transition IDs through grouping, retry, restart, send, cancellation, and dead
letter. Restart during a queued retry must reopen the same durable delivery
with the same transition links; it must not synthesize a new operational
transition. `internal/notifications/queue.go` records bounded queue,
retry/sent/failed/dead-letter/cancelled outcomes and open-to-enqueue latency
without destination, record, resource, or evidence labels. Delivery state
remains notification truth only and cannot resolve or reopen the alert
lifecycle.

The queue owner may expose a read-only, content-free telemetry aggregate over
its retained per-attempt audit rows: total delivery attempts, including
retries, plus successful deliveries and terminal failed/dead-letter outcomes
since a caller-supplied cutoff. A failed attempt that is returned to `pending`
for retry is not a terminal delivery failure. The aggregate must be computed in storage,
must not return or copy notification IDs, alert links, destinations,
recipients, endpoint URLs, titles, bodies, error text, or timestamps, and must
not mutate queue or alert state. The install-wide monitoring owner may sum that
aggregate across provisioned tenants for the outbound seven-day notification
outcome counters. Because completed queue rows are retention-bounded, this is a
seven-day delivery signal only and must not be presented as lifetime delivery
history or as proof that an alert was resolved.

Queue health is retention-bounded delivery truth. `GetQueueStats` counts every
row still retained by the queue: `sent`, `failed`, and `cancelled` rows for
seven days, dead-letter rows for 30 days, and nonterminal rows until they
complete. The notification health API must report `degraded` when any retained
`failed` or `dlq` row exists and `unavailable`, never healthy, when those
counts cannot be read. It also reports `degraded`, with `deliveries_retrying` and a
`retrying` count, while a pending or sending row has already failed four times.
Retries now run for about half an hour before a dead letter, so waiting for the
terminal state called an unreachable destination healthy all that time. The first
three failures do not degrade health, and delivery or an operator retry clears it. A
scheduled retry therefore keeps the error of its last attempt on the row. A
given-up delivery that is queued again counts only once it has been tried. While
anything has been given up on, `deliveries_retrying` does not announce the
delivery warning again, because the warning's own message to the broken
destination is one of those retried. The monitoring fingerprint also groups
an outage's first persistent retries with exhaustion of the retry budget.
The counts, reason codes and warning text still track each change.
The checks in `internal/notifications/delivery_health_test.go` and
`TestProjectNotificationDeliveryHealthLifecycle` exercise this rule. The response
must expose fixed reason codes and retention metadata rather than raw queue
errors or notification content.

Operator recovery is owned by the queue, not by database-file deletion. The
settings-write retry action returns all retained `failed` and `dlq` rows to
`pending`, resets their queue-attempt counters to a fresh retry budget, keeps
their operational links, and wakes the processor; it never rewrites existing
per-attempt audit rows. The settings-write dismiss action transitions those
same rows to `cancelled`, preserves both queue and audit history, and clears
the active health warning. Both actions are transactional across the selected
terminal set and report the number of rows actually transitioned.

### Dead-letter list is a read-only summary

The admin dead-letter list returns a dedicated response type for queue
inspection. It keeps the row ID used by individual retry and dismiss, the
delivery type and destination identity, queue status, attempt budget and
timestamps, alert references, operational links and the optional payload byte
count. The list does not infer an attempt class from stored error text, which
can disagree with the sender's recorded verdict. The bounded delivery log below
remains the source for individual attempts. The list does not return provider
snapshots, complete alert payloads or raw provider errors. It does not alter
the record used by the worker, change a retry budget or make an attempt.
The HTTP summary and operator action checks in
`internal/api/alerting/notification_queue_additional_test.go` exercise these
boundaries with synthetic persisted HTTP 423/425 cases: the queue summary
omits the class while the delivery log keeps the recorded `server_error`.

### User-facing delivery log and honest test sends

The queue owner exposes its retained per-attempt audit rows to the local
notification-management API as a bounded, newest-first delivery log
(`GetDeliveryLog` in `internal/notifications/delivery_log.go`). Each entry
carries the attempt outcome (`sent`, `retry`, `failed`, `dead_letter`,
`cancelled`), derived by the same single rule that feeds the delivery outcome
metric in `RecordAudit`, plus alert identifiers, normalized destination
identity, attempt count, failure class, error text, and timestamp. Audit rows
persist destination identity in a dedicated `destination_id` column. Missing
identities resolve from retained operational links first. System alerts can
have no such link. Both queue reads and older audit entries then use the
matching retained provider snapshot to recover the original identity before
applying the usual diagnostic alias. An unavailable or unreadable snapshot
leaves the identity blank. Current settings never fill it in.

Delivery activity and rehearsals use the queue's attempt count. They keep
the provider cause without repeating the queue ID and operation in the
diagnostic. The mail client cannot supply the total because each queued
attempt makes at most one SMTP transaction. Direct sends still report
their own attempts. Earlier audit rows retain their original text.

The log preserves each failed attempt even after a later success. Its optional
`followUp` uses the same notification ID and a later audit sequence number.
It says `sent` only for a successful send with the same alert identifiers.
A reduced group or a subsequent failure is `retried`. A queue cancellation
or a pending retry of a terminal failure can take effect without another
send, so reads also report `cancelled` and `requeued` from queue state.
Neither timestamps nor attempt counts can order a manual retry reliably.
This projection does not affect classification, retry eligibility or counts.
Only a sent follow-up to an unconfirmed attempt or an interrupted reply
warrants a possible duplicate label. An attempt count alone cannot tell
whether the receiver accepted a second copy. Check the history before
and after a retry with the local mail and HTTP receivers.
The Failures & retries filter uses this disposition to put current failures
ahead of past attempts. All retains the timeline. The receiver test checks
both views after a user dismisses the failed delivery warning while Pulse
is still retrying the original notification.

`GET /api/notifications/delivery-log`
(settings-read scope) serves the log as local operator evidence: webhook
secrets are redacted from error text at the API boundary, the payload names
its retention windows instead of presenting itself as lifetime history, and an
unreadable queue is an error, never an empty log. The API queries the longest
retained class (30 days) and reports `completed_retention_days: 7` plus
`dead_letter_retention_days: 30`, because completed audit rows are removed with
their seven-day queue rows while dead-letter audit rows remain with their
30-day queue rows. Reads default to 50 entries and are capped at 200; the
operator evidence view requests that bounded maximum. This per-attempt surface is
deliberately distinct from the content-free telemetry aggregate above, which
remains identity-free. Test sends bypass the queue and must not appear in the
delivery log, and the destinations UI says so where the log renders.
For connectivity failures the audit writer also keeps a fixed connection
issue when the sender's error identifies it. Preserve DNS errors ahead
of timeouts or refusals from the resolver. A closed connection cannot
prove delivery. Keep the original class, outcome, retry policy and
telemetry. Read older attempts with no issue and never infer one from
their text. See `TestGetDeliveryLogKeepsTheConnectionIssueAfterRestart`
and `TestGetDeliveryLogUpgradesWithoutGuessingAtOldErrors`.
The frontend client normalizes the `entries` collection through the shared API
collection helper before validating each record, so a malformed collection or
row cannot bypass the canonical client boundary or create a module-local
fallback shape.

Because test sends also bypass the alert activation gate, a bare success
result is exactly how installs come to believe delivery works while every
real alert is suppressed. Successful responses from
`POST /api/notifications/test` and `POST /api/notifications/webhooks/test`
must therefore report `deliveryPaused: true` whenever the notification
manager is disabled. Show one warning by that destination explaining how
to resume live alerts. Direct people without alert policy access to an
administrator. Dismissal, a settings edit, a new test or confirmed live
delivery clears the warning. Activation must leave failed tests visible.
A delayed reply must respect a confirmed change to delivery while the
test was running. First-time setup and settings use the same test state.
An edit during the request invalidates a success and marks a failure as
belonging to earlier settings. Setup requires a fresh test before offering
the arrival confirmation for the changed destination.

A webhook test must also send the headers a real delivery sends. When a
built-in service has no custom template, Pulse renders that service's body,
so the service template's static headers are part of the wire format and
override stored copies under any spelling of the same name.
`prepareWebhookDeliveryContext` applies them to every firing delivery and to
every recovery except ntfy's, and `BuildEnhancedWebhookTestConfig` uses the same
`withWebhookTemplateHeaders` rule; other stored headers stay. The stored
headers are only a copy the UI seeded at creation, and an edit can blank or
replace them. Before this rule, a Telegram webhook with a blank stored
Content-Type passed Test while Telegram ignored every real alert's JSON body
and answered "message text is empty" (#2540). A custom template means the
user owns the body, so stored headers stand. Generic webhooks have no
built-in body and keep their stored headers. ntfy recoveries build their own
plain-text request and are outside this rule.

Queued ntfy alerts and recoveries use the queued message key as
`X-Sequence-ID` unless the user supplied a sequence header or query
parameter. Check the rendered URL. A sequence in the path takes
precedence at ntfy. Direct sends and Test have no queue key.
A retransmission keeps the sequence across restarts so a client can
update the same notification. Never reuse it for a different message,
rewrite the saved settings or count it as a delivery receipt.
`ntfy_transition_test.go` and `ntfy_outage_test.go` check distinct
messages and a signed recovery retried after restart.

`internal/notifications/webhook_template_headers_test.go` drives a real
queued Telegram alert with damaged stored Content-Type values, and compares
Test, grouped and resolved requests for every built-in service.

`NormalizeWebhookConfig` drops header entries with a blank name or value at
every ingress and on load, so a header cleared in the editor is removed
rather than sent empty. An empty Content-Type would otherwise replace the
default `application/json` on generic webhooks, which have no template
headers to restore it. The webhook API resolves the editor's masked values
per key before normalization, so the `***REDACTED***` mask is never stored or
sent (see the api-contracts webhook clause).
`TestGenericWebhookBlankStoredHeaderKeepsDefaultContentType` pins the
delivery side.

The editor shows the format and offers Add header before displaying
examples. Verify a draft and a saved webhook against a local receiver.
After clearing the template, custom field and extra header, check the
default JSON again after reload.

### Occurrence-bound delivery receipts

An alert whose guest moved to another node is admitted and cancelled under the ID
it was first sent with (`Alert.DeliveryID`), so receipts, queued rows and the keys
receivers see stay the same for the whole occurrence.

The notification owner records successful firing delivery by exact alert ID,
nanosecond start time, and a normalized destination identity. Email recipients,
webhook ID plus URL, and Apprise mode/base/config/targets are part of that
identity, so a later occurrence or reconfigured destination cannot inherit an
older receipt. A resolved notification is eligible only for destinations that
received that exact firing occurrence. Successful recovery delivery deletes
the receipt; persistent receipts survive restart and are retention-bounded.
Receipt read failure suppresses recovery rather than inventing prior delivery.

### Destination alert routing

Email and every enabled alert webhook may define a normalized resource-tag
filter and an `all` or `any` match mode. Empty filters preserve global
delivery. Matching is exact after trimming and case folding, and grouped
firing alerts are filtered independently for each destination; Apprise remains
global by resource tag. Tags may arrive through the canonical `tags`, `resourceTags`,
`hostTags`, or `serviceTags` alert metadata keys.

Email, every enabled alert webhook, and Apprise may also define a normalized
minimum severity of `all`, `warning`, `warning-only`, or `critical`. Omitted or unknown values
preserve backwards-compatible all-alert delivery. Grouped firing alerts are
filtered independently per destination, after both tag and severity policy are
applied, so one incident batch may produce different destination payloads.
The meanings are exact: `all` accepts info, warning, and critical; `warning`
accepts warning and critical but excludes info; `critical` accepts only
critical; `warning-only` is the one exclusive band, accepting warning but
excluding critical, the legacy `error` alias, and info (#2430). A warning that
escalates to critical is therefore not re-sent to a `warning-only`
destination, while its resolution still follows the firing-delivery receipt.
Delivery rehearsal reports that suppression as reason `severity` with
warning-only wording. API normalization, frontend editing, and persisted
configuration must round-trip the warning floor and `warning-only` rather than
reducing either to all-alert delivery.

The delivered payload must preserve the selected alerts' canonical severity.
Single and grouped email subjects, summary counts, alert rows, and plain-text
fallbacks represent Info separately from Warning. ntfy derives the highest
severity in a group without promoting an all-info group: informational
delivery uses the `INFO` title prefix, default priority, and
`information_source` tag; warning and critical retain their higher attention
postures. Destination filtering is not complete if the final template relabels
or visually promotes the alert.

Resolved delivery deliberately bypasses current tag and severity matching and
is filtered by occurrence-bound delivery receipts instead. This guarantees that a
destination which received a firing occurrence can receive its recovery even
if resource tags or destination policy change. Configuration copies must
isolate filter slices, mixed-version updates must preserve omitted routing
fields, and explicit empty filters must remain the supported clear operation.

Cooldown state is published only after firing receipts are recorded. Persistent
workers atomically claim a still-pending row, and resolution cancellation updates
rows under the same queue lock.
This prevents a stale pending snapshot from being sent after cancellation while
preserving grouped-row and operational-link lifecycle semantics. A destination
with delivery disabled or failed has no receipt and receives no misleading
recovery. These rules remain delivery truth only and cannot resolve the
alerts-owned lifecycle.

`internal/notifications/delivery_receipts_test.go`,
`internal/notifications/notifications_test.go`, and
`internal/notifications/queue_test.go` prove occurrence and destination
isolation, persistence, cleanup, and cancellation/claim ordering.

### External watchdog transport is a credential-bearing destination boundary

`internal/notifications/deadman_config.go` owns normalization and validation
for healthchecks-compatible success-ping URLs. Possession of the URL can forge
healthy state, so configuration is encrypted at rest, exported only inside the
passphrase-encrypted configuration bundle, and represented to API clients by a
redacted sentinel. URLs are bounded to HTTP(S), exclude userinfo, fragments,
localhost, loopback, unspecified, and link-local targets, and must name the
base success endpoint rather than `/start`, `/fail`, or `/log`.
Endpoint suffix validation inspects the once-decoded URL path, including
encoded separators and an encoded trailing slash, so percent-encoded event
names cannot bypass this success-only guard. Encoded base tokens and suffix
words in query values remain valid; the configured URL is not rewritten.
`TestValidateDeadManPingURL` covers these rejected and accepted forms.
`TestDeadManRunCycleRejectsEncodedNonSuccessEndpoint` proves rejection before
transport, a misconfigured state without a success timestamp, and no token in
the diagnostic. These are local validation/runtime proofs, not installed
watchdog acceptance or recipient delivery evidence.
Literal addresses are also compared against every Pulse host interface, while
the monitoring dialer repeats that comparison after DNS resolution. Failure to
enumerate local interfaces fails closed. A private LAN watchdog remains valid
only when its resolved address belongs to a different machine; pointing a
hostname or normal LAN address back at Pulse is rejected as same-host.

The monitoring-owned sender uses a dedicated transport that bypasses ambient
HTTP proxies, revalidates DNS answers at dial time, never follows redirects,
and returns sanitized error classes that cannot disclose the URL or token.
Private LAN watchdogs remain valid when separately hosted. Network and 5xx
failures receive two bounded retries; permanent response failures do not. A
healthy signal is GET, while canonical-loop stall and restart-gap diagnostics
are bounded text POSTs containing Pulse health and UTC timing only—never alert
content, infrastructure names, destination credentials, or tenant data. This
watchdog path is deliberately independent of notification queue activation,
quiet hours, grouping, and escalation routing.

### Destination configuration publishes only committed state

Email, Apprise, and webhook create, update, and delete handlers treat encrypted
configuration persistence as the publication boundary. They serialize
destination writes, build complete webhook candidate inventories, persist the
candidate first, and only then update the live notification manager. A failed
write returns `500` and leaves the live destination inventory unchanged, so an
operator cannot receive success for routing state that a restart would undo or
have queued delivery cancelled by an uncommitted disable action. The forced
failure paths are pinned in
`internal/api/alerting/notifications_test.go`; the API ordering proof lives in
`internal/api/contract_test.go`.

### Escalation delivery can select exact logical destinations

Escalation dispatch accepts optional logical destination IDs in addition to the
legacy channel target. Exact selection is applied before destination tag and
severity policy: `email` selects the enabled email job, `apprise` selects the
enabled Apprise job, and `webhook:<id>` selects only that enabled webhook.
Unknown or unavailable IDs produce no job and never fall back to a broader
channel. A no-job exact selection also leaves notification cooldown state
untouched so configuration drift cannot masquerade as successful paging.

Destination IDs never contain endpoint URLs, credentials, or Apprise targets.
All retry, queue, receipt, grouping, and recovery semantics remain owned by the
selected notification job after routing.

### Terminal destination failures distinguish rejection from server failure

The closed notification failure-class contract uses `rejected` for newly
recorded destination HTTP 4xx responses after the dedicated authentication and
rate-limit classes, and `server_error` for newly recorded HTTP 5xx responses.
Explicit HTTP 5xx status evidence is classified before generic timeout wording
so a 504 remains a destination server failure rather than connectivity.
Pre-upgrade audit rows retain their original class until retention removes them.
Both classes are recorded only on local audit rows and exported, when telemetry
is enabled, as identity-free aggregate terminal failure counts; raw response
content and destination identity never leave Pulse.

`internal/notifications/queue_test.go` pins the local classification order and
the terminal-only retry/dead-letter accounting boundary.

### Delivery failure class is declared by the sender, never read from a response

The failure class is authoritative where the sender knows it and heuristic only
where nobody does. `internal/notifications/failure_class.go` owns that order:
a class declared by the sender through `NotificationFailureError` wins, then
Go's own error types decide (`*textproto.Error` carries the SMTP reply code,
x509 and TLS errors mean `tls`, while DNS errors, timeouts, failed network
operations and propagated EOF/truncation mean `connectivity`), and only then
is the error message text consulted. A connection closing during AUTH or TLS
does not prove a credential or certificate verdict. The structured SMTP/TLS
verdicts still outrank generic network evidence, and opaque failures remain
`unknown` when no declared or structured evidence identifies them.
Explicit `EmailAcceptanceUnconfirmedError` also remains `unknown`: loss of
the final DATA acknowledgement must not be presented as a definitive delivery
or rejection, nor as an ordinary pre-acceptance connection failure.

A failed rehearsal records the last result. A refusal on a second attempt
cannot rule out acceptance on the first. `GetDeliveryRehearsal` directs
users to the error for a single, definitive refusal. Otherwise it asks
them to check for the message before retrying. The structured cause and
retry policy stay independent of that wording. Covered by
`TestDeliveryRehearsalRefusedRetryDoesNotRuleOutFirstDelivery`.

Two rules follow and are not optional. A destination's response body must never
determine its own failure class: every site that builds an error from an HTTP
status classifies from the status code, so arbitrary body text is withheld and
cannot make a 500 that says "rate limit" record as
`rate_limited`. And an SMTP reply code is not read like an HTTP status: a 5xx
reply is the destination refusing the message (`rejected`, or `authentication`
for 530/534/535/538 and `configuration` for the 500-504 syntax replies), while
only the transient 4xx replies are `server_error`.

`RecordAuditError` is the canonical audit entry point because it is the one
that preserves a declared class; `RecordAudit` re-derives from text and is
retained only for callers that never had the error value.

`internal/notifications/failure_class_test.go` pins the precedence order, the
SMTP reply-code mapping, and the rule that response-body text cannot steer the
recorded class.

### The retry ladder is gated on the failure class

Delivery retries are for conditions that can clear. `authentication`,
`configuration`, and `rejected` are verdicts about the request itself: the same
payload, sent again to the same destination with the same credentials, gets the
same answer. Those three dead-letter on the attempt that produced them, without
consuming the remaining ladder. `connectivity`, `rate_limited`, `server_error`,
`tls`, and an unclassified failure keep the full ladder, because nothing about
them proves a later attempt fails. TLS is deliberately on the retrying side: a
handshake can fail transiently during rotation, and the cost of one wasted
ladder is lower than the cost of dropping a recoverable notification.

Two receivers say something else with their HTTP status than the shared table.
Apprise answers 424 when a target could not be reached, so the Apprise sender
declares it `server_error`. With several possible targets the failure also lowers
the attempt budget to three (`NotificationFailureError.MaxAttempts`), because
Apprise does not say who already has the message. Apprise answers 204 when it had
nothing to send to, which is a configuration failure. Old Microsoft Teams
connectors answer 200 and report the failure in the body. `readWebhookResponse`
checks the first 4 KB for the fixed failure phrase only on a Teams or Teams
Adaptive Card HTTP 2xx response. It declares `server_error` and keeps nothing
of the body. Other receivers, including HTTP Apprise, can echo the same alert
text without turning their acceptance into a retry. The local HTTP controls
in `apprise_could_not_send_test.go` exercise both outcomes.

Payload template parse, execution and JSON-validation failures are declared
configuration failures at the renderer. Ordinary and enhanced delivery,
including plain-text ntfy, share that renderer; ntfy retains plain-text payloads
without JSON validation. Malformed retained email, webhook and Apprise config,
and unsupported retained notification types, are also configuration failures.
These local failures stop on the first attempt rather than repeatedly trying a
job that cannot be rendered or decoded. Diagnostics retain a fixed stage
message and the wrapped cause for errors.Is/As, without copying configured
template text, rendered payloads or private configuration into logs and audits.
Retained configuration snapshots and explicit operator retry authority remain
unchanged. This does not rewrite historical audit classes or private jobs.

`NotificationFailureClass.Retryable` is the single owner of that split. Neither
the queue nor any destination type may keep its own list. This generalises to
every destination the decision webhook delivery already made for HTTP 4xx in
`isRetryableWebhookError`.

For a queued firing or recovery the queue owns the retry schedule. Each
attempt makes at most one SMTP transaction. A temporary refusal releases the
destination worker for fresh mail and appears in activity before another try.
This uses the job's private envelope and leaves the shared rate window and
direct sends intact. `TestQueuedSMTPAttemptsMatchDeliveryLog` checks both
events against a real SMTP server that accepts each second attempt, then
checks a direct send on the same manager.

For a manual email test, the user decides when to try again. Return the
first SMTP result, including a temporary refusal or a refused recipient.
Use the same sender and private envelope for saved and edited settings.
Do not change the shared rate window, queue schedule or report retries.
`TestManualEmailReturnsFirstSMTPVerdict` exercises each path against a
local server that refuses the first attempt and accepts the next.

The SMTP transport's inner retry loop must apply that same classifier after
an unsuccessful send, before sleeping or attempting another connection.
Permanent authentication, configuration, and rejection failures return on that
attempt; transient failures retain up to `MaxRetries + 1` transport attempts.
The returned error preserves the structured cause and reports the actual
attempt count, not the configured maximum. This applies equally to ordinary,
threaded, and attachment email through `sendEmailWithOptions`.

`internal/notifications/email_retry_class_test.go` exercises the real sender
with in-memory SMTP handshake failures: permanent 550/535/554/501 replies stop
at one attempt, while transient 421 retains three configured attempts even
when its prose mentions authentication. It checks classification and the
reported attempt count. This is transport-only proof, not queue persistence,
post-DATA acceptance, or an installed recipient receipt.

Dead-lettering early must not lose the notification: `RetryTerminalFailures`
remains the operator's recovery path, returning eligible retained terminal
failures to the queue with a fresh budget once the credentials or configuration
are fixed. Resolution removes obsolete firing entries from that eligibility;
retry must not resurrect an incident which has already recovered.
A dead-letter row records `failureClass` and a `deadLetterReason` of
`failure_class_not_retryable` or `max_retries_exhausted` so the two are
distinguishable in local logs.

`internal/notifications/failure_class_test.go` pins the retryable split and
that a deterministic failure dead-letters on its first attempt.


### Resolution remains final across terminal retries and restart

Resolution cancellation covers pending, sending, failed, and dead-lettered
firing rows. A wholly obsolete row becomes cancelled; a grouped row retains
only unrelated firing alerts and their operational links. Recovery jobs are
not cancelled by this operation. Only removed pending entries contribute to
the pending-suppression return count; terminal or interrupted sends must not
be counted as proof that firing was never delivered.

The cancellation verdict persists across queue reopen and bulk operator
retry. Per-item retry also rejects cancelled and already-sent rows atomically,
so a stale retry request cannot bypass resolution or duplicate a completed
delivery. Pending, sending, failed, and dead-lettered rows remain eligible for
the existing retry scheduler.

Cancelling a row retains its failed-attempt audit history and announces the
changed queue-health verdict only after releasing the database mutex. Clearing obsolete retained failures does not prove
that a destination has been repaired. Nor does this operation retrospectively
identify obsolete rows whose resolution happened before this behaviour was
installed; historical backlogs still require incident reconciliation.

`internal/notifications/queue_resolution_retry_test.go` proves failed and
dead-lettered cancellation across durable reopen and actual queue processing,
preservation of unrelated grouped firing and recovery jobs, retained failed
attempts, callback lock release and committed-state visibility, and the
per-item retry eligibility matrix. These are component proofs, not installed
receiver receipts or exactly-once delivery guarantees.

### Delivery that is off waits, a destination that is off cancels

Turning delivery off as a whole pauses the queue. Nothing is claimed, rows keep
their attempts, and a row claimed at that moment goes back to pending. An alert that
clears meanwhile takes its unsent firing with it. A recovery is still admitted for the
destinations that got the firing, and leaves when delivery returns. On return,
firings nobody tried to send wait one grouping window and a minute longer, so that
the current message about the same alert (`NotifyOpenAlerts`) can replace them.
Before, turning delivery off cancelled everything, and turning it on did not send
an alert that had been waiting (`notification_pause_guide_test.go`).

At processing time, a disabled/removed destination
returns `ErrNotificationDeliverySkipped`. The queue persists that job as
cancelled with the policy reason and cancelled operational links. It does not
write a provider-attempt audit, a successful receipt, or a delivery failure, and
operator retry does not replay the cancelled job. Existing attempt history is
retained. Queue health reconciliation runs after releasing the database mutex
and the row.

`queue_disabled_delivery_test.go` exercises the real manager/queue boundary for
email, webhook and Apprise, firing and recovery, and shows that a global pause
keeps the row while destination disablement cancels it. This corrects false successful queue/audit records; it does not
establish maintenance-window expiry, stop an already-started provider request,
or repair historical false-success records.

### SMTP transaction-stage retry regression coverage

`TestEmailRetryRespectsSMTPTransactionReplies` extends the greeting-failure
fixture through MAIL, RCPT, DATA command and completed-message replies. At each
stage, structured 550 replies stop after one attempt despite temporary prose;
451 replies retain the three-attempt configured budget, and a 451 followed by
acceptance stops after the second attempt. This checks the sender's wrapped
errors and retry termination, not only the failure classifier. The in-memory
plain-SMTP fixture sends no external mail and does not qualify TLS, installed
recipient receipt or queue persistence.

### Webhook diagnostic userinfo confidentiality

`RedactWebhookURLSecrets` masks the entire URL userinfo (including username-only
credentials), before its existing Telegram-path and query-secret redaction.
Unparseable URLs produce `[invalid webhook URL]`, not a raw credential-bearing
fallback. Valid destination host/path and non-secret query fields remain useful
for diagnosis. Transport-error redaction copies the URL error and retains its
underlying cause without changing the original error or the configured URL.
This follows the credential-exclusion principle in the
[OWASP Logging Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html#data-to-exclude).

Regression tests cover plain/encoded/user-only credentials, malformed URLs,
non-authority at signs, combined path/query redaction, error unwrapping and
actual rate-limit log output. These queue-free tests establish local diagnostic
redaction, not destination receipt, installed recovery or release qualification.
No claim is made that arbitrary custom path/query secrets are recognised.

Delivery-log errors use `RedactWebhookDiagnosticSecrets` so URLs embedded in
otherwise useful error text receive the same masking without discarding the
surrounding status context. Malformed embedded URLs still fail closed.

### Slack webhook diagnostic path confidentiality

The same helper masks paths on the exact `hooks.slack.com` and
`hooks.slack-gov.com` hosts. `/services/` remains as a diagnostic marker; legacy
paths become `/REDACTED`. Matching uses the parsed, case-insensitive hostname
and clears the encoded path representation, so ports and escaped path segments
do not bypass masking. Other hosts retain their diagnostic paths. Userinfo and
known query credentials remain redacted; configured destinations are unchanged.

[Slack's incoming-webhook documentation](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/)
identifies the webhook URL as secret and documents GovSlack's separate domain.
Queue-free regression tests cover both hosts, encoded and legacy paths,
lookalike/unrelated hosts, transport errors and actual rate-limit log output.
This does not establish customer exposure, recipient receipt or recognition of
arbitrary custom webhook secrets.

### Discord webhook diagnostic path confidentiality

On exact `discord.com` and legacy `discordapp.com` hosts, the shared redactor
masks the suffix after `/webhooks/`, including the webhook ID and token.
Versioned API prefixes remain visible; encoded paths, host casing and ports
cannot bypass masking. Unrelated paths and lookalike hosts are unchanged.
Configured destinations and transport error causes are not modified.

[Discord's webhook reference](https://docs.discord.com/developers/resources/webhook)
identifies the secure webhook token and token-authorised operations. Focused
synthetic regressions cover helper output, transport diagnostics and actual
rate-limit logs. This is not evidence of customer exposure, recipient receipt,
release qualification, or protection of arbitrary custom-host credentials.

### Telegram diagnostic path parsing

Telegram bot-path masking operates on the parsed, decoded URL path and clears
RawPath after replacement. This covers percent-encoded bot prefixes without
mistaking a hostname or a URL inside a query for a bot path. Method suffixes,
query diagnostics and fragments remain intact; configured destinations and
transport-error causes are unchanged. Host-independent masking is retained for
local API servers, which are supported by the
[Telegram API documentation](https://core.telegram.org/bots/api#making-requests).

Focused regression tests cover escaped prefixes/tokens, local servers, missing
method suffixes, query URLs, fragments, transport errors and rate-limit logs.
This is diagnostic containment, not evidence of customer exposure or recipient
delivery. Arbitrary path secrets and unrecognised query credentials remain
outside this bounded change.

### Bounded diagnostic confidentiality: query representations and bypass callers

Recognised query names are token, apikey, api_key, key, secret and
password, matched case-insensitively after one URL query decode. Every repeated
occurrence is masked, including mixed literal/escaped names and mixed-case
spellings. Case folding is limited to diagnostic matching: original query-name
spelling is retained, and configured outbound URLs are not normalised. Unrelated names, ordering and values
remain intact; invalid name escapes fail closed. This is diagnostic projection,
not mutation of configured destinations or a claim to recognise arbitrary secrets.

`TestRedactWebhookMixedCaseQuerySecrets` covers all six recognised names plus
an escaped mixed-case name through URL, embedded-message and transport-error
projection. It preserves unrelated lookalikes, the original request URL and
wrapped error identity; these synthetic cases do not establish customer exposure.

Resolved ntfy must apply the same transport-error projection before both its
error log and returned error. Common HTTP execution preserves payload bytes,
event identity and error causes; URLs containing userinfo remain rejected by
outbound validation even though historical diagnostic userinfo is masked.

The caller matrix and retained Delivery regression tests exercise URL/message
helpers, actual rate-limit logs, common transport and resolved-ntfy transport
errors/logs with synthetic secrets. HTTP delivery-log regression verifies encoded
and repeated query credentials while retaining diagnostic context and entry
identity. Existing exact-output tables bound Slack/GovSlack/legacy, Discord,
Telegram/local paths, malformed URLs and non-secret lookalikes. Earlier proof
missed decoded query representations and a separate ntfy transport caller:
provider-only helper examples were not sufficient sink coverage. This contract
does not assert arbitrary response-body/third-party error secrecy, installed
recipient delivery, candidate qualification or historical customer exposure.

### Saved notification choices at monitor construction

`internal/monitoring/monitor_notification_startup_test.go` exercises the actual
monitor constructor twice against the same saved configuration without applying
notification-manager setters in the fixture. It checks initial routing, both
resolve choices, enabled/activation gating and encrypted webhook configuration
restoration. Email and HTTP Apprise receiver settings are also saved and
compared after each construction, including synthetic credentials, recipient
lists, severity filters, email tag filters and enabled/disabled choices.
No transport is invoked. The cases include webhook, Apprise, email and all
destinations.

This boundary uses the configuration persistence API to save choices, not the
HTTP or browser save path. It does not start a new operating-system process,
drive an alert lifecycle or establish recipient delivery. Those installed
acceptance obligations remain separate from constructor restoration coverage.

### Interrupted HTTP response bodies retain the delivery verdict

Webhooks and HTTP Apprise share the bounded `readWebhookResponse` verdict.
When response headers establish a non-2xx status, a subsequent body
read failure retains that HTTP status in the error and its authoritative
notification failure class. Terminal rejections must not become connectivity
retries merely because the diagnostic body is truncated. Response headers,
including Retry-After, and the read error remain available without the
body text. A failed 2xx body read normally leaves delivery unconfirmed.
An interrupted Apprise response without a complete receipt must keep
that failure for firing, recovery and Test.

An HTTP 200 can contain a complete application receipt even when the
connection ends before Content-Length. Accept only an unexpected EOF
on an uncompressed response when all bytes read fit in the 4 KiB verdict
buffer. Require the configured service's success reply. Slack returns
`ok`. Pushover returns status 1. Telegram requires `ok` and a positive
message ID in the result. ntfy returns a message event and ID. Gotify
returns a positive ID. [Discord](https://docs.discord.com/developers/resources/webhook#execute-webhook)
can return the posted message with a message ID, channel ID and the
matching webhook and author IDs. The [Apprise notify response](https://github.com/caronc/apprise-api/blob/d946c99b9f19b7bef3ed4bd35fa22a1f8baa5eda/apprise_api/api/views.py#L826-L844)
has an explicit null error and an array of log entries. A log message
alone cannot confirm a post.
Reject partial or conflicting JSON, error replies and an empty HTTP 200.
Keep the incomplete read flag and byte count without retaining the reply.
A confirmed post is not proof that the user saw it.

`TestWebhookRetryKeepsCompleteServiceReceipt` checks actual HTTP calls
and history. `TestWebhookShortResponseNeedsACompleteServiceReceipt`
and `TestWebhookReceiptKeepsStatusAndReadMetadata` cover invalid bodies,
rejections, retries, confidentiality and the read limit. Reaching the
response cap retains the existing limit semantics. The payload, TLS
policy, network restrictions and retry budgets remain unchanged.

Transport-only `TestWebhookTruncatedResponseClassification` covers 200, 401,
403, 422, 429 and 503 with interrupted bodies. `TestWebhookRetryTruncatedResponse`
proves a truncated 403 stops after one attempt with terminal history, while a
truncated 503 can retry to 204 with its event identity intact. No queue or
storage workers are started by these tests; this is not installed delivery
acceptance or a change to retry budgets.

### HTTP retry classification agrees across delivery layers

HTTP 421 retains a connectivity class; 423 and 425 retain a server-error class
for temporary receiver conditions. These are already retryable exceptions in
the webhook transport, and must not become terminal rejections when a wrapped
transport error reaches the queue. Authentication, configuration and other
permanent HTTP rejections still stop early; attempt limits remain unchanged.

`TestWebhookHTTPRetryPolicyMatchesQueueClassification` exercises every status
400–599 through a synthetic HTTP transport with misleading diagnostic text,
wraps its returned error and checks both transport retry policy and the shared
class predicate used by the queue. `TestClassFromHTTPStatus` pins the reason
classes. This proves the classification boundary without starting queue/storage
workers; it does not establish installed receipt or queue scheduling execution.

### Initial routing edits and previously queued firing work

Changing the initial target affects new sends; it does not rewrite a previously
queued email or revoke independent per-level escalation routing. Queue delivery
uses the admitted destination configuration while checking current global and
destination enablement. Resolution independently cancels obsolete firing work.
`queue_policy_change_test.go` verifies retained email routing after a webhook
initial-target edit with an in-memory SMTP acceptance, and prevents a previously
fetched pending item from sending after cancellation. This does not establish
recipient inbox timing or recall mail already accepted by a provider.

### Warning-level destination controls

Email settings and webhook edit/create/list controls retain warning as distinct
from all and critical. A warning selection must not become all through frontend
normalization. Existing backend severity admission and delivery queues remain
unchanged. The notification API adapter round trips and WebhookConfig edit/save
regression establish frontend control preservation, not provider delivery.

### Resolution cancellation is occurrence-qualified

The monitor's delayed recovery path calls `CancelResolvedAlert` with the
captured ID/start-time snapshot. It removes only that occurrence's pending
in-memory grouping members and cooldown record. Persistent
`CancelByAlertOccurrence` shares the existing cancellation machinery, but matches both ID and start time: pending, sending,
failed and dead-letter firing rows are cancelled or rewritten without removing
a recurring incident or unrelated members/operational links in a mixed row.
Missing occurrence identity is a no-op. The explicit identifier-wide API, audit
history, destination receipts, retry budget, recovery rows and best-effort
in-flight semantics remain unchanged.

`queue_occurrence_cancellation_test.go` verifies all four row states after a
fresh database reopen, nanosecond-distinct occurrences, operational-link and
failed-attempt preservation, missing-identity safety, grouping/cooldown retention
and the unchanged ID-wide API. Monitor connected controls additionally require
HTTP acceptance of the surviving occurrence through the autonomous queue.

The live monitor does not interpret pending-only cancellation counts as
recipient acceptance. Per-occurrence/per-destination receipts remain the sole
recovery admission proof, including partial delivery and lost RAM markers after
restart; an unannounced destination receives no recovery.

### A close that was not a recovery says what happened

A resolved alert can carry an `alerts.AlertResolution` when it closed without
recovering. `moved_to_agent` means the metric now belongs to the resource's
linked Pulse agent, `docker_host_removed` and `agent_removed` that the alert's
Docker host or Pulse agent was removed from Pulse, and `agent_silent` that an
alert about a rebuild or array check closed because its agent stopped
reporting. `not_checked` means nothing had checked the alert for 24 hours.
`kubernetes_gone` means the alert's pod or node left its cluster's reports, and
`kubernetes_cluster_removed` that the cluster was removed from Pulse.
`container_recreated` means the container was recreated and the new one has the
same problem under an alert of its own, and `container_stopped` that an alert
about a running container closed because it stopped.
`no_longer_monitored` means its connection, node or availability check is gone.
Delivery is unchanged: the close
is still queued, gated on the firing receipt and sent, and PagerDuty still
receives `resolve` for the alert's dedup key. Only the wording changes.
`resolvedAlertMessage` gives the resolution's summary with the alert named
("Memory alert moved to pve1 (Host Agent). This is not a recovery: check the
agent for the current reading.") in place of the ordinary recovery sentence for
every templated webhook `.Message`. Grouped lists append the
short outcome ("moved to pve1 (Host Agent)") to the moved entry. ntfy titles a
single moved alert `MOVED: <resource>`. Email and Apprise title it `Pulse alert
moved: <resource>` and add the summary after the breach message. For every
other reason `resolvedAlertVerb` makes those titles say closed. Recovery
visuals follow the same rule: when any close in a resolved delivery was not a
recovery, `WebhookPayloadData.NotRecovered` is set and the built-in templates
drop them (Discord's green embed becomes the neutral blue, both Teams cards
lose recovery green, Mattermost's check emoji becomes `:arrow_right:`), and
ntfy swaps its green check tag for `arrow_right`, for a single alert or a batch.
Built-in titles still say Resolved, which is accurate for the closed alert;
custom templates can read `.NotRecovered`, and one that hard-codes recovery
text keeps it. The resolution rides the Alert JSON, so it survives the delivery
queue round trip and appears in the default JSON payload's `alerts` array.
Issue #1682 is the precedent: a recipient called "is now healthy" a false
factual claim when an alert closed without recovering.
The resolve transition such a close links to has cause `ownership_transferred`
in `internal/operationaltrust/contracts.go`, not `recovery_evidence`. A
notification link records the transition ID and lifecycle state, never the
cause, so delivery, receipts and recovery admission treat it exactly like a
recovery's resolve transition. `TestOwnershipTransferOnlyClosesWithEvidence`
pins that the cause may only enter `resolved` and only with evidence.

Verification: `resolved_handover_test.go` drives the firing, its receipt and
the queued close through the normal entry points for ntfy, and renders Discord,
both Teams cards, Mattermost, PagerDuty, a grouped Slack list, a grouped ntfy
batch and email/Apprise content, plus the ordinary recovery wording and visuals.

### A recovery names the alert that cleared

A guest can have several alerts open, so clearing one says nothing about the
others. An ordinary recovery therefore reads "Memory alert for pihole on pve has
cleared" (`resolvedAlertMessage`) and never says that the resource is healthy.
Grouped recoveries name each closed alert the same way ("Memory alert for pihole
on pve", `resolvedAlertListEntry`). This covers ntfy and the `.Message` of every
webhook template, custom ones included. Slack's top-level text, the only part a
push notification shows, carries that sentence too. Email and Apprise give each
closed alert's type and original message in the body. A machine back under the
package-update limit keeps its own message. A grouped recovery is titled
"Resolved: 6 alerts" in every built-in chat and push template and leaves out the
resource, node, type and duration, which described only the first alert. Single titles, subjects, colours, receipts,
grouping and the default JSON payload are unchanged. Proof:
`internal/notifications/recovery_names_alert_test.go`.

### Default email subjects retain bounded resource and host identity

Single firing subjects retain severity/type and name the resource and its host.
Digest subjects retain every severity count and include up to three distinct
resource/host labels, sorted and deduplicated before shortening, with `+N more`
for omitted labels (not omitted alerts). A host display name retains its raw
host alongside it when they differ; absent node identity is `unknown host`,
never an inferred connection/instance. An empty resource name falls back to its
resource ID, then `Unknown resource`. Each supplied label/type is bounded to
48 UTF-8 bytes, with visible truncation; controls/whitespace become spaces.
Bodies keep full identities. A subject alone cannot uniquely identify
the resource or establish its current host.

In a built-in human-readable body, show a separate node only for a
different host. Ordinary webhook recovery text already includes the
resource and its host. A handover or package message supplies its own
text and still needs the identity fields. Keep service titles and group
headings, raw node fields, custom templates and structured payloads
intact. The Pushover message budget counts the same fields the template
renders. HTML messages wrap long identifiers. The group reserves space
for readings, levels and times, even next to an unbroken name. On narrow
screens the resource spans a full row above them. Link recovery names
to the same history entries as the plain text. Keep a configured footer
in both parts of the message. The awkward and grouped receiver checks
render the delivered HTML for both a firing and its recovery. See `TestNotificationBodyNamesTheMachineOnce`,
`TestNotificationBodyKeepsSeparateHostAndTemplateData` and
`TestPushoverDetailLengthMatchesRenderedIdentity`.
If the whole message is the standard reading, show the metric and
value once and keep the threshold. A custom explanation still gets its
separate fields. See `TestNotificationBodyShowsTheStandardReadingOnce`.

Email-only recovery subjects carry the same bounded identity while preserving
single resolved/moved and batch resolved wording. Occurrence threading,
recovery receipt admission, routing, queue policy and other destination titles
are unchanged. Both ordinary and attachment MIME construction encode Unicode
subjects with RFC 2047 and fold at spaces/encoded-word boundaries; they still
sanitize header line breaks. `email_subject_identity_test.go` checks the
three-host collision, display/raw/missing identities, severity, deterministic
bounds/overflow, full bodies, MIME decode/injection safety and normal
single/grouped/recovery construction through an in-memory transport. This is
source acceptance, not SMTP/Gmail delivery or an installed reporter retest.
Literal ASCII encoded-word syntax in supplied names is itself MIME-encoded,
so decoding the subject once preserves the name rather than interpreting it as
another identity. The literal-encoded-word control covers both MIME builders.

### Notifications link to the alert they report

With a public URL configured, a notification links to the alert itself rather
than to Pulse's front page: `alertHistoryURL` builds
`/alerts/history?alert=<id>`, the address the frontend opens one alert at
(`buildAlertHistoryAlertPath`); a Patrol finding, which reaches notifications
as a synthetic alert History never stores, links to the Patrol page
(`alertLinkURL`), as does a batch made only of findings; and `alertsPageURL`
links any other grouped
notification to the Alerts overview while its alerts fire and to Alert
History once they resolve. Single emails end with "View this alert in
Pulse"; grouped emails link each alert's name and point their footer at the
overview. Apprise and resolved text add a "View in Pulse" line per alert next
to the existing Dashboard line. Webhook templates get `{{.AlertURL}}` (the
alert link, the grouped page link, or the existing `{{.Instance}}` fallback
without a public URL); the built-in Telegram, Slack, Teams, PagerDuty, Teams
Adaptive Card, Gotify, ntfy and Mattermost templates link it and say "View in
Pulse" where they said "View in Proxmox", and the default JSON payloads add
`alertUrl`. `{{.Instance}}` keeps its meaning, so custom templates are
unchanged. The link carries only the alert id already present in every
payload (`alert_links_test.go`).

### SMTP editor settings follow the public configuration

The existing Email notification form offers only settings accepted by its
save/read path. Reply-to, max retries and retry delay were UI-only values:
`buildEmailConfigPayload` and `NotificationsAPI.updateEmailConfig` omitted them,
and the notification manager supplies its own retry policy. They are no longer
editable or fabricated by the form defaults. `UIEmailConfig` extends the public
`EmailConfig` rather than declaring unsupported settings separately.

`EmailProviderSelect.supported-settings.test.tsx` checks their absence both
before and after expanding the form, default/payload parity, and supported
SMTP, rate-limit and routing preservation through edits and reloads with email
on or off. Backend configuration, transport, retry policy, TLS, queue recovery
and notification delivery are unchanged. Browser controls are synthetic, not
native SMTP acceptance or a containing release.

### Buffered warnings survive graceful process boundaries

`TestGroupedWarningGracefulProcessRestartAndReload` drives ordinary CheckHost
warning callbacks through real alert/notification managers, persists active
warning dispatch markers and performs actual SIGTERM/normal-exit process
restarts plus same-process manager reload. Zero-repeat and positive-cooldown
cases collect the initial CheckHost snapshots and persist/drain their producer
before public notifier admission, so producer fsync cannot consume the short
grouping window during setup. Later restored callbacks still dispatch directly.
This deliberately scopes accepted notifier work, not the separate shared
producer-admission/drain gap. The restart
cases retain accepted pending batches; two loopback destinations receive the
two-warning group no earlier than its original window. Another real process
restart precedes occurrence/destination receipt-gated recoveries. No queue
clock edit or fabricated successful firing receipt is used.
`TestMonitorReloadKeepsBufferedWarning` separately covers the production
monitor constructor/stop/reconstruction with saved notification policy and
destinations: pending work remains delayed with no attempt or audit. These are
source/native process proofs, not installed-service, external provider, stable
release or reporter recovery. A crash before graceful checkpointing can still
lose volatile firing buffers; this repair makes no crash-durability promise.


### Accepted receipts and already-admitted recoveries survive graceful restart

Receipt-projection failures identify the destination with the canonical delivery-log
ID. Internal receiver fingerprints and receipt keys stay out of diagnostics and raw
support logs. These digests identify receiver content and generations; they never
store or verify a login password. Pending transport configuration retains its
existing private queue-storage boundary until settlement, including acknowledged
work pinned beyond ordinary retention.

Successful firing receipts own cooldown for the exact alert ID, occurrence
start, destination identity and durable destination generation. Their persisted highest known severity and
nondecreasing completion time are read from SQLite for each durable callback. One receiver's
success cannot suppress another receiver. Scheduled escalations keep their own
cadence. A legacy receipt has unknown severity and permits the first known
severity, rather than fabricating a critical history. No destination establishes
no successful delivery marker. A successful provider audit supplies accepted
delivery authority while its receipt projection remains pending. Generation-binding
failures defer the provider attempt until the binding can be persisted. Queue cache-miss
reads remain inside the existing notification admission lease through shutdown.
Unreadable cooldown evidence retains the existing availability-first firing policy:
it does not establish prior success, and duplicate firing delivery is possible
during a storage read outage. This differs from a known accepted provider outcome,
whose remaining local settlement never requests another provider send.

Receipt retention follows the delivery obligation. Current destinations retain
alerts-owned active occurrences without an age limit. One receipt per occurrence
and current destination bounds duplicate/configuration growth, but it does not
bound the lifetime number of independent producer occurrences. Patrol and other
producers without lifecycle authority accumulate receipts indefinitely until
explicit resolution or destination retirement. Patrol currently has no resolution
path, so only retirement ends retention for those findings. This regresses main's 30-day expiry
for that class. Hourly cleanup performs one owner lookup per retained occurrence,
including a linear active scan and possible history walk, and loads all receipt
rows into memory. Its time and memory costs are unbounded. Producer identity/tags and owner-aware expiry are explicitly tracked
in `notification-callback-shutdown-admission`; this is not bounded retention for
those producers. An
explicit resolution is retained with the receipt and supplies a 30-day settlement
window when healthy alerts authority confirms no retained occurrence and no later
activation. An alerts-owned positive resolution also supplies that window and is retained in
the receipt before history can compact. An
active occurrence or later refire overrides an older local disposition. Missing, unreadable,
degraded or shutting-down current-state authority never establishes inactivity.
A retained explicit resolution older than 30 days plus authoritative current absence
can settle an obligation even when history health remains unavailable. Without
current-state authority these exceptional obligations remain held until repair or
explicit destination retirement; no age-only deletion is inferred.
Uncertain obligations remain held until positive resolution or explicit destination
retirement. They are exceptional retained obligations, not an age-based assertion
that a recovery is no longer owed. Firing admission invalidates stale cleanup
snapshots. Only positive lifecycle reactivation cancels delayed recovery; a
delayed firing callback for a resolved occurrence is discarded, and unavailable
authority leaves the recovery intact. The positive resolution remains until a
newer successful firing replaces it; admission alone is not provider acceptance.
Resolution disposition and new queue snapshots preserve nanosecond precision.
Legacy whole-second snapshots cannot establish a later activation within that
same second; positive live active authority remains decisive.

Removing, disabling or changing a destination's recipient/endpoint identity
explicitly retires that old destination's recovery obligations. Global pause
does not. Recipient fingerprints include receiver-routing headers, custom fields,
payload routing and account/relay identity as well as the endpoint; operational
timeout, severity and TLS controls do not independently create a new recipient.
Mention formatting, SMTP password and webhook signing-secret rotation preserve correlation to their
independently identified receiver. Generic HTTP authentication/routing fields and
Apprise account keys can select a different tenant, so changing them explicitly
retires the recipient generation. The registry retains only current identities and UUID generations,
without a permanent catalogue of every retired configuration.
Testing a saved webhook applies template headers to the request alone.
Even an empty header map belongs to its snapshot. A test must leave the
active recipient and its recovery receipt intact. The regression test
`TestSavedWebhookTestPreservesRecoveryReceipt` also checks that a real
routing header change still separates recipients.
Webhook keys include receiver fingerprints as well as logical ID and endpoint,
so accounts sharing one relay endpoint remain independent. Legacy ID/endpoint
keys migrate transactionally to a uniquely identified current receiver. If several
current receivers could own an old key with no recorded fingerprint, the old
obligation remains explicitly uncertain. Removing one receiver later cannot turn
that ambiguous evidence into authority for the survivor. Positive lifecycle
settlement or removal of that legacy endpoint bounds the retained obligation.
When no retained snapshot identifies the old receiver, historical routing changes
before upgrade cannot be reconstructed from absent configuration. A contradictory
retained receiver snapshot holds only that legacy endpoint. An entirely unreadable
legacy snapshot cannot be attributed and conservatively holds all legacy endpoints.
Held receipts cannot authorise a current receiver's recovery: still-active warnings
that do not fire again may receive no recovery. Current receiver normalisation
prevents blank headers and supported aliases from creating false contradictions.
This pre-admission replay limitation is part of the callback follow-up below.
Complete bootstrap reconciliation runs only after the canonical monitor attests
that every saved destination loaded successfully, before queue activation, and
retires identities changed while stopped. A failed saved-destination read holds the queue and refuses notification
configuration reads, writes and tests before persistence. Monitoring and alert
detection continue for both configuration read and delivery storage write faults.
The existing validated full configuration backup import remains available: it
positively replaces the saved inventory and returns a fixed saved-but-restart-required
response if live reload has not reconstructed the notification owner. It applies
normal independent settings and leaves notification publication held until that
reconstruction. A full live monitor reload can apply the restored inventory directly. The
hold clears only when a repaired owner restarts, so an empty partial inventory
cannot overwrite saved destinations. New notification callbacks are not queued during that hold;
previously admitted jobs remain durable. Hold-period firings (including warnings)
and resolved receipts without a recovery row share the explicit callback re-admission
follow-up. Storage preparation or reconciliation failure also holds delivery rather
than refusing monitor construction. No volatile queue fallback activates in canonical
deferred bootstrap when persistent queue construction fails. The legacy low-level unqualified start
cannot infer removals and is unsuitable for restoring saved inventories. The
shipped monitor and tenant bootstrap use explicit complete-inventory attestation. An exact
later configuration revert requires a new successful firing and cannot resurrect
the retired receipt. Already admitted recoveries retain their receipt through
pending, sending and retryable failed/dead-letter states. Their existing terminal
retention or operator disposition bounds that hold. Retired unpinned receipts
compact on the next cleanup pass. Live same-ID endpoint edits preserve already-admitted
configuration snapshots; retirement does not retarget those jobs or revoke an
in-flight provider request. Such late completions do not authorise new recoveries
for the retired endpoint, including a revert before that request completes.
Already admitted firing snapshots still reach their original receiver under the
existing enabled-ID policy. Explicit recipient retirement means those old
generations no longer admit a new recovery; it never retargets an old snapshot or
rebinds it to a newer generation. Positive same-start refire ends the previous cooldown
and cancels that exact occurrence's delayed recovery before dispatch.
Retirement and destination-registry removal commit together. A failed retirement
refuses live publication, leaving the previous configuration visible. HTTP setters
also restore the previously saved configuration and return failure for a retry.
Configuration import preserves unchanged webhook generations, retires changed or
removed receivers atomically, rejects duplicate IDs and reloads saved Apprise state.
Create and import reject duplicate nonempty logical IDs before saving. Existing
readable legacy inventories, including ID-less or duplicate-ID receivers, still
restore. Fingerprinted receiver keys keep distinct accounts independent, and
bootstrap maps only legacy evidence whose receiver can be identified.

Cleanup asks the lifecycle owner outside queue locks, then compares receipt
completion, generation and disposition revisions before deleting. Lifecycle lookups
are shared per occurrence and pending recovery pins are collected once per pass.
Unreadable pending data conservatively pins its identifiable destination or provider.
Actual provider acceptance is persisted in the existing successful audit before
receipt projection. Once that acknowledgement is durable, retries perform local
settlement only, including after restart, without another provider request or
provider attempt. Pending acknowledged rows retain their audit beyond ordinary
audit retention and supply cooldown and recovery authority until projection can
finish. Scalar occurrence facts commit in the same transaction as the successful audit.
Their indexed exact identity, severity, completion and resolution/recovery
disposition supply authority independently of mutable retained queue JSON.
Durable audit order prevents late projection from resurrecting consumed recovery
or consuming a newer firing in the same generation. Corrupt acknowledged queue
configuration or alert payload can still settle from those accepted facts without
another provider call. Unreadable legacy acknowledged payloads whose facts cannot
be reconstructed remain explicitly incomplete and require storage restoration.
Final-status failures retry locally. In-process recovery of abandoned accepted
sending rows excludes attempts still owned by live workers.
A crash before acknowledgement persists can repeat an external send; if audit
storage itself fails, ordinary bounded provider retries remain in force. This is
durable cooldown and recovery correlation, not exactly-once provider delivery.
Generation and receipt bookkeeping failures retain pending work on a 30-second
cadence without consuming provider attempts or fabricating provider outcome audits.
Unsettled storage reports unavailable delivery health. Known retained terminal
failures remain individually retryable/dismissible alongside that unavailable
status. Their confirmation counts exclude local settlement work. Future completion
timestamps are clamped on write and invalid future evidence is repaired at startup,
so corrected clocks do not re-arm cooldown on every restart.

The migrated four-column receipt primary key is a forward schema transition.
An older binary's receipt upsert is incompatible with it and its reads do not
understand retirement. Downgrade requires restoring the previous database backup;
ordinary source rollback does not establish notification database compatibility.

`delivery_continuity_test.go` covers real HTTP, separate native processes,
severity escalation, new occurrences, destination scope, legacy schema migration,
monotonic concurrent completions and cache-miss shutdown. The connected
`delivery_retention_continuity_test.go` covers the aged receipt reproduction,
explicit/unknown lifecycle authority, pending recovery pins and destination
rotation/revert across reopen, same-URL account changes, malformed pending data,
storage-failure rollback and the acknowledged-send/receipt-commit crash boundary.
The monitoring constructor tests exercise complete and corrupt saved configuration;
HTTP configuration controls exercise durable rollback after publication failure.
Source verification does not qualify installed
providers, physical power loss, a release or population reliability.

When a retained resolution exists, complete current active-state absence can
reject a stale firing even when history is unhealthy. Fresh firings without that
disposition remain admissible, including Patrol findings owned outside alerts.Manager. It never supplies resolution or an expiry timestamp by itself. An aged explicit
receipt resolution plus complete current absence permits settlement despite a
permanent history gap; pending recovery pins and completion revision checks still apply. Already
admitted firings waiting for genuinely unavailable current-state authority report
`occurrence_lifecycle_unavailable`, separately from storage settlement. New firing
callbacks are not queued while a known resolved occurrence lacks reactivation
authority. Resolution cancellation is guarded by a durable monotonic disposition
sequence checked again under the queue lock, including across backward clock steps.
Only a newer resolution order invalidates reactivation; compacting old facts cannot
drop a valid firing. Queued recovery matching uses exact occurrence identity rather
than comparing separately sourced wall clocks.
Retained legacy queue snapshots that contradict today's sole receiver prevent
shared receipt evidence from becoming that receiver's cooldown or recovery proof.
Exact already-admitted legacy recovery copies remain retired and pinned at their
immutable receiver until local completion consumes them.

Independent notification producers do not acquire alerts-manager lifecycle ownership
merely by using SendAlert. Their successful receipts remain unknown
obligations until positive resolution or explicit destination retirement if no
matching lifecycle authority exists. Shared producer lifecycle/admission ownership
belongs to the callback follow-up; absence from another producer's inventory is
not evidence that the notification should be dropped or its receipt expired.

Fresh firing admission without a retained resolution deliberately preserves work
from independent producers. It also permits replay of an alerts-owned stale firing
whose resolution never reached notifier admission, including checkpointed work at
shutdown. Producer tags/owner identity are required to restore owner-specific stale
rejection without dropping findings. This trade remains in the callback follow-up.
Owner callbacks must invoke the notifier outside their owner's locks whenever its
lifecycle provider can query that owner. The monitor's asynchronous firing adapter
and escalation wrapper satisfy this convention; a synchronous subscriber must not
call the notifier while holding the alerts lock.

`receipt_continuity_test.go` covers migration, severity/completion monotonicity,
legacy uncertainty, cache eviction, destination separation, expiry, exact revert,
all three transport retirement paths, pending/retryable/unreadable work and shutdown
admission. `receipt_retention_continuity_test.go` promotes the independent real-HTTP
one-day/31-day retention experiment; `notification_restart_continuity_test.go` in
monitoring promotes its graceful reopen and two-native-process receiver controls,
including owed recovery and a new occurrence. The old negative experiments remain
unaltered evidence. These are synthetic queue/receiver controls, not original-estate,
crash, signal-driven shutdown, installed-service or external-provider recovery.
A late completion for a removed endpoint keeps its own receipt without publishing
a cooldown for the replacement. A durable read of an older occurrence cannot
evict the newer occurrence's cache entry. Explicit configuration changes invalidate
the cache's destination scope; they do not permit recovery for a different endpoint.
Configuration retirement is serialized separately from the manager's policy lock.
Live policy and its shutdown lease are published first, then storage is updated
without that lock; a blocked accepted enqueue cannot hide a channel-disable or
destination change from its observers. Existing email-disable drain controls and
`TestReceiptRetirementPublishesPolicyBeforeWaitingForQueue` pin this ordering and
require the retirement write to survive shutdown. No read/retention gate is waived.

### Destinations belong to the organization's managers (6 November 2026)

An organization's owners and admins read and write its email, Apprise and webhook
destinations, through that organization's manager and persistence. Nothing falls
back to the default organization. Apprise CLI stays with instance administrators:
a CLI target is a bare command-line argument, runs as this server and skips the
outbound checks every other destination passes, so an organization manager reaches
Apprise through an API server. Targets already saved as CLI targets may be saved
again unchanged; targets saved under API mode may not be carried across.
`NormalizeAppriseConfig` drops any target starting with a dash for everyone, since
it would reach the CLI as an option such as `--attach`.
`internal/notifications/apprise_argument_test.go` and
`internal/api/notifications_org_authority_test.go` pin these.

### SMTP server for organization managers (13 November 2026)

An organization manager without instance authority cannot save or test an email
destination whose SMTP server is this server's loopback, link-local or cloud
metadata address (or, on Pulse Cloud, a private address). The check is
`securityutil.CheckTenantOutboundDestination` in
`internal/api/alerting/notifications.go`. Webhook and Apprise API targets keep
their existing outbound validation.

A blank SMTP server names no destination for that check, so unset and disabled
settings still save, and delivery refuses it instead: `net.Dial` reads an
address without a host as this machine.
`EnhancedEmailManager.smtpServerAddress` in
`internal/notifications/email_enhanced.go` returns a configuration failure
before any dial, for tests with supplied settings, tests of saved settings and
alert delivery alike. `TestEmailBlankServerIsNeverDialed` and
`TestTenantAdministratorCannotReachLoopbackThroughBlankSMTPServer` pin this.

### Alert-delivery rehearsal (16 November 2026)

`StartDeliveryRehearsal` admits an identified, labelled notification producer
through `SendAlert`, the shared routing/grouping planner, persistent queue,
current destination policy, provider transport, retries and delivery receipts.
It never creates an infrastructure incident or evaluates a resource threshold.
Each rehearsal is partitioned from ordinary alert messages while retaining the
ordinary grouping deadline. There is no direct-send fallback if durable queue
admission fails. Finishing calls ordinary occurrence cancellation and
`SendResolvedAlert`. Recovery requires the same successful firing receipt as any
other producer and respects saved recovery and delivery policy.

The queue owns durable rehearsal admission and indexed run/job associations.
Reports combine explicit admission/routing exclusions with retained queue rows
and attempt audit evidence. Pending, deferred, failed, suppressed and unavailable
remain distinct. Passed means provider acceptance, not observed inbox receipt.
Finishing does not erase a terminal provider failure. Unreadable evidence fails
closed; a failed evidence write fences that rehearsal until restart. An
interrupted admission without retained queue evidence is unavailable, never
assumed delivered or silently resent. Same-ID creation and recovery requests are
idempotent. History is bounded to seven days and 100 runs, with one unfinished
run per organization. Expiration uses ordinary occurrence cancellation before
removing its evidence and does not fabricate a recovery.

`internal/notifications/rehearsal_test.go` exercises real local HTTP firing and
recovery, ordinary retries, rejection diagnostics, restart, same-ID idempotency,
routing/schedule holds, early finish, separate grouped messages, expiry and
queue/evidence failure. These controls do not qualify external providers,
physical crash recovery, resource evaluation, escalation, mobile push or the
independent external watchdog.

Rehearsal notification links open the exact result at
`/alerts/notifications?rehearsal=<id>`, including an older retained run outside
the recent list. They never point at a nonexistent infrastructure incident.

Rehearsal outcomes separate the human explanation from redacted transport
diagnostics. The outcome card demotes raw queue/provider details into a keyboard
operable disclosure. Rehearsal failures remain ordinary delivery-health evidence.

Reports also reconstruct destination identity from retained queue jobs when a
shutdown checkpoint commits work before a failed report write. A missing report
projection cannot omit that destination or its actual queue outcome after reopen.
The checkpoint evidence-failure regression covers this interrupted boundary.

### Progressive queue retry and rate-limit backoff (20 November 2026)

Ordinary alert dispatch and firing groups saved at shutdown inherit the
queue's retry limit at admission. The saved row carries that limit across a
restart. `TestOriginalAlertDeliveredAfterTwoMinuteOutage` sends one alert and
checks that the same queue row delivers its original occurrence after the
destination recovers, including when the firing group was buffered at shutdown.

`NotificationQueue` keeps `defaultQueueMaxAttempts = 8` with fast initial
retries (`1s`, `2s`, `4s` for attempts 0–2) so transient blips and delivery
rehearsals recover within seconds, then stretches later retries across roughly
33 minutes (`30s`, `2m`, `5m`, `10m`, capped at `15m` for attempt 7+) so brief
ISP, DNS, SMTP, or webhook outages recover without dead-lettering alerts.
`calculateBackoffForRetry` passes the classified `NotificationFailureClass` into
`calculateBackoffForClass`, enforcing a 60-second minimum floor from attempt 3
onward for `NotificationFailureRateLimited` responses so persistent HTTP 429s
cool down cleanly. On HTTP 429 and 503 responses, `readWebhookResponse` also
parses bounded `Retry-After` (seconds or HTTP-date) and `X-RateLimit-Reset-After`
(for HTTP 429) headers. For Telegram HTTP 429 only, it also checks complete
JSON replies up to 4 KiB for a positive integer `parameters.retry_after` in
seconds. The longer hint wins, capped at 15 minutes. No response text is
retained or logged. The delay travels on `NotificationFailureError`, and
`NotificationQueue.processNotification` uses `RetryAfterFromError(err)` and
`calculateBackoffForRetry` to compute one deadline. For HTTP 429 the destination
wait and the individual retry in `scheduleRetryAt` use that same deadline.
Queue deadlines have one-second precision. `queueDeadline` rounds a fractional
retry deadline up to the next whole second, just as it does for a firing group
saved at shutdown. Another alert waking the worker must never shorten the
receiver's requested wait. A whole-second deadline stays unchanged.

`TestCalculateBackoff`, `TestCalculateBackoffForClass_RateLimitedFloor`,
`TestCalculateBackoffForRetryHonorsServerHintAndBounds`,
`TestQueueDeadlineNeverShortensADelay`,
`TestNotificationQueueHonorsRetryAfterHintOnRateLimitedFailure`,
`TestReadWebhookResponsePropagatesRetryAfterAndDiscordResetHeader`, and
the full `internal/notifications` suite (including rehearsal, acknowledgement
budget, and burst rate-limit tests) verify the schedule, class floor, and header
propagation. `TestTelegramRetryAfterQueue` checks the stored deadline after a
local Bot API rejection. `TestTelegramRetryAfterScope` covers competing hints,
the cap, invalid replies and other receivers.

### Authoritative classification of deterministic configuration and stdlib transport failures (21 November 2026)

Deterministic local configuration and policy rejections — including webhook URL
validation (`validateWebhookURLWithContext`), dial-time SSRF private/unspecified
IP blocks and redirect-limit exhaustion (`createSecureWebhookClientWithURLDiagnostics`),
URL template rendering (`renderWebhookURL`), Telegram `chat_id` validation
(`extractTelegramChatID`), built-in Telegram tag/budget failures, request
construction/normalization failures, disabled resolved webhooks, Apprise HTTP
URL/payload setup errors, and local CLI lookup/permission errors (`exec.ErrNotFound`,
`syscall.EACCES`) — now declare `NotificationFailureConfiguration` authoritatively
via `FailfWithClass` / `ClassifyNotificationFailureError` rather than falling into
`NotificationFailureUnknown`. Both `isRetryableWebhookError` and `NotificationQueue`
dead-letter them on the first attempt instead of wasting transport and queue retry
budgets, while DNS resolution failures remain `NotificationFailureConnectivity`
(retryable) and unconfirmed SMTP DATA acceptance remains `NotificationFailureUnknown`.
Standard library HTTP/TLS/HTTP2 transport prose (`http: server gave HTTP response
to HTTPS client`, `http: server closed idle connection`, `http2: client connection
lost`, `http2: server sent GOAWAY`, `use of closed network connection`, `malformed
HTTP response`, and `unsupported protocol scheme`) also maps cleanly in
`ClassifyNotificationFailure`.

`TestDeterministicWebhookAndLocalConfigurationErrorsClassifyAsConfiguration` and
`TestClassifyNotificationFailure_StdlibHTTPAndTransportErrors` in
`internal/notifications/failure_class_test.go`, alongside the full
`internal/notifications` suite, verify these classifications and immediate
non-retryable stop behavior.

### Apprise destination status in notification health (21 November 2026)

`GET /api/notifications/health` (`internal/api/alerting/notifications.go`) now
reports `apprise` alongside `email` and `webhooks` (`{"enabled", "configured"}`
when saved configuration is readable, or `{"status": "unavailable"}` when
configuration is held unavailable), and `NotificationsAPI.getHealth()`
normalizes an optional `destinations` summary (`{ available, enabledCount }`)
only when all three channel statuses are present so unreadable inventory never
masquerades as an empty setup.

`internal/api/alerting/notifications_health_test.go`,
`internal/api/alerting/notifications_test.go`, and
`frontend-modern/src/api/__tests__/notifications.test.ts` verify this boundary.

### Damaged notification queue

`NewNotificationQueue` checks the file structure at startup. Only positive
damage (`SQLITE_CORRUPT`, `SQLITE_NOTADB` or a structural `quick_check` finding)
renames the database and its journals to `.damaged-<UTC time>` and starts an
empty queue, because a held queue would stop every alert for good. A full disk,
a lock, missing access or any other failure still holds the saved queue as
before. The set-aside file keeps owner-only access and is never read or removed
by Pulse. `internal/notifications/queue_damaged_test.go` covers both sides.

### Automatic destination-recovery DLQ replay (21 November 2026)

When a fresh ordinary queued delivery succeeds and reaches `sent`,
`NotificationQueue.processNotification` uses that delivery as evidence of
destination recovery. A worker settling an already-recorded provider
acknowledgement (including after restart) does not trigger recovery or record
another successful attempt. A send whose acknowledgement is durable but whose
local completion is pending does not trigger a batch on later settlement.

The queue re-queues up to 25 eligible `failed`/`dlq` rows completed in the
last 24 hours for the exact same channel family (firing and `_resolved`) and
snapshotted destination configuration. Rows with a successful audit are never
re-queued. Deterministic failures (`authentication`, `configuration`,
`rejected`) do not consume batch slots, including when classified from a
legacy error without a stored class. The five-minute per-destination cooldown
and audit attempt ceiling are unchanged; a replay has one delivery attempt.

A receiver that returns hears about each alert once. A delivered firing removes
the same occurrence from every firing for that exact destination that was tried
before and failed, and a batch replays only its newest message per occurrence.
Removed alerts leave a mixed group in place, and an emptied row is cancelled with
"A newer message about this alert was sent". A failed message that is newer and
at a higher level is still sent. Untried rows, recoveries and rows that cannot
be replayed never lose or replace a message this way.
`internal/notifications/queue_repeats_test.go` covers these rules.

The queue's own delivery warning is a snapshot of a past delivery problem.
A fresh delivery to the same saved destination retires a stopped copy of
that warning, even if the receiver refused it. Otherwise the warning alone
can keep the incident open and hide the next outage. This runs before the
replay limits. No refused message is automatically retried.

A warning on its own becomes cancelled with the failed attempts still in
history. In a group, the other members and their links remain. The rule
applies only to the firing. It leaves recoveries, current retries, other
alerts and other destinations alone. The standing alert in Pulse continues
to reflect outstanding failures. See
`TestReceiverRecoveryRetiresOnlyItsFailedDeliveryWarning` and
`TestDeliveryWarningRetiresOutsideReplayLimits`.

Current occurrence, pause and destination checks still apply before sending.
Direct test sends and queued rehearsal deliveries do not release a recovery
batch; ordinary recovery does not re-queue labelled rehearsal jobs. Manual
`RetryTerminalFailures` retains its separate policy.

`internal/notifications/dlq_recovery_replay_test.go` covers the retry window,
exact snapshots, non-retryable rows ahead of eligible rows, cooldown and the
one-replay limit. `internal/notifications/dlq_recovery_processor_test.go`
exercises recipient acceptance, local settlement after restart and labelled
rehearsal isolation through the real processor. Retained history still
describes provider acceptance, not inbox receipt.


### Structured email subject prefix, brand name, and footer note

`EmailConfig` (`internal/notifications/notification_config.go`) carries three
optional structured plain-text fields — `SubjectPrefix` (max 64 runes),
`BrandName` (max 80 runes), and `FooterNote` (max 240 runes) — normalized by
`NormalizeEmailBranding` inside `normalizeEmailConfig` to strip control
characters and line breaks, collapse whitespace, and enforce length bounds
before persistence or rendering. All email send paths in
`internal/notifications/email_delivery.go` (`sendAlertEmail` and
`sendTestEmail`) apply these
overrides inside the compiled-in template (`EmailTemplateWithBranding`,
`resolvedEmailSubjectWithBranding`) with HTML escaping; raw HTML and custom
template files remain intentionally unsupported.
When omitted or empty, rendered subjects and bodies remain byte-compatible with
existing defaults (`[Pulse Alert]`, `Pulse Monitoring`, no extra footer note).
`UpdateEmailConfig` preserves omitted branding fields via `presenceCheck` and
clears them when explicit empty strings are submitted. Email branding edits do
not alter `notificationDeliveryConfigurationFingerprint`, preserving destination
continuity across edits.

`internal/notifications/email_branding_test.go` and
`internal/api/alerting/email_branding_test.go` verify default compatibility,
custom single/grouped/resolved rendering, CRLF and HTML-escaping sanitization,
rune bounds, destination continuity stability, and API presence/clear semantics.

### Saved destination credentials stay with their destination

A blank SMTP password, a blank Apprise API key and a masked webhook header or
custom-field value mean "keep the saved value" on both update and Test. The
saved value is kept only for the destination it was entered for: the same SMTP
host and port without losing TLS/STARTTLS, the same Apprise server origin
without turning off its certificate check, or the same webhook URL or HTTP
origin (scheme, host and port, with templated origins matching only themselves).
Any other request fails with HTTP 400 before a save, live mutation or send and
asks for the value again, so a caller who cannot read a credential cannot have
it delivered to a server of their choice. An email config that names no server
restores no password, because the mailer dials a blank host as this machine.
An Apprise config that names no server keeps the key, which is sent nowhere
without a server URL. The policy lives in
`internal/notifications/saved_credential_destination.go`.
`TestSavedSMTPPasswordStaysWithItsServer`,
`TestSavedAppriseAPIKeyStaysWithItsServer` and
`TestSavedWebhookValuesStayWithTheirAddress` in
`internal/api/alerting/saved_credential_destination_test.go` pin update and
Test for each destination.

### External watchdog ping URLs never target metadata services or Pulse itself

`ValidateDeadManPingURL` in `internal/notifications/deadman_config.go` refuses
cloud metadata hostnames (`metadata.google.internal`, `metadata.goog`) and
literal cloud metadata, credential and platform service addresses (for example
169.254.169.254, 168.63.129.16, 100.100.100.200, 192.0.0.192, fd00:ec2::254)
with a message that never echoes the URL. `IsDeadManSameHostIP` also judges the
IPv4 destination embedded in NAT64, 6to4, Teredo and ISATAP addresses, and
`IsDeadManForbiddenIP` combines both checks for delivery-time use. Private LAN
watchdogs on another host stay valid. `TestValidateDeadManPingURL` and
`TestIsDeadManForbiddenIP` in `internal/notifications/deadman_config_test.go`
pin the refusals and the private-network control.

### Pushover webhook setup instructions match Messages API defaults (19 December 2026)

`GetWebhookTemplates` in `internal/notifications/webhook_templates.go` describes
Pushover's optional `device` custom field as defaulting to all devices (removing
the stale `(optional, overrides ResourceName)` text after `#7072` stopped
falling back to `ResourceName`), and documents optional `retry` (default 60s,
min 30s) and `expire` (default 3600s, max 10800s) custom fields for emergency
`priority: 2`. `TestGetWebhookTemplates_PushoverSettings` in
`internal/notifications/templates_test.go` pins the instruction text and
conditional template fields; `scripts/tests/test_webhook_verification_docs.py`
pins the same instruction text in the template source.

### Email configuration API reports saved-password presence without returning secrets (20 December 2026)

`GetEmailConfig` in `internal/api/alerting/notifications.go` returns
`emailConfigResponse` via `redactEmailConfig`, adding boolean `hasPassword`
while continuing to blank `password`, matching `appriseConfigResponse`
(`hasApiKey`). `frontend-modern/src/api/notifications.ts` reads `hasPassword`
from `GET /api/notifications/email` and never sends it on
`PUT /api/notifications/email`. Stored SMTP passwords never leave the server;
saved-credential retention rules in `allowPreservingSavedSMTPDestination` and
`EmailConfigKeepsSMTPServer` are unchanged. Verified by
`TestNotificationHandlers/GetEmailConfig`,
`TestNotificationHandlers/GetEmailConfig_WithoutSavedPassword`,
`TestSavedSMTPPasswordStaysWithItsServer`, and `notifications.test.ts`.

### Built-in webhook templates render alert-type units (20 December 2026)

Every built-in webhook template in `internal/notifications/webhook_templates.go`
renders value and threshold through `{{.ValueFormatted}}` and
`{{.ThresholdFormatted}}`. No template derives a unit from `.Type`.
`prepareWebhookDataAtPublicURL` fills both fields from the rounded payload
`Value` and `Threshold` via `alertReading`, which email and Apprise use too.
Units come from `metricUnit`:

- `%` for `cpu`, `memory`, `disk`, `usage`, `disk-wearout`,
  `docker-container-memory-limit` and `docker-service-health`
- ` MB/s` for `diskRead`, `diskWrite`, `networkIn` and `networkOut`
- `°C` for `temperature`, `diskTemperature` and `disk_temperature`
- ` days` for `backup-age` and ` minutes` for `message-age`. `snapshot-age` is in
  ` days` or ` GiB`, as the alert's `primaryMetric` says
- no unit for state and count alerts

Built-in messages, email and Apprise show value and threshold only when
`showsReading` says there is a limit to compare with (`{{.HasReading}}` in
templates). An offline machine, a custom sensor and a RAID array have none, so
their message stands alone. Built-in text names the type in words
(`alertTypeDisplay`), never the raw identifier, and shows no alert or resource
ID. Machine-read fields keep the raw values. PagerDuty's summary starts with
the resource and machine. Proof: `alert_wording_test.go`.

`pushoverBuiltInFiringDetailsLen` counts the same formatted strings.
`TestBuiltInWebhookTemplatesRenderAlertTypeUnits` and
`TestBuiltInWebhookTemplatesDoNotHardCodeMetricUnits` in
`internal/notifications/webhook_metric_units_test.go` pin the rendered units
and the absence of hard-coded units. `scripts/tests/test_webhook_verification_docs.py`
pins the matching `docs/WEBHOOKS.md` text.

### Custom webhook templates have limits (24 December 2026)

A rendered body or URL is refused past 1 MiB. A template from a user also gets a work budget
in `internal/notifications/webhook_template_budget.go`: every loop pass, template call and
text-building function spends it. This stops a template that loops without printing, which an
output limit cannot see, inside the render itself, so no goroutine is left behind. Loop
passes have a larger allowance than built text, so grouping alerts with a loop inside a
loop works for hundreds of alerts. A template that can call itself is refused, because
nested calls take stack that no budget sees. A new template function needs a shape that
`limitFuncs` knows. All refusals are configuration failures. Stock templates only have the output limit.
Proof: `internal/notifications/webhook_template_budget_test.go`.

### Notification test endpoints expose authoritative `failureClass` (20 December 2026)

`writeTestNotificationError` and `TestWebhook` in
`internal/api/alerting/notifications.go` now include `failureClass` on `400`
test-failure JSON responses using the queue's canonical classifiers
(`notifications.ClassifyNotificationFailureError(err)` and
`notifications.ClassFromHTTPStatus(status)` for non-2xx webhook replies). This
keeps live destination test diagnosis aligned with the delivery queue for EOF,
SMTP 4xx/5xx, and HTTP 408/423/4xx/5xx responses without client-side text
guessing. Verified by `TestWriteTestNotificationError` and
`TestTestWebhookReturnsAuthoritativeFailureClass` in
`internal/api/alerting/notifications_test.go`.

The test endpoints and queue use `NotificationFailureClass.ConnectionIssue`
to distinguish name lookup, refusal, timeout and an interrupted response
before redaction. A rehearsal reads the same issue from the failed attempt
even after recovery cancels a pending retry. Never infer a delivery from a
lost reply. A manual email test that loses the completed-message verdict
retains the unknown class. Ask the user to check their inbox before
testing again and leave the original error in the details.
See `TestRehearsalKeepsTheInterruptedReplyAfterRecovery`.

### Isolating a rejected message in a group

When a receiver refuses a group of alerts, Pulse can send the healthy members
separately. This applies to firing and recovery messages. A split requires
an explicit refusal of the message itself.

- Webhooks and HTTP Apprise require HTTP 400, 413 or 422 and a structured
  `NotificationFailureRejected` verdict. Apprise 424 can mean that some
  targets received the message and never causes a split.
- Mail requires a permanent message refusal in the final SMTP DATA reply.
  The same code during the envelope or recipient exchange cannot trigger a
  split. Neither can an authentication failure, temporary refusal or lost
  acknowledgement. The sender retains the reply code and cause without
  repeating the server's response text in the delivery log.
- Individual alerts, rehearsals and previously accepted messages never split.

`NotificationQueue.isolateRejectedGroup` in
`internal/notifications/group_rejection_isolation.go` cancels the refused
parent row and inserts two pending rows in one transaction. Each child keeps
the original destination settings, retry budget, creation time and receipt
epoch. Operational links move to their own child's ID. Ambiguous ownership
aborts the transaction. The parent stays in the audit as cancelled. Child
methods use the channel name followed by `-isolated`, so later recoveries
cannot rejoin a split group.

Each accepted child earns receipts for its own alerts. Retrying the retained
failure leaves successful siblings alone. A durable count of child rows limits
each original group to eight splits (16 child rows). This isolates a single
refused member in a group of up to 256 alerts and bounds work for a broken
destination. Direct sends use the same refusal checks and split limit.

Splitting a rejected group of 32 around one bad alert can require 11 requests.
The queue's split webhook messages leave the last send of each one-minute
window available for another firing or recovery on the same URL. They wait
for the window to reset without spending an attempt. The ten-request limit
and provider backoff still apply. Other URLs keep their own counters.
`TestIsolationLeavesRoomForANewWebhook` and
`TestWebhookIsolationRateHoldIncludesRecoveries` cover both paths.

`internal/notifications/group_rejection_test.go` exercises real local SMTP and
HTTP Apprise receivers, direct delivery, per-member receipts, links and manual
retry. `internal/notifications/webhook_rejection_isolation_test.go` covers
webhook payload and endpoint errors, the fan-out limit, recovery grouping,
telemetry and reopening the queue. The structured HTTP status tests in
`internal/notifications/failure_class_test.go` and the Telegram receiver in
`internal/notifications/telegram_literal_text_test.go` cover the provider
boundary and the grouped failure reported in #4332.

### Teams, Mattermost, and Gotify payload fitting and local rate-limit RetryAfter (22 December 2026)

- **Teams (`teams` MessageCard and `teams-adaptive` Adaptive Card / Workflows), Mattermost, and Gotify payload fitting (`internal/notifications/teams_mattermost_payload_budget.go`, `webhook_templates.go`, `webhook_delivery.go`, `slack_payload_budget.go`):**
  - Built-in `teams` and `teams-adaptive` templates now guard `potentialAction` / `actions` with `{{if .AlertURL}}` (and escape `{{.Level | title | jsonString}}` in `teams-adaptive`) so default installs without a configured `publicURL` do not send empty `OpenUri`/`Action.OpenUrl` URLs that Microsoft Teams rejects with HTTP `400`. Built-in `mattermost` and `gotify` firing templates likewise guard `[View in Pulse](...)` with `{{if .AlertURL}}`.
  - `renderWebhookPayloadJSON` runs `fitTeamsPayload` and `fitTeamsAdaptivePayload` (stripping invalid/non-HTTP `OpenUri` / `Action.OpenUrl` actions, ensuring non-empty MessageCard `summary`, and bounding serialized JSON payloads to Microsoft Teams' 28 KB / 28,672-byte ceiling), `fitMattermostPayload` (ensuring non-empty `text` when no attachments exist and bounding `text` and attachment `text`/`fallback` to Mattermost's 16,383-rune ceiling), and `fitGotifyPayload` (ensuring non-empty `message`). Valid bodies within limits are returned unchanged byte for byte.
  - Grouped firing and resolved Teams and Mattermost sends pre-fit alert lists line-by-line via `teamsGroupedMessage`, `teamsGroupedResolvedMessage`, `mattermostGroupedMessage`, and `mattermostGroupedResolvedMessage` (sharing `fitGroupedAlertLines` and `fitGroupedResolvedEntries`), preserving whole alert entries and stating `"… and N more not shown"`.
- **Local send-limit holds and provider 429 pacing (`webhook_delivery.go`, `webhook_enhanced.go`, `email_delivery.go`, `email_enhanced.go`, `delivery_flights.go`, `delivery_settlement.go`, `destination_rate_limits.go`, `quiet_hours_queue.go`, `queue.go`):**
  - Queued webhook (`webhookDelivery.queued`) and queued email (`EnhancedEmailManager.queued`, `job.QueueID != ""`) deliveries defer cleanly via `webhookRateHold` (`webhookRateHoldMessage`) when Pulse's local 1-minute send cap (`WebhookRateLimitWindow` or email `RateLimit`) is full, without spending delivery attempts, writing `rate_limited` failure audits, persisting a provider-429 wait in `notification_rate_limits`, or degrading `DeliveryHealth`. Held `resolved-group` rows leave the grouping method (`rate-held` for email, `telegram-sized` for webhooks) so later recoveries cannot merge into an already-due batch, and `dropSupersededRecoveries` treats rate-held recoveries as waited so alerts that fired again during the hold are pruned before delivery. Direct (non-queued) webhook and email sends retain `FailfWithClassAndRetryAfter(NotificationFailureRateLimited, ...)` with the remaining wait until window reset.
  - HTTP 429 pauses only the affected destination. Pulse saves the original deadline and a digest of the worker key in `notification_rate_limits` before rescheduling the row. The wait survives a restart, a resolved alert or an exhausted retry budget. Startup restores unexpired waits before starting the workers. The queue checks the deadline and claims a worker under the same lock.
  - Delivery success clears the wait. An explicit retry of retained failures clears waits only for the destinations retried, in the same transaction as the affected rows. Cleanup removes expired waits.

Verified by `TestFitTeamsPayloadSanitizesURLsSummaryAndByteLimit`, `TestFitTeamsAdaptivePayloadSanitizesURLsAndByteLimit`, `TestFitMattermostAndGotifyPayloads`, `TestBuiltInTeamsMattermostGotifyTemplatesOmitEmptyAlertURLAndFitLargeGroups`, and `TestLocalWebhookRateLimitPropagatesRetryAfterAndWaitsForWindowReset` in `internal/notifications/teams_mattermost_payload_budget_test.go`, `TestWaitingRecoveryIsSentOnceAndOnlyWhileTrue` in `internal/notifications/waiting_recovery_test.go`, plus `TestQueuedWebhooksHoldLocalRateLimitWithoutRecordingFailures`, `TestDirectWebhookStillReturnsLocalRateLimitErrorWhenWindowFull`, `TestQueuedEmailsHoldLocalRateLimitWithoutRecordingFailures`, `TestQueuedEmailResolvedGroupLeavesGroupingMethodOnLocalRateHold`, `TestDirectEmailStillReturnsLocalRateLimitErrorWhenWindowFull`, `TestDestinationRateLimitCooldownPacesBacklogAndIsolatesHealthyPeers`, `TestDestinationRateLimitSurvivesRestart`, `TestRetryTerminalFailuresClearsDestinationRateLimitCooldown`, and `TestTelegramFloodControlCoolsDownDestinationBatch` in `internal/notifications/rate_limit_pacing_test.go`.

### Requested alerts have plain labels and units (24 December 2026)

Email and webhook text names the `requested-*` alert types by what they are about and
gives limits the unit of the matching metric. Delivery, grouping and templates are
unchanged. Proof: `internal/notifications/email_template_test.go`.

### Queue files are owner-only and monitored names stay plain in chat (24 December 2026)

`notification_queue.db` and its `-wal` and `-shm` files are set to mode 0600 before SQLite
opens them, because rows hold the destination settings used for a send. A volume that cannot
store modes logs a warning and still delivers. The built-in Slack, Discord, Mattermost, Gotify
and Teams templates pass monitored names and messages through `slackText` or `chatText`, so a name
cannot mention a channel or show a disguised link. Mentions the user configured, Pulse's own
link and custom templates are unchanged. A refused webhook address is shown to the user, so the
refusal leaves out the address itself and Pulse's DNS server. Proof: `queue_files_test.go` and `chat_text_test.go`
in `internal/notifications/`.

### Where a mixed batch links (25 December 2026)

Alerts lists no Patrol findings. A batch links to the page of its first entry, which its message
leads with: `/patrol` for a finding, and the Alerts pages otherwise. Proof: `alert_links_test.go`.

### The example webhook payload escapes text (24 December 2026)

The example in the webhook form puts `| jsonString` after every text variable, and the help
under it says why. Alert text can contain quotes, which made the unescaped example invalid
JSON and lost every alert in that delivery.

Proof: `frontend-modern/src/utils/__tests__/alertWebhookPresentation.test.ts`.

### A failed test email names the email setting (25 December 2026)

When a mail server answers STARTTLS with a 5xx code, the test result says which Security setting
to change, and that None sends the password unencrypted. Other causes keep the advice for their
failure class. Failure classes and retries do not change.

Proof: `components/Alerts/AlertDestinationTestResultBanner.test.tsx`.

### A group is headed by its worst alert (25 December 2026)

Webhooks, email and Apprise order a group with `worstFirst`: critical, warning,
info, then the oldest. The first alert gives the title, level, priority, `{{.ID}}`
and `X-Pulse-Event-ID`, so a warning that came in first no longer hides a critical
alert, and a group that clears together is named like it fired. A webhook whose
receiver can open a ticket under the first alert's ID keeps the arrival order
(`firstAlertNamesIncident`: PagerDuty, HaloPSA, ConnectWise and custom
templates that use `{{.ID}}`). Only its level is the highest in the group. Apprise says each alert's message once and shows
a reading only where there is one. A grouped email counts its alerts without
calling them new. It marks the ones that are not.
Proof: `internal/notifications/group_wording_test.go`.

### Custom templates get real line breaks and every payload names its event (25 December 2026)

A grouped `{{.Message}}` holds real line breaks, so `jsonString` no longer shows a
literal `\n`. When a custom template does not render valid JSON,
`renderWebhookPayloadJSONForService` renders it again with the message already
escaped, which keeps templates without `jsonString` working and saves an alert
whose message holds a quote. ntfy is plain text and is left alone. A line break
in a templated URL still becomes `\n`. The default JSON payload carries
`event: "alert"` on a firing, beside its unchanged fields, as it already did
`event: "resolved"` on a recovery. The last-resort test payload for an unknown
service escapes its values. Proof: `custom_template_message_test.go`.

### Mentions, line breaks and test incidents (25 December 2026)

Slack shows a plain `@channel` in a webhook message as text, so its built-in
templates send the configured `@channel`, `@here` or `@everyone` as `<!channel>` and
so on (`slackMention`). Other mentions pass unchanged. Teams and Gotify read
Markdown, which joins lines, so their grouped lists have a blank line between
alerts. ntfy leaves out `View in Pulse` when there is no public URL. A PagerDuty
**Test** with the built-in format sends the resolve for the incident it opened
in the same request and reports a failure if PagerDuty refuses it. A custom
template is sent once. Proof: `internal/notifications/group_wording_test.go`.

A **Test** carries the configured mention, as alerts and recoveries do, in both
built-in and custom templates. Leaving it out made a working mention look broken.
Proof: `internal/notifications/webhook_test_mention_test.go`.

The Discord, Slack, Teams, Mattermost, Gotify, PagerDuty and Pushover fitters read
and write JSON through `decodeWebhookJSONBody` and `encodeWebhookJSONBody`. All of
these except Gotify shorten a grouped firing list with `fitGroupedAlertLines`. Add
a JSON provider by calling these helpers, not by copying them.

### SMTP delivery keeps the saved outbound policy (27 December 2026)

- `EnhancedEmailManager` connects through the policy saved with the SMTP server
  for alerts, scheduled reports and tests, on plain, STARTTLS and TLS connections.
  `email_outbound_policy_test.go` proves that a refused address is never contacted
  and that an instance administrator's server still is. The policy is not part of
  the delivery fingerprint, so changing it keeps a destination's receipts.

### Reminders and escalations say what they are (25 December 2026)

`alertsWithReason` labels each firing just before it is sent. An escalation is
marked when it is dispatched, and `NotificationReason` keeps that mark in the
queue. Any other firing is a reminder only when a delivery receipt, saved or still
in memory, shows that this destination heard about the same occurrence at that
level or a higher one. A first message that failed or waited is therefore never
called a reminder, and a level it was never told is news. A repeat of the last
escalation level is queued as `escalation-repeat`. It goes out as a reminder where
the destination knows the alert and as an escalation where it does not. A held
escalation keeps its mark, on a copy, when a later message refreshes the row.

Built-in headings, email subjects and Apprise titles get a prefix, and lists mark
each alert that is not new. HaloPSA and ConnectWise keep their summary, because
ticket rules match it, and say it in the description. PagerDuty keeps its summary
and carries `reason` in its custom details. Webhook fields are only added:
`reason` for the message and `notificationReason` for each alert in the default
payload. `event` stays `alert`, and `{{.Message}}` in a custom template does not
change. Proof: `internal/notifications/notice_reason_test.go`.

### Patrol messages and secret filter (26 December 2026)

An address in a Patrol finding's title or resource name stays readable in alerts, but
chat and mail programs no longer open or preview it. Slack is asked for no previews.
The secret filter also masks `DB_PASS`-style keys, XML elements, indented key blocks,
kubeconfig client keys, Slack and Discord webhook addresses, and passwords in JSON
that is itself inside a JSON string.
Proof: `pkg/secretredact/redact_test.go`,
`internal/api/patrol_finding_notifications_test.go`, `internal/notifications/chat_text_test.go`.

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
