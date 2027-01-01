# 🔄 Reverse Proxy Setup

Pulse uses WebSockets for real-time updates and agent channels. Your proxy **MUST** support WebSockets on:

- `/ws`: real-time browser dashboard updates
- `/api/agent/ws`: unified agent command channel (when `--enable-commands` is enabled, authenticating via agent registration)
- `/api/agent/proxmox-proxy/ws`: read-only outbound Proxmox VE and PBS monitoring proxy (used by monitoring-only `--enable-proxmox` agents behind NAT/firewalls, authenticating via agent registration with `agent:report` scope)

Proxy the full `/` origin as shown in the examples below, or ensure every path-scoped rule forwards `Upgrade`, `Connection`, and long read timeouts (such as Nginx's `proxy_read_timeout 86400`) on all three WebSocket routes. Forwarding WebSocket upgrades only on `/ws` breaks agent channels on `/api/agent/ws` and `/api/agent/proxmox-proxy/ws`.

## Before configuring the proxy

Use HTTPS at the public proxy and keep Pulse's backend private. The examples
below are configuration fragments, not complete TLS or authentication setups.
Keep Pulse authentication enabled; TLS termination does not authenticate users.
For identity supplied by an IdP/proxy, follow the separate
[proxy authentication guide](PROXY_AUTH.md), including its Header Trust Boundary.

A same-origin reverse proxy needs no CORS exception. Keep the UI and API on the
same public origin rather than adding `*` to repair a login or routing error.
For a separate trusted browser app, follow the
[exact-origin CORS checks](TROUBLESHOOTING.md#cors-errors).

**Forwarded HTTPS headers are trusted only from a configured immediate peer.**
Set `PULSE_TRUSTED_PROXY_CIDRS` in Pulse's deployment configuration to the proxy
address **as seen by Pulse**, not the browser's address or the public hostname.
For a proxy on the same host connecting to `127.0.0.1:7655`, use:

```dotenv
PULSE_TRUSTED_PROXY_CIDRS=127.0.0.1/32
```

Use `::1/128` instead if that connection actually uses IPv6 loopback. A Docker
proxy normally reaches Pulse from its private container/network address, not
loopback; trust only that proxy's fixed address or a narrowly isolated proxy
network. Do not trust a whole LAN or all Docker networks to make a warning go
away. Wildcard ranges `0.0.0.0/0` and `::/0` are rejected at startup.

At the public edge, replace client-supplied forwarded scheme, host and client-IP
headers with values established by the proxy; do not append an untrusted value.
Pulse takes the client address from the right-most `X-Forwarded-For` entry
that is not a trusted proxy, so entries a client sent itself are ignored. With
multiple proxy hops (for example a CDN in front of your proxy), either have the
final proxy replace `X-Forwarded-For` with the real client address it
established from the upstream hop, or add each upstream hop's address range to
`PULSE_TRUSTED_PROXY_CIDRS`. Otherwise Pulse sees every user as the upstream
hop, so they share one login lockout and rate limit.
Agents behind that hop also share one limit on new command connections.
`PULSE_TRUSTED_NETWORKS` is not a
substitute for proxy trust, and proxy trust is not an authentication bypass.

Direct loopback trust requires a loopback peer, no reverse-proxy forwarding
headers (`X-Forwarded-For`, `Forwarded`, `X-Real-IP`, `X-Forwarded-Host`,
`X-Forwarded-Proto`, `Via` and similar headers), a local `Host` (`localhost`,
`*.localhost` or a loopback IP) and a same-origin or non-browser request.
A proxy on the same host that sends Pulse a `localhost` or loopback `Host`
must also send `X-Forwarded-For` (all the configs below do). With no forwarding
headers at all, Pulse cannot tell the proxy's requests from a local user's.
Recovery sessions also need a token read from the data directory, but before
authentication is configured such a proxy still passes on local access.
See [configuration overrides](CONFIGURATION.md#common-overrides-environment-variables).

If a reverse proxy attaches `Authorization: Basic`, `X-API-Token` or
`Authorization: Bearer` headers on forwarded requests, Pulse rejects cross-site
browser writes under `/api/` with **403 `CSRF origin validation failed`** unless
the browser origin has a matching CORS grant. For Basic credentials, only an
exact listed origin in `ALLOWED_ORIGINS` is accepted (`*` does not grant
credentialed browser writes). For API tokens, an exact listed origin or `*`
admits the write. Never strip `Origin`, `Referer` or `Sec-Fetch-Site` headers in
a proxy that injects credentials for all users, because that removes cross-site
write protection. Non-browser API clients using Basic authentication do not
receive browser session cookies, so script calls do not consume browser session
slots.

## ⚡ Quick Configs

### Nginx

Inside your HTTPS `server` block, for a single public-edge proxy:

```nginx
location / {
    proxy_pass http://127.0.0.1:7655;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Host $host;
    proxy_set_header X-Forwarded-Port $server_port;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-Scheme "";
    proxy_set_header Forwarded "";

    # Critical for WebSockets
    proxy_read_timeout 86400; # 24h
}
```

If browsers reach Nginx on a public port other than 443, such as
`https://pulse.example.com:8443`, use `$http_host` instead of `$host` in both the
`Host` and `X-Forwarded-Host` lines. `$host` drops the port, so Pulse refuses live
updates and saved changes with **403**.

### Caddy

Caddy handles the WebSocket upgrade and sets forwarded client-IP, host and
scheme headers automatically. The removals below discard other client-supplied
forwarding metadata. Pulse still needs the matching trusted-peer setting above:

```caddy
pulse.example.com {
    reverse_proxy 127.0.0.1:7655 {
        header_up -Forwarded
        header_up -X-Forwarded-Scheme
        header_up -X-Forwarded-Port
    }
}
```

### Traefik (Docker Compose)

These labels assume an existing HTTPS entrypoint named `websecure` and a
configured certificate. Keep Pulse on the private proxy network; do not publish
its backend port publicly. Apply trusted-peer configuration to Pulse separately.
Keep Traefik's `forwardedHeaders.insecure` disabled; upstream forwarded headers
need their own narrow trusted-IP configuration, not blanket client trust.

```yaml
labels:
  - "traefik.enable=true"
  - "traefik.http.routers.pulse.rule=Host(`pulse.example.com`)"
  - "traefik.http.routers.pulse.entrypoints=websecure"
  - "traefik.http.routers.pulse.tls=true"
  - "traefik.http.routers.pulse.service=pulse"
  - "traefik.http.services.pulse.loadbalancer.server.port=7655"
```

### Apache

Inside a TLS-enabled virtual host, with the `proxy`, `proxy_http`,
`proxy_wstunnel`, `rewrite` and `headers` modules enabled:

```apache
ProxyPreserveHost On
ProxyAddHeaders On
RequestHeader unset X-Forwarded-For
RequestHeader unset X-Forwarded-Host
RequestHeader unset X-Forwarded-Port
RequestHeader unset X-Real-IP
RequestHeader set X-Forwarded-Proto "https"
RequestHeader unset X-Forwarded-Scheme
RequestHeader unset Forwarded
RewriteEngine On
RewriteCond %{HTTP:Upgrade} websocket [NC]
RewriteCond %{HTTP:Connection} upgrade [NC]
RewriteRule ^/?(.*) "ws://127.0.0.1:7655/$1" [P,L]

ProxyPass / http://127.0.0.1:7655/
ProxyPassReverse / http://127.0.0.1:7655/
```

---

## ⚠️ Common Issues

### "HTTPS: HTTP only" in Security Posture

If your reverse proxy terminates SSL but the **Security Posture** card under **Settings → Security → Security Overview** (`/settings/security-overview`) shows **HTTPS** as **HTTP only**:

Pulse's secure-cookie and request-origin logic recognises direct TLS, or
`X-Forwarded-Proto: https` from an immediate peer in
`PULSE_TRUSTED_PROXY_CIDRS`; a header from any other peer is ignored for those
decisions, even when the browser used HTTPS. Adding the header alone is not sufficient.
The Security Posture HTTPS
indicator is different: `GET /api/security/status` sets `hasHTTPS` whenever the
request has direct TLS or any `X-Forwarded-Proto: https` header, whatever the
peer. For privileged sessions (`detailLevel: "privileged"`), the global security
warning banner uses `hasHTTPS` together with the browser's `https:` URL
consistently across banner visibility, warning wording, `Security score: X/5`,
and the **HTTPS connection** row under **Show Details**, so a TLS-terminating
reverse proxy sending `X-Forwarded-Proto: https` no longer contradicts the score
or raises a false HTTP warning. Neither a passing **Security Posture** indicator
nor a cleared global security warning banner proves that
`PULSE_TRUSTED_PROXY_CIDRS` is configured correctly for secure cookies and CSRF
origin checks, and "HTTP only" means neither TLS nor that header reached Pulse.
When authentication is disabled (`detailLevel: "public"`),
`/api/security/status` omits `hasHTTPS`, so the **Authentication is disabled**
banner falls back to the browser's `https:` URL for **HTTPS connection**. For
authenticated non-admin sessions (`detailLevel: "authenticated"`), the global
security warning banner stays hidden.

Check the proxy's actual backend connection address and the effective Pulse
setting first, then check that the TLS proxy sends exactly `https`. For Nginx,
keep `proxy_set_header X-Forwarded-Proto $scheme` inside the HTTPS server's
location; do not label a plain-HTTP request as HTTPS. Caddy normally needs no
header override. Any Caddy `header_up` override belongs **inside** its
`reverse_proxy` block, not directly in the site block.

After applying configuration through your normal deployment path, sign in
through the real HTTPS URL and recheck Security Posture and live dashboard
updates. If using SSO, check its redirect/callback on that same URL. A successful
`/api/health` request alone does not verify authentication, WebSockets or proxy
trust. Do not disable authentication, certificate verification or origin checks,
or expose the backend, to test this. Share only redacted configuration and
HTTP/error status, not cookies, proxy secrets or a full network export.

### Other Issues

- **"Connection lost" (Workloads), "Disconnected", "Reconnecting...", "Sync reconnecting", "Backend healthy", "Waiting for data", "Updates stalled" or a stuck "Connecting to Pulse" screen:** separate the WebSocket upgrade from state delivery. If an already-observed upgrade failed through this proxy, check its `Upgrade` and `Connection` forwarding. An HTTP 101 or welcome message without subsequent state is a different failure, and changing those headers is not an established remedy.

  **Waiting for data** means the WebSocket connected before the first dashboard snapshot arrived, and on standalone servers an amber **Updates stalled** badge means `GET /api/health` reported `websocketStateStalled: true` (`Backend is reachable, but live dashboard state updates are stalled.`). Neither is fixed by changing proxy headers.

  If the **Connecting to Pulse** screen waits longer than 10 seconds, it checks `GET /api/health` directly: `The Pulse server is responding, but preparing dashboard data has been stalled for at least 30 seconds.` means `websocketStateStalled: true` rather than a proxy-header fault, whereas `Pulse did not answer its health check. The server may be stopped, still starting or unreachable from this browser.` points to an upstream or proxy reachability error.

  Once the dashboard is open, a notice under the header shows a server-reported stall at once. Other new interruptions get 30 seconds to recover before the warning appears. Once shown, the warning stays visible and updates as the reason changes. `Live updates are disconnected. The Pulse server answers its health check, but this page is not receiving new data.` means the server answers but this page's live connection has not recovered. `Pulse is not answering.` means the health check itself failed from this browser. `Live updates have stalled.` is a server-side state stall that proxy changes do not fix.

  Use the [stalled-dashboard guidance](TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled), even if `/api/health` returns 200. Keep authentication, TLS and origin checks enabled, and do not expose the backend to test a bypass.
- **502 Bad Gateway**: Check Pulse's actual listener and the proxy's upstream address, port and network reachability; this does not by itself prove Pulse is stopped. Container `localhost` refers to that container, not another service.
- **413 Request Entity Too Large**: Nginx refuses request bodies over 1 MB by default, but Pulse accepts Docker, Podman and Kubernetes agent reports up to 2 MiB. Add `client_max_body_size 2m;` to the Pulse `location`.
- **403 CSRF origin validation failed**: Pulse blocked a browser write whose origin did not match its expected scheme, host and port, or arrived cross-site through a proxy attaching proxy-auth, Basic or API-token credentials. Check that the proxy preserves the public `Host` header, sends `X-Forwarded-Proto: https` on TLS routes and is listed in `PULSE_TRUSTED_PROXY_CIDRS`. Do not strip browser origin headers in a credential-injecting proxy.
- **CORS Errors**: Do not add CORS headers in the proxy. Pulse handles them. Set **Settings → System → Network → CORS Allowed Origins** (`/settings/system-network`) or use `ALLOWED_ORIGINS` if needed.
- **OIDC redirects fail**: [Check the saved callback address](OIDC.md#check-the-callback-address)
  against the identity provider's registration before changing proxy headers.
- **OIDC or SAML IdP fetches fail behind a same-host proxy**: Server-side SSO discovery, JWKS, token, userinfo, and SAML metadata requests allow public and private LAN/VLAN addresses over `http://` or `https://`, but by default block loopback (`127.0.0.0/8`, `::1`), link-local (`169.254.0.0/16`, `fe80::/10`, including rootless Podman `pasta` host gateways such as `169.254.1.1`), cloud metadata and credential endpoints (`169.254.169.254`, `169.254.169.0/24`, `169.254.170.0/24`, AWS `fd00:ec2::/64`, GCP `fd20:ce::254`, Alibaba `100.100.100.200`, Oracle `192.0.0.192`, Azure `168.63.129.16`, `metadata.google.internal`, `metadata.goog`), multicast, unspecified, and IPv6 transition addresses embedding blocked IPv4 destinations.

  Every redirect hop must stay on the same origin, so configure the final `https://` issuer or metadata URL directly rather than relying on an `http://` to `https://` or cross-host redirect. OIDC discovery, JWKS key refresh, token exchange, and token refresh requests also enforce a 15-second HTTP client timeout (matching the 15-second sign-in callback deadline) on both default and custom CA bundle clients, so a stalled `jwks_uri` fetch fails cleanly and the next sign-in retries automatically without restarting Pulse. Reach a same-host identity provider over a routable private LAN/VLAN or shared container-network address with TLS verification enabled, or when loopback or a link-local host gateway is the only route on a self-hosted server, opt in exact `https://` origins with `PULSE_SSO_TRUSTED_ORIGINS` (keeping TLS verification and same-origin redirects on, adding the provider host to `NO_PROXY` if `HTTP_PROXY` or `HTTPS_PROXY` is set, and noting that hosted Pulse Cloud ignores it). See [Outbound network boundaries for IdP fetches](OIDC.md#outbound-network-boundaries-for-idp-fetches).
- **Offset relative ages or false stale checks behind a proxy**: The web UI anchors relative ages, schedule countdowns, backup-age shields, and Availability freshness checks to live Pulse server wall time using same-origin non-cached HTTP `Date` response headers (ignoring responses with an `Age` header greater than `0`) and live WebSocket `pong` timestamps, engaging above 2.5 seconds of measured skew and releasing below 1.5 seconds while never anchoring to monitoring snapshot `lastUpdate` timestamps.

  Keep API responses uncached at the proxy so cached `Age > 0` responses do not suppress HTTP `Date` samples, do not strip `Date` headers, and keep the proxy host clock NTP-synced if the proxy generates its own `Date` header rather than forwarding Pulse's. Published releases through v6.10.0 do not yet include this server-clock anchoring and still compare timestamps against the raw browser clock.
- **Wrong client IPs**: Check the immediate peer and header replacement above. Do not broaden proxy trust or change authentication to repair attribution.
