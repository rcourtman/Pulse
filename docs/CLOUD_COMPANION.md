# Hosted Cloud Companion

Hosted Cloud Companion adds two external safety nets to a self-hosted Pulse instance without moving your monitoring data to the cloud:

1. **Off-site dead-man watchdog:** sends an alert from outside your network if your Pulse server, power, or ISP goes down longer than your chosen grace window, and sends a recovery notice when the connection returns.
2. **Zero-config browser remote access:** opens your Pulse dashboard in any browser over HTTPS without opening inbound router ports, setting up dynamic DNS, or running a VPN.

Open it from **Settings → System → Cloud Companion** (`/settings/system-cloud-companion`) when your build includes the Cloud Companion preview.

## Why off-site alerting matters

A self-hosted monitor cannot alert you when the server running it loses power, freezes, or loses its internet connection. Cloud Companion solves that failure domain by watching your Pulse server's outbound tunnel from an independent hosted relay (`relay.pulserelay.pro`).

## How it works and what stays local

Your Pulse server keeps all metrics, logs, alerts, and credentials on your own machine. Cloud Companion opens a single outbound TLS connection from Pulse to the hosted relay:

- No inbound firewall ports or port forwarding are required.
- Saving either **Enable off-site outage watchdog** or **Allow authenticated browser remote access** automatically enables the outbound relay tunnel and generates the instance's relay identity keypair if one is not already present.
- The relay tracks only whether your outbound tunnel is online, your configured grace window, and your off-site webhook destination so it can fire an outage alert when your server stops checking in.
- Stored webhook URLs are write-only in the UI. After saving, Pulse displays only the destination hostname so webhook tokens and secrets are never sent back to the browser.
- The hosted relay never stores your infrastructure metrics, guest inventories, or Pulse passwords.

## Set up the off-site dead-man watchdog

1. Go to **Settings → System → Cloud Companion** (`/settings/system-cloud-companion`).
2. Turn on **Enable off-site outage watchdog**.
3. Choose an **Offline grace window** (`1 minute`, `2 minutes`, `5 minutes`, `15 minutes`, `30 minutes`, or `1 hour`). Five minutes (`300` seconds) is the default to avoid false alarms during quick router reboots or Pulse upgrades. API requests normalize custom values into the `60`–`86400` second range.
4. Choose a **Webhook payload format** that matches your notification tool:
   - **Generic JSON webhook** (`generic`, default): paste any public HTTPS endpoint that accepts JSON `POST` payloads.
   - **Discord webhook** (`discord`): paste a Discord channel webhook URL (`https://discord.com/api/webhooks/...`).
   - **ntfy topic URL** (`ntfy`): enter your topic URL (for example `https://ntfy.sh/your-private-topic` or your own HTTPS ntfy server).
   - **Slack webhook** (`slack`): paste a Slack incoming webhook URL (`https://hooks.slack.com/services/...`).
5. Enter an **Instance label** (up to 80 characters, for example `Homelab PVE` or `Office Cluster`) so alerts identify which site went offline.
6. Enter the destination in **Off-site HTTPS webhook URL**, click **Save Cloud Companion settings**, and once the status card shows **Connected to Cloud Companion relay**, click **Send off-site test alert** to verify delivery from the hosted relay (**Send off-site test alert** stays disabled until a webhook is saved and the tunnel is connected).
7. To clear the destination later, click **Remove saved webhook**, which removes the stored URL and pauses the off-site watchdog.

### Webhook security rules

Pulse and the hosted relay enforce strict outbound destination checks:

- Only public `https://` URLs up to `2048` characters are accepted. Embedded URL credentials (`user:pass@`) are rejected.
- Plain `http://`, `localhost` (and `*.localhost`), `.local` and `.internal` hostnames, cloud metadata hostnames (`metadata.google.internal`, `metadata.goog`, with or without a trailing dot), cloud metadata and credential IPs (`169.254.169.254`, `169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`, `168.63.129.16`), loopback, link-local, private LAN, special-use ranges (`0.0.0.0/8`, CGNAT (`100.64.0.0/10`), `192.0.0.0/24`, benchmark (`198.18.0.0/15`), and reserved `240.0.0.0/4`), IPv6 transition addresses embedding non-public IPv4 targets, multicast, and unspecified IP targets are blocked.
- Redirects to non-public or non-HTTPS addresses are rejected.

## Use zero-config browser remote access

Browser remote access is off by default and requires explicit opt-in:

1. In **Settings → System → Cloud Companion** (`/settings/system-cloud-companion`), turn on **Allow authenticated browser remote access** and click **Save Cloud Companion settings**.
2. Click **Generate remote access link** to mint a time-limited one-time link valid for **7 days** (**One-time remote access link (shown once)**). Pulse stores only the SHA-256 hash of the token on the server.
3. Open that link on your phone or remote laptop. The relay exchanges the one-time token for an `HttpOnly` secure session cookie scoped to your instance, and Pulse still enforces your normal Pulse login on top of the relay session.
4. Generating a new link or clicking **Revoke active link** immediately invalidates the active link and ends existing remote relay browser sessions.

A browser shows one Pulse server at a time over remote access. Opening the link of a second server switches that browser to it, in every tab.

Set up a Pulse sign-in before you use browser remote access. A remote browser always has to sign in, even where Pulse allows access from its own machine without one.

## Before you update to a release candidate or stable version

While Cloud Companion is in preview, only alpha and beta versions show its settings page. Updating to a release candidate or stable version hides the page, but it doesn't turn anything off. The watchdog and browser remote access keep running with the settings you saved.

Before you update, turn off anything you don't want to keep and click **Save Cloud Companion settings**.

If you have already updated, open **Settings → Security → Pulse Mobile** and turn off **Allow Pulse Mobile connections**. This stops the watchdog and browser remote access, and it also disconnects any paired phones. If the watchdog was on, you will get one outage alert after the grace window, because the relay can't tell that you turned it off on purpose.

## Plan availability and access

Individual homelab monitoring in Pulse stays free with no host or container limits. Hosted Cloud Companion uses dedicated off-site relay infrastructure and requires the `relay` licence entitlement (available on standalone **Cloud Companion** and included with **Pulse Pro**, **Pulse Business**, continuing **Relay**, legacy **Pro+**, **Cloud**, **MSP**, and **Enterprise/custom** licences).

Self-hosted Community installs can start a **14-day free Cloud Companion trial** directly from **Settings → System → Cloud Companion** using email verification with no card required and no reinstall. When a trial expires, the hosted relay disables off-site watchdogs automatically before disconnecting so no false outage alerts fire, and the instance reverts cleanly to Community.

Managing Cloud Companion requires administrator access. Non-admin accounts see **Cloud Companion settings are read-only for this account.** Over the API, `GET /api/settings/companion` requires administrator access, `settings:read`, and the `relay` licence entitlement, while `PUT /api/settings/companion`, `POST /api/settings/companion/test-alert`, `POST /api/settings/companion/browser-token`, and `DELETE /api/settings/companion/browser-token` require administrator access, `settings:write`, and `relay`.

## Troubleshooting

- **Status shows Waiting for relay connection:** confirm your Pulse host can reach `https://relay.pulserelay.pro` over outbound TCP port `443` and that no egress firewall or TLS-intercepting proxy blocks WebSocket upgrades.
- **Test alert fails or button is disabled:** verify the webhook URL uses `https://` on a publicly reachable host, save the settings, wait until the status card shows **Connected to Cloud Companion relay**, and check the **Last delivery error** line in the status card.
- **Remote access link returns 403:** the link has expired (after 7 days), was already exchanged on another device, was revoked, or browser remote access is turned off. Generate a fresh link from **Settings → System → Cloud Companion**.
