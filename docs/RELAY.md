# Relay / Pulse Mobile

> **Pulse Mobile is being retired on 31 March 2027.** Paired phones keep working until then. Relay is no longer sold as a plan; existing Relay subscribers have Pro features at their current price. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination under Alerts, and reach the Pulse web UI away from home through your own VPN or tunnel.

Pulse Relay is the end-to-end encrypted connection between a Pulse instance and paired Pulse Mobile devices. It lets the app reach your server without exposing it to the public internet. It does not provide remote access to the Pulse web UI.

> Supported Pulse Mobile clients pair from **Settings → Security → Pulse Mobile** (`/settings/system-relay`) using a QR code or deep link and connect through Pulse Relay over an end-to-end encrypted channel.

## How It Works

```text
┌──────────┐         ┌──────────────┐         ┌──────────┐
│  Pulse    │◄──E2E──►│  Relay       │◄──WSS──►│  Pulse   │
│  Mobile   │  ECDH   │  Server      │         │  Server  │
└──────────┘         └──────────────┘         └──────────┘
```

1. Your Pulse server maintains a persistent WebSocket connection to the relay server.
2. A mobile client connects to the relay server to open an encrypted channel tunnel without sending its API token to the relay.
3. An ECDH key exchange authenticated with your Pulse server's Ed25519 identity key creates a per-channel encryption key.
4. The mobile client authenticates with its API token inside the encrypted channel, and all tunneled remote-access traffic stays encrypted end-to-end. The relay server never sees the API token or plaintext traffic and cannot impersonate a paired phone.

## Quick Start

1. Go to **Settings → Security → Pulse Mobile**.
2. Turn on **Allow Pulse Mobile connections**.
3. Use the **QR Code** or **Deep Link** to pair a supported Pulse Mobile client.
4. Your paired mobile client connects through relay.

## Requirements

- **An existing licence with the `relay` entitlement** — Relay is no longer sold.
  Existing Relay subscribers receive Pro features at their current price for as
  long as their subscription continues, including after the app retires.
- **Outbound WebSocket** — Pulse must be able to reach `relay.pulserelay.pro` (port 443).
- **No inbound ports** — you do not need to open any ports on your firewall.

## Security

Relay operates on a zero-trust transport model:

| Property | Detail |
|---|---|
| **Encryption** | Mandatory per-channel ECDH key exchange verified against the server's pinned Ed25519 identity key before any DATA frame is served |
| **Trust boundary** | The phone's `relay:mobile:access` API token is sent only inside the encrypted channel after Ed25519 verification. The relay server never sees the API token or plaintext payloads and cannot impersonate paired phones |
| **Authentication** | Per-session in-channel mobile authentication inside the encrypted tunnel |
| **Back-pressure** | Data limiters prevent channel flooding |
| **License-gated** | Requires an active licence with the `relay` entitlement |
| **Configurable** | Can be enabled/disabled at any time via Settings |
| **Audit** | Pulse Mobile relay access token creation is recorded in the audit trail. Relay connection events are written to the Pulse server log. |

## Configuration

### UI

**Settings → Security → Pulse Mobile**: toggle **Allow Pulse Mobile connections**, view the pairing QR code or deep link, and check relay status.

### Environment Variables

For headless / container deployments, two env vars override the persisted
`relay.enc` values at load time. Unset leaves the file value untouched.

| Variable | Description | Default |
|---|---|---|
| `PULSE_RELAY_ENABLED` | Enable/disable relay (`true`/`false`/`yes`/`no`/`1`/`0`). Unrecognized values are ignored. | *(unset)* |
| `PULSE_RELAY_SERVER` | Override relay server URL. Must be `ws://` or `wss://`. Invalid values are logged and ignored. | `wss://relay.pulserelay.pro/ws/instance` |

Env vars take precedence over the file at load. Saving from the UI after an
env override is active persists the env-effective state to disk, so clearing
the env var alone will not revert the change — disable in the UI too.

### Storage

Relay configuration is stored encrypted in `relay.enc` in the Pulse data directory.

## API Reference

All six routes require the `relay` licence entitlement (`HTTP 402` when unlicensed) and administrator access for browser sessions. For API tokens, `/api/settings/relay*` routes require an instance-wide token with the listed scope, while `/api/onboarding/*` routes accept either `relay:mobile:access` or `settings:read`.

| Method | Endpoint | Access & Scope | Description |
|---|---|---|---|
| `GET` | `/api/settings/relay` | Admin session or instance token (`settings:read`) | Get relay status and config |
| `PUT` | `/api/settings/relay` | Admin session or instance token (`settings:write`) | Update relay settings |
| `GET` | `/api/settings/relay/status` | Admin session or instance token (`settings:read`) | Get live relay connection status |
| `GET` | `/api/onboarding/qr` | Admin session or token (`relay:mobile:access` or `settings:read`) | Generate mobile onboarding QR code |
| `POST` | `/api/onboarding/validate` | Admin session or token (`relay:mobile:access` or `settings:read`) | Validate a mobile onboarding connection |
| `GET` | `/api/onboarding/deep-link` | Admin session or token (`relay:mobile:access` or `settings:read`) | Generate mobile deep link |

## Pulse Mobile Pairing

### iOS / Android

1. Pulse Mobile remains available for existing licences with the `relay` entitlement until **31 March 2027** (Relay is no longer sold). Enter your activation key on the authenticated [download page](https://pulserelay.pro/download.html) to get install links.
2. Open Pulse Mobile and tap **Connect to Server**.
3. Scan the QR code from **Settings → Security → Pulse Mobile** in your Pulse web UI.
4. The app connects via the relay for push notifications and secure Open Pulse handoff.

### Multiple Servers

Pulse Mobile can pair with multiple Pulse instances. Each pairing has its own encrypted channel.

## Troubleshooting

### Relay showing "Disconnected"

For an existing paired phone, inspect **Settings → Security → Pulse Mobile** without
changing it: distinguish whether relay is enabled, whether the server's relay
connection is active, and whether the affected phone connects. An active server
connection does not prove phone delivery. Relay is no longer sold; do not buy
or switch plans as a troubleshooting step. If the panel shows a licence error,
keep its exact redacted wording rather than changing the subscription.

Use the original time, Pulse server and app versions, and any existing error
or screenshot. Unknown details are valid. If logs are needed, follow the
[bounded Pulse log readers](TROUBLESHOOTING.md#inspect-notification-logs) on the
Pulse server, then review only relevant lines locally. Do not post full logs,
QR codes, pairing deep links, cookies, tokens or private server addresses.

Keep the existing pairing and configuration. Do not disable/re-enable relay,
delete a pairing, rescan a QR code, restart services or change firewall rules
merely to collect evidence. A public relay health response would not establish
that this server's WebSocket or the phone's encrypted session recovered.

### Pulse Mobile can't connect

Compare the affected phone's existing connection error with the server's
[Relay status](#relay-showing-disconnected). If another already-paired phone
works, retain that distinction; do not pair another device as a test. Preserve
the current pairing and use the existing error or redacted screenshot in the
[same support thread](TROUBLESHOOTING.md#-getting-help).

### Open Pulse handoff not loading

Keep app connectivity separate from access to the web UI: Relay connects the
app, **not the web UI**. Open the Pulse web address in the phone's browser using
your own VPN or tunnel away from home. If the browser works but the app's
handoff does not, report that distinction and the existing app error without
restarting or re-pairing.

For alerts after **31 March 2027**, add [ntfy, Gotify or Pushover](WEBHOOKS.md#-quick-setup)
under **Alerts → Notifications**. These destinations do not require Relay or
a Pulse Mobile pairing. A successful Test is not proof of ordinary alert delivery;
see [notification delivery checks](TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing).

## Using Pulse on Your Phone (Add to Home Screen)

Instead of Pulse Mobile, you can open the Pulse web UI in your phone's browser
and add it to your home screen so it launches as a standalone app window.

- **Web app manifest and icons (coming in v6.12.0):** Pulse serves
  `/manifest.webmanifest` (`application/manifest+json`, `display: "standalone"`,
  relative `start_url` and `scope` of `./`) along with `/apple-touch-icon.png`,
  `/pwa-192.png`, `/pwa-512.png`, and `/pwa-maskable-512.png` (`image/png`).
  Published releases through v6.10.0 and the v6.11.0 release line do not include
  this manifest or these icons yet.
- **Works with authentication enabled:** Pulse serves the manifest and
  home-screen icons without requiring a signed-in session, so browsers can fetch
  the app name and icon before you sign in. Your dashboard data and API routes
  keep their normal authentication rules.
- **No offline cache or push relay:** Adding Pulse to your home screen does not
  install a service worker or cache monitoring data offline. Your phone still
  needs a live connection to your Pulse server over your LAN, VPN, or HTTPS
  reverse proxy, and mobile push alerts come from an [ntfy, Gotify or Pushover](WEBHOOKS.md#-quick-setup)
  notification destination.
- **HTTPS:** Chrome and other Chromium browsers only offer to install Pulse when you open it over
  HTTPS with a certificate the phone trusts. Pulse itself works over plain HTTP.
- **Reverse proxies:** If your reverse proxy puts its own sign-in screen in
  front of Pulse, sign in to it in the same browser first. The browser then
  sends that sign-in when it reads the app name and icons.

## See Also

- [Configuration Guide](CONFIGURATION.md#relay) — environment variables
- [Security](../SECURITY.md#existing-mobile-pairings-retirement) — security for existing paired phones
- [Plans & Entitlements](PULSE_PRO.md) — feature availability by plan
