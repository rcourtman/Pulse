#!/usr/bin/env python3
"""Execute the canonical security guide with synthetic secrets and loopback.

Run via pulse-worker-source-proof. The fixture checks copied requests and private
files, not a deployed Pulse instance; existing Go tests check transfer authority,
encryption and lockout handlers.
"""

from __future__ import annotations

import json
import os
from pathlib import Path
import re
import stat
import subprocess
import tempfile
import unittest

from test_api_auth_docs import (ROOT, TEST_TOKEN, exercise_curl,
                                private_recording_server, recording_server,
                                request_helper)


DOC = ROOT / "SECURITY.md"
TEST_PASSPHRASE = "synthetic-security-export-passphrase"
EXPECTED = (
    ("GET", "/api/state/summary", None),
    ("POST", "/api/config/export", {"passphrase": TEST_PASSPHRASE}),
    ("GET", "/api/monitoring/scheduler/health", None),
    ("POST", "/api/security/reset-lockout", {"identifier": "username"}),
    ("POST", "/api/security/reset-lockout", {"identifier": "198.51.100.100"}),
)


def blocks() -> list[str]:
    return re.findall(r"```bash\n(.*?)```", DOC.read_text(encoding="utf-8"), re.DOTALL)


def recipes() -> list[str]:
    return [step for block in blocks() for step in re.split(r"\n(?=# )", block)
            if "pulse_api " in step]


def private_export_request(home: Path):
    request = home / ".config/pulse/export-request.json"
    request.parent.mkdir(parents=True, exist_ok=True)
    request.write_text(json.dumps({"passphrase": TEST_PASSPHRASE}))
    request.chmod(0o600)


class SecurityDocsTest(unittest.TestCase):
    def test_shipped_copy_matches_canonical_guide(self):
        self.assertEqual(DOC.read_bytes(),
                         (ROOT / "frontend-modern/public/docs/SECURITY.md").read_bytes())

    def test_copied_requests_use_the_existing_private_response_helper(self):
        requests = recipes()
        self.assertEqual(len(requests), len(EXPECTED))
        for request, (method, path, _body) in zip(requests, EXPECTED):
            self.assertEqual(request.count("pulse_api "), 1,
                             "each copied block must send only its selected operation")
            self.assertIn(f"pulse_api {method} {path}", request)
            self.assertNotRegex(request, r"(?:\b\w*TOKEN=|X-API-Token:|Authorization:|Bearer\s|--cookie\b)")
            self.assertNotRegex(request, r"(?:--insecure|--verbose|--trace\S*|--location|\s-k\b)")
            if path == "/api/config/export":
                self.assertIn('pulse_api POST /api/config/export < "$request_file"', request)
                self.assertNotIn('"passphrase":', request)
            elif method == "POST":
                self.assertIn("<<'JSON'", request)
        shell = "\n".join(blocks())
        self.assertNotRegex(shell, r"(?:--token\s|PULSE_AUTH_PASS=|API_TOKEN[S]?=|curl\s)")
        self.assertNotIn("rm -rf", shell)
        self.assertNotIn("authorized_keys", shell)
        for block in blocks():
            subprocess.run(["bash", "-n", "-c", block], check=True, capture_output=True)

    def export_preparation(self):
        return next(block for block in blocks() if 'vi "$request_file"' in block)

    def test_export_preparation_protects_new_and_existing_files_without_erasing_them(self):
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            tools = home / "tools"
            tools.mkdir()
            editor = tools / "vi"
            editor.write_text('#!/bin/sh\n[ "$#" = 1 ] && [ "$1" = "$HOME/.config/pulse/export-request.json" ]\n')
            editor.chmod(0o700)
            env = dict(os.environ, HOME=str(home), PATH=f"{tools}:{os.environ['PATH']}")
            request = home / ".config/pulse/export-request.json"
            for existing in (False, True):
                with self.subTest(existing=existing):
                    if existing:
                        private_export_request(home)
                        request.chmod(0o644)
                        request.parent.chmod(0o755)
                    # No caller-provided -e: the copied block must fail closed.
                    subprocess.run(["bash", "-c", self.export_preparation()], env=env, check=True, timeout=10)
                    self.assertEqual(stat.S_IMODE(request.stat().st_mode), 0o600)
                    self.assertEqual(stat.S_IMODE(request.parent.stat().st_mode), 0o700)
                    self.assertEqual(request.read_text(), json.dumps({"passphrase": TEST_PASSPHRASE}) if existing else "")

    def test_exact_methods_paths_and_bodies_with_both_supported_headers(self):
        with private_recording_server() as (port, requests):
            for key, value in (("X-API-Token", TEST_TOKEN), ("Authorization", "Bearer " + TEST_TOKEN)):
                for step, (method, path, body) in zip(recipes(), EXPECTED):
                    with self.subTest(header=key, method=method, path=path), tempfile.TemporaryDirectory() as temporary:
                        home = Path(temporary)
                        private_export_request(home)
                        before = len(requests)
                        result = exercise_curl(self, home, f"{key}: {value}", port,
                                               request_helper() + "\n" + step,
                                               private_response=True)
                        self.assertEqual(result.returncode, 0, result.stderr.decode())
                        self.assertEqual(len(requests), before + 1)
                        self.assertEqual(requests[-1][0], path)
                        self.assertEqual(requests[-1][1][key], value)
                        self.assertNotIn("X-Curlrc-Injected", requests[-1][1])
                        self.assertEqual(requests[-1][2], method)
                        self.assertEqual(json.loads(requests[-1][3]) if body is not None else None, body)
                        self.assertNotIn(TEST_PASSPHRASE.encode(), result.stdout + result.stderr)
                        self.assertNotIn(TEST_PASSPHRASE, (home / "argv.json").read_text())

    def test_loopback_security_requests_bypass_environment_proxy(self):
        with private_recording_server() as (port, requests), recording_server() as (proxy_port, proxy_requests):
            for step, (method, path, _body) in zip(recipes(), EXPECTED):
                with self.subTest(method=method, path=path), tempfile.TemporaryDirectory() as temporary:
                    home = Path(temporary)
                    private_export_request(home)
                    before = len(requests)
                    result = exercise_curl(self, home, f"X-API-Token: {TEST_TOKEN}", port,
                                           request_helper() + "\n" + step,
                                           private_response=True, proxy_port=proxy_port)
                    self.assertEqual(result.returncode, 0, result.stderr.decode())
                    self.assertEqual(len(requests), before + 1)
                    self.assertEqual(requests[-1][0], path)
                    self.assertEqual(proxy_requests, [], "proxy received a private loopback request")

    def test_http_errors_redirects_and_partial_bodies_fail_privately_without_retry(self):
        for status, partial, expected_exit in ((401, False, 22), (403, False, 22),
                                               (500, False, 22), (302, False, 1),
                                               (200, True, 18)):
            with self.subTest(status=status, partial=partial), private_recording_server(status, partial) as (port, requests):
                for step, (method, path, _body) in zip(recipes(), EXPECTED):
                    with self.subTest(method=method, path=path), tempfile.TemporaryDirectory() as temporary:
                        home = Path(temporary)
                        private_export_request(home)
                        before = len(requests)
                        result = exercise_curl(self, home, f"X-API-Token: {TEST_TOKEN}", port,
                                               request_helper() + "\n" + step,
                                               private_response=True)
                        self.assertEqual(result.returncode, expected_exit, result.stderr.decode())
                        self.assertEqual(len(requests), before + 1,
                                         "a failed or uncertain operation must not be retried or redirected")
                        self.assertEqual(requests[-1][0], path)
                        self.assertNotIn(TEST_PASSPHRASE.encode(), result.stdout + result.stderr)

    def test_export_paths_are_checked_before_editor_or_transport(self):
        export = next(step for step in recipes() if "/api/config/export" in step)
        for operation, script in (("prepare", self.export_preparation()),
                                  ("send", export)):
            for component in (".config", ".config/pulse", ".config/pulse/export-request.json"):
                for kind in ("symlink", "dangling", "wrong-type"):
                    with self.subTest(operation=operation, component=component, kind=kind), tempfile.TemporaryDirectory() as temporary:
                        home = Path(temporary) / "home"
                        home.mkdir()
                        node = home / component
                        node.parent.mkdir(parents=True, exist_ok=True)
                        target = Path(temporary) / "target"
                        is_file = component.endswith(".json")
                        if kind != "dangling":
                            if is_file:
                                target.write_text("preserve existing sensitive fixture\n")
                                target.chmod(0o640)
                            else:
                                target.mkdir()
                                target.chmod(0o750)
                        if kind == "wrong-type":
                            if is_file:
                                os.mkfifo(node)
                            else:
                                node.write_text("not a directory\n")
                        else:
                            node.symlink_to(target)
                        tools = home / "tools"
                        tools.mkdir()
                        for name in ("vi", "curl"):
                            tool = tools / name
                            tool.write_text(f'#!/bin/sh\n: > "$HOME/{name}-called"\nexit 79\n')
                            tool.chmod(0o700)
                        before_mode = stat.S_IMODE(target.stat().st_mode) if target.exists() else None
                        env = dict(os.environ, HOME=str(home), PATH=f"{tools}:{os.environ['PATH']}")
                        result = subprocess.run(["bash", "-c", request_helper() + "\n" + script],
                                                env=env, capture_output=True, timeout=10)
                        self.assertNotEqual(result.returncode, 0)
                        self.assertFalse((home / "vi-called").exists())
                        self.assertFalse((home / "curl-called").exists())
                        self.assertNotIn(TEST_PASSPHRASE.encode(), result.stdout + result.stderr)
                        if before_mode is not None:
                            self.assertEqual(stat.S_IMODE(target.stat().st_mode), before_mode)
                            if is_file:
                                self.assertEqual(target.read_text(), "preserve existing sensitive fixture\n")
                            else:
                                self.assertEqual(list(target.iterdir()), [])
                        else:
                            self.assertFalse(target.exists())

    def test_preparation_failures_stop_before_editor_and_send_failures_before_transport(self):
        export = next(step for step in recipes() if "/api/config/export" in step)
        for operation, script, commands in (("prepare", self.export_preparation(), ("mkdir", "chmod", "touch")),
                                             ("send", export, ("chmod",))):
            for command in commands:
                with self.subTest(operation=operation, command=command), tempfile.TemporaryDirectory() as temporary:
                    home = Path(temporary)
                    private_export_request(home)
                    tools = home / "tools"
                    tools.mkdir()
                    for name in ("vi", "curl"):
                        tool = tools / name
                        tool.write_text(f'#!/bin/sh\n: > "$HOME/{name}-called"\n')
                        tool.chmod(0o700)
                    failure = tools / command
                    failure.write_text("#!/bin/sh\nexit 73\n")
                    failure.chmod(0o700)
                    env = dict(os.environ, HOME=str(home), PATH=f"{tools}:{os.environ['PATH']}")
                    result = subprocess.run(["bash", "-c", request_helper() + "\n" + script],
                                            env=env, capture_output=True, timeout=10)
                    self.assertEqual(result.returncode, 73)
                    self.assertFalse((home / "vi-called").exists())
                    self.assertFalse((home / "curl-called").exists())
                    self.assertEqual((home / ".config/pulse/export-request.json").read_text(),
                                     json.dumps({"passphrase": TEST_PASSPHRASE}))

    def test_guidance_retains_authority_and_credential_lifecycle_boundaries(self):
        guide = " ".join(DOC.read_text().split())
        for boundary in ("monitoring:read", "settings:read", "settings:write", "CSRF",
                         "organization-bound", "direct loopback", "only to configuration export",
                         "12 characters", "public", "separate from the export",
                         "entire configuration bundle", "31 March 2027", "no longer sold",
                         "does not reset a password", "deleting `.env` is not a universal reset",
                         "fingerprint", "Revoking the public key", "privileged inspection"):
            self.assertTrue(boundary in guide, f"missing safety boundary: {boundary}")
        self.assertIn("docs/UNIFIED_AGENT.md#private-file-installation-linux-macos-and-nas", guide)
        self.assertIn("docs/TROUBLESHOOTING.md#i-forgot-my-password", guide)
        for boundary in ("same Bash session", "not an installed Pulse command",
                         "prints only its HTTP status", "preserves earlier responses",
                         "bypasses environment proxies", "does not follow redirects",
                         "private response-file path", "not a complete result",
                         "not proof of an import or tested recovery", "concurrent path replacement",
                         "Choose **one** request", "separate counters",
                         "do not run both examples as a batch", "repeat an uncertain POST"):
            self.assertIn(boundary, guide)
        self.assertNotIn("### What's **Not** Encrypted", guide)

    def test_transfer_recovery_does_not_recommend_a_network_export_bypass(self):
        source = DOC.read_text()
        transfer = source.split("## Export/Import Protection\n", 1)[1].split("\n## ", 1)[0]
        guide = " ".join(transfer.split())
        for boundary in ("instance administrator", "owner/admin", "viewer or editor",
                         "trusted-proxy identity", "explicitly supplied token",
                         "no configured authentication", "direct loopback",
                         "private-network and forwarded requests are not loopback",
                         "only to configuration export", "It never enables import",
                         "server's own network namespace", "your laptop's `localhost`",
                         "Do not change network exposure or remove working authentication",
                         "anyone who can reach the export endpoint",
                         "own passphrase", "provider and SSO secrets",
                         "Export encryption does not authenticate the caller",
                         "private network is not an access-control boundary",
                         "never enables import", "never overrides configured authentication",
                         "Do not test exposure by making a public export"):
            self.assertIn(boundary, guide)
        self.assertLess(transfer.index("### Use existing authorised access"),
                        transfer.index("### Recover an installation with no authentication"))
        self.assertLess(transfer.index("### Recover an installation with no authentication"),
                        transfer.index("### Existing unprotected-export exception"))
        self.assertIn("docs/MIGRATION.md#confirm-organisation-and-access", transfer)
        self.assertIn("docs/TROUBLESHOOTING.md#i-forgot-my-password", transfer)
        # Keep the supported exception visible, but never as a copyable
        # deployment recipe or a shortcut in the troubleshooting summary.
        for block in blocks():
            self.assertNotIn("ALLOW_UNPROTECTED_EXPORT", block)
        summary = source.split("**Export blocked?**", 1)[1].split("\n", 1)[0]
        self.assertIn("#exportimport-protection", summary)
        self.assertNotIn("ALLOW_UNPROTECTED_EXPORT", summary)
        self.assertNotIn("Allow Unprotected Export (Homelab)", source)

    def test_encrypted_file_examples_match_the_actual_store_and_data_path(self):
        guide = " ".join(DOC.read_text().split())
        persistence = (ROOT / "internal/config/persistence.go").read_text()
        crypto = (ROOT / "internal/crypto/crypto.go").read_text()
        for filename in ("nodes.enc", "email.enc", "webhooks.enc", "apprise.enc",
                         "deadman.enc", "truenas.enc", "vmware.enc",
                         "availability_targets.enc", "ai.enc", "sso.enc", "relay.enc"):
            with self.subTest(filename=filename):
                self.assertIn(f'resolveLeaf("{filename}")', persistence)
                self.assertIn(f"`{filename}`", guide)
        self.assertRegex(crypto, r'encryptionKeyFileName\s*=\s*"\.encryption\.key"')
        for boundary in ("active data directory", "`PULSE_DATA_DIR`", "`/etc/pulse`",
                         "`/data`", "existing deployment's actual data path"):
            self.assertIn(boundary, guide)
        self.assertNotIn("/etc/pulse/nodes.enc", guide)

    def test_key_scope_and_recovery_never_imply_safe_public_or_unmatched_copies(self):
        guide = " ".join(DOC.read_text().split())
        for boundary in ("stored alongside", "not an encrypted credential file",
                         "matching key", "can decrypt", "entire data directory",
                         "private recovery backup", "not in a public attachment",
                         "owner-only", "0600", "0700", "service ownership",
                         "Do not delete or regenerate the key", "mix files from different instances",
                         "Preserve the existing files", "not verified recovery",
                         "docs/MIGRATION.md"):
            self.assertIn(boundary, guide)

    def test_deployment_credentials_and_unencrypted_evidence_remain_private(self):
        guide = " ".join(DOC.read_text().split())
        for boundary in ("not whole-directory or whole-disk encryption",
                         "environment files", "service definitions", "agent token files",
                         "logs and history", "bcrypt", "plaintext `PULSE_AUTH_PASS`",
                         "does not rewrite", "original deployment source",
                         "hashes and raw client credentials private",
                         "does not scrub earlier backups", "external deployment configuration"):
            self.assertIn(boundary, guide)
        for overclaim in ("Passwords never stored in plain text", "Tokens never stored in plain text",
                          "Credentials encrypted at rest (always enabled)"):
            self.assertNotIn(overclaim, guide)

    def test_security_score_and_log_masking_are_not_disclosure_guarantees(self):
        guide = " ".join(DOC.read_text().split())
        for boundary in ("not a complete security audit", "every file is encrypted",
                         "not a guarantee", "Free-text errors and historical records",
                         "Review excerpts locally", "#collect-diagnostics-safely",
                         "#inspect-notification-logs"):
            self.assertIn(boundary, guide)
        self.assertNotIn("token values masked with `***` in all outputs", guide)

    def test_security_checks_use_existing_bounded_evidence_not_broad_log_recipes(self):
        source = DOC.read_text()
        audit = source.split("#### Auditing Your Deployment\n", 1)[1].split("\n---\n", 1)[0]
        checklist = source.split("### Verification Checklist\n", 1)[1].split("\n## ", 1)[0]
        self.assertNotRegex(audit + checklist,
                            r"(?:systemctl status|journalctl|docker logs|ls /home/|```bash)")
        for link in ("docs/TEMPERATURE_MONITORING.md#check-existing-linux-readings-safely",
                     "docs/VM_DISK_MONITORING.md#backup-safety"):
            self.assertIn(link, audit)
        for link in ("docs/TROUBLESHOOTING.md#inspect-notification-logs",
                     "docs/TROUBLESHOOTING.md#if-you-already-posted-private-information"):
            self.assertIn(link, checklist)
        guide = " ".join((audit + checklist).split())
        for boundary in ("does not prove", "does not revoke", "full service definitions",
                         "container inspections", "Copy as cURL", "partial hint match"):
            self.assertIn(boundary, guide)

    def test_logging_defaults_and_file_only_rotation_match_server_source(self):
        source = DOC.read_text()
        logging = source.split("### Runtime Logging Configuration\n", 1)[1].split("\n## ", 1)[0]
        rows = dict(re.findall(r"^\| `(LOG_[A-Z_]+)` \| [^|]+ \| (.*?) \|$",
                               logging, re.MULTILINE))
        config = (ROOT / "internal/config/config.go").read_text()
        defaults = dict(re.findall(r'envconfig:"(LOG_[A-Z_]+)" default:"([^"]*)"', config))
        self.assertEqual(set(rows), set(defaults))
        self.assertEqual({key: ("Unset" if not value else f"`{value}`")
                          for key, value in defaults.items()}, rows)
        writer = (ROOT / "internal/logging/logging.go").read_text()
        # The configured server calls the shared constructor with its bounded
        # warning callback; the standalone wrapper passes no callback.
        self.assertIn("newRollingFileWriterWithWarning(cfg, warnFile)", writer)
        self.assertRegex(writer, r'func newRollingFileWriterWithWarning\(cfg Config, warn fileWarning\).*?\{\s*'
                                r'path := strings.TrimSpace\(cfg.FilePath\)\s*'
                                r'if path == "" \{\s*return nil, nil')
        guide = " ".join(logging.split())
        for boundary in ("only when `LOG_FILE` is configured", "systemd journal",
                         "container logs", "browser log buffer", "separate **Audit Log**",
                         "Zero or negative", "do not disable cleanup",
                         "do not redact", "do not delete logs or shorten retention"):
            self.assertIn(boundary, guide)
        self.assertNotIn("manage audit log retention", guide)

    def test_logging_changes_preserve_the_existing_deployment_and_runtime_distinction(self):
        logging = DOC.read_text().split("### Runtime Logging Configuration\n", 1)[1].split("\n## ", 1)[0]
        # Environment-file settings are not a new-install command or a shell
        # script containing a systemd [Service] stanza.
        self.assertNotIn("```bash", logging)
        guide = " ".join(logging.split())
        for boundary in ("server-wide threshold immediately", "at startup unless `LOG_LEVEL`",
                         "docs/CONFIGURATION.md#log-levels", "environment file or drop-in",
                         "inside the Pulse container", "recreate/redeploy",
                         "`docker restart` does not apply it", "same image",
                         "persistent data mounts", "credentials and other settings"):
            self.assertIn(boundary, guide)

    def test_debug_display_and_support_bundle_guidance_does_not_invite_replay_or_disclosure(self):
        source = DOC.read_text()
        logging = source.split("### Runtime Logging Configuration\n", 1)[1].split("\n## ", 1)[0]
        observability = source.split("### Scheduler Health API\n", 1)[1].split("\n### ", 1)[0]
        self.assertNotIn("Enable debug logging temporarily", source)
        guide = " ".join(logging.split())
        for boundary in ("Debug is not a prerequisite", "repeat the failed action",
                         "previous working level", "not proof of underlying recovery",
                         "**Pause Stream**", "**Clear Log Output**", "only the browser display",
                         "complete log file", "configuration and environment information",
                         "Keep it private", "locally reviewed, redacted excerpts",
                         "backups, freeze/thaw", "unresponsive-host incident"):
            self.assertIn(boundary, guide)
        for section in (logging, observability):
            self.assertIn("docs/TROUBLESHOOTING.md#collect-diagnostics-safely", section)
        self.assertIn("not proof that every workload or collector is healthy", observability)

    def test_security_headers_cors_scopes_and_review_baseline_match_source(self):
        source = DOC.read_text()
        guide = " ".join(source.split())
        self.assertNotIn("X-XSS-Protection: 1; mode=block", source)
        self.assertIn("X-XSS-Protection: `0`", source)
        self.assertIn('w.Header().Set("X-XSS-Protection", "0")',
                      (ROOT / "internal/api/security.go").read_text())
        self.assertNotIn("Settings → API Tokens", source)
        self.assertNotIn("### Dismissing Warnings", source)
        self.assertIn("Hardening priorities", source)
        self.assertIn("Recommended hardening steps", source)
        self.assertIn("comma-separated list of exact origins", guide)
        self.assertIn("Vary: Origin", source)
        self.assertIn("agent:exec", source)
        self.assertIn("monitoring-only", source)
        scopes_go = (ROOT / "pkg/auth/scopes.go").read_text()
        canonical_scopes = re.findall(r'Scope[A-Za-z0-9_]+\s*=\s*"([^"]+)"', scopes_go)
        for scope in canonical_scopes:
            if scope == "*":
                continue
            with self.subTest(scope=scope):
                self.assertIn(f"`{scope}`", source)
        review = (ROOT / "docs/SECURITY_REVIEW.md").read_text()
        self.assertEqual(review.encode("utf-8"),
                         (ROOT / "frontend-modern/public/docs/SECURITY_REVIEW.md").read_bytes())
        self.assertIn("internal/api/resourceapi/load_test.go", review)
        self.assertIn("go test ./internal/api ./internal/api/resourceapi", review)
        self.assertIn("func TestLoad_500Node_ConcurrentResources(",
                      (ROOT / "internal/api/resourceapi/load_test.go").read_text())

    def test_auto_registration_credential_pin_and_exec_ceiling_match_source(self):
        source = DOC.read_text(encoding="utf-8")
        section = source.split("### Auto-Registration Security\n", 1)[1].split("\n### ", 1)[0]
        guide = " ".join(section.split())
        setup_go = (ROOT / "internal/api/configapi/config_setup_handlers.go").read_text(encoding="utf-8")

        for marker in (
            "func defaultVerifyAutoRegisterCredential(",
            "func refuseAgentAutoRegisterCredential(",
            "func (h *ConfigHandlers) agentAutoRegisterAuthorityStands(",
            "config.ProxmoxFingerprintsConflict(inst.Fingerprint,",
            "if !(agentAuth && !agentAuthority.installGrant) && !inst.VerifySSLExplicit && inst.VerifySSL && inst.Fingerprint == \"\"",
            "if req.EnableCommands && !apihttp.EnsureScope(w, r, config.ScopeAgentExec)",
        ):
            self.assertIn(marker, setup_go)

        for phrase in (
            "verifies that the matched connection accepts the submitted PVE or PBS token",
            "refusing with HTTP `403` otherwise",
            "rechecks that the agent token is still valid with the same registration authority",
            "never replaces an existing saved TLS certificate pin with a conflicting certificate",
            "never lowers strict TLS verification on a saved connection",
            "requires `agent:exec` on the calling token in addition to `settings:write`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide)

        # Keep the two-bullet list shape expected by registrationSecurityGuide.test.ts.
        bullet_lines = [line for line in section.splitlines() if line.startswith("- ")]
        self.assertEqual(len(bullet_lines), 2)
        self.assertEqual(DOC.read_bytes(), (ROOT / "frontend-modern/public/docs/SECURITY.md").read_bytes())

    def test_security_review_packet_and_diagnostics_log_api_docs_match_source(self):
        review_doc = ROOT / "docs/SECURITY_REVIEW.md"
        auth_packet_doc = ROOT / "docs/security-review/AUTH_CREDENTIAL_REVIEW.md"
        api_doc = ROOT / "docs/API.md"

        review_text = review_doc.read_text(encoding="utf-8")
        auth_packet_text = auth_packet_doc.read_text(encoding="utf-8")
        api_text = api_doc.read_text(encoding="utf-8")

        # Shipped Help mirrors must match repo docs byte-for-byte.
        for src in (review_doc, auth_packet_doc, api_doc):
            mirror = ROOT / "frontend-modern/public" / src.relative_to(ROOT)
            self.assertEqual(src.read_bytes(), mirror.read_bytes(), f"mirror mismatch for {src}")

        # Verify container SSH warning vs block and cluster-peer SSH runtime markers.
        container_ssh_test = (ROOT / "internal/monitoring/container_ssh_collection_test.go").read_text(encoding="utf-8")
        self.assertIn("TestContainerSSHCollectionWarnsWithoutBypassingKeyOrHostTrust", container_ssh_test)
        self.assertNotIn("Review the block on storing host SSH private keys inside Pulse containers", review_text)
        review_norm = " ".join(review_text.split())
        for phrase in (
            "logs a security warning while still using an existing mounted private key under strict host-key verification, rather than blocking key use",
            "Proxmox host-agent cluster-peer SSH sensor reads (enabled under `--enable-proxmox` unless `--disable-cluster-peer-sensors` is set)",
            "internal/monitoring/container_ssh_collection_test.go",
            "internal/hostagent/cluster_sensors.go",
            "internal/api/request_body_authority.go",
            "internal/api/session_read_authority.go",
            "internal/api/token_response_authority.go",
            "internal/api/token_stream_lifetime.go",
            "internal/api/websocket_auth.go",
        ):
            with self.subTest(doc="SECURITY_REVIEW.md", phrase=phrase):
                self.assertIn(phrase, review_norm)

        # Verify every backticked repository file path in both review packets exists.
        path_re = re.compile(r"`((?:internal|pkg|cmd|scripts|docs|\.github)/[A-Za-z0-9_./-]+\.(?:go|sh|md|yml|py))`")
        for doc_path, text in ((review_doc, review_text), (auth_packet_doc, auth_packet_text)):
            for ref in sorted(set(path_re.findall(text))):
                with self.subTest(doc=str(doc_path.relative_to(ROOT)), ref=ref):
                    self.assertTrue((ROOT / ref).exists(), f"missing referenced path {ref}")

        # Verify AUTH_CREDENTIAL_REVIEW.md covers current landed auth/CSRF/SAML/withdrawal/bundle boundaries.
        packet_norm = " ".join(auth_packet_text.split())
        for phrase in (
            "CSRF token lifecycle (4-hour TTL, 3-hour 55-minute cookie cap, proactive GET refresh)",
            "exact-origin CSRF checks on proxy-auth, Basic, and API-token browser writes",
            "SP-initiated SAML login cookie binding, single-use replay rejection, default-off `allowIdpInitiated`, validated SP-initiated SLO, issuer-scoped SSO principals",
            "Logged-out sessions and revoked or narrowed tokens lose access promptly on in-flight request bodies, SSE streams, ZIP support-bundle downloads, and open WebSocket connections.",
            "support-bundle `system-info.json` summaries expose only allowlisted diagnostic metadata or credential presence",
            "internal/api/log_bundle.go",
            "internal/api/log_handlers.go",
        ):
            with self.subTest(doc="AUTH_CREDENTIAL_REVIEW.md", phrase=phrase):
                self.assertIn(phrase, packet_norm)

        # Verify docs/API.md Diagnostics and Logs contracts match Go source.
        diagnostics_go = (ROOT / "internal/api/diagnostics.go").read_text(encoding="utf-8")
        routes_go = (ROOT / "internal/api/router_routes_registration.go").read_text(encoding="utf-8")
        log_handlers_go = (ROOT / "internal/api/log_handlers.go").read_text(encoding="utf-8")
        log_bundle_go = (ROOT / "internal/api/log_bundle.go").read_text(encoding="utf-8")

        self.assertIn("const diagnosticsCacheTTL = 45 * time.Second", diagnostics_go)
        self.assertIn('w.Header().Set("X-Diagnostics-Cached-At"', diagnostics_go)
        self.assertIn("func (r *Router) diagnosticsForCaller(", diagnostics_go)
        self.assertIn('r.mux.HandleFunc("/api/logs/stream", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.logHandlers.HandleStreamLogs)))', routes_go)
        self.assertIn('r.mux.HandleFunc("/api/logs/download", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.logHandlers.HandleDownloadBundle)))', routes_go)
        self.assertIn("ticker := time.NewTicker(streamAuthorityRecheckInterval)", log_handlers_go)
        stream_authority_go = (ROOT / "internal/api/stream_sign_in_authority.go").read_text(encoding="utf-8")
        self.assertIn("var streamAuthorityRecheckInterval = 15 * time.Second", stream_authority_go)
        self.assertIn("retainResponseAuthority(h.config, config.ScopeSettingsRead, true, responseMediaZIP, h.writeDownloadBundle)", log_handlers_go)
        self.assertIn("http.MaxBytesReader(w, r.Body, 4096)", log_handlers_go)
        self.assertIn('validLevels := map[string]bool{"debug": true, "info": true, "warn": true, "error": true}', log_handlers_go)
        for env_key in ('"GOMAXPROCS"', '"GOGC"', '"GOMEMLIMIT"'):
            self.assertIn(env_key, log_bundle_go)

        api_norm = " ".join(api_text.split())
        for phrase in (
            "cached per scope for 45 seconds (singleflight-deduped with a 30-second compute timeout and an `X-Diagnostics-Cached-At` RFC3339 response header)",
            "API-token callers see only the API tokens they are permitted to manage",
            "All four log routes require instance-level administrator authority (`403` for tenant-bound API tokens and non-admin proxy-auth callers):",
            "Rechecks the session, password sign-in or instance token before writes and every 15 seconds while idle, so logout, a changed password or token withdrawal closes the stream.",
            "Losing the administrator role closes it within about 25 seconds.",
            "downloads a private ZIP archive (`pulse-support-bundle-<timestamp>.zip`) containing `pulse.log`",
            "plus validated `GOMAXPROCS`, `GOGC`, and `GOMEMLIMIT` values (invalid values become `[REDACTED]`), never the full process environment.",
            "Raw log files are **not** scrubbed, so treat the archive as private rather than an anonymised export or a configuration backup.",
            "accepts a JSON body up to 4096 bytes (`{\"level\": \"debug\"|\"info\"|\"warn\"|\"error\"}`, case-insensitive, returning `400` on invalid levels)",
            "persists it to `system.json` so `debug` stays active across restarts until set back to `info`.",
        ):
            with self.subTest(doc="API.md", phrase=phrase):
                self.assertIn(phrase, api_norm)

    def test_sso_outbound_network_boundaries_match_runtime(self):
        source = DOC.read_text(encoding="utf-8")
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/SECURITY.md").read_bytes(),
        )
        section = source.split("### SSO / Single Sign-On\n", 1)[1].split("\n### ", 1)[0]
        guide = " ".join(section.split())

        for phrase in (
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
            "always blocked ahead of every allow flag",
            "`100.64.0.0/10`",
            "`192.0.0.0/24`",
            "`198.18.0.0/15`",
            "`240.0.0.0/4`",
            "15-second HTTP client timeout on both the default and custom CA bundle clients",
            "IPv6 transition addresses embedding blocked IPv4 destinations",
            "redirects must stay on the same origin",
            "docs/OIDC.md#outbound-network-boundaries-for-idp-fetches",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide)

        sso_outbound = (ROOT / "internal/api/sso_outbound.go").read_text(encoding="utf-8")
        for marker in (
            'AllowedSchemes:      []string{"http", "https"}',
            "AllowPrivateIPs:     true",
            "AllowLoopback:       allowLoopbackSSOFetch",
        ):
            self.assertIn(marker, sso_outbound)

        outbound_http = (ROOT / "pkg/securityutil/outbound_http.go").read_text(encoding="utf-8")
        for marker in (
            '"loopback addresses are not allowed"',
            '"169.254.169.254"',
            '"169.254.169.0/24"',
            '"169.254.170.0/24"',
            '"fd00:ec2::/64"',
            '"fd20:ce::254"',
            '"100.100.100.200"',
            '"192.0.0.192"',
            '"168.63.129.16"',
            "TreatSpecialUseAsPrivate",
            '"link-local addresses are not allowed"',
            '"metadata.google.internal", "metadata.goog"',
            '"redirects must stay on the same origin"',
            "EmbeddedIPv4Candidates(ip)",
        ):
            self.assertIn(marker, outbound_http)

        oidc_service = (ROOT / "internal/api/oidc_service.go").read_text(encoding="utf-8")
        self.assertIn("const oidcHTTPClientTimeout = 15 * time.Second", oidc_service)

        full_guide = " ".join(source.split())
        for phrase in (
            "`bound_by_token_ids`, `bound_by_token_names`",
            "Revoke the superseded token in **Settings → Security → API Access**",
            "admitted on its next reconnect instead of reinstalling again",
        ):
            with self.subTest(reinstall_phrase=phrase):
                self.assertIn(phrase, full_guide)

        token_binding = (ROOT / "internal/api/agent_exec_token_binding.go").read_text(encoding="utf-8")
        for marker in (
            'Strs("bound_by_token_ids", holderIDs)',
            'Strs("bound_by_token_names", holderNames)',
            "revoke the superseded token (Settings > Security > API Access) instead of reinstalling again",
        ):
            self.assertIn(marker, token_binding)

    def test_host_local_agent_security_opt_outs_match_runtime(self):
        source = DOC.read_text(encoding="utf-8")
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/SECURITY.md").read_bytes(),
        )
        guide = " ".join(source.split())

        for phrase in (
            "pvesh get /cluster/status",
            "/root/.ssh/id_ed25519",
            "/root/.ssh/id_rsa",
            "8 seconds per peer and 15 seconds total",
            "--disable-cluster-peer-sensors",
            "PULSE_DISABLE_CLUSTER_PEER_SENSORS=true",
            "Centralized agent profiles cannot override this local opt-out.",
            "docs/TEMPERATURE_MONITORING.md#proxmox-cluster-peer-sensor-collection",
            "Host-local Docker registry credentials",
            "X-Registry-Auth",
            "Those credentials stay on the agent host and are never sent to the Pulse server.",
            "--disable-registry-credentials",
            "PULSE_DISABLE_REGISTRY_CREDENTIALS=true",
            "docs/AGENT_SECURITY.md#agent-privilege-model",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide)

        agent_main = (ROOT / "cmd/pulse-agent/main.go").read_text(encoding="utf-8")
        for marker in (
            "PULSE_DISABLE_CLUSTER_PEER_SENSORS",
            '"disable-cluster-peer-sensors"',
            "PULSE_DISABLE_REGISTRY_CREDENTIALS",
            '"disable-registry-credentials"',
        ):
            self.assertIn(marker, agent_main)

        cluster_sensors = (
            ROOT / "internal/hostagent/cluster_sensors.go"
        ).read_text(encoding="utf-8")
        for marker in (
            "clusterSensorsPerPeerTimeout = 8 * time.Second",
            "clusterSensorsTotalBudget    = 15 * time.Second",
            '"/root/.ssh/id_ed25519"',
            '"/root/.ssh/id_rsa"',
        ):
            self.assertIn(marker, cluster_sensors)

        docker_agent = (ROOT / "internal/dockeragent/agent.go").read_text(
            encoding="utf-8"
        )
        self.assertIn("if cfg.DisableRegistryCredentials {", docker_agent)

    def test_global_security_warning_banner_guidance_matches_runtime(self):
        source = DOC.read_text(encoding="utf-8")
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/SECURITY.md").read_bytes(),
        )
        guide = " ".join(source.split())

        for phrase in (
            "### Global Security Warning Banner",
            "Enable Security →",
            "Settings → Security → Overview",
            "Show Details",
            "detailLevel=privileged",
            "Security score: X/5",
            "Credentials encrypted at rest",
            "Export requires authentication",
            "API token configured",
            "Authentication enabled",
            "HTTPS connection",
            "Audit logging enabled (not scored)",
            "backend-detected `hasHTTPS`",
            "detailLevel=public",
            "Authentication is disabled",
            "Full posture checks require authentication and administrator access.",
            "detailLevel=authenticated",
            "For 1 day",
            "For 1 week",
            "Forever",
            "securityWarningDismissed",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide)

        warning_tsx = (
            ROOT / "frontend-modern/src/components/SecurityWarning.tsx"
        ).read_text(encoding="utf-8")
        for marker in (
            "const DISMISSED_STORAGE_KEY = 'securityWarningDismissed';",
            "{ duration: 'day', label: 'For 1 day' }",
            "{ duration: 'week', label: 'For 1 week' }",
            "{ duration: 'forever', label: 'Forever' }",
            "Boolean(data.hasHTTPS || runningOverHttps)",
            "label: 'Credentials encrypted at rest'",
            "label: 'Export requires authentication'",
            "label: 'API token configured'",
            "label: 'Authentication enabled'",
            "label: 'HTTPS connection'",
            "label: 'Audit logging enabled'",
            "note: 'not scored'",
            'fallback="Authentication is disabled"',
            "Full posture checks require authentication and administrator access.",
            "Enable Security →",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, warning_tsx)

        presentation_ts = (
            ROOT / "frontend-modern/src/utils/securityScorePresentation.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "if (detailLevel === 'authenticated')",
            "if (detailLevel === 'public')",
            "if (!options.exportProtected)",
            "return Boolean(options.publicAccess && !options.hasHTTPS);",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, presentation_ts)

    def test_export_contents_and_org_bound_token_boundaries_match_source(self):
        source = DOC.read_text(encoding="utf-8")
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/SECURITY.md").read_bytes(),
        )
        guide = " ".join(source.split())

        for phrase in (
            "SSO provider configuration (including client secrets)",
            "API-token records",
            "Apprise and external dead-man watchdog settings",
            "alert rules, overrides, intent policies and schedules",
            "guest metadata",
            "TrueNAS, vSphere, and Machine Availability connections",
            '"accessCredentialsRestored": false',
            "Organization binding boundary:",
            "POST /api/security/reset-lockout",
            "/api/security/tokens",
            "/api/security/sso/providers",
            "/api/system/settings/update",
            "/api/logs/level",
            "/api/updates/status",
            "/api/settings/relay",
            "instance-wide (unbound or `default`-bound) `settings:write` token",
            "Tokens bound to a non-default organization are refused with HTTP `403`.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, guide)

        export_go = (ROOT / "internal/config/export.go").read_text(encoding="utf-8")
        for marker in (
            'AlertIntent   *alerts.AlertIntentPolicyDocument `json:"alertIntentPolicies,omitempty"`',
            'Apprise       notifications.AppriseConfig       `json:"apprise"`',
            'DeadMan       notifications.DeadManConfig       `json:"deadMan"`',
            'GuestMetadata map[string]*GuestMetadata         `json:"guestMetadata,omitempty"`',
            'SSO           *SSOConfig                        `json:"sso,omitempty"`',
            'APITokens     []APITokenRecord                  `json:"apiTokens,omitempty"`',
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, export_go)

        export_handler = (
            ROOT / "internal/api/configapi/config_export_import_handlers.go"
        ).read_text(encoding="utf-8")
        self.assertIn('"accessCredentialsRestored": !keepAccessCredentials', export_handler)

        org_bound_test = (
            ROOT / "internal/api/org_bound_token_authority_test.go"
        ).read_text(encoding="utf-8")
        for route in (
            '"/api/system/settings/update"',
            '"/api/system/settings"',
            '"/api/security/sso/providers"',
            '"/api/security/tokens"',
            '"/api/security/reset-lockout"',
            '"/api/logs/level"',
            '"/api/updates/status"',
            '"/api/settings/relay"',
        ):
            with self.subTest(route=route):
                self.assertIn(route, org_bound_test)

    def test_proxmox_proxy_channel_and_runtime_branding_boundaries_match_source(self):
        security_doc = " ".join(DOC.read_text(encoding="utf-8").split())
        agent_sec_path = ROOT / "docs/AGENT_SECURITY.md"
        self.assertEqual(
            agent_sec_path.read_bytes(),
            (ROOT / "frontend-modern/public/docs/AGENT_SECURITY.md").read_bytes(),
        )
        agent_sec = " ".join(agent_sec_path.read_text(encoding="utf-8").split())

        for phrase in (
            "Narrow white-label branding boundary:",
            "PUT /api/runtime/branding",
            "256 KiB request body limit",
            "403 white_label_required",
            "GET /api/runtime/branding",
            "/api/agent/proxmox-proxy/ws",
            "keeping `/api/agent/ws` restricted to `agent:exec`",
            "docs/AGENT_SECURITY.md#read-only-outbound-proxmox-and-pbs-api-proxy",
        ):
            with self.subTest(doc="SECURITY.md", phrase=phrase):
                self.assertIn(phrase, security_doc)

        for phrase in (
            "### Read-Only Outbound Proxmox and PBS API Proxy",
            "/api/agent/proxmox-proxy/ws",
            "opens no `operation-receipts.db`",
            "separate `proxmoxProxyAgents` table",
            "continues to reject `monitoring_collector` tokens unchanged",
            "`agent:report` scope bound to at most one organization",
            "`bound_agent_id`, `bound_hostname`, and token-identity ownership checks",
            "**30-second** default (**60-second** max) timeout",
            "**8 MiB** uncompressed response cap",
            "**768 KiB** base64-gzipped frame cap",
            "`proxmox-pve-proxy.json` or `proxmox-pbs-proxy.json`",
            "`https://127.0.0.1:8006` for PVE, `https://127.0.0.1:8007` for PBS",
            "`/etc/pve/local/pve-ssl.pem` for PVE, `/etc/proxmox-backup/proxy.pem` for PBS",
            "split-port agent ingest currently routes `/api/agent/ws` and `/api/agents/*` rather than `/api/agent/proxmox-proxy/ws`",
        ):
            with self.subTest(doc="docs/AGENT_SECURITY.md", phrase=phrase):
                self.assertIn(phrase, agent_sec)

        agentexec_proxy = (ROOT / "internal/agentexec/proxmox_proxy.go").read_text(encoding="utf-8")
        for marker in (
            'defaultProxmoxProxyTimeoutSeconds  = 30',
            'maxProxmoxProxyTimeoutSeconds      = 60',
            'maxProxmoxProxyDecompressedBytes   = 8 << 20',
            'maxProxmoxProxyEncodedPayloadBytes = 768 << 10',
            'strings.HasPrefix(path, "/api2/json/")',
            'func (s *Server) HandleProxmoxProxyWebSocket(',
            's.proxmoxProxyAgents[sessionKey] = ac',
        ):
            with self.subTest(file="internal/agentexec/proxmox_proxy.go", marker=marker):
                self.assertIn(marker, agentexec_proxy)

        token_binding = (ROOT / "internal/api/agent_exec_token_binding.go").read_text(encoding="utf-8")
        for marker in (
            "func (r *Router) admitProxmoxProxyToken(",
            "record.HasScope(config.ScopeAgentReport)",
            "if len(orgs) > 1 {",
            'record.Metadata["bound_agent_id"]',
            'record.Metadata["bound_hostname"]',
            "agenttokens.CredentialKindMonitoringCollector",
        ):
            with self.subTest(file="internal/api/agent_exec_token_binding.go", marker=marker):
                self.assertIn(marker, token_binding)

        hostagent_proxy = (ROOT / "internal/hostagent/proxmox_proxy.go").read_text(encoding="utf-8")
        for marker in (
            'defaultPVELoopbackBaseURL = "https://127.0.0.1:8006"',
            'defaultPBSLoopbackBaseURL = "https://127.0.0.1:8007"',
            '"proxmox-pve-proxy.json"',
            '"proxmox-pbs-proxy.json"',
            '0o600',
            'certPath = "/etc/pve/local/pve-ssl.pem"',
            'certPath = "/etc/proxmox-backup/proxy.pem"',
        ):
            with self.subTest(file="internal/hostagent/proxmox_proxy.go", marker=marker):
                self.assertIn(marker, hostagent_proxy)

        hostagent_commands = (ROOT / "internal/hostagent/commands.go").read_text(encoding="utf-8")
        self.assertIn("func NewProxmoxProxyClient(", hostagent_commands)
        self.assertIn('wsEndpoint = "/api/agent/proxmox-proxy/ws"', hostagent_commands)

        branding_go = (ROOT / "internal/api/runtime_branding.go").read_text(encoding="utf-8")
        self.assertIn("const maxRuntimeBrandingBodyBytes = 256 << 10", branding_go)
        self.assertIn('"white_label_required"', branding_go)
        reg_router = (ROOT / "internal/api/router_routes_registration.go").read_text(encoding="utf-8")
        self.assertIn("HandleUpdateRuntimeBranding", reg_router)
        server_go = (ROOT / "pkg/server/server.go").read_text(encoding="utf-8")
        self.assertIn('case "/api/agent/ws",', server_go)
        self.assertNotIn('"/api/agent/proxmox-proxy/ws"', server_go)

    def test_security_review_and_auth_packet_cover_proxmox_proxy_branding_redaction_and_sqlite_bounds(self):
        review_doc = ROOT / "docs/SECURITY_REVIEW.md"
        auth_packet_doc = ROOT / "docs/security-review/AUTH_CREDENTIAL_REVIEW.md"
        for src in (review_doc, auth_packet_doc):
            mirror = ROOT / "frontend-modern/public" / src.relative_to(ROOT)
            self.assertEqual(src.read_bytes(), mirror.read_bytes(), f"mirror mismatch for {src}")

        review_norm = " ".join(review_doc.read_text(encoding="utf-8").split())
        for phrase in (
            "narrow organization-owner `PUT /api/runtime/branding` (`white_label` entitlement without instance-admin `/api/system/settings/update` access)",
            "`internal/api/runtime_branding.go`",
            "`internal/api/runtime_branding_test.go`",
            "dedicated read-only `/api/agent/proxmox-proxy/ws` channel (`proxmoxProxyAgents` session isolation",
            "`internal/agentexec/proxmox_proxy.go`",
            "`internal/agentexec/proxmox_proxy_test.go`",
            "`internal/api/agent_exec_token_binding.go`",
            "`internal/hostagent/proxmox_proxy.go`",
            "`internal/hostagent/proxmox_proxy_test.go`",
            "signed download URL redaction (`scheme://host/path`, stripping query credentials, fragments, and userinfo",
            "`internal/updates/display_url.go`",
            "`internal/updates/display_url_test.go`",
            "`internal/updates/pro_runtime_switch.go`",
            "`internal/updates/pro_runtime_switch_test.go`",
            "fail-fast SQLite driver panic containment through `pkg/db.OpenSQLite` (enforced across all production SQLite opens, including `cloudcp`)",
            "bounded 45-second `metrics.db` write transactions, and 3-minute `metrics.db` persistence-stall detection wired into both the independent `metrics-persistence` system alert and external watchdog `/fail`",
            "`pkg/db/sqlite_fatal.go`",
            "`pkg/db/sqlite_fatal_test.go`",
            "`pkg/metrics/store.go`",
            "`internal/monitoring/monitor_alerts.go`",
            "`internal/monitoring/system_alerts.go`",
        ):
            with self.subTest(doc="SECURITY_REVIEW.md", phrase=phrase):
                self.assertIn(phrase, review_norm)

        packet_norm = " ".join(auth_packet_doc.read_text(encoding="utf-8").split())
        for phrase in (
            "narrow organization-owner `PUT /api/runtime/branding` (`white_label` entitlement without instance-admin `/api/system/settings/update` access)",
            "signed Pro download URL query-string stripping (`scheme://host/path`)",
            "signed Pro download URLs strip query-string credentials, fragments, and userinfo to `scheme://host/path`",
            "Organization-admin white-label edits via `PUT /api/runtime/branding` require the `white_label` entitlement and `settings:write`, stay bounded to the branding fields (256 KiB payload limit)",
            "`internal/api/router_routes_registration.go`",
            "`internal/api/runtime_branding.go`",
            "`internal/api/runtime_branding_test.go`",
            "`internal/updates/display_url.go`",
            "`internal/updates/display_url_test.go`",
        ):
            with self.subTest(doc="AUTH_CREDENTIAL_REVIEW.md", phrase=phrase):
                self.assertIn(phrase, packet_norm)

        # Bind SQLite panic containment and metrics write/stall bounds to source.
        sqlite_fatal = (ROOT / "pkg/db/sqlite_fatal.go").read_text(encoding="utf-8")
        self.assertIn("func OpenSQLite(dsn string) (*sql.DB, error)", sqlite_fatal)
        sqlite_test = (ROOT / "pkg/db/sqlite_fatal_test.go").read_text(encoding="utf-8")
        self.assertIn("func TestProductionCodeUsesOpenSQLiteInsteadOfRawSQLiteOpen(", sqlite_test)
        metrics_store = (ROOT / "pkg/metrics/store.go").read_text(encoding="utf-8")
        self.assertIn("defaultWriteTxTimeout  = 45 * time.Second", metrics_store)
        self.assertIn("DefaultIngestionStallAfter = 3 * time.Minute", metrics_store)
        monitor_alerts = (ROOT / "internal/monitoring/monitor_alerts.go").read_text(encoding="utf-8")
        self.assertIn("m.metricsStore.IngestionStall(now, m.metricsStore.IngestionStallAfter())", monitor_alerts)
        system_alerts = (ROOT / "internal/monitoring/system_alerts.go").read_text(encoding="utf-8")
        self.assertIn("alerts.MetricsPersistenceAlertType", system_alerts)

    def test_security_review_covers_outbound_metadata_floor_oidc_timeout_and_superseded_tokens(self):
        review_doc = ROOT / "docs/SECURITY_REVIEW.md"
        review_mirror = ROOT / "frontend-modern/public/docs/SECURITY_REVIEW.md"
        self.assertEqual(review_doc.read_bytes(), review_mirror.read_bytes())

        review_norm = " ".join(review_doc.read_text(encoding="utf-8").split())
        for phrase in (
            "15-second HTTP client timeout on OIDC IdP discovery, JWKS refresh, code exchange, and refresh requests across both default and custom-CA clients",
            "`internal/api/oidc_service.go`",
            "`internal/api/oidc_service_test.go`",
            "`internal/api/oidc_jwks_timeout_test.go`",
            "exclusive token-to-agent ownership binding (`bound_agent_id`) refuses conflicting unexpired command-token bindings even for a live holder",
            "Settings → Security → API Access",
            "`internal/agentexec/server.go`",
            "`internal/agentexec/server_coverage_test.go`",
            "`internal/api/host_agent_removal_lifecycle_integration_test.go`",
            "never-allowed cloud metadata and credential endpoint floor (`169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`, `168.63.129.16`",
            "Pulse Cloud hosted-tenant outbound refusals covering private, loopback, link-local, and shared/special-use internal ranges (`100.64.0.0/10`, `192.0.0.0/24`, `198.18.0.0/15`, `240.0.0.0/4`)",
            "`internal/securityutil/connection_outbound.go`",
            "`internal/securityutil/connection_outbound_test.go`",
            "`internal/securityutil/tenant_outbound.go`",
            "`internal/securityutil/tenant_outbound_test.go`",
            "`pkg/securityutil/outbound_http_test.go`",
        ):
            with self.subTest(doc="SECURITY_REVIEW.md", phrase=phrase):
                self.assertIn(phrase, review_norm)

        outbound_go = (ROOT / "pkg/securityutil/outbound_http.go").read_text(encoding="utf-8")
        for cidr in ("169.254.170.0/24", "fd20:ce::254", "100.100.100.200"):
            self.assertIn(cidr, outbound_go)
        oidc_go = (ROOT / "internal/api/oidc_service.go").read_text(encoding="utf-8")
        self.assertIn("const oidcHTTPClientTimeout = 15 * time.Second", oidc_go)
        binding_go = (ROOT / "internal/api/agent_exec_token_binding.go").read_text(encoding="utf-8")
        self.assertIn('"bound_by_token_ids"', binding_go)

    def test_security_review_and_auth_packet_cover_sso_trusted_origins_and_oidc_timeout(self):
        review_doc = ROOT / "docs/SECURITY_REVIEW.md"
        auth_packet_doc = ROOT / "docs/security-review/AUTH_CREDENTIAL_REVIEW.md"
        for src in (review_doc, auth_packet_doc):
            mirror = ROOT / "frontend-modern/public" / src.relative_to(ROOT)
            self.assertEqual(src.read_bytes(), mirror.read_bytes(), f"mirror mismatch for {src}")

        review_norm = " ".join(review_doc.read_text(encoding="utf-8").split())
        for phrase in (
            "host-only `PULSE_SSO_TRUSTED_ORIGINS` exact `https://` opt-in for same-host loopback and link-local unicast SSO providers",
            "keys origins by IDNA ASCII host to match `net/http` connection pooling",
            "binds dialer relaxation to the round tripper's matched origin context",
            "ignored in hosted Pulse Cloud mode",
            "`internal/api/sso_outbound.go`",
            "`internal/api/sso_trusted_origins_test.go`",
            "`pkg/securityutil/local_address_origins.go`",
            "`pkg/securityutil/local_address_origins_test.go`",
        ):
            with self.subTest(doc="SECURITY_REVIEW.md", phrase=phrase):
                self.assertIn(phrase, review_norm)

        packet_norm = " ".join(auth_packet_doc.read_text(encoding="utf-8").split())
        for phrase in (
            "15-second OIDC IdP HTTP client timeout across default and custom-CA clients",
            "host-only `PULSE_SSO_TRUSTED_ORIGINS` exact `https://` opt-in for same-host loopback and link-local unicast SSO fetches (ignored in hosted Pulse Cloud mode)",
            "OIDC IdP discovery, JWKS refresh, code exchange, and refresh requests enforce a 15-second HTTP client timeout on both default and custom-CA clients",
            "host-configured `PULSE_SSO_TRUSTED_ORIGINS` relaxes loopback and link-local unicast checks only for exact IDNA ASCII `https://` SSO origins bound to the round tripper's request context",
            "`internal/api/sso_outbound.go`",
            "`internal/api/oidc_jwks_timeout_test.go`",
            "`internal/api/sso_trusted_origins_test.go`",
            "`pkg/securityutil/local_address_origins.go`",
            "`pkg/securityutil/local_address_origins_test.go`",
        ):
            with self.subTest(doc="AUTH_CREDENTIAL_REVIEW.md", phrase=phrase):
                self.assertIn(phrase, packet_norm)

        sso_outbound_go = (ROOT / "internal/api/sso_outbound.go").read_text(encoding="utf-8")
        self.assertIn('const ssoTrustedOriginsEnv = "PULSE_SSO_TRUSTED_ORIGINS"', sso_outbound_go)
        self.assertIn("LocalAddressOrigins: ssoTrustedOrigins()", sso_outbound_go)
        local_origins_go = (ROOT / "pkg/securityutil/local_address_origins.go").read_text(encoding="utf-8")
        self.assertIn("func ParseLocalAddressOrigins(", local_origins_go)

    def test_root_security_guide_covers_sso_trusted_origins(self):
        self.assertEqual(
            DOC.read_bytes(),
            (ROOT / "frontend-modern/public/docs/SECURITY.md").read_bytes(),
        )
        guide_norm = " ".join(DOC.read_text(encoding="utf-8").split())
        for phrase in (
            "PULSE_SSO_TRUSTED_ORIGINS",
            "host environment variable only",
            "opt in exact `https://` origins",
            "keeping TLS verification, same-origin redirects, and the cloud metadata block enforced",
            "add the provider host to `NO_PROXY` if `HTTP_PROXY` or `HTTPS_PROXY` is set",
            "hosted Pulse Cloud ignores this variable",
        ):
            with self.subTest(doc="SECURITY.md", phrase=phrase):
                self.assertIn(phrase, guide_norm)

        sso_outbound_go = (ROOT / "internal/api/sso_outbound.go").read_text(encoding="utf-8")
        self.assertIn('const ssoTrustedOriginsEnv = "PULSE_SSO_TRUSTED_ORIGINS"', sso_outbound_go)
        self.assertIn("Ignoring SSO trusted origins in hosted mode", sso_outbound_go)

    def test_security_guides_cover_webhook_and_companion_cloud_metadata_floor(self):
        for rel_src, rel_mirror in (
            ("SECURITY.md", "frontend-modern/public/docs/SECURITY.md"),
            ("docs/PRODUCTION_SECURITY.md", "frontend-modern/public/docs/PRODUCTION_SECURITY.md"),
        ):
            src = ROOT / rel_src
            mirror = ROOT / rel_mirror
            self.assertEqual(src.read_bytes(), mirror.read_bytes())
            guide_norm = " ".join(src.read_text(encoding="utf-8").split())
            for phrase in (
                "Alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks enforce",
                "ahead of **Allowed Private IP Ranges for Webhooks** at both URL validation and dial time",
                "Cloud Companion off-site webhooks also refuse private, loopback, link-local, and special-use internal ranges",
            ):
                with self.subTest(doc=rel_src, phrase=phrase):
                    self.assertIn(phrase, guide_norm)

        outbound_go = (ROOT / "pkg/securityutil/outbound_http.go").read_text(encoding="utf-8")
        self.assertIn("func IsCloudMetadataIP(", outbound_go)
        self.assertIn("func IsCloudMetadataHostname(", outbound_go)
        webhook_ssrf = (ROOT / "internal/notifications/webhook_ssrf.go").read_text(encoding="utf-8")
        self.assertIn("if isCloudMetadataWebhookHost(host)", webhook_ssrf)
        self.assertIn("if pkgsecurityutil.IsCloudMetadataIP(ip)", webhook_ssrf)
        webhook_delivery = (ROOT / "internal/notifications/webhook_delivery.go").read_text(encoding="utf-8")
        self.assertIn("if pkgsecurityutil.IsCloudMetadataHostname(host)", webhook_delivery)
        self.assertIn("if pkgsecurityutil.IsCloudMetadataIP(ip)", webhook_delivery)
        companion_go = (ROOT / "internal/api/companion_handlers.go").read_text(encoding="utf-8")
        self.assertIn("pkgsecurityutil.IsCloudMetadataHostname(lowerHost)", companion_go)
        self.assertIn("pkgsecurityutil.IsCloudMetadataIP(ip) || pkgsecurityutil.IsSpecialUseInternalIP(ip)", companion_go)

        review_src = ROOT / "docs/SECURITY_REVIEW.md"
        review_mirror = ROOT / "frontend-modern/public/docs/SECURITY_REVIEW.md"
        self.assertEqual(review_src.read_bytes(), review_mirror.read_bytes())
        review_norm = " ".join(review_src.read_text(encoding="utf-8").split())
        for phrase in (
            "alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks",
            "ahead of **Allowed Private IP Ranges for Webhooks** at both URL validation and pinned dial time",
            "`6to4`/`Teredo` embedded IPv4 forms",
            "trailing-dot FQDNs",
            "URL link-local literals parsed via `net.IP` refused unconditionally",
            "`pkg/securityutil/outbound_http.go`",
            "`pkg/securityutil/cloud_metadata_test.go`",
            "`internal/notifications/webhook_ssrf.go`",
            "`internal/notifications/webhook_delivery.go`",
            "`internal/notifications/webhook_metadata_floor_test.go`",
            "`internal/api/companion_handlers.go`",
            "`internal/api/companion_webhook_validation_test.go`",
        ):
            with self.subTest(doc="docs/SECURITY_REVIEW.md", phrase=phrase):
                self.assertIn(phrase, review_norm)

    def test_security_review_baseline_script_runs_documented_boundaries(self):
        script = (ROOT / "scripts/security_review_auth_credentials.sh").read_text(encoding="utf-8")
        self.assertIn("./pkg/securityutil", script)
        for test_name in (
            "TestHandleUpdateRuntimeBrandingRequiresWhiteLabelEntitlement",
            "TestHandleUserRoleActions",
            "TestLicenseEntitlementsWithholdLicenseeFieldsFromTokensWithoutSettingsRead",
            "TestLicenseStatusAndLedgerRoutesRequireReadScopes",
            "TestLogStreamRejectsWithdrawnTokenAuthority",
            "TestOIDCServiceRecoversAfterHungJWKSRequest",
            "TestRBACAdminResetRequestLifetime",
            "TestRBACEndpointsRequireAuthInAPIMode",
            "TestRBACHandlersReportLegacyMigrationFailure",
            "TestRBACHandlersReportSQLiteReadFailure",
            "TestRBACIntegrityCheck_RejectsCrossTenantQueryOrgID",
            "TestRBACIntegrityQueryRejectsDamagedSelection",
            "TestRBACUserActionPathsRejectBeforeStoreAndBody",
            "TestResetAdminRoleEndpoint_RejectsCrossTenantBodyOrgID",
            "TestSAMLSPPathsStayOnPublicAuthority",
            "TestSSOOutboundHTTPOptions_TrustedOrigins",
            "TestSSOProviderWritesRequireInstanceWideToken",
            "TestSessionReadLogoutJSON",
            "TestSessionReadLogoutWebSocket",
            "TestSupportBundleMediaDoesNotWidenAssistantResults",
            "TestWithoutLicenseeBillingFieldsClearsEveryLicenseeField",
        ):
            with self.subTest(test_name=test_name):
                self.assertIn(test_name, script)

    def test_security_review_packet_covers_rbac_boundaries_and_deduplicates_entries(self):
        review_src = ROOT / "docs/SECURITY_REVIEW.md"
        review_mirror = ROOT / "frontend-modern/public/docs/SECURITY_REVIEW.md"
        packet_src = ROOT / "docs/security-review/AUTH_CREDENTIAL_REVIEW.md"
        packet_mirror = ROOT / "frontend-modern/public/docs/security-review/AUTH_CREDENTIAL_REVIEW.md"
        self.assertEqual(review_src.read_bytes(), review_mirror.read_bytes())
        self.assertEqual(packet_src.read_bytes(), packet_mirror.read_bytes())

        review_text = review_src.read_text(encoding="utf-8")
        self.assertEqual(review_text.count("- `pkg/securityutil/outbound_http.go`"), 1)

        for label, path in (
            ("docs/SECURITY_REVIEW.md", review_src),
            ("docs/security-review/AUTH_CREDENTIAL_REVIEW.md", packet_src),
        ):
            norm = " ".join(path.read_text(encoding="utf-8").split())
            for phrase in (
                "rbac_store_unavailable",
                "self_modification_denied",
                "self_deprovision_denied",
                "/api/admin/rbac/integrity",
                "/api/admin/rbac/reset-admin",
                "request_cancelled",
                "`internal/api/access_control_handlers.go`",
                "`internal/api/access_admin_handlers.go`",
                "`internal/api/access_admin_recovery.go`",
            ):
                with self.subTest(doc=label, phrase=phrase):
                    self.assertIn(phrase, norm)

    def test_security_guides_and_review_packet_cover_license_route_scopes(self):
        for rel_src, rel_mirror in (
            ("SECURITY.md", "frontend-modern/public/docs/SECURITY.md"),
            ("docs/UPGRADE_v6.md", "frontend-modern/public/docs/UPGRADE_v6.md"),
            ("docs/PRODUCTION_SECURITY.md", "frontend-modern/public/docs/PRODUCTION_SECURITY.md"),
            ("docs/SECURITY_REVIEW.md", "frontend-modern/public/docs/SECURITY_REVIEW.md"),
            (
                "docs/security-review/AUTH_CREDENTIAL_REVIEW.md",
                "frontend-modern/public/docs/security-review/AUTH_CREDENTIAL_REVIEW.md",
            ),
        ):
            src = ROOT / rel_src
            mirror = ROOT / rel_mirror
            self.assertEqual(src.read_bytes(), mirror.read_bytes())
            norm = " ".join(src.read_text(encoding="utf-8").split())
            for phrase in (
                "/api/license/status",
                "settings:read",
                "/api/license/monitored-system-ledger",
                "monitoring:read",
                "/api/license/entitlements",
                "licensed_email",
                "expires_at",
                "days_remaining",
                "in_grace_period",
                "grace_period_end",
                "payment_failed",
                "/api/license/commercial-posture",
            ):
                with self.subTest(doc=rel_src, phrase=phrase):
                    self.assertIn(phrase, norm)

        for rel_review in (
            "docs/SECURITY_REVIEW.md",
            "docs/security-review/AUTH_CREDENTIAL_REVIEW.md",
        ):
            norm = " ".join((ROOT / rel_review).read_text(encoding="utf-8").split())
            for source_ref in (
                "`internal/api/router_routes_licensing.go`",
                "`internal/api/subscription_entitlements.go`",
                "`internal/api/license_route_scope_test.go`",
            ):
                with self.subTest(doc=rel_review, source_ref=source_ref):
                    self.assertIn(source_ref, norm)

        router_go = (ROOT / "internal/api/router_routes_licensing.go").read_text(encoding="utf-8")
        self.assertIn(
            'r.mux.HandleFunc("/api/license/status", RequireAdmin(r.config, RequireScope(config.ScopeSettingsRead, r.licenseHandlers.HandleLicenseStatus)))',
            router_go,
        )
        self.assertIn(
            'r.mux.HandleFunc("GET /api/license/monitored-system-ledger", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleMonitoredSystemLedger)))',
            router_go,
        )
        entitlements_go = (ROOT / "internal/api/subscription_entitlements.go").read_text(encoding="utf-8")
        self.assertIn("func withoutLicenseeBillingFields(", entitlements_go)
        scope_tests_go = (ROOT / "internal/api/license_route_scope_test.go").read_text(encoding="utf-8")
        for test_name in (
            "TestLicenseStatusAndLedgerRoutesRequireReadScopes",
            "TestLicenseEntitlementsWithholdLicenseeFieldsFromTokensWithoutSettingsRead",
            "TestWithoutLicenseeBillingFieldsClearsEveryLicenseeField",
        ):
            self.assertIn(f"func {test_name}(", scope_tests_go)

    def test_security_review_covers_fetch_url_watchdog_audit_and_scheduler_health(self):
        review_src = ROOT / "docs/SECURITY_REVIEW.md"
        review_mirror = ROOT / "frontend-modern/public/docs/SECURITY_REVIEW.md"
        self.assertEqual(review_src.read_bytes(), review_mirror.read_bytes())

        review_norm = " ".join(review_src.read_text(encoding="utf-8").split())
        for phrase in (
            "`GET /api/monitoring/scheduler/health` requiring `monitoring:read`",
            "`internal/api/router_routes_monitoring.go`",
            "AI `fetch_url` enforcing the same unconditional cloud metadata floor ahead of `PULSE_AI_ALLOW_LOOPBACK` and `PULSE_AI_ALLOW_PRIVATE_IPS` with pre-connect resolution and pinned-IP dialing (`DialPinnedIPs`) to close the DNS rebinding window",
            "save-time normalization and validation of `ollama_base_url`, `openai_base_url`, and `zai_base_url` (returning HTTP `400` without persisting invalid overrides)",
            "External watchdog (`/api/alerts/deadman`) save-time and dial-time refusal of cloud metadata hostnames and addresses plus NAT64, 6to4, Teredo, and ISATAP embedded IPv4 forms (`IsDeadManForbiddenIP`) alongside Pulse Cloud hosted-tenant HTTP `403` refusals via `withTenantOutboundPolicy` (leaving self-hosted LAN watchdogs unchanged)",
            "audit webhook save-time validation applying the same metadata floor and embedded IPv4 checks in both `internal/api` and `pkg/audit`",
            "`internal/ai/service.go`",
            "`internal/ai/service_tools_test.go`",
            "`internal/api/ai_handlers.go`",
            "`internal/api/ai_handlers_test.go`",
            "`internal/api/alerting/alerts.go`",
            "`internal/api/alerting/deadman_handlers_test.go`",
            "`internal/monitoring/deadman.go`",
            "`internal/monitoring/deadman_test.go`",
            "`internal/notifications/deadman_config.go`",
            "`internal/notifications/deadman_config_test.go`",
            "`internal/api/activity_audit_handlers.go`",
            "`internal/api/audit_handlers_test.go`",
            "`pkg/audit/webhook.go`",
            "`pkg/audit/webhook_validation_test.go`",
        ):
            with self.subTest(doc="docs/SECURITY_REVIEW.md", phrase=phrase):
                self.assertIn(phrase, review_norm)

        ai_service = (ROOT / "internal/ai/service.go").read_text(encoding="utf-8")
        self.assertIn("securityutil.DialPinnedIPs(", ai_service)
        self.assertIn("func isBlockedFetchHost(", ai_service)
        self.assertIn("func isBlockedFetchIP(", ai_service)
        ai_handlers = (ROOT / "internal/api/ai_handlers.go").read_text(encoding="utf-8")
        self.assertIn('"zai_base_url "+err.Error()', ai_handlers)
        alerts_go = (ROOT / "internal/api/alerting/alerts.go").read_text(encoding="utf-8")
        self.assertIn("securityutil.CheckTenantOutboundDestination(r.Context(), config.PingURL)", alerts_go)
        monitoring_routes = (ROOT / "internal/api/router_routes_monitoring.go").read_text(encoding="utf-8")
        self.assertIn(
            'r.mux.HandleFunc("/api/monitoring/scheduler/health", RequireAuth(r.config, RequireScope(config.ScopeMonitoringRead, r.handleSchedulerHealth)))',
            monitoring_routes,
        )

    def test_security_deployment_and_api_docs_cover_watchdog_import_policy(self):
        expectations = {
            "PRODUCTION_SECURITY.md": (
                "Organization backup imports (`POST /api/config/import`) enforce that same tenant outbound policy on `deadMan.pingUrl`",
                "HTTP `403` (`Backup not imported.`) before staging anything",
            ),
            "SECURITY_REVIEW.md": (
                "organization backup imports (`POST /api/config/import`) holding `archive.DeadMan.PingURL` to `CheckTenantOutboundDestination` in `checkTenantImport`",
                "`internal/api/configapi/config_import_tenant_limits.go`",
                "`internal/api/configapi/config_import_tenant_limits_test.go`",
            ),
            "DEPLOYMENT_MODELS.md": (
                "Organization backup imports (`POST /api/config/import`) hold `deadMan.pingUrl` to that same tenant outbound policy",
                "HTTP `403` (`Backup not imported.`) before staging anything",
            ),
            "API.md": (
                "External watchdog `deadMan.pingUrl` excluded by tenant outbound policy",
                "Organization backup imports (`POST /api/config/import`) enforce that same tenant outbound policy on `deadMan.pingUrl`",
            ),
        }
        for name, phrases in expectations.items():
            src = ROOT / "docs" / name
            mirror = ROOT / "frontend-modern/public/docs" / name
            self.assertEqual(src.read_bytes(), mirror.read_bytes(), f"{name} mirror out of sync")
            norm = " ".join(src.read_text(encoding="utf-8").split())
            for phrase in phrases:
                with self.subTest(doc=f"docs/{name}", phrase=phrase):
                    self.assertIn(phrase, norm)

        import_limits = (ROOT / "internal/api/configapi/config_import_tenant_limits.go").read_text(encoding="utf-8")
        self.assertIn('checkTenantImportDestination(ctx, "External watchdog", archive.DeadMan.PingURL)', import_limits)


if __name__ == "__main__":
    unittest.main()
