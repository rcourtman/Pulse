# 🔔 Webhooks

Pulse includes built-in templates for popular services and a generic JSON template for custom endpoints.

## 🚀 Quick Setup

1. In **Alerts → Notifications**, select **Add Webhook**.
2. Choose a service. Follow **Setup Instructions** if shown. If the presets
   fail to load, you can still set up a **Generic** webhook.
3. Enter a name, the URL and any fields marked `(required)`. Pushover needs
   `token` and `user`. Pulse flags missing fields before you test or save.
4. Enable the webhook to use **Test**. Test the draft in the editor or
   the saved webhook on its card. Read the result beside the button. Select
   **Dismiss** to close it. For a failure, open **Technical details** for
   the server response. If you see **Not retried**, fix the cause first.
   See how to [read inline destination test results](ALERTING.md#read-inline-destination-test-results).

A test can pass while real alerts fail. Check the
[troubleshooting guide](TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing)
before retrying. A queued alert keeps its original URL and credentials
after an edit. For Telegram’s “message text is empty” error, see the
[Telegram delivery checks](TROUBLESHOOTING.md#telegram-test-works-but-real-alerts-say-message-text-is-empty).

To check saved routing and recovery, expand **Rehearse alert delivery** in
**Alerts → Notifications**. Check each destination under **Delivery results**.
Open **Delivery details** for the cause or **Open settings** to fix it.
See [rehearse the saved delivery path](ALERTING.md#rehearse-the-saved-delivery-path).

To remove a webhook, select **Delete**, then **Confirm delete** or **Cancel**.
When you disable or delete a webhook that an escalation level still targets,
open **Alerts → Schedule → Alert escalation** to repair the level with
**Use enabled destinations**, **Remove unavailable**, or **Open Notifications**.
See [control reminders and handle an incident](ALERTING.md#control-reminders-and-handle-an-incident).

## 📝 Service URLs

| Service | URL Format |
|---------|------------|
| **Discord** | `https://discord.com/api/webhooks/{id}/{token}` |
| **Slack** | `https://hooks.slack.com/services/...` |
| **Teams** | `https://{tenant}.webhook.office.com/webhookb2/{webhook_path}` (legacy MessageCard) |
| **Teams (Adaptive Card)** | `https://{tenant}.webhook.office.com/webhookb2/{webhook_path}` or Teams Workflows webhook URL |
| **Telegram** | `https://api.telegram.org/bot{bot_token}/sendMessage?chat_id={chat_id}` |
| **PagerDuty** | `https://events.pagerduty.com/v2/enqueue` |
| **Pushover** | `https://api.pushover.net/1/messages.json` |
| **Gotify** | `https://gotify.example.com/message?token={token}` |
| **ntfy** | `https://ntfy.sh/{topic}` |
| **Mattermost** | `https://{your-mattermost-server}/hooks/{webhook_id}` |
| **HaloPSA** | `https://{your-tenant}.halopsa.com/api/tickets` |
| **ConnectWise PSA** | `https://{region}.myconnectwise.net/v4_6_release/apis/3.0/service/tickets` |
| **Generic** | `https://example.com/webhook` |

### Inline URL validation and service-mismatch quick-fixes

Before you save or test a webhook in **Alerts → Notifications**, Pulse checks for common provider URL and service mistakes (when the URL does not contain `{{` template placeholders):

- **Service-mismatch quick-fixes**: if **Service Type** is left as **Generic** with no custom payload template and you paste a known Discord, Slack, Telegram, Pushover, PagerDuty, `ntfy.sh`, or Microsoft Teams URL, Pulse shows a one-click **Switch to \<Service\>** button (for Teams URLs, **Switch to Teams (Adaptive)**). If **Service Type** is set to legacy **Microsoft Teams** (`teams`) with a Teams Workflows / Power Automate URL, Pulse warns that Workflows URLs require Adaptive Cards and reject legacy MessageCard payloads, offering **Switch to Teams (Adaptive)**. Switching services preserves custom headers you added and replaces only the previous template's default headers (such as `Content-Type`).
- **Telegram** (`api.telegram.org`): requires `/bot<BOT_TOKEN>/sendMessage?chat_id=<CHAT_ID>` before save or test. Pasting a `/getUpdates` URL offers a **Use `/sendMessage`** quick-fix, and omitting `/sendMessage` after `/bot<token>` offers an **Add `/sendMessage`** quick-fix.
- **Discord**: blocks Discord channel links (`/channels/...`) before save or test and points to **Server Settings → Integrations → Webhooks**.
- **ntfy**: blocks bare URLs that omit a topic path (for example, `https://ntfy.sh`) before save or test, and warns inline if you add custom `Title`, `Priority`, or `Tags` headers that built-in **ntfy** overwrites on firing alerts.
- **Gotify**: warns inline when the URL omits `/message` and offers an **Add `/message`** quick-fix alongside the `?token=` / `X-Gotify-Key` reminder.

## 🎨 Custom Templates

For a **Generic** webhook, open **Message format** to write a Go template
for the JSON payload. Clear the template to use **Default JSON** again.

**Variables (common):**
- `{{.ID}}`, `{{.Event}}`, `{{.MessageKey}}`, `{{.Level}}`, `{{.Type}}`
- `{{.ResourceName}}`, `{{.ResourceID}}`, `{{.ResourceType}}`, `{{.Node}}`, `{{.NodeDisplayName}}`
- `{{.Message}}`, `{{.Value}}`, `{{.Threshold}}`, `{{.Duration}}`, `{{.Timestamp}}`
- `{{.Instance}}` (Pulse public URL if configured)
- `{{.AlertURL}}` (opens the alert in Pulse's Alert History, or the Alerts page for a grouped notification. Empty when no public URL is configured)
- `{{.TenantID}}`, `{{.TenantName}}` (tenant identity in multi-tenant orgs and MSP client runtimes; empty on plain single-tenant installs)
- `{{.CustomFields.<name>}}` (user-defined fields in the UI)
- `{{.Metadata}}` (alert metadata map)
- `{{.AlertCount}}`, `{{.Alerts}}` (grouped alerts)
- `{{.Mention}}` (platform-specific mention, if configured. **Test** sends it too, so a test can notify a whole channel. Versions up to v6.12.0 left it out of tests)

**Convenience fields:**
- `{{.ValueFormatted}}`, `{{.ThresholdFormatted}}` (value and threshold with the
  alert type's unit. Pulse appends `%` for `cpu`, `memory`, `disk`, `usage`,
  `disk-wearout`, `docker-container-memory-limit`, and `docker-service-health`.
  It appends `MB/s` for `diskRead`, `diskWrite`, `networkIn`, and `networkOut`,
  and `°C` for `temperature` and `diskTemperature`. It appends `days` for
  `backup-age`, `minutes` for `message-age`, and `days` or `GiB` for
  `snapshot-age`. Other alert types such as offline and restart-loop carry no
  unit. Every built-in service template renders these fields.)
- `{{.HasReading}}` (false when the alert has no value to compare with a limit,
  such as an offline machine. The built-in templates then leave both out.)
- `{{.StartTime}}`, `{{.ResolvedAt}}`, `{{.ResolvedAtISO}}` (RFC3339 resolution timestamp and its alias on resolved events)
- `{{.Acknowledged}}`, `{{.AckTime}}`, `{{.AckUser}}`
- `{{.Reason}}` (from v6.12.0, why a firing is sent: `new`, `reminder` or `escalation`.
  It is empty when an alert resolves. A group that contains a new alert is `new`,
  and each member's `.NotificationReason` holds its own, empty for a new alert)
- `{{.NotRecovered}}` (a resolved batch includes a known non-recovery close;
  inspect each member's `.Resolution` for its reason and successor)

**Template helpers:** `alertType` (turns `{{.Type}}` into a readable name, such as `Backup age` for `backup-age`), `title`, `upper`, `lower`, `printf`, `urlquery`/`urlencode`, `urlpath`/`pathescape`, `jsonString`, `html` (escapes `<`, `>`, `&` and quotes for receivers that parse HTML)

**Template limits:** a rendered body or URL can be up to 1 MiB. Pulse also stops a custom template that loops too many times, builds too much text or calls itself, and reports a configuration error instead of sending. Ordinary templates, including loops over `{{.Alerts}}`, stay below these limits.

`jsonString` is the safe way to embed string values inside a JSON payload — it escapes quotes, backslashes, and control characters without wrapping the value in surrounding quotes, so you can write `"text": "{{.Message | jsonString}}"` and stay valid JSON even when the message contains `"` or newlines. Pulse's shipped templates use it extensively; prefer it over manual escaping in custom templates.

**Service-specific notes:**
- **Discord**: choose **Discord** in the service picker rather than **Generic** so Pulse applies its Discord embed-limit protections. See [Discord embed limits and long messages](#discord-embed-limits-and-long-messages).
- **Slack**: choose **Slack** in the service picker rather than **Generic** so Pulse applies its Slack Block Kit limit protections. In the **Mention** field, `@channel`, `@here` and `@everyone` are sent in the form that notifies, for alerts and recoveries. See [Slack Block Kit limits and long messages](#slack-block-kit-limits-and-long-messages).
- **Microsoft Teams**: choose **Teams (Adaptive)** (`teams-adaptive`) for new setups and Teams Workflows / Power Automate webhook URLs. Legacy **Teams** (`teams`) sends the deprecated Office 365 Connector `MessageCard` format. See [Microsoft Teams: Adaptive Card vs legacy MessageCard](#microsoft-teams-adaptive-card-vs-legacy-messagecard).
- **Telegram**: include `chat_id` in the URL query string. Use the numeric chat ID (negative for groups and channels),
  or a public channel's or supergroup's username with its `@`, for example `?chat_id=@my_alerts_channel`. Add the bot to
  that channel as an administrator so it can post. Private channels have no username, so use their numeric ID.
- **Telegram templates**: `{{.ChatID}}` is populated from the URL query string for the built-in Telegram service only. See [Telegram formatting and long messages](#telegram-formatting-and-long-messages).
- **PagerDuty**: choose **PagerDuty** in the service picker rather than **Generic** so Pulse applies its Events API v2 payload protections, and set `routing_key` as a custom field (or header) in the webhook config. See [PagerDuty Events API v2 limits and deduplication](#pagerduty-events-api-v2-limits-and-deduplication).
- **Pushover**: choose **Pushover** in the service picker rather than **Generic** so Pulse applies its Pushover payload-fitting protections. Add `token` and `user` custom fields (required). Legacy `app_token` and `user_token` inputs are migrated automatically. Optional `priority` (`-2` to `2`), `sound`, and `device` custom fields override the level-based defaults. Emergency `priority` (`2`) alerts also accept optional `retry` (minimum 30 seconds) and `expire` (up to 10,800 seconds) custom fields. See [Pushover payload limits and emergency priority](#pushover-payload-limits-and-emergency-priority).
- **Gotify**: create an application in Gotify and include its application token in the URL query string (`https://{your-gotify-server}/message?token={your-app-token}`). Built-in Gotify sends Markdown JSON with priority `10` for critical, `5` for warning, and `2` for info or resolved alerts. If your Gotify server runs on a private network, allowlist its address or range under **Settings → System → Network → Webhook Security** and enter the final `https://` URL directly rather than relying on an `http://` redirect.
- **ntfy**: choose **ntfy** in the service picker before entering the topic URL. Leave the service as Generic only when you want to send a custom JSON payload. Built-in ntfy sends a plain-text body with automatic `Title`, `Priority`, and `Tags` headers. For protected or self-hosted topics, add an `Authorization` custom header (`Bearer ...` or `Basic ...`). See [ntfy headers, priorities, and tags](#ntfy-headers-priorities-and-tags).
- **Mattermost**: uses an incoming webhook URL (`https://{your-mattermost-server}/hooks/{webhook_id}`) with Markdown formatting. The **Mention** field (`@channel`, `@all`, or `@username`) goes at the top of both alert and recovery messages. Versions up to v6.12.0-beta.1 added it to recoveries only.
- **HaloPSA** (`halopsa`): sends alert and resolved JSON ticket payloads with `summary`, `details`, `pulse_alert_id`, `pulse_message_key`, and (from a client workspace) `client_id` and `client_name`. Alert payloads also carry `priority_id` (`1` for critical, `2` for warning, `3` otherwise). Resolved payloads carry `resolved`, `not_recovered` and `resolved_at` instead. Add an `Authorization` custom header (`Bearer ...`) or your runbook secret header.
- **ConnectWise PSA** (`connectwise`): sends alert and resolved JSON ticket payloads with `summary`, `initialDescription`, `pulse_alert_id`, `pulse_message_key`, and (from a client workspace) `company.name` and `tenant_id`. Alert payloads also carry `severity`, `impact` and `priority.name`. Resolved payloads carry `resolved`, `not_recovered` and `resolved_at` instead. ConnectWise accepts at most 100 characters in `summary`, so Pulse ends a longer one with `…`. The description holds the full text. Add `Authorization` (`Basic base64(company+publicKey:privateKey)`) and `clientId` custom headers.

**Example Payload:**
```json
{
  "text": "Alert: {{.Level | jsonString}} - {{.Message | jsonString}}",
  "value": {{.Value}}
}
```

Keep `jsonString` inside the JSON string's quotes. Leave numeric `.Value`
unquoted. A simple test message can work without escaping while a real alert
containing quotes, backslashes or newlines produces invalid or altered JSON.

The message of a grouped notification has several lines. With `jsonString` each
one arrives as its own line. If a template leaves `jsonString` out and the
result is not valid JSON, Pulse escapes the values and tries once more, so a
quote in a name or message does not lose the alert. A template that already
renders valid JSON is sent as it is.

**Text in the URL:** pass each value through `urlquery` after the `?` and through
`urlpath` before it, for example `?text={{.Message | urlquery}}`. Pulse encodes
spaces and other characters a URL cannot hold, but without the helper a `&` or
`#` in an alert still cuts the text short.

This minimal payload is a text summary, not a structured record of every
group member or its firing/recovery identity. Use the [full PSA payload](#sample-psa-payloads)
when a receiver needs those fields; do not use the summary alone to deduplicate
incidents or close tickets.

### Telegram formatting and long messages

Telegram rejects a message with HTTP 400 when its formatting does not parse or
its text is longer than 4,096 characters. From v6.9.0, the built-in Telegram
webhook (service **Telegram** with no custom template) handles both for you:

- It sends HTML and escapes the alert text, resource, node and other values it
  inserts. Characters such as `_`, `*`, `<` and `&` arrive as ordinary text, so
  a message like `poll_nodes failed` can no longer break the formatting.
- A grouped notification that would be too long is sent as several messages,
  with the most severe alerts first, before the first send attempt. Each part is a separate
  delivery, so Telegram rejecting one part does not take the alerts in the
  other parts with it.
- A single alert whose message is too long is shortened with `…` in Telegram.
  The alert itself is unchanged in Pulse.

Pulse does not escape or shorten text from a custom template. It does not
split a group **to fit the length limit** if you use a custom template, if the
URL contains placeholders (`{{`) that could change the chat, or if Pulse has
already tried to send the group.

If Telegram returns HTTP 400, [Pulse can split a rejected group][rejections]
even when the message was short. This starts in `v6.12.0`.

To send your own Telegram format, add a **Generic** webhook with the same
`sendMessage?chat_id=...` URL, because only Generic shows the custom template
field. `{{.ChatID}}` is filled in only for the built-in Telegram service, so put
your numeric chat ID in the template itself. With `"parse_mode": "HTML"`, pass
every inserted text value through `html` and then `jsonString`, in that order:

```json
{
  "chat_id": "123456789",
  "text": "<b>{{.Level | title | html | jsonString}}: {{.ResourceName | html | jsonString}}</b>\n{{.Message | html | jsonString}}",
  "parse_mode": "HTML"
}
```

Pulse has no escaping helper for Telegram Markdown. For plain text, leave
`parse_mode` out. A custom template must also stay under 4,096 characters,
including for a grouped notification, so keep what it renders for `{{.Alerts}}`
short.

### Discord embed limits and long messages

For direct **Discord** webhooks, Pulse asks Discord to
[confirm the post](https://docs.discord.com/developers/resources/webhook#execute-webhook).
If a test succeeds but the channel stays empty, remove `wait=false` from
the webhook URL. Pulse respects an explicit setting.

Discord rejects a whole webhook message with HTTP 400 when any embed field
name or value is empty, or when an embed exceeds Discord's character or count
limits.
See [how Pulse handles rejected groups][rejections].

On releases through `v6.11.0`, Pulse's own system alerts (such as
stalled monitoring, watchdog, notification delivery, or metrics persistence
alerts, which have no node) could send an empty Node field, and large grouped
alerts could overrun Discord's 4,096-character description limit.

Starting in `v6.12.0`, every **Discord** webhook send (live, grouped, resolved,
and **Test**, with either the built-in format or a custom template) is fitted
to Discord's limits before delivery:

- Embed fields whose name or value is empty or whitespace are dropped, so
  system alerts without a node reach Discord instead of failing with HTTP 400.
- Over-limit text is shortened with `…` (`content` 2,000, `title` 256,
  `description` 4,096, field `name` 256, field `value` 1,024, `footer` 2,048,
  and `author` 256 characters).
- Payloads keep at most 10 embeds and 25 fields per embed, and combined embed
  text stays within 6,000 characters (descriptions shrink first, then trailing
  fields, then trailing embeds).
- Payloads already within Discord's limits are sent byte-for-byte unchanged, so
  valid custom templates keep their exact layout.
- When a grouped notification's description would exceed 4,096 characters,
  Pulse lists whole alert lines while they fit and ends with
  `… and K more not shown`. Every alert stays in Pulse's alert list. Unlike
  built-in Telegram, oversized Discord groups are not split into multiple
  queued messages.

These protections apply only when the webhook service is set to **Discord**. If
you leave the service as **Generic** with a `discord.com/api/webhooks/...` URL,
Pulse sends whatever your template renders without dropping empty fields or
shortening oversized embeds.

### Pushover payload limits and emergency priority

Pushover rejects a whole Messages API request with HTTP 400 when `device` is
invalid or unknown for the user, `timestamp` is not a Unix integer, `message`
is blank or longer than 1,024 characters, `title`, `url`, or `url_title` exceed
their limits, or emergency `priority: 2` omits `retry` and `expire`.
See [how Pulse handles rejected groups][rejections].

On releases through `v6.11.0`, the built-in Pushover template sent the resource
name as `device` when no `device` custom field was set, sent an RFC3339
timestamp string instead of a Unix integer, omitted configured `device` values
on resolved alerts, and had no length fitting or emergency `retry`/`expire`
defaults.

Starting in `v6.12.0`, every **Pushover** webhook send (live, grouped,
resolved, and **Test**, with either the built-in format or a custom template)
is fitted to Pushover's Messages API rules before delivery:

- Built-in firing and resolved templates emit `device` only when the `device`
  custom field is configured, omit empty `Node` bullets on system alerts, and
  forward optional `retry` and `expire` custom fields on firing alerts. Blank
  `device` values are omitted automatically.
- `timestamp` strings (RFC3339 or numeric) are converted to Unix integers, and
  unparseable timestamp strings are dropped so Pushover uses receive time.
- Over-limit text is shortened with `…` (`message` 1,024, `title` 250, and
  `url_title` 100 characters) without splitting UTF-8 characters. A `url`
  longer than 512 characters is dropped together with `url_title` rather than
  sending a broken link, and a blank `message` falls back to the title or
  `"Pulse Alert"`.
- Emergency `priority: 2` alerts supply or clamp integer `retry` (default 60
  seconds, minimum 30 seconds) and `expire` (default 3,600 seconds, maximum
  10,800 seconds).
- Payloads already within Pushover's rules are sent byte-for-byte unchanged, so
  valid custom templates keep their exact layout.
- When a built-in grouped notification and its details footer would exceed
  1,024 characters, Pulse lists whole alert entries while they fit and ends
  with `… and K more not shown`, keeping the details footer intact. Every alert
  stays in Pulse's alert list. Unlike built-in Telegram, oversized Pushover
  groups are not split into multiple queued messages.

These protections apply only when the webhook service is set to **Pushover**.
If you leave the service as **Generic** with an
`api.pushover.net/1/messages.json` URL, Pulse sends whatever your template
renders without fitting timestamps, limits, or emergency `retry`/`expire`
fields.

### Slack Block Kit limits and long messages

Slack Incoming Webhooks reject a whole Block Kit payload with HTTP 400
(`invalid_blocks` or `no_text`) when any block exceeds Slack's character or
element caps or contains an empty text object.
See [how Pulse handles rejected groups][rejections].

Starting in `v6.12.0`, every **Slack** webhook send (live, grouped, resolved,
and **Test**, with either the built-in format or a custom template) is fitted
to Slack's Block Kit limits before delivery:

- The built-in firing template omits the **View in Pulse** link when
  `AlertURL` is empty.
- Over-limit text is shortened with `…` (`header` 150, `section` text 3,000,
  section `fields` 2,000, `context` elements 3,000, and top-level fallback
  `text` 40,000 characters), empty text objects are dropped, and block and
  element counts stay within Slack's limits (50 blocks, 10 section fields, and
  10 context elements).
- Payloads already within Slack's limits are sent byte-for-byte unchanged, so
  valid custom templates keep their exact layout.
- When a built-in grouped firing or recovery message would exceed 3,000
  characters, Pulse keeps whole alert entries while they fit and ends with
  `… and K more not shown`. Every alert stays in Pulse's alert list. Unlike
  built-in Telegram, oversized Slack groups are not split into multiple queued
  messages.

These protections apply only when the webhook service is set to **Slack**. If
you leave the service as **Generic** with a `hooks.slack.com/services/...` URL,
Pulse sends whatever your template renders without dropping blank text objects
or shortening oversized blocks.

### PagerDuty Events API v2 limits and deduplication

PagerDuty Events API v2 rejects a request with HTTP 400 when `payload.summary`
is blank or longer than 1,024 characters, `payload.source` is blank,
`dedup_key` exceeds 255 characters, or `client_url` or `links[].href` is blank
or not a valid HTTP(S) URL.
See [how Pulse handles rejected groups][rejections].

Starting in `v6.12.0`, every **PagerDuty** webhook send (live, grouped,
resolved, and **Test**, with either the built-in format or a custom template)
is fitted to PagerDuty's Events API v2 rules before delivery:

- The built-in firing template falls back from `Node` to `ResourceName` to
  `pulse-monitoring` for `payload.source` (so system alerts without a node
  still trigger) and emits `client_url` and `links` only when `AlertURL` is
  non-empty.
- `dedup_key` values longer than 255 characters are deterministically shortened
  with a SHA-256 suffix so trigger and resolve events keep the exact same
  `dedup_key` and still auto-resolve the incident.
- Invalid or blank `client_url`, `links[].href`, `images[].src`, and
  `payload.timestamp` values are omitted instead of triggering HTTP 400.
  `payload.summary` is kept non-empty and within 1,024 characters, and
  `payload.severity` is normalized to `critical`, `error`, `warning`, or
  `info`.
- Payloads already within PagerDuty's rules are sent byte-for-byte unchanged,
  so valid custom templates keep their exact layout.
- With the built-in format, alerts that fire together are sent as one event
  each, so every alert has its own incident and closing one does not close the
  others. A custom template still receives the whole group in one request.
  A large outage is sent at up to 10 events a minute. The rest wait their turn
  without using up retry attempts, so none are lost.
- With the built-in format, Pulse also resolves an alert whose event got no
  answer from PagerDuty in time, because PagerDuty may have opened the incident.
- With the built-in format, **Test** opens an incident and resolves it at once.
  If PagerDuty does not accept the second event, the test fails and says that
  the incident is still open. A custom template is sent once and stays open.

These protections apply only when the webhook service is set to **PagerDuty**.
If you leave the service as **Generic** with an
`events.pagerduty.com/v2/enqueue` URL, Pulse sends whatever your template
renders without fitting summaries, `dedup_key`, or optional link fields.

### ntfy headers, priorities, and tags

Built-in **ntfy** webhooks send a `text/plain` body with automatic `Title`,
`Priority`, and `Tags` headers rather than JSON:

- **Firing alerts (single, grouped, and Test)**: `Priority` is `urgent` for
  critical, `high` for warning, and `default` for info. `Tags` is
  `<severity>,pulse,<type>`, using `rotating_light` for critical, `warning` for
  warning, and `information_source` for info, paired with the alert type on a
  single alert or `grouped` on a grouped batch. `Title` is
  `<LEVEL>: <resource> on <node>` (or `<LEVEL>: <resource>` when there is no
  node) for a single alert, or `<LEVEL>: <N> alerts` for a grouped batch. Pulse
  writes `Content-Type`, `Title`, `Priority`, and `Tags` for firing sends, so
  custom headers with those names do not override the built-in firing values.
  When you add a custom `Title`, `Priority`, or `Tags` header on a built-in
  **ntfy** webhook, Pulse also warns inline in the form that firing
  notifications overwrite those headers.
- **Resolved alerts**: `Priority` is `default`. Normal recoveries send
  `Tags: white_check_mark,pulse,resolved` with `Title: RESOLVED: <resource>`
  (or `RESOLVED: <N> alerts`). When a resolved delivery includes a non-recovery
  close such as `moved_to_agent`, Pulse sends `Tags: arrow_right,pulse,resolved`
  instead of a green check mark, and titles a single moved alert
  `MOVED: <resource>`. Any other non-recovery close, such as
  `docker_host_removed`, `agent_removed`, `agent_silent`, `not_checked`,
  `container_recreated`, `container_stopped`, `kubernetes_gone`,
  `kubernetes_cluster_removed` or `no_longer_monitored`, is titled `CLOSED: <resource>`.
  On resolved alerts, custom `Title`, `Priority` and `Tags` headers replace
  these values.
- **Signing**: when `signingSecret` is set, Pulse signs the exact plain-text
  wire bytes ntfy receives with `X-Pulse-Timestamp` and `X-Pulse-Signature`.

### ntfy message size limit

ntfy publishes a request body as a notification message only when it is valid
UTF-8 and no larger than the server's `message-size-limit`, which defaults to
4,096 bytes. A larger body becomes a file attachment instead. On ntfy.sh the
phone then shows "You received a file: attachment.txt" rather than the alert.
A self-hosted server without an attachment cache rejects the publish with
HTTP 400. See [how Pulse handles rejected groups][rejections].

Every **ntfy** webhook send (single, grouped, resolved, and **Test**, with
either the built-in format or a custom template) is fitted to that default
limit before delivery:

- Bodies that are already valid UTF-8 and at most 4,096 bytes are sent byte for
  byte unchanged.
- When a built-in grouped firing body would exceed the limit, Pulse lists whole
  alert lines while they fit and ends with `… and K more not shown`. The
  heading, `Alert Details` block, and `View in Pulse` link (when Pulse has a
  public URL) are kept. A single
  alert with a very long message has its message shortened with `…`, again
  keeping the details and link.
- When a grouped recovery would exceed the limit, Pulse keeps whole
  `- <alert>` lines and ends with `… and K more not shown`.
- Any other body, including one rendered from a custom template, has invalid
  UTF-8 replaced with `�`. If it is still too large, it is cut at a character
  boundary and ends with `…`.
- The signature covers the fitted bytes ntfy receives.

Every alert stays in Pulse's alert list. Oversized ntfy groups are not split
into multiple messages. If your server raises `message-size-limit`, Pulse still
fits to 4,096 bytes, which matches ntfy's guidance for phone push delivery.

### Microsoft Teams: Adaptive Card vs legacy MessageCard

Pulse offers two built-in Microsoft Teams presets in the service picker:

- **Teams (Adaptive)** (`teams-adaptive`): recommended for new setups and
  required when posting to Microsoft Teams Workflows / Power Automate webhook
  URLs. It sends an Adaptive Card v1.4 envelope (`"type": "message"` with
  `"contentType": "application/vnd.microsoft.card.adaptive"`), colouring the
  title `Attention` for critical, `Warning` for warning, and `Good` for info,
  with `Accent` for non-recovery closes and `Good` for recoveries, plus an
  `Action.OpenUrl` **View in Pulse** button on firing alerts. The built-in
  Adaptive Card template does not render `{{.Mention}}`. If you need mentions,
  use a **Generic** webhook with the same URL and your own Adaptive Card under
  **Message format**. The built-in card's `Current Value` and `Threshold`
  facts use `{{.ValueFormatted}}` and `{{.ThresholdFormatted}}`.
- **Microsoft Teams** (`teams`): sends the legacy Office 365 Connector
  `MessageCard` format (`"@type": "MessageCard"`), which Microsoft deprecated
  in favour of Adaptive Cards. It sets `themeColor` to `FF0000` (critical),
  `FFA500` (warning), `00FF00` (info), `0076D7` (non-recovery close), or
  `2DC72D` (recovery), renders optional `{{.Mention}}` in `text`, shows
  `{{.ValueFormatted}}` and `{{.ThresholdFormatted}}` values, and includes an
  `OpenUri` **View in Pulse** button on firing alerts.

### Teams, Mattermost and Gotify limits

Starting in `v6.12.0`, Pulse fits these messages to the receiver's limits
before sending, when the matching service is selected:

- **Teams** (both presets): the payload stays within 28 KB. Long text is
  shortened first. **View in Pulse** buttons without a valid HTTP(S) link are
  left out.
- **Mattermost**: message text is shortened to 16,383 characters.
- **Gotify**: a blank message is replaced by the title, or by `Pulse Alert`.

## 📦 Delivery Contract

These fields and behaviors are stable; ticket-routing integrations can rely on them.

**Events.** `{{.Event}}` is `"alert"` or `"resolved"` — there is no separate
"info" event class. The default JSON payload, sent when a generic webhook has no
template, says the same in its `event` field. Reminders and escalations are also
`"alert"`. The `reason` field and `{{.Reason}}` tell them apart. A resolved event closes an alert occurrence, not necessarily
a recovered condition; see [non-recovery closes](#resolved-does-not-always-mean-recovered).
Resolved delivery depends on **Recovery notifications** (Alerts → Schedule, set to Enabled) and a
successful firing-delivery receipt for that occurrence and destination. Do not
assume that every configured webhook receives both events.

**Default JSON.** Without a template, a generic webhook sends its alerts as a
list in `alerts`, even when there is only one.

- **Firing:** `event`, `reason`, `source`, `count`, `grouped`, `timestamp` (Unix
  seconds) and `alerts`.
- **Resolved:** `event`, `source`, `count`, `resolvedAt` (Unix seconds),
  `resolvedAtIso` and `alerts`.
- **Each alert:** includes `id`, `type`, `level`, `resourceId`, `resourceName`,
  `node`, `message`, `value`, `threshold` and `startTime`.

`alertUrl` is added when Pulse has a public URL. **Test** sends a sample alert
in the firing format. To send a labelled sample through your saved delivery
settings, use [Rehearse alert delivery](ALERTING.md#rehearse-the-saved-delivery-path).

**Severity.** Metric alerts commonly use `"warning"` or `"critical"`;
informational conditions can use `"info"`. Event and severity are separate:
an informational firing still has event `"alert"`. Each destination's
`resolved` webhook carries the highest firing severity that destination
actually received for that occurrence, even if a metric alert stepped down from
`"critical"` to `"warning"` before clearing (older releases, including v6.9.0,
could emit the stepped-down level instead). When pairing firing and resolved
webhooks in an external automation, match on alert `ID` (and occurrence
`startedAt` where present) rather than relying on severity alone. Preserve and
flag an unrecognised level rather than silently dropping the notification.
Minimum severity and other delivery policies still apply.

**Alert type.** `{{.Type}}` is the metric or condition that fired: `cpu`, `memory`, `disk`, `diskRead`, `diskWrite`, `networkIn`, `networkOut`, `connectivity`, and similar. The alert ID (`{{.ID}}`) correlates firing and recovery, but can be reused when the same condition fires again. It is not a unique incident or delivery ID.

**Message key.** `{{.MessageKey}}` is the stable, language-neutral condition key for rebuilding or translating a notification. Canonical alerts use `<kind>.<type>` (for example, `metric-threshold.disk`); older alert paths fall back to `{{.Type}}`. Combine it with `{{.Event}}` and `{{.ResourceType}}` when the receiving system needs separate wording for firing/recovery events or different resource classes. Unlike a numeric message index, the symbolic key does not change when another alert type is added.

**Tenant identity.** In multi-tenant organizations and MSP client runtimes, `{{.TenantID}}` and `{{.TenantName}}` identify which tenant fired the alert. Client runtimes get identity from the `PULSE_TENANT_ID` / `PULSE_TENANT_NAME` environment; shared-process organizations stamp the org ID and display name automatically.

**Destination routing.** Email and each alert webhook apply minimum severity
and resource tags together in **Alerts → Notifications**. An empty tag filter
removes only the tag restriction, not minimum severity or other delivery
policies. **Warnings and critical alerts** includes critical alerts. Choose
**Warning alerts only** (`"minimumSeverity": "warning-only"`) for a channel
that should not duplicate a **Critical alerts only** destination. Multiple
destinations can match the same firing alert, and groups are filtered member
by member. See the
[severity and tag routing guide](CONFIGURATION.md#destination-severity-and-tag-routing)
for exact all/any matching and Docker label syntax. Recovery remains qualified
by a successful firing-delivery receipt for the same occurrence and destination,
even if tags or minimum severity change before recovery; other recovery controls
and holds still apply.

### Retries and retained failures

Normal queued firing and recovery webhooks have a budget of **up to eight
queue delivery attempts, including the initial attempt**, spread over about
half an hour (three attempts before `v6.12.0`). Some failures stop
sooner. There is no separate HTTP retry loop or guarantee of delivery. For
HTTP 429 or 503, a usable `Retry-After` can extend the usual wait up to
15 minutes. It cannot shorten the wait or add attempts. On HTTP 429, when
`Retry-After` is absent or unusable, Pulse also accepts positive numeric seconds
in `X-RateLimit-Reset-After` within the same 1-second to 15-minute cap.

Alert webhook deliveries time out after **30 seconds** (**10 seconds** for
**Test** sends), with a **5-second** DNS lookup timeout and **10-second** TCP
dial timeout. Pulse also limits each webhook URL to **10 requests per minute**.
Queued deliveries past that local cap wait until the minute resets. Email
destinations that reach their own per-minute limit wait in the same way. The
wait is not a failure and does not use up a retry attempt.

| Observed failure | Automatic queue behaviour |
| --- | --- |
| Authentication, configuration or rejected request (most HTTP 4xx, including 400, 401 and 403) | No automatic retry of the same request. Pulse keeps the failure unless it splits a rejected group as described below. |
| HTTP 408, 421, 423, 425 or 429; HTTP 5xx; connectivity or unknown failure | Can retry with backoff while the saved attempt budget remains; exhaustion retains a terminal failure. |
| TLS failure (certificate trust, expiry, hostname or HTTP-on-HTTPS mismatch) | Stops as soon as this failure is classified, even with attempts left. Retains the delivery as a terminal failure. Fix the server certificate or TLS settings rather than retrying, and do not disable verification. |

**Rejected groups.** From `v6.12.0`, if a receiver rejects a grouped webhook
with HTTP 400, 413 or 422, Pulse splits the group and sends the smaller parts.
That way, other alerts can still get through. A rejected single alert stops
immediately. After eight splits across the original group, any part still
rejected stops as a terminal failure. Check **Alerts → Notifications** to see
which parts failed before you retry.

[rejections]: WEBHOOKS.md#retries-and-retained-failures

HTTP responses map to failure classes directly: `401`, `403`, and `407` record
`authentication`, `402` records `configuration`, `408` and `421` record
`connectivity`, `423`, `425`, and `5xx` record `server_error`, `429` records
`rate_limited`, and other `4xx` statuses record `rejected`. Immediate
non-retryable TLS classification applies across webhooks, email/SMTP, and
Apprise. Webhook and email destinations have no Skip TLS Verify setting (only
Apprise HTTP provides one).

A terminal failure means **no further automatic retry**. It does not confirm
delivery. Pulse keeps the attempt in **Alerts → Notifications**.
**Failure causes** lists the most frequent cause first. Open **Delivery
details** to see what to check. **Not retried** marks authentication, TLS,
configuration and rejection errors. Fix the cause before retrying.

Select a cause in the warning to filter the list. The counts cover the last
seven days.
The **All causes** menu in **Recent delivery activity** counts only
the attempts in the log. Each attempt shows the destination, timestamp,
failure class and HTTP status.

**Failures & retries** puts current failures first. **All** shows attempts
and held or deferred notifications, newest first. Use **Held & deferred**,
**Sent** or **Cancelled** to narrow the list. If nothing matches, select
**Show all activity**.

- **Failed** shows the same cause as **Delivery rehearsal** and the number
  of attempts after a retry. A refusal that stops on the first attempt shows
  **Not retried**. Open **Technical details** for the error and repeated advice.
- **Held** and **Deferred** show the alert type and why Pulse is waiting.
  **Recent delivery activity** and **Alerts → Overview** use the same
  reasons, including **Snoozed**, **Grouped under primary alert**,
  **Awaiting backup check**, **Maintenance window**, **Resource muted**,
  **Resource retired**, **Expected offline**, **Container runtime muted**
  and **Flapping**. For flapping, check when the pause ends.
- Expand a group to see every alert ID in that delivery.

**Rehearse alert delivery** shows **In progress** even when closed. Open it
to check the severity. Choose **Send recovery and finish rehearsal** to end
the run.

A pending or held delivery is not a terminal failure.
Quiet hours and other delivery policies can postpone it. There is no fixed
delivery deadline promised by the attempt count.

When a later live alert or recovery succeeds for the **exact same saved
destination configuration**, Pulse can automatically re-queue up to 25 recent
(24-hour) retryable retained failures for that destination once, subject to a
five-minute cooldown per destination. Authentication, configuration, rejected
and TLS failures, edited destinations, rehearsals and deliveries older than 24
hours are not automatically re-queued. A successful **Test** does not trigger
this recovery either.

Alert-webhook response text is deliberately withheld from delivery errors,
logs and Test summaries because receivers can echo credentials or alert content.
Pulse drains at most 1 MiB of each webhook response body (`WebhookMaxResponseSize`)
to record bounded byte-count metadata without storing the text.
Withholding is not a delivery verdict: retain the HTTP status and failure class.
For read failures, bounded byte counts and safe use of existing receiver records,
follow the [withheld-response guidance](TROUBLESHOOTING.md#webhook-response-body-is-withheld).
Do not enable Debug or replay a request to obtain the hidden text.

Delivery activity masks recognised URL credentials, not all private information.
Older records and other error sources can retain provider text or private
infrastructure details; they are not retroactively scrubbed. Keep full errors
and screenshots private; follow the [delivery evidence precautions](TROUBLESHOOTING.md#recover-retained-delivery-failures)
before sharing a manually redacted excerpt. A `REDACTED` marker is not proof
that the remaining text is safe to post.

Before choosing **Retry retained deliveries** or **Dismiss retained failures**,
follow [retained-failure recovery](TROUBLESHOOTING.md#recover-retained-delivery-failures).
Both actions open an inline confirmation panel (**Confirm retry** / **Cancel**
or **Confirm dismiss** / **Cancel**) showing the retained-failure count before
running. When non-retryable causes are present, the retry confirmation also
warns that retained deliveries keep the settings saved at queue time and should
be dismissed if you updated destination settings inside Pulse. When
rate-limited deliveries are queued, it advises waiting for provider rate limits
to clear before retrying. **Retry retained deliveries** acts on all retained terminal failures,
not just one webhook, and keeps their original destination settings. A
successful **Test** uses current settings and
does not validate or resend those saved deliveries. Do not repeat tests or
batch retries to diagnose rate limiting. A receiver can see a duplicate if an
earlier request was accepted but Pulse did not receive its response; preserve
[receiver deduplication](#receiver-correlation-and-deduplication).

Turning off the global **Send notifications** switch holds pending alert
deliveries. When it is on again, alerts that are still open are sent once and alerts
that cleared unsent are not. Disabling or removing a
destination can block queued work, but **does not recall a request already in
flight**, revoke a provider credential or delete the receiver's copy. Follow
the [pause and cancellation limits](TROUBLESHOOTING.md#pause-and-cancellation-limits)
before treating a paused banner or cancelled row as containment. Alert delivery
controls do not stop the separate [audit forwarding route](#-audit-webhooks-probusinesslegacy-procloud).

### Correlation and signatures

**Correlation header.** Alert webhooks carry `X-Pulse-Event-ID` in the form
`<alertID>:<event>` (e.g. `a1b2c3:alert`, `a1b2c3:resolved`). Retries retain it,
but later occurrences, severity changes and reminders can share it too. A group
is ordered most severe first, then oldest first, and uses the ID of its first
alert, not a unique ID for every member or batch. PagerDuty groups keep the
order in which the alerts arrived, so an open incident keeps its key. **Do not
deduplicate permanently on this header or on alert ID and event alone:** doing
so can silently discard a later incident or a changed group. See
[receiver correlation and deduplication](#receiver-correlation-and-deduplication).
Alert-derived HTTP headers (`X-Pulse-Event-ID`, and `Title` on ntfy deliveries)
percent-encode control bytes other than tab and deterministically shorten
values over 2,048 bytes with a SHA-256 suffix so an unusual or oversized
identifier cannot reject an entire grouped delivery.

**Signed deliveries.** Set a `signingSecret` on the webhook config to enable HMAC signing. Signed requests carry:

- `X-Pulse-Timestamp`: Unix seconds at send time.
- `X-Pulse-Signature`: `v1=` + hex HMAC-SHA256 over `timestamp + "." + body`, keyed with the shared secret.

Verify before parsing the JSON or performing any action. Read the original body
as bytes and the complete `X-Pulse-Timestamp` and `X-Pulse-Signature` header
values; reject missing or duplicate signing headers. Do not re-serialize JSON,
trim the body, or trust a timestamp from the payload instead of the header.

This Python example accepts timestamps within five minutes of the receiver's
clock, rejects malformed headers, and compares the HMAC in constant time. Keep
both machines' clocks synchronised. Load the shared secret from private receiver
configuration, not from the request, a command argument or a log. Pulse trims
surrounding whitespace from its configured secret; the verifier does the same.
An empty secret must never authenticate a request.

```python
import hashlib
import hmac
import re
import time

MAX_SKEW_SECONDS = 300


def verify(secret: str, timestamp: str, body: bytes, signature: str) -> bool:
    secret = secret.strip()
    if not secret or not isinstance(body, bytes):
        return False
    if not isinstance(timestamp, str) or re.fullmatch(r"[0-9]{1,12}", timestamp) is None:
        return False
    if not isinstance(signature, str) or re.fullmatch(r"v1=[0-9a-f]{64}", signature) is None:
        return False
    if abs(time.time() - int(timestamp)) > MAX_SKEW_SECONDS:
        return False
    expected = "v1=" + hmac.new(
        secret.encode(), timestamp.encode() + b"." + body, hashlib.sha256
    ).hexdigest()
    return hmac.compare_digest(expected, signature)
```

A time window rejects old captures, **not every replay**: the same signed
request can arrive more than once within that window, and Pulse signs each
retry with its current send time. After verification, deduplicate atomically
using the [receiver rules below](#receiver-correlation-and-deduplication),
not the signature, send timestamp or alert ID alone. An `alert` and its later
`resolved` are different events, not duplicates. The `X-Pulse-Event-ID` header is a useful
correlation hint, but is **not covered by this HMAC**: do not let a changed
header bypass deduplication of an otherwise identical signed event. The sample
PSA payload below includes each member's occurrence identity for this purpose. A valid HMAC
establishes integrity, not that processing succeeded; retain your receiver's
normal durable processing and retry handling. Never log the secret or full
credential-bearing request while diagnosing a rejection.

The webhook form has no field for the secret, so set it through the API. Editing the webhook in the form afterwards keeps it. List responses mask the secret, and an update that echoes the masked placeholder keeps the stored one.

```http
POST /api/notifications/webhooks
Content-Type: application/json

{
  "name": "PSA Bridge",
  "url": "https://psa.example.com/inbound/pulse",
  "service": "generic",
  "enabled": true,
  "signingSecret": "<random 32+ byte secret>"
}
```

### Resolved does not always mean recovered

When a linked Pulse agent takes over a node metric, the node's open alert can
close with reason `moved_to_agent` even while its last reading is above the
threshold. The event is still `resolved` so integrations can close the old
occurrence, but **this is not a recovery**. Record it as moved, not healthy;
check the successor agent's current reading and alert policy separately.
Do not assume that the successor has already fired an equivalent alert.

The [full PSA template](#sample-psa-payloads) below includes each member's
`resolutionReason`, `successorResourceId` and `successorName`. For a member
without a resolution, these strings are empty: the sender treats that close
as an ordinary recovery, not proof that every metric or workload is healthy.
On a firing event they are not recovery evidence at all.

Use the reason on **each member**, not just the primary alert or the batch's
`notRecovered` flag. A group can contain both moved alerts and ordinary
recoveries. The flag identifies known non-recovery closes, but `false` is not
an independent health verdict. Retain an unknown non-empty reason or missing
fields from an older/custom payload for reconciliation; do not silently map
them to healthy. An absent successor identity does not justify guessing from
a display name. Keep the original occurrence and any successor separate.

### Receiver correlation and deduplication

Keep ticket correlation separate from suppressing repeated processing:

- Scope durable receiver records to the **configured sender and destination**
  and tenant, not just a resource name or alert ID. Read identity from the
  authenticated payload's fields after verifying the request; retain it across
  receiver restarts. The tenant field is context, not permission to act in an
  arbitrary account.
- For normal queued firing and recovery notifications, use each member of
  `{{.Alerts}}`, not only the primary `{{.ID}}`. The [full PSA template below](#sample-psa-payloads)
  includes each member's `alertId` and full-precision UTC `startedAt`. These
  identify its observed occurrence; a later start with the same ID must be
  processed as a new occurrence. Firing and recovery use the same occurrence
  record, so an old delayed recovery must not close a newer incident.
- For a `resolved` event, inspect each member's [resolution reason](#resolved-does-not-always-mean-recovered).
  Close a moved occurrence as moved, not recovered, and keep unknown or
  incomplete outcomes for reconciliation. Do not mark an entire mixed group
  healthy from its event name or primary summary.
- Within that record, handle `event` **and severity**. A warning becoming
  critical is an update, not a duplicate warning. Decide explicitly whether
  reminders update the existing ticket; do not create another ticket for each
  retry or discard a severity increase. Group membership can change without
  changing the header: process every member, even when the primary is unchanged.
- The primary `{{.StartTime}}` string has only whole-second precision. Member
  `StartTime` values in `{{.Alerts}}` are Go times and can be formatted with
  fractional seconds as below. Do not assume the shorter string is universally
  unique. A test or legacy payload can lack member identity; keep incomplete or
  ambiguous events for reconciliation rather than silently treating them as
  duplicates. **Test** alone does not validate this lifecycle.
- Commit receiver state and the ticket action atomically, or use your ticket
  system's durable idempotent operation. Do not mark an event processed before
  its action succeeds. Exact signed-byte replays can be rejected separately,
  but a queue retry may render a new body or send timestamp: hashing those alone
  is not logical-event deduplication. There is no universal exactly-once key in
  this legacy header.

Validate in an authorised test environment with firing, retry, warning-to-critical,
recovery, recurrence of the same condition, a changed multi-alert group and
a mixed moved/recovered close.
Check actual tickets and receiver restart behaviour before enabling automatic
actions. Do not cause a production outage or notification storm for this test.

## 🛡️ Security

- **Private IPs**: By default, webhooks to private IPs are blocked, and the delivery fails as a configuration problem. To allow a receiver on your own network, add its address or range, such as `192.168.1.0/24`, to **Allowed Private IP Ranges for Webhooks** under **Settings → System → Network → Webhook Security**, then save. Cloud instance metadata and credential endpoints (`169.254.169.254`, `169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`, `168.63.129.16`, `metadata.google.internal`, and `metadata.goog`, including trailing-dot hostnames, DNS answers, and IPv6 transition addresses that embed them) are refused ahead of the allowlist whatever it contains. A URL that names a link-local address (`169.254.0.0/16` or IPv6 link-local) directly is also refused whatever the list contains, but a hostname whose DNS answer is link-local is treated like other private addresses. Do not add link-local ranges to the list.
- **A receiver on the Pulse machine itself**: Add `127.0.0.1` under **Webhook Security**, then use `http://localhost:<port>` or `http://127.0.0.1:<port>`. When `localhost` also resolves to the IPv6 address `::1`, Pulse still sends to `127.0.0.1`. A receiver that listens only on `::1` needs `::1` added as well. In Docker, `localhost` is the Pulse container itself, so a receiver running elsewhere on the host needs an address the container can reach.
- **Headers**: Add custom headers (e.g., `Authorization: Bearer ...`) in the webhook config. Custom headers are sent as static values: Pulse does not expand Go template placeholders (`{{...}}`) in custom headers and skips any header whose value contains `{{`. Use URL templates (which evaluate `{{...}}` with helpers such as `urlquery` and `urlpath`) or the payload template when you need per-alert values. Pulse sets `X-Pulse-Event-ID` (and `X-Pulse-Timestamp` and `X-Pulse-Signature` when `signingSecret` is configured) after custom headers, so custom headers cannot override them.
- **Signing**: Prefer `signingSecret` (above) over bare bearer headers when the receiver supports verification — it authenticates the payload itself, not just the connection.
- **Saved headers and custom fields**: Masked values in custom headers and custom fields stay preserved only while editing the same webhook URL origin. Changing the webhook address to a different scheme, host, or port requires entering those saved values again. A masked `signingSecret` can still be kept across URL edits because it only signs the payload and is never sent to the receiver.
- **Same-origin redirects**: Alert webhooks follow redirects only within the same scheme, host, and port, stopping on a third redirect (at most 2 redirects across 3 requests). Cross-origin redirects fail immediately as configuration errors without forwarding alert bodies, custom headers, or signatures. A redirect that would drop the message (HTTP 301, 302 or 303) also fails, so a login page cannot make an alert look sent. A redirect must use HTTP 307 or 308. Apprise HTTP endpoints follow the same rule. When a reverse proxy redirects `http://` to `https://` or to another host or port, update the saved destination to the final URL directly.
- **Outbound HTTP/HTTPS proxies**: Alert webhooks and Apprise HTTP requests deliberately ignore `HTTP_PROXY` and `HTTPS_PROXY` and dial pinned resolved IP addresses directly so an outbound proxy cannot bypass private-IP SSRF checks. Ensure the Pulse host has a direct network route to the receiver, and allowlist private targets in **Settings → System → Network → Webhook Security** when intended.

## 🧾 Audit Webhooks (Pro/Business/legacy Pro+/Cloud)

Audit webhooks forward recorded security events, such as logins and settings
changes, to an authorised receiver. They are separate from **Alerts →
Notifications**: alert templates, signing secrets, retry policies and delivery
activity do not configure or describe this sender.

Delivery requires the `audit_logging` capability and a supporting runtime
(included on Pro, Business, legacy Pro+, Cloud, MSP, and Enterprise/custom
licenses). On Community installs, **Settings → Security → Audit Webhooks**
remains visible in Settings as a locked preview for discovery without adding
prompts to monitoring pages. An active licence on the public Community runtime
does not enable these hooks (`audit_logging` is blocked with
`paid_runtime_required`). If the panel says **Pulse Pro runtime required**, use
its **Switch to Pulse Pro** button to open **Settings → System → Plans &
Billing** (`/settings/pulse-intelligence/billing/plan`, **Plan** tab) to use
**Switch this install to Pulse Pro** (systemd or Proxmox VE LXC), **Switch this
container to Pulse Pro** (Docker), or **Open Pulse Pro downloads**
(`https://pulserelay.pro/download.html`) on deployments the Plan tab cannot
switch (see
[Switching from Community to the Pulse Pro Runtime](AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime)).
Your data and settings stay as they are. Do not buy another licence or reset
data to clear the gate.

### Setup
1. Sign in as an instance administrator (not a non-instance organization owner or
   admin) and open **Settings → Security → Audit Webhooks** in the intended
   organisation. Configuration is organisation-scoped, while access stays
   instance administration.
2. Add a receiver you control, using HTTPS with valid certificate trust, for
   example `https://audit.example.com/ingest/pulse`. This is a placeholder, not
   a destination to send real events to. Audit delivery blocks loopback,
   private/reserved IPs (`RFC 1918`, `fc00::/7`, link-local, `0.0.0.0/8`),
   IPv6 transition addresses (NAT64, 6to4, Teredo, ISATAP) embedding blocked
   IPv4 destinations, internal/metadata hostnames, and public names resolving to
   those addresses. It does not apply Pulse Cloud's tenant-only special-use
   block, so a non-metadata receiver in `100.64.0.0/10` (such as Tailscale)
   remains deliverable. See
   [Audit Webhook Destination Rules](AUDIT_LOGGING.md#audit-webhook-destination-rules).
   The alert-webhook private-network setting does not relax this audit
   restriction. Do not bypass it by changing DNS, TLS verification or network
   isolation. A private-only SIEM needs a separately secured, authorised
   ingress design.
3. Saving the URL is configuration acceptance, not a delivery test. Check the
   receiver against an already-recorded event during normal operation. Do not
   create failed logins, change roles or trigger an alert just to test delivery.

The API configuration route is `/api/admin/webhooks/audit`. It requires
instance **administrator access** (with RBAC `admin` permission on
`audit_logs`) and the `audit_logging` licence capability, with both
`settings:read` and `settings:write` for GET, and `settings:write` for updates (`POST` or `PUT`). API tokens bound to
a non-default organisation are refused with HTTP `403` (`Admin privileges
required`), even with `settings:read` or `settings:write`, so programmatic
updates for a non-default organisation need an instance-wide token paired with
`X-Pulse-Org-ID`. Its write body is a **complete URL list**, not an append
operation. Prefer the signed-in UI and do not copy bearer tokens or session
cookies into commands, URLs or reports.

### Delivery and missing events

Audit forwarding is **best effort**, not guaranteed delivery of every event.
Each destination has its own in-memory queue, which holds at most 1,000 events
and drops new events when full, so a receiver that is down does not hold back
the others. A restart does not replay a queue from stored history. Each event gets
up to four attempts (the initial request plus three retries), with waits of
1, 5 and 30 seconds and a 30-second request timeout. These bounds are not a
total delivery deadline. Only an HTTP 2xx response counts as send success; it
does not prove the receiver verified or durably stored the event.

Three workers deliver to each destination concurrently, so receivers must tolerate duplicates
and out-of-order arrival. After the attempts are exhausted there is **no audit
dead-letter queue or automatic history replay**. Alert **Recent delivery
activity**, **Dismiss** and **Retry** do not recover audit deliveries. Removing
an endpoint changes future routing; it is not a guaranteed cancellation of a
request already in flight.

For a missing event, reconcile the intended organisation's retained audit
history, a bounded local sender error and the receiver's own record. Absence at
the receiver is not proof that the action was never recorded. A history query
error is not an empty history. Use [private, filtered audit reads and exports](AUDIT_LOGGING.md#viewing-audit-events)
when authorised, not a broad export or a production replay. Preserve keys and
history; do not restart or clear data to make the discrepancy disappear.

### Security
The POST envelope contains `event` (`audit.` plus the event type), `timestamp`
and `data` (the recorded event). Its event ID is `data.id`, also sent as
`X-Pulse-Event-ID`; keep receiver deduplication scoped to the originating
instance/organisation. Event IDs and headers alone do not authenticate a sender.

When signing was available at capture, the signature is **`data.signature`**,
not a top-level payload field. It authenticates the signer's canonical event
fields, **not the raw POST body**; the alert webhook `X-Pulse-Signature`
timestamp/body verifier above is not an audit verifier. Events captured without
signing can omit this field. Retain unsigned, failed or unknown verification
outcomes rather than treating them as authenticated events or as proof of
tampering. A valid signature does not establish complete history, freshness or
freedom from replay. Use the [stored-event verification guidance](AUDIT_LOGGING.md#tamper-detection)
and the signature format supported by the originating version before a receiver
acts on an event.

The default encrypted key is at **`audit/.audit-signing.key`** relative to the
instance or organisation data directory, alongside the audit store, and needs
its matching `.encryption.key`. A runtime can use a different audit directory
or a managed signing key; follow [its actual storage configuration](AUDIT_LOGGING.md#storage),
not a guessed root path. Do not copy an encrypted key into a raw-body HMAC
recipe, disclose keys or reset them to fix delivery. There is no
`PULSE_AUDIT_SIGNING_KEY` override.

Audit events can contain users, IPs, paths and private details; endpoint URLs
and sender errors can contain ingest secrets. Keep raw payloads, full URLs,
headers and logs private. Share only a locally reviewed, redacted excerpt.

## 🏢 Provider-hosted MSP webhooks

See [MSP.md](MSP.md) for the full provider operations guide (topology, ingress isolation, reports).

Provider-hosted MSP runs one isolated Pulse runtime per client workspace. That means alert routes and webhook destinations are configured inside the client runtime, not in one shared cross-client alert table. A webhook for Client A only sees Client A alerts because Client A has its own Pulse runtime, data, tokens, and notification config.

Built-in webhook templates include **HaloPSA** (`halopsa`), **ConnectWise PSA** (`connectwise`), Gotify, PagerDuty, Slack, and Generic. HaloPSA and ConnectWise PSA templates include alert and resolved ticket payloads with client/tenant tagging so tickets route to the right customer board. Use the Generic webhook for other PSA or ITSM tools that accept custom inbound payloads. This is webhook routing, not a bespoke PSA integration.

Typical MSP setup:

1. Open the client workspace from Pulse Account.
2. Add that client's notification destinations in **Alerts → Notifications**.
3. Use HaloPSA, ConnectWise PSA, Gotify, PagerDuty, Slack, or Generic depending on where the client or provider team wants alerts to land.
4. Keep each destination scoped to the client runtime so alert payloads and resolved events never cross into another client's workflow.

## 🏢 Multi-tenant organization integrations

In shared-process multi-tenant mode (self-hosted with `PULSE_MULTI_TENANT_ENABLED=true` and an Enterprise license with the `multi_tenant` capability) alerts and notification destinations are isolated **per organization**. Every alert and webhook request resolves an organization and operates only on that org's own alert state and webhook config.

Use this for one owner separating internal sites, departments, teams, or environments. It is not the canonical Pulse MSP model for separate customer businesses; MSP uses isolated client workspaces with their own runtime boundaries.

### Select the organisation without widening access

**Selection is not authorisation.** Pulse selects a request's organisation in
this order, then checks whether the authenticated user or token may access it:

1. An explicit `X-Pulse-Org-ID` header.
2. Otherwise, the `pulse_org_id` browser cookie.
3. With neither present, a token bound to exactly one organisation selects it.
4. Otherwise, the `default` organisation; this is not permission to access it.

A header or cookie takes precedence over automatic token selection, but does
not change the token's binding. A token supplied alongside a signed-in browser
session is checked as that token: the user's administrator access does not
widen it. A token bound to several organisations needs an explicit selection
when targeting a non-default organisation; Pulse does not guess which one.

For the UI, use the **Org Switcher** and confirm the ID in **Settings →
Organization → Overview**, not just a similar display name. For automation,
use a token bound to the intended organisation with only the required scopes.
Keep authentication in a [private header file](API.md#api-token-recommended);
do not copy browser cookies, CSRF tokens or credentials into commands. If you
supply `X-Pulse-Org-ID`, it must name an organisation the token already allows.

| Existing response | What to check before another change |
|---|---|
| `400 invalid_org` | Confirm the Pulse instance and exact organisation ID. An ID from another installation is not a destination on this one. |
| `403 access_denied` | Check the selected header/cookie and the token's organisation binding, or the signed-in user's membership. Adding scopes does not grant access to another organisation. |
| `403 default_org_access_denied` | A signed-in user without an API token targeted `default` in shared-process multi-organisation mode without instance-administrator authority or explicit `default` membership. Switch to an organisation the user belongs to, or have an instance administrator grant `default` access. |
| `403 org_suspended` | The organisation is suspended or pending deletion. Stop the integration change. Renaming or re-enrolling it does not restore access. Only the administrator of the Pulse service can lift a suspension. |

Read the error code and message locally: HTTP `403` alone does not distinguish
organisation access from a missing scope or another gate. Do not replace a
scoped token with an unrestricted one to clear the error. Keep complete
webhook responses and configuration private; share only a locally reviewed,
redacted error and consistent aliases if help is needed.

### Wiring organization alerts into external systems

There are two integration models. The push model is usually the right fit when tickets or incidents should open and close automatically.

**Push (recommended): one outbound webhook per organization.** Create a
**Generic** webhook for each organization and point it at your external system's
inbound endpoint (an ITSM/PSA inbound webhook, an email connector, or middleware
that opens service tickets). Shape the JSON with a [custom template](#-custom-templates)
to match the receiving system's schema. The bridge can open or update a ticket
on `alert` and close that occurrence on `resolved`, subject to the [delivery
conditions above](#-delivery-contract) and its [resolution reason](#resolved-does-not-always-mean-recovered).
Do not label a moved close as recovery. Add authentication as a custom header
in the settings form; keep its value private.

Configure it from the UI (**Alerts → Notifications → Add Webhook**) in the
intended organisation as an instance administrator or an owner/admin of that
organisation. The HTTP example below describes the API contract, and its
authentication values are placeholders rather than a command to paste into a
terminal. Because notification destinations hold reusable webhook URLs and
credentials, `/api/notifications/*` refuses API tokens bound to a non-default
organisation with HTTP `403` (`Admin privileges required`) whatever scopes they
hold. Programmatic creation for a non-default organisation therefore requires an
**instance-wide** (non-org-bound) token with `settings:write` paired with
`X-Pulse-Org-ID: <orgID>`. Keep the receiver's own credential private too, as it
is not a Pulse API token.

```http
POST /api/notifications/webhooks
X-Pulse-Org-ID: acme-corp
Authorization: Bearer <token with settings:write>
Content-Type: application/json

{
  "name": "ConnectWise (Acme)",
  "url": "https://psa.example.com/inbound/pulse",
  "method": "POST",
  "service": "generic",
  "enabled": true,
  "headers": { "Authorization": "Bearer <psa-token>" },
  "template": "{\"summary\":\"{{.Level | jsonString}}: {{.ResourceName | jsonString}} {{.Message | jsonString}}\",\"event\":\"{{.Event | jsonString}}\",\"alertId\":\"{{.ID | jsonString}}\",\"startedAt\":\"{{.StartTime | jsonString}}\"}"
}
```

The exact ticket fields differ by platform (ConnectWise, Autotask, Halo, and
others each expect their own inbound shape), so map the template to your
platform's contract. This short example carries only the primary alert and a
whole-second start. For a bridge handling real grouped notifications, use the
member-aware template below; do not use the short example as an exactly-once key.

### Sample PSA payloads

Use this extended template only with a Pulse version that exposes
`NotRecovered` and member `Resolution`; **v6.5.0 does not have these fields**.
Consult the help bundled with your installed version before replacing a
working template. If rendering reports a missing field, leave failed deliveries
retained rather than retrying the batch or removing the reason fields and
treating every close as recovery. A newer guide on the website does not establish
that its supporting software has been released.

A fuller template for normal queued firing and recovery notifications includes
tenant context and every member's occurrence, severity, condition and close reason. The
primary fields remain convenient summary context, **not the whole batch**:

```json
{
  "event": "{{.Event | jsonString}}",
  "notRecovered": {{.NotRecovered}},
  "alertId": "{{.ID | jsonString}}",
  "messageKey": "{{.MessageKey | jsonString}}",
  "severity": "{{.Level | jsonString}}",
  "alertType": "{{.Type | jsonString}}",
  "tenantId": "{{.TenantID | jsonString}}",
  "tenantName": "{{.TenantName | jsonString}}",
  "resource": "{{.ResourceName | jsonString}}",
  "resourceType": "{{.ResourceType | jsonString}}",
  "node": "{{.Node | jsonString}}",
  "summary": "{{.Message | jsonString}}",
  "value": {{.Value}},
  "threshold": {{.Threshold}},
  "startedAt": "{{.StartTime | jsonString}}",
  "duration": "{{.Duration | jsonString}}",
  "alertCount": {{.AlertCount}},
  "alerts": [{{$comma := ""}}{{range .Alerts}}{{if .}}{{$comma}}
    {
      "alertId": "{{.ID | jsonString}}",
      "startedAt": "{{.StartTime.UTC.Format "2006-01-02T15:04:05.999999999Z07:00" | jsonString}}",
      "severity": "{{.Level | jsonString}}",
      "alertType": "{{.Type | jsonString}}",
      "resourceId": "{{.ResourceID | jsonString}}",
      "resource": "{{.ResourceName | jsonString}}",
      "summary": "{{.Message | jsonString}}",
      "resolutionReason": "{{with .Resolution}}{{.Reason | jsonString}}{{end}}",
      "successorResourceId": "{{with .Resolution}}{{.SuccessorResourceID | jsonString}}{{end}}",
      "successorName": "{{with .Resolution}}{{.SuccessorName | jsonString}}{{end}}"
    }{{$comma = ","}}{{end}}{{end}}
  ]
}
```

An abridged primary summary for a **critical** alert (the template also emits
the `alerts` member array):

```json
{
  "event": "alert",
  "alertId": "f3a9c2d1",
  "severity": "critical",
  "alertType": "cpu",
  "tenantId": "client-acme",
  "tenantName": "Acme Corp",
  "resource": "web-01",
  "node": "pve1",
  "summary": "CPU usage 95.2% exceeds threshold 90%",
  "value": 95.2,
  "threshold": 90,
  "startedAt": "2026-06-10T14:03:00Z",
  "duration": "5m"
}
```

A **warning** alert is identical except `"severity": "warning"`. Map
informational levels too; a two-priority mapping does not cover every condition.

The **resolved** event retains the original member `alertId` and `startedAt`,
letting the bridge close that occurrence's ticket rather than a later incident
with the same ID. For an **ordinary recovery** (empty member `resolutionReason`),
its primary summary is shown below. A moved close instead carries
`resolutionReason: "moved_to_agent"` and successor context in the member array;
it must not produce the healthy ticket outcome shown here. Member `summary`
retains the original alert message, so use the structured reason rather than
parsing that text for recovery.

```json
{
  "event": "resolved",
  "alertId": "f3a9c2d1",
  "severity": "critical",
  "alertType": "cpu",
  "tenantId": "client-acme",
  "tenantName": "Acme Corp",
  "resource": "web-01",
  "node": "pve1",
  "summary": "CPU alert for web-01 on pve1 has cleared",
  "value": 95.2,
  "threshold": 90,
  "startedAt": "2026-06-10T14:03:00Z",
  "duration": "22m"
}
```

For ConnectWise specifically, point the webhook at a ConnectWise inbound API
callback (or middleware that calls the ConnectWise REST API). Map each member's
severity to ticket priority and the tenant to your configured company. Combine
[`signingSecret`](#-delivery-contract) with the [receiver correlation rules](#receiver-correlation-and-deduplication),
not header-only deduplication. Verify your platform's processing and recovery
behaviour before treating the bridge as production-ready.

**Pull (poll): org-scoped read API.** Issue a `monitoring:read` token bound to each organization and poll that org's alerts. Send `X-Pulse-Org-ID` (or rely on the org-bound token) so you get only that organization's data:

- `GET /api/alerts/active` — currently firing alerts for the org.
- `GET /api/alerts/history` — historical alerts for the org.

To acknowledge or clear from the PSA side, use a `monitoring:write` token: `POST /api/alerts/acknowledge` and `POST /api/alerts/clear`.

### Scope and targeting summary

| Action | Endpoint | Authority & Scope |
|--------|----------|-------------------|
| Create per-org webhook | `POST /api/notifications/webhooks` | Instance or org admin session, or instance-wide token with `settings:write` (non-default org-bound tokens receive `403`) |
| Update / delete per-org webhook | `PUT` / `DELETE /api/notifications/webhooks/<id>` | Instance or org admin session, or instance-wide token with `settings:write` (non-default org-bound tokens receive `403`) |
| List per-org webhooks | `GET /api/notifications/webhooks` | Instance or org admin session, or instance-wide token with `settings:read` or `settings:write` (non-default org-bound tokens receive `403`) |
| Read active / historical alerts | `GET /api/alerts/active`, `GET /api/alerts/history` | Signed-in user, or org-bound/instance-wide token with `monitoring:read` |
| Acknowledge / clear alerts | `POST /api/alerts/acknowledge`, `POST /api/alerts/clear` | Signed-in user, or org-bound/instance-wide token with `monitoring:write` |

Target a non-default organization on `/api/notifications/*` with an
instance-wide API token and `X-Pulse-Org-ID: <orgID>` (or use the UI with an
instance or organization admin session). On `/api/alerts/*`, you can target an
organization with either `X-Pulse-Org-ID: <orgID>` or an org-bound API token.
See [API.md](API.md) for the full endpoint and token reference.
