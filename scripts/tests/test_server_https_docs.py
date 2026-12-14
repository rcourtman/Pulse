#!/usr/bin/env python3
"""Check the copyable HTTPS drop-in without installing or starting any unit."""

import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]


def https_drop_in():
    guide = (ROOT / "docs/CONFIGURATION.md").read_text(encoding="utf-8")
    _, _, section = guide.partition("### HTTPS with systemd\n")
    section = section.split("\n### ", 1)[0]
    matches = re.findall(r"^\x60\x60\x60ini\n(.*?)^\x60\x60\x60$", section, re.M | re.S)
    if len(matches) != 1:
        raise AssertionError("expected one copyable systemd HTTPS drop-in")
    return matches[0]


class ServerHttpsDocsTest(unittest.TestCase):
    def test_drop_in_contains_all_three_service_environment_assignments(self):
        header, *assignments = https_drop_in().splitlines()
        self.assertEqual(header, "[Service]")
        variables = {}
        for assignment in assignments:
            match = re.fullmatch(r'Environment="([A-Z_]+)=([^"]+)"', assignment)
            self.assertIsNotNone(match, assignment)
            name, value = match.groups()
            self.assertNotIn(name, variables)
            variables[name] = value
        self.assertEqual(set(variables), {"HTTPS_ENABLED", "TLS_CERT_FILE", "TLS_KEY_FILE"})
        self.assertEqual(variables["HTTPS_ENABLED"], "true")
        for key in ("TLS_CERT_FILE", "TLS_KEY_FILE"):
            self.assertTrue(Path(variables[key]).is_absolute(), variables[key])

    @unittest.skipUnless(shutil.which("systemd-analyze"), "systemd parser unavailable")
    def test_systemd_accepts_the_example_as_a_drop_in(self):
        with tempfile.TemporaryDirectory(prefix="pulse-https-docs-") as directory:
            root = Path(directory)
            unit = root / "pulse-https-example.service"
            unit.write_text(
                "[Unit]\nDefaultDependencies=no\n[Service]\nExecStart=/bin/true\n",
                encoding="utf-8",
            )
            drop_ins = root / (unit.name + ".d")
            drop_ins.mkdir()
            (drop_ins / "override.conf").write_text(https_drop_in(), encoding="utf-8")
            result = subprocess.run(
                ["systemd-analyze", "verify", "--man=no", "--generators=no", str(unit)],
                env={**os.environ, "SYSTEMD_UNIT_PATH": directory},
                capture_output=True, text=True, timeout=10,
            )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stderr, "", result.stderr)

    def test_reverse_proxy_help_matches_security_overview_and_cors_labels(self):
        canonical = ROOT / "docs/REVERSE_PROXY.md"
        shipped = ROOT / "frontend-modern/public/docs/REVERSE_PROXY.md"
        self.assertEqual(canonical.read_bytes(), shipped.read_bytes())
        text = " ".join(canonical.read_text(encoding="utf-8").split())
        self.assertIn(
            "**Security Posture** card under **Settings → Security → Security Overview** (`/settings/security-overview`) shows **HTTPS** as **HTTP only**",
            text,
        )
        self.assertIn(
            "**Settings → System → Network → CORS Allowed Origins** (`/settings/system-network`)",
            text,
        )
        self.assertNotIn("Settings → System → Network → Allowed Origins", text)
        posture = (ROOT / "frontend-modern/src/utils/securityScorePresentation.ts").read_text(encoding="utf-8")
        self.assertIn("label: 'HTTPS'", posture)
        self.assertIn("'HTTP only'", posture)
        network = (ROOT / "frontend-modern/src/components/Settings/NetworkBoundarySettingsSection.tsx").read_text(encoding="utf-8")
        self.assertIn("CORS Allowed Origins", network)

    def test_reverse_proxy_help_matches_loopback_and_credential_origin_runtime(self):
        canonical = ROOT / "docs/REVERSE_PROXY.md"
        shipped = ROOT / "frontend-modern/public/docs/REVERSE_PROXY.md"
        self.assertEqual(canonical.read_bytes(), shipped.read_bytes())
        text = " ".join(canonical.read_text(encoding="utf-8").split())
        for phrase in (
            "Direct loopback trust requires a loopback peer",
            "no reverse-proxy forwarding headers",
            "`localhost`, `*.localhost` or a loopback IP",
            "same-origin or non-browser request",
            "Authorization: Basic",
            "X-API-Token",
            "Authorization: Bearer",
            "403 `CSRF origin validation failed`",
            "exact listed origin in `ALLOWED_ORIGINS`",
            "Never strip `Origin`, `Referer` or `Sec-Fetch-Site` headers",
            "Non-browser API clients using Basic authentication do not receive browser session cookies",
            "**403 CSRF origin validation failed**:",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        loopback = (ROOT / "internal/api/loopback_trust.go").read_text(encoding="utf-8")
        self.assertIn("func isDirectLoopbackRequest(req *http.Request) bool", loopback)
        self.assertIn("isLocalRequestHost(req.Host)", loopback)
        router = (ROOT / "internal/api/router.go").read_text(encoding="utf-8")
        self.assertIn("!originMayUseCredentials && isCrossSiteBasicAuthWrite(req)", router)
        self.assertIn("!originHasCORSGrant && isCrossSiteAPITokenWrite(req)", router)
        basic = (ROOT / "internal/api/basic_auth_session.go").read_text(encoding="utf-8")
        self.assertIn("func issueBasicBrowserSession(", basic)

    def test_reverse_proxy_help_matches_sso_outbound_network_boundaries(self):
        canonical = ROOT / "docs/REVERSE_PROXY.md"
        shipped = ROOT / "frontend-modern/public/docs/REVERSE_PROXY.md"
        self.assertEqual(canonical.read_bytes(), shipped.read_bytes())
        text = " ".join(canonical.read_text(encoding="utf-8").split())
        for phrase in (
            "OIDC or SAML IdP fetches fail behind a same-host proxy",
            "public and private LAN/VLAN addresses over `http://` or `https://`",
            "loopback (`127.0.0.0/8`, `::1`)",
            "link-local (`169.254.0.0/16`, `fe80::/10`",
            "rootless Podman `pasta` host gateways such as `169.254.1.1`",
            "`169.254.169.254`",
            "`169.254.169.0/24`",
            "`169.254.170.0/24`",
            "`fd00:ec2::/64`",
            "`fd20:ce::254`",
            "`100.100.100.200`",
            "`192.0.0.192`",
            "`168.63.129.16`",
            "`metadata.google.internal`",
            "`metadata.goog`",
            "IPv6 transition addresses embedding blocked IPv4 destinations",
            "Every redirect hop must stay on the same origin",
            "15-second HTTP client timeout (matching the 15-second sign-in callback deadline)",
            "both default and custom CA bundle clients",
            "stalled `jwks_uri` fetch fails cleanly and the next sign-in retries automatically without restarting Pulse",
            "OIDC.md#outbound-network-boundaries-for-idp-fetches",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        sso_outbound = (ROOT / "internal/api/sso_outbound.go").read_text(encoding="utf-8")
        for marker in (
            'AllowedSchemes:      []string{"http", "https"}',
            "AllowPrivateIPs:     true",
            "AllowLoopback:       allowLoopbackSSOFetch",
        ):
            self.assertIn(marker, sso_outbound)

        oidc_service = (ROOT / "internal/api/oidc_service.go").read_text(encoding="utf-8")
        self.assertIn("const oidcHTTPClientTimeout = 15 * time.Second", oidc_service)

        outbound_http = (ROOT / "pkg/securityutil/outbound_http.go").read_text(encoding="utf-8")
        for marker in (
            '"loopback addresses are not allowed"',
            '"169.254.169.254"',
            '"link-local addresses are not allowed"',
            '"metadata.google.internal", "metadata.goog"',
            '"redirects must stay on the same origin"',
            "EmbeddedIPv4Candidates(ip)",
        ):
            self.assertIn(marker, outbound_http)

    def test_reverse_proxy_help_matches_security_warning_https_and_detail_levels(self):
        canonical = ROOT / "docs/REVERSE_PROXY.md"
        shipped = ROOT / "frontend-modern/public/docs/REVERSE_PROXY.md"
        self.assertEqual(canonical.read_bytes(), shipped.read_bytes())
        text = " ".join(canonical.read_text(encoding="utf-8").split())
        for phrase in (
            "`GET /api/security/status` sets `hasHTTPS` whenever the request has direct TLS or any `X-Forwarded-Proto: https` header, whatever the peer.",
            'privileged sessions (`detailLevel: "privileged"`)',
            "global security warning banner uses `hasHTTPS` together with the browser's `https:` URL",
            "`Security score: X/5`",
            "**HTTPS connection** row under **Show Details**",
            "Neither a passing **Security Posture** indicator nor a cleared global security warning banner proves that `PULSE_TRUSTED_PROXY_CIDRS` is configured correctly",
            'When authentication is disabled (`detailLevel: "public"`), `/api/security/status` omits `hasHTTPS`',
            "**Authentication is disabled** banner falls back to the browser's `https:` URL",
            'For authenticated non-admin sessions (`detailLevel: "authenticated"`), the global security warning banner stays hidden.',
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        security_warning = (ROOT / "frontend-modern/src/components/SecurityWarning.tsx").read_text(encoding="utf-8")
        for marker in (
            "const hasFullPosture = data.detailLevel === undefined || data.detailLevel === 'privileged';",
            "const effectiveHasHTTPS = hasFullPosture",
            "? Boolean(data.hasHTTPS || runningOverHttps)",
            ": runningOverHttps;",
            "label: 'HTTPS connection'",
            "Authentication is disabled",
        ):
            self.assertIn(marker, security_warning)

        auth_security = (ROOT / "internal/api/router_routes_auth_security.go").read_text(encoding="utf-8")
        self.assertIn(
            'HasHTTPS:                            req.TLS != nil || strings.EqualFold(req.Header.Get("X-Forwarded-Proto"), "https"),',
            auth_security,
        )

    def test_reverse_proxy_help_names_all_three_websocket_routes(self):
        canonical = ROOT / "docs/REVERSE_PROXY.md"
        shipped = ROOT / "frontend-modern/public/docs/REVERSE_PROXY.md"
        self.assertEqual(canonical.read_bytes(), shipped.read_bytes())
        text = " ".join(canonical.read_text(encoding="utf-8").split())
        for phrase in (
            "`/ws`: real-time browser dashboard updates",
            "`/api/agent/ws`: unified agent command channel",
            "`/api/agent/proxmox-proxy/ws`: read-only outbound Proxmox VE and PBS monitoring proxy",
            "`agent:report` scope",
            "Forwarding WebSocket upgrades only on `/ws` breaks agent channels on `/api/agent/ws` and `/api/agent/proxmox-proxy/ws`.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, text)

        auth_security = (ROOT / "internal/api/router_routes_auth_security.go").read_text(encoding="utf-8")
        for route in (
            'r.mux.HandleFunc("/ws", r.handleWebSocket)',
            'r.mux.HandleFunc("/api/agent/ws", r.handleAgentWebSocket)',
            'r.mux.HandleFunc("/api/agent/proxmox-proxy/ws", r.handleAgentProxmoxProxyWebSocket)',
        ):
            with self.subTest(route=route):
                self.assertIn(route, auth_security)

        router = (ROOT / "internal/api/router.go").read_text(encoding="utf-8")
        self.assertIn('"/api/agent/ws",', router)
        self.assertIn('"/api/agent/proxmox-proxy/ws",', router)


if __name__ == "__main__":
    unittest.main()
