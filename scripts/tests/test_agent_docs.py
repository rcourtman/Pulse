#!/usr/bin/env python3
"""Exercise documented agent setup without installing a service or real token.

TLS listeners are guest-local: run with pulse-worker-source-proof. Windows
checks cover the documented source contract, not native ACL/service execution.
"""

import json
import os
from pathlib import Path
import re
import shlex
import shutil
import stat
import subprocess
import tempfile
import unittest

from agent_installer_test_support import credential_path_parser_fixture
from test_pbs_docs import certificate, fixture_environment, server


ROOT = Path(__file__).resolve().parents[2]
NAMES = ("UNIFIED_AGENT.md", "TEMPERATURE_MONITORING.md")
TOKEN = "synthetic-agent-docs-secret"
CLEANUP_PATH = "/rcourtman/Pulse/main/scripts/uninstall-sensor-proxy.sh"


def blocks(name, language="bash"):
    text = re.sub(r"^ {1,3}", "", (ROOT / "docs" / name).read_text(), flags=re.MULTILINE)
    return re.findall(r"```" + language + r"\n(.*?)```", text, re.DOTALL)


def recipe(name, needle):
    found = [block for block in blocks(name) if needle in block]
    if len(found) != 1:
        raise AssertionError(f"expected one {name} recipe containing {needle!r}")
    return found[0]


def run_recorded_recipe(command, env):
    # A copied command may exit successfully without invoking the installer.
    # Its evidence must not come from the preceding profile or uninstall.
    receipt = Path(env["INSTALL_RECEIPT"])
    receipt.unlink(missing_ok=True)
    result = subprocess.run(["bash", "-eu", "-c", command], env=env,
                            capture_output=True, timeout=10)
    args = json.loads(receipt.read_text()) if receipt.is_file() else None
    return result, args


class AgentDocsTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temporary = tempfile.TemporaryDirectory()
        cls.cert, cls.key = certificate(Path(cls.temporary.name), "agent-docs")
        cls.other_cert, _ = certificate(Path(cls.temporary.name), "untrusted")

    @classmethod
    def tearDownClass(cls):
        cls.temporary.cleanup()

    def test_mirrors_and_no_secret_or_unchecked_bootstrap_commands(self):
        for name in NAMES:
            with self.subTest(name=name):
                doc = (ROOT / "docs" / name).read_bytes()
                self.assertEqual(doc, (ROOT / "frontend-modern/public/docs" / name).read_bytes())
                shell = "\n".join(blocks(name))
                self.assertNotRegex(shell, r"--token(?:\s|=)|PULSE_TOKEN=|curl[^\n]*http://")
                self.assertNotRegex(shell, r"curl[^`]*\|\s*(?:sudo\s+)?bash")
                boundary = ("Stop if the download fails" if name == "UNIFIED_AGENT.md"
                            else "Stop if preparation or download fails")
                self.assertIn(boundary, doc.decode())
        windows = "\n".join(blocks(NAMES[0], "powershell"))
        self.assertNotRegex(windows, r"(?i)\biex\b|\birm\b|Invoke-Expression|http://|\$env:PULSE_TOKEN\s*=")

    def test_changed_unix_recipes_parse(self):
        parsed_recipes = []
        for name in NAMES:
            for block in blocks(name):
                if any(word in block for word in ("agent-install.sh", "agent-token", "sensor-proxy-uninstall.sh")):
                    with self.subTest(name=name, command=block):
                        subprocess.run(["bash", "-n", "-c", block], check=True, capture_output=True)
                    parsed_recipes.append(block.strip())
        # Include runner-only removal, saved-state helper maintenance, and
        # ARMv6 repair (preflight, then update), as well as setup/cleanup.
        self.assertEqual(len(parsed_recipes), 21)
        recovery = 'sudo bash "$HOME/.config/pulse/agent-install.sh" --update --state-dir /var/lib/pulse-agent'
        self.assertIn(recovery + " --preflight-only", parsed_recipes)
        self.assertIn(recovery, parsed_recipes)
        self.assertLess(parsed_recipes.index(recovery + " --preflight-only"), parsed_recipes.index(recovery))

    def test_private_file_preparation_preserves_existing_token(self):
        command = recipe(NAMES[0], 'credential_file="$config_dir/agent-token"')
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            tools = home / "tools"
            tools.mkdir()
            editor = tools / "vi"
            editor.write_text('#!/bin/sh\n[ "$#" = 1 ] && [ -f "$1" ]\n')
            editor.chmod(0o700)
            env = fixture_environment(home)
            env["PATH"] = f"{tools}:{os.environ['PATH']}"
            token = home / ".config/pulse/agent-token"
            for existing in (False, True):
                if existing:
                    token.write_text(TOKEN + "\n")
                    token.chmod(0o644)
                    token.parent.chmod(0o755)
                # Run the fence as copied, without supplying errexit for it.
                result = subprocess.run(["bash", "-c", command], env=env, capture_output=True, timeout=10)
                self.assertEqual(result.returncode, 0, result.stderr.decode())
                self.assertEqual(stat.S_IMODE(token.stat().st_mode), 0o600)
                self.assertEqual(stat.S_IMODE(token.parent.stat().st_mode), 0o700)
                self.assertEqual(token.read_text(), TOKEN + "\n" if existing else "")
                self.assertNotIn(TOKEN.encode(), result.stdout + result.stderr)

    def test_private_file_preparation_refuses_symlinks_and_nonregular_tokens(self):
        command = recipe(NAMES[0], 'credential_file="$config_dir/agent-token"')
        for placement in (".config", ".config/pulse", ".config/pulse/agent-token"):
            for kind in ("symlink", "dangling-symlink", "directory", "fifo"):
                # Directories are normal parents; reject non-regular token files.
                if kind == "directory" and placement != ".config/pulse/agent-token":
                    continue
                with self.subTest(placement=placement, kind=kind), tempfile.TemporaryDirectory() as temporary:
                    home = Path(temporary)
                    path = home / placement
                    path.parent.mkdir(parents=True, exist_ok=True)
                    target = home / "untouched"
                    target.mkdir(mode=0o755)
                    target.chmod(0o755)
                    witness = target / "agent-token"
                    witness.write_text(TOKEN)
                    witness.chmod(0o644)
                    if kind == "symlink":
                        path.symlink_to(witness if placement.endswith("agent-token") else target)
                    elif kind == "dangling-symlink":
                        path.symlink_to(home / "must-not-be-created")
                    elif kind == "directory":
                        path.mkdir()
                    else:
                        os.mkfifo(path)
                    tools = home / "tools"
                    tools.mkdir()
                    editor = tools / "vi"
                    editor.write_text('#!/bin/sh\nprintf called > "$EDITOR_RECEIPT"\n')
                    editor.chmod(0o700)
                    receipt = home / "editor-called"
                    env = fixture_environment(home)
                    env.update(PATH=f"{tools}:{os.environ['PATH']}", EDITOR_RECEIPT=str(receipt))
                    result = subprocess.run(["bash", "-c", command], env=env, capture_output=True, timeout=10)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertFalse(receipt.exists(), "unsafe preparation must stop before opening the editor")
                    self.assertEqual(witness.read_text(), TOKEN)
                    self.assertEqual(stat.S_IMODE(witness.stat().st_mode), 0o644)
                    self.assertEqual(stat.S_IMODE(target.stat().st_mode), 0o755)
                    self.assertFalse((home / "must-not-be-created").exists())
                    self.assertNotIn(TOKEN.encode(), result.stdout + result.stderr)

    def test_download_refuses_unsafe_paths_before_contacting_server(self):
        command = recipe(NAMES[0], 'installer_file="$config_dir/agent-install.sh"')
        for placement, kind in ((".config", "symlink"), (".config/pulse", "symlink"),
                                (".config/pulse", "missing"),
                                (".config/pulse/agent-install.sh", "file"),
                                (".config/pulse/agent-install.sh", "directory"),
                                (".config/pulse/agent-install.sh", "symlink"),
                                (".config/pulse/agent-install.sh", "dangling-symlink")):
            with self.subTest(placement=placement, kind=kind), tempfile.TemporaryDirectory() as temporary:
                home = Path(temporary)
                path = home / placement
                path.parent.mkdir(parents=True, exist_ok=True)
                target = home / "untouched"
                target.mkdir(mode=0o755)
                target.chmod(0o755)
                witness = target / "agent-install.sh"
                witness.write_text("previous inspected installer\n")
                witness.chmod(0o644)
                if kind == "symlink":
                    path.symlink_to(witness if placement.endswith(".sh") else target)
                elif kind == "dangling-symlink":
                    path.symlink_to(home / "must-not-be-created")
                elif kind == "directory":
                    path.mkdir()
                elif kind == "file":
                    path.write_text("existing installer\n")
                tools = home / "tools"
                tools.mkdir()
                curl = tools / "curl"
                curl.write_text('#!/bin/sh\nprintf called > "$CURL_RECEIPT"\nexit 19\n')
                curl.chmod(0o700)
                receipt = home / "curl-called"
                env = fixture_environment(home)
                env.update(PATH=f"{tools}:{os.environ['PATH']}", CURL_RECEIPT=str(receipt))
                result = subprocess.run(["bash", "-c", command], env=env, capture_output=True, timeout=10)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(receipt.exists(), "unsafe download must stop before invoking curl")
                self.assertEqual(witness.read_text(), "previous inspected installer\n")
                self.assertEqual(stat.S_IMODE(witness.stat().st_mode), 0o644)
                self.assertEqual(stat.S_IMODE(target.stat().st_mode), 0o755)
                if kind == "file":
                    self.assertEqual(path.read_text(), "existing installer\n")
                self.assertFalse((home / "must-not-be-created").exists())

    def test_failed_download_or_publish_conflict_never_replaces_installer(self):
        command = recipe(NAMES[0], 'installer_file="$config_dir/agent-install.sh"')
        for mode, expected_exit in (("partial", 23), ("publish-conflict", 1)):
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as temporary:
                home = Path(temporary)
                private = home / ".config/pulse"
                private.mkdir(parents=True, mode=0o700)
                tools = home / "tools"
                tools.mkdir()
                curl = tools / "curl"
                curl.write_text('''#!/usr/bin/env python3
import os, sys
from pathlib import Path
args = sys.argv[1:]
assert args[0] == '--disable'
Path(args[args.index('--output') + 1]).write_text('downloaded prefix\\n')
print('200', end='')
if os.environ['DOWNLOAD_MODE'] == 'partial':
    sys.exit(23)
Path(os.environ['HOME'], '.config/pulse/agent-install.sh').write_text('other saved installer\\n')
''')
                curl.chmod(0o700)
                env = fixture_environment(home)
                env.update(PATH=f"{tools}:{os.environ['PATH']}", DOWNLOAD_MODE=mode)
                result = subprocess.run(["bash", "-c", command], env=env, capture_output=True, timeout=10)
                self.assertEqual(result.returncode, expected_exit, result.stderr.decode())
                installer = private / "agent-install.sh"
                if mode == "partial":
                    self.assertFalse(installer.exists())
                else:
                    self.assertEqual(installer.read_text(), "other saved installer\n")
                downloads = list(private.glob("agent-download.*"))
                self.assertEqual(len(downloads), 1)
                self.assertEqual(downloads[0].read_text(), "downloaded prefix\n")
                self.assertEqual(stat.S_IMODE(downloads[0].stat().st_mode), 0o600)

    def test_windows_file_handoff_matches_installer_contract(self):
        windows = "\n".join(blocks(NAMES[0], "powershell"))
        for expected in ("-ErrorAction Stop", "/inheritance:r", "*${userSid}:(OI)(CI)F",
                         "*S-1-5-18:(OI)(CI)F", "$LASTEXITCODE -ne 0",
                         "-FilePath notepad.exe", "-Wait", "-OutFile $installerFile",
                         "Remove-Item Env:PULSE_TOKEN", "-TokenFile $tokenFile"):
            self.assertIn(expected, windows)
        source = (ROOT / "scripts/install.ps1").read_text()
        self.assertIn('[string]$TokenFile = $env:PULSE_TOKEN_FILE,', source)
        self.assertIn('if ([string]::IsNullOrWhiteSpace($Token) -and -not [string]::IsNullOrWhiteSpace($TokenFile))', source)
        self.assertIn('(Get-Content -Path $resolvedTokenFile -Raw -ErrorAction Stop).Trim()', source)

    def download(self, home, command, port, ca=None, hostname="localhost"):
        private = home / ".config/pulse"
        private.mkdir(parents=True, exist_ok=True, mode=0o700)
        tools = home / "tools"
        tools.mkdir(exist_ok=True)
        recorder = tools / "curl"
        recorder.write_text(
            "#!/usr/bin/env python3\nimport json, os, sys\nfrom pathlib import Path\n"
            "Path(os.environ['CURL_RECEIPT']).write_text(json.dumps(sys.argv[1:]))\n"
            "os.execv(os.environ['REAL_CURL'], [os.environ['REAL_CURL'], *sys.argv[1:]])\n"
        )
        recorder.chmod(0o700)
        trace = home / "curl-trace.txt"
        (home / ".curlrc").write_text(
            f'header = "X-Curlrc-Injected: {TOKEN}"\ninsecure\nlocation\ntrace-ascii = "{trace}"\n'
        )
        env = fixture_environment(home)
        env.update(PATH=f"{tools}:{os.environ['PATH']}", REAL_CURL=shutil.which("curl"),
                   CURL_RECEIPT=str(home / "curl-argv.json"), CURL_HOME=str(home),
                   XDG_CONFIG_HOME=str(home / ".config"))
        command = command.replace("https://pulse.example.com", f"https://{hostname}:{port}")
        command = command.replace("https://raw.githubusercontent.com", f"https://{hostname}:{port}")
        if ca is not None:
            if "curl --disable " in command:
                command = command.replace("curl --disable ", f'curl --disable --cacert "{ca}" ', 1)
            else:
                command = command.replace("curl ", f'curl --cacert "{ca}" ', 1)
        result = subprocess.run(["bash", "-c", command], env=env, capture_output=True, timeout=20)
        argv = json.loads((home / "curl-argv.json").read_text())
        self.assertNotIn(TOKEN, " ".join(argv))
        self.assertNotIn(TOKEN.encode(), result.stdout + result.stderr)
        for argument in ("--connect-timeout", "--max-time", "--fail", "--output"):
            self.assertIn(argument, argv)
        self.assertNotIn("--insecure", argv)
        self.assertNotIn("-k", argv)
        self.assertEqual(argv[0], "--disable")
        self.assertFalse(trace.exists(), "local curl settings must not enable tracing")
        return result

    def test_downloads_require_verified_tls_and_success(self):
        for name, path, needle, output in (
            (NAMES[0], "/install.sh", 'installer_file="$config_dir/agent-install.sh"', "agent-install.sh"),
            (NAMES[1], CLEANUP_PATH, 'helper_file="$config_dir/sensor-proxy-uninstall.sh"', "sensor-proxy-uninstall.sh"),
        ):
            for status, ca, hostname, expected in (
                (200, self.cert, "localhost", 0),
                (204, self.cert, "localhost", 1),
                (302, self.cert, "localhost", 1),
                (403, self.cert, "localhost", 22),
                (200, None, "localhost", 60),
                (200, self.other_cert, "localhost", 60),
                (200, self.cert, "127.0.0.1", 60),
            ):
                with self.subTest(name=name, status=status, expected=expected):
                    with tempfile.TemporaryDirectory() as temporary:
                        with server(self.cert, self.key, status, b"# harmless installer fixture\n", path) as (port, requests):
                            home = Path(temporary)
                            result = self.download(home, recipe(name, needle), port, ca, hostname)
                            self.assertEqual(result.returncode, expected, result.stderr.decode())
                            if expected == 0:
                                self.assertEqual((home / ".config/pulse" / output).read_bytes(), b"# harmless installer fixture\n")
                                self.assertEqual(stat.S_IMODE((home / ".config/pulse" / output).stat().st_mode), 0o600)
                            else:
                                self.assertFalse((home / ".config/pulse" / output).exists(),
                                                 "a failed temporary download must not become the cleanup helper")
                            if expected == 60:
                                self.assertEqual(requests, [])
                            for requested_path, headers in requests:
                                self.assertEqual(requested_path, path)
                                self.assertNotIn("Authorization", headers)
                                self.assertNotIn("X-Curlrc-Injected", headers)
                            self.assertLessEqual(len(requests), 1, "a redirect or error must not trigger another request")

    def test_every_profile_passes_only_private_file_not_token_arguments(self):
        profiles = []
        for name in NAMES:
            profiles.extend(block for block in blocks(name) if 'bash "$HOME/.config/pulse/agent-install.sh"' in block and "--token-file" in block)
        self.assertEqual(len(profiles), 10)
        fixture = credential_path_parser_fixture()
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            private = home / ".config/pulse"
            private.mkdir(parents=True, mode=0o700)
            (private / "agent-install.sh").write_text(fixture)
            token = private / "agent-token"
            token.write_text(TOKEN + "\n")
            token.chmod(0o600)
            env = fixture_environment(home)
            env.update(EXPECTED_TOKEN=TOKEN, INSTALL_RECEIPT=str(home / "installer-argv.json"))
            for command in profiles:
                with self.subTest(command=command):
                    # The NAS retry uses an explicitly chosen mounted volume.
                    # Exercise that placeholder in the fixture, never /share.
                    if "data_volume=/share/CACHEDEV1_DATA" in command:
                        volume = home / "data volume"
                        volume.mkdir(exist_ok=True)
                        command = command.replace("data_volume=/share/CACHEDEV1_DATA",
                                                  "data_volume=" + shlex.quote(str(volume)))
                    result, args = run_recorded_recipe(command, env)
                    self.assertEqual(result.returncode, 0, result.stderr.decode())
                    self.assertIsNotNone(args, "copied profile did not invoke its installer")
                    self.assertEqual(args[:4], ["--url", "https://pulse.example.com", "--token-file", str(token)])
                    self.assertNotIn(TOKEN.encode(), result.stdout + result.stderr)
            expected_profiles = [[], ["--enable-proxmox", "--proxmox-type", "pve"],
                                 ["--enable-proxmox", "--proxmox-type", "pbs"],
                                 ["--enable-docker"], ["--enable-docker=false"],
                                 ["--enable-kubernetes"], ["--enable-host=false", "--enable-docker"],
                                 ["--enable-proxmox"]]
            actual_profiles = [re.findall(r"--(?:enable-[a-z]+(?:=false)?|disable-auto-update|proxmox-type\s+(?:pve|pbs))", p) for p in profiles]
            for expected in expected_profiles:
                # Compare the actual argv tokens, retaining the type's value.
                self.assertIn(" ".join(expected), [" ".join(a) for a in actual_profiles])
        source = (ROOT / "scripts/install.sh").read_text()
        self.assertIn('read_collector_token_file_safely "$TOKEN_FILE_PATH" true', source)

    def test_skipped_or_failed_recipe_cannot_reuse_a_previous_receipt(self):
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            receipt = home / "argv.json"
            env = fixture_environment(home)
            env["INSTALL_RECEIPT"] = str(receipt)
            for command, expected_exit in ((":", 0), ("exit 7", 7)):
                with self.subTest(command=command):
                    receipt.write_text(json.dumps(["--previous-profile"]))
                    result, args = run_recorded_recipe(command, env)
                    self.assertEqual(result.returncode, expected_exit)
                    self.assertIsNone(args)
                    self.assertFalse(receipt.exists())

    def test_retarget_uninstall_and_cleanup_use_saved_script_without_new_token(self):
        expected = (["--retarget", "--url", "https://pulse.example.com"], ["--uninstall"],
                    ["--uninstall", "--local-only"])
        commands = [recipe(NAMES[0], "--retarget --url"), recipe(NAMES[0], 'agent-install.sh" --uninstall\n'),
                    recipe(NAMES[1], "--uninstall --local-only")]
        with tempfile.TemporaryDirectory() as temporary:
            home = Path(temporary)
            private = home / ".config/pulse"
            private.mkdir(parents=True, mode=0o700)
            fixture = '#!/bin/bash\npython3 - "$@" <<\'PY\'\nimport json, os, sys\nfrom pathlib import Path\nPath(os.environ["INSTALL_RECEIPT"]).write_text(json.dumps(sys.argv[1:]))\nPY\n'
            for name in ("agent-install.sh", "sensor-proxy-uninstall.sh"):
                (private / name).write_text(fixture)
            env = fixture_environment(home)
            tools = home / "tools"
            tools.mkdir()
            sudo = tools / "sudo"
            sudo.write_text('#!/bin/sh\nexec "$@"\n')
            sudo.chmod(0o700)
            env["PATH"] = f"{tools}:{env['PATH']}"
            env["INSTALL_RECEIPT"] = str(home / "argv.json")
            for command, args in zip(commands, expected):
                result, recorded_args = run_recorded_recipe(command, env)
                self.assertEqual(result.returncode, 0, result.stderr.decode())
                self.assertEqual(recorded_args, args)

    def test_unified_agent_cli_flags_and_env_vars_match_binary_source(self):
        doc_path = ROOT / "docs/UNIFIED_AGENT.md"
        mirror_path = ROOT / "frontend-modern/public/docs/UNIFIED_AGENT.md"
        self.assertEqual(doc_path.read_bytes(), mirror_path.read_bytes())

        doc_text = doc_path.read_text(encoding="utf-8")
        agent_main = (ROOT / "cmd/pulse-agent/main.go").read_text(encoding="utf-8")
        target_metrics = (ROOT / "internal/agenttarget/metrics.go").read_text(encoding="utf-8")

        for flag_name, env_name in (
            ("agent-id-file", "PULSE_AGENT_ID_FILE"),
            ("state-dir", "PULSE_STATE_DIR"),
            ("cacert", "PULSE_CACERT"),
            ("server-fingerprint", "PULSE_SERVER_FINGERPRINT"),
            ("disable-cluster-peer-sensors", "PULSE_DISABLE_CLUSTER_PEER_SENSORS"),
            ("command-authority", "PULSE_COMMAND_AUTHORITY"),
            ("enable-live-logs", "PULSE_ENABLE_LIVE_LOGS"),
            ("docker-compose-sources", "PULSE_DOCKER_COMPOSE_SOURCES"),
            ("deploy-ssh-user", "PULSE_DEPLOY_SSH_USER"),
            ("log-file", "PULSE_LOG_FILE"),
        ):
            with self.subTest(flag=flag_name):
                self.assertIn(f'"{flag_name}"', agent_main)
                self.assertIn(f'"{env_name}"', agent_main)
                self.assertIn(f"`--{flag_name}`", doc_text)
                self.assertIn(f"`{env_name}`", doc_text)

        for flag_name in ("enroll", "release-identity", "validate-url"):
            with self.subTest(flag_only=flag_name):
                self.assertIn(f'"{flag_name}"', agent_main)
                self.assertIn(f"`--{flag_name}`", doc_text)
        self.assertIn("const validateURLRejectedExitCode = 65", agent_main)
        self.assertIn("exits `65`", doc_text)

        # Every live CLI flag registered on pulse-agent must be documented.
        source_flags = set(re.findall(r'fs\.(?:String|Bool|Int|Duration)\("([a-z0-9-]+)"', agent_main))
        source_flags.update(re.findall(r'fs\.Var\([^,]+,\s*"([a-z0-9-]+)"', agent_main))
        for flag_name in sorted(source_flags):
            with self.subTest(documented_flag=flag_name):
                self.assertIn(f"`--{flag_name}`", doc_text)

        # Health endpoints, listener disable keywords, updater ack nudge, and Prometheus metrics.
        for token in ('mux.HandleFunc("/status"', 'case "off", "none", "disabled":',
                      "hostCfg.OnServerVersion = updater.NudgeVersion",
                      '"kubernetes_enabled"'):
            self.assertIn(token, agent_main)
        for phrase in ("`/status`", "`none` and `disabled`", "report acknowledgement advertises a\nnewer server version",
                       "`kubernetes_enabled`"):
            self.assertIn(phrase, doc_text)
        for metric_name, src in (
            ("pulse_agent_info", agent_main),
            ("pulse_agent_up", agent_main),
            ("pulse_agent_module_enabled", agent_main),
            ("pulse_agent_module_ready", agent_main),
            ("pulse_agent_destination_configured", target_metrics),
            ("pulse_agent_destination_delivery_up", target_metrics),
        ):
            with self.subTest(metric=metric_name):
                self.assertIn(f'Name: "{metric_name}"', src)
                self.assertIn(f"`{metric_name}`", doc_text)

        # Canonical Agent Doctor route across agent/update/FAQ Help and mirrors.
        workspace_model = (ROOT / "frontend-modern/src/components/Settings/infrastructureWorkspaceModel.ts").read_text(encoding="utf-8")
        self.assertIn("INFRASTRUCTURE_AGENT_DOCTOR_PATH = `${INFRASTRUCTURE_BASE_PATH}/agent-doctor`", workspace_model)
        for name in ("UNIFIED_AGENT.md", "AUTO_UPDATE.md", "FAQ.md"):
            with self.subTest(agent_doctor_doc=name):
                src_bytes = (ROOT / "docs" / name).read_bytes()
                self.assertEqual(src_bytes, (ROOT / "frontend-modern/public/docs" / name).read_bytes())
                self.assertIn("/settings/infrastructure/agent-doctor", src_bytes.decode("utf-8"))

    def test_passive_network_and_accelerator_telemetry_bounds_match_runtime(self):
        routing_go = (ROOT / "internal/hostmetrics/routing.go").read_text(encoding="utf-8")
        peers_go = (ROOT / "internal/hostmetrics/socket_peers.go").read_text(encoding="utf-8")
        accel_go = (ROOT / "internal/monitoring/guest_accelerators.go").read_text(encoding="utf-8")

        for token in (
            'procNetRoutePath      = "/proc/net/route"',
            'resolvConfPath        = "/etc/resolv.conf"',
            'resolvedUpstreamsPath = "/run/systemd/resolve/resolv.conf"',
            "maxDefaultGateways = 8",
            "maxDNSServers      = 8",
        ):
            self.assertIn(token, routing_go)

        for token in (
            'procNetTCPPath  = "/proc/net/tcp"',
            'procNetTCP6Path = "/proc/net/tcp6"',
            "maxActivePeers = 128",
            'netip.MustParsePrefix("100.64.0.0/10")',
        ):
            self.assertIn(token, peers_go)

        for token in (
            "maxReportedAccelerators   = 8",
            "maxAcceleratorLabelLength = 24",
        ):
            self.assertIn(token, accel_go)

        for name in ("UNIFIED_AGENT.md", "AGENT_SECURITY.md"):
            src_bytes = (ROOT / "docs" / name).read_bytes()
            self.assertEqual(src_bytes, (ROOT / "frontend-modern/public/docs" / name).read_bytes())
            normalized = " ".join(src_bytes.decode("utf-8").split())
            for phrase in (
                "/proc/net/route",
                "/etc/resolv.conf",
                "/run/systemd/resolve/resolv.conf",
                "/proc/net/tcp",
                "/proc/net/tcp6",
                "`128`",
                "`fc00::/7`",
                "`100.64.0.0/10`",
                "public internet, loopback, link-local, multicast, and self-IP",
                "`/dev/nvidia*`",
                "`/dev/kfd*`",
                "`/dev/dri*`",
                "`/dev/apex*`",
                "`/dev/hailo*`",
                "`8`",
                "`24`",
            ):
                with self.subTest(doc=name, phrase=phrase):
                    self.assertIn(phrase, normalized)

    def test_standalone_vms_and_stale_telemetry_help_match_runtime(self):
        feature_releases = json.loads(
            (ROOT / "frontend-modern/src/utils/featureReleases.json").read_text(encoding="utf-8")
        )
        self.assertEqual(feature_releases["standaloneVms"]["stage"], "released")

        staleness_ts = (
            ROOT / "frontend-modern/src/features/standalone/standaloneStaleness.ts"
        ).read_text(encoding="utf-8")
        self.assertIn(
            "Telemetry is stale for ${list}. CPU, memory, disk, and sensor readings shown are last known values until their agents report again.",
            staleness_ts,
        )
        self.assertIn(
            "Host agent telemetry is stale for ${list}. VM states and metrics shown for affected guests are last known values.",
            staleness_ts,
        )

        surface_tsx = (
            ROOT / "frontend-modern/src/features/standalone/StandalonePageSurface.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn(
            "Virtual machines reported by standalone Pulse Agents (Unraid, Linux libvirt/KVM, and XCP-ng) appear here automatically.",
            surface_tsx,
        )

        src_bytes = (ROOT / "docs/UNIFIED_AGENT.md").read_bytes()
        self.assertEqual(
            src_bytes,
            (ROOT / "frontend-modern/public/docs/UNIFIED_AGENT.md").read_bytes(),
        )
        normalized = " ".join(src_bytes.decode("utf-8").split())
        for phrase in (
            "Machines → VMs",
            "/standalone/vms",
            "/standalone/vms?host=<id>",
            "/standalone/vms?q=<name>",
            "Unraid, Linux libvirt/KVM, and XCP-ng",
            "Telemetry is stale for <host>. CPU, memory, disk, and sensor readings shown are last known values until their agents report again.",
            "Host agent telemetry is stale for <host>. VM states and metrics shown for affected guests are last known values.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_agent_security_v5_upgrade_and_registry_pull_auth_match_runtime(self):
        registry_go = (ROOT / "internal/dockeragent/registry.go").read_text(encoding="utf-8")
        self.assertIn("func (r *RegistryChecker) PullRegistryAuth(", registry_go)
        self.assertIn("if r == nil || r.credentials == nil {", registry_go)

        agent_main_go = (ROOT / "cmd/pulse-agent/main.go").read_text(encoding="utf-8")
        self.assertIn("PULSE_DISABLE_REGISTRY_CREDENTIALS", agent_main_go)
        self.assertIn('"disable-registry-credentials"', agent_main_go)

        src_bytes = (ROOT / "docs/AGENT_SECURITY.md").read_bytes()
        self.assertEqual(
            src_bytes,
            (ROOT / "frontend-modern/public/docs/AGENT_SECURITY.md").read_bytes(),
        )
        normalized = " ".join(src_bytes.decode("utf-8").split())
        for phrase in (
            "--disable-registry-credentials",
            "PULSE_DISABLE_REGISTRY_CREDENTIALS",
            "X-Registry-Auth",
            "never sent to the Pulse server",
            "v6.11.0-beta.3",
            "pulse version v5.x.y",
            "UPGRADE_v6.md#do-i-need-to-uninstall-pulse-v5-first",
            "collector-read-token",
            "UPGRADE_v6.md#do-i-need-to-uninstall-my-existing-pulse-unified-agents-first",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_unified_agent_remote_proxmox_proxy_matches_runtime(self):
        commands_go = (ROOT / "internal/hostagent/commands.go").read_text(encoding="utf-8")
        self.assertIn('wsEndpoint = "/api/agent/proxmox-proxy/ws"', commands_go)

        agent_main_go = (ROOT / "cmd/pulse-agent/main.go").read_text(encoding="utf-8")
        self.assertIn('"proxmox-type"', agent_main_go)

        proxmox_setup_go = (ROOT / "internal/hostagent/proxmox_setup.go").read_text(
            encoding="utf-8"
        )
        self.assertIn('json:"proxyAgentId,omitempty"', proxmox_setup_go)

        src_bytes = (ROOT / "docs/UNIFIED_AGENT.md").read_bytes()
        self.assertEqual(
            src_bytes,
            (ROOT / "frontend-modern/public/docs/UNIFIED_AGENT.md").read_bytes(),
        )
        normalized = " ".join(src_bytes.decode("utf-8").split())
        self.assertNotIn("The agent does not forward those API reads", normalized)
        for phrase in (
            "Direct API over LAN or VPN (preferred when reachable)",
            "without `--enable-proxmox` and `proxyAgentId`",
            "Zero-VPN read-only outbound agent proxy",
            "`--enable-proxmox`",
            "`--proxmox-type pve` or `--proxmox-type pbs`",
            "`proxyAgentId`",
            "`GET /api2/json/...`",
            "`/api/agent/proxmox-proxy/ws`",
            "`--enable-commands`, `agent:exec`, inbound firewall ports, or a VPN",
            "AGENT_SECURITY.md#read-only-outbound-proxmox-and-pbs-api-proxy",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_agent_security_locked_update_pill_command_channel_offline_matches_runtime(self):
        badge_model = (
            ROOT / "frontend-modern/src/components/shared/containerUpdateBadgeModel.ts"
        ).read_text(encoding="utf-8")
        badge_tsx = (
            ROOT / "frontend-modern/src/components/shared/ContainerUpdateBadge.tsx"
        ).read_text(encoding="utf-8")
        docs_links = (
            ROOT / "frontend-modern/src/utils/docsLinks.ts"
        ).read_text(encoding="utf-8")

        for source_name, content, token in (
            ("containerUpdateBadgeModel.ts", badge_model, "isCommandChannelOfflineUpdateRefusal"),
            ("containerUpdateBadgeModel.ts", badge_model, "reasonCode === 'command_agent_disconnected'"),
            (
                "containerUpdateBadgeModel.ts",
                badge_model,
                "Command channel to ${host} is offline. Open Help for the connection checks.",
            ),
            ("ContainerUpdateBadge.tsx", badge_tsx, "when={state.isCommandChannelOffline()}"),
            ("ContainerUpdateBadge.tsx", badge_tsx, "href={DOCKER_COMMAND_CHANNEL_OFFLINE_DOC_URL}"),
            (
                "docsLinks.ts",
                docs_links,
                "DOCKER_COMMAND_CHANNEL_OFFLINE_DOC_URL = `${getShippedDocUrl('DOCKER.md')}#command-agent-is-not-connected`",
            ),
        ):
            with self.subTest(source=source_name, token=token):
                self.assertIn(token, content)

        src_bytes = (ROOT / "docs/AGENT_SECURITY.md").read_bytes()
        self.assertEqual(
            src_bytes,
            (ROOT / "frontend-modern/public/docs/AGENT_SECURITY.md").read_bytes(),
        )
        normalized = " ".join(src_bytes.decode("utf-8").split())
        for phrase in (
            "`command_agent_disconnected`",
            "does not open the **Enable remote commands** dialog or mint a new token",
            "[Command agent is not connected](DOCKER.md#command-agent-is-not-connected)",
            "`Update available. Command channel to <host> is offline. Open Help for the connection checks.`",
            "rather than reinstalling the agent or retrying blindly",
            "passive locked **Update** badge displaying the refusal reason",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_agent_security_reinstall_superseded_token_recovery_matches_runtime(self):
        binding_go = (
            ROOT / "internal/api/agent_exec_token_binding.go"
        ).read_text(encoding="utf-8")
        for token in (
            "decision.admit || decision.firstBind || decision.legacyMigrate || decision.backfillID",
            "r.agentExecIdentityHeldByAnotherToken(organizationID, record, requestedID)",
            'strings.TrimSpace(other.Metadata["bound_agent_id"]) != agentID',
        ):
            with self.subTest(source="agent_exec_token_binding.go", token=token):
                self.assertIn(token, binding_go)

        src_bytes = (ROOT / "docs/AGENT_SECURITY.md").read_bytes()
        self.assertEqual(
            src_bytes,
            (ROOT / "frontend-modern/public/docs/AGENT_SECURITY.md").read_bytes(),
        )
        normalized = " ".join(src_bytes.decode("utf-8").split())
        for phrase in (
            "Exclusive ownership is also enforced on already-bound command registrations",
            "reinstall a commands-enabled agent with a fresh install token while an older unexpired token in the same organization remains bound to that host's agent ID",
            "Generating another install command only mints another token and repeats the refusal",
            "**Settings → Security → API Access**",
            "revoke the older superseded token bound to that host, and let the running agent reconnect its command channel",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)

    def test_agent_security_conflict_diagnostics_registry_budget_and_server_clocks(self):
        binding_go = (
            ROOT / "internal/api/agent_exec_token_binding.go"
        ).read_text(encoding="utf-8")
        budget_go = (
            ROOT / "internal/dockeragent/registry_check_budget.go"
        ).read_text(encoding="utf-8")
        nodes_ts = (ROOT / "frontend-modern/src/api/nodes.ts").read_text(
            encoding="utf-8"
        )
        doctor_ts = (
            ROOT
            / "frontend-modern/src/components/Settings/infrastructureAgentUpdateCommandsModel.ts"
        ).read_text(encoding="utf-8")
        connections_ts = (
            ROOT
            / "frontend-modern/src/components/Settings/connectionsTableModel.ts"
        ).read_text(encoding="utf-8")

        for source_name, content, token in (
            ("agent_exec_token_binding.go", binding_go, 'Strs("bound_by_token_ids", holderIDs)'),
            ("agent_exec_token_binding.go", binding_go, 'Strs("bound_by_token_names", holderNames)'),
            ("registry_check_budget.go", budget_go, "dockerRegistryCheckCycleBudget = 2 * time.Minute"),
            ("registry_check_budget.go", budget_go, "dockerRegistryCheckTimeout = 60 * time.Second"),
            ("nodes.ts", nodes_ts, "const nowUnix = getServerNow() / 1000;"),
            ("infrastructureAgentUpdateCommandsModel.ts", doctor_ts, "nowMs = getServerNow(),"),
            ("connectionsTableModel.ts", connections_ts, "nowMs: number = getServerNow(),"),
        ):
            with self.subTest(source=source_name, token=token):
                self.assertIn(token, content)

        src_bytes = (ROOT / "docs/AGENT_SECURITY.md").read_bytes()
        self.assertEqual(
            src_bytes,
            (ROOT / "frontend-modern/public/docs/AGENT_SECURITY.md").read_bytes(),
        )
        normalized = " ".join(src_bytes.decode("utf-8").split())
        for phrase in (
            "bounded 2-minute per-cycle budget (at most 60 seconds per lookup)",
            "incomplete cycle fails rather than sending a partial container list",
            "Both Agent Doctor and the Connections table anchor agent and connection activity ages to live server wall time rather than the browser's local clock",
            "logs the conflicting token IDs and names (`bound_by_token_ids` and `bound_by_token_names`)",
            "validates the setup token's expiry against live server wall time rather than the local workstation clock",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)


if __name__ == "__main__":
    unittest.main()
