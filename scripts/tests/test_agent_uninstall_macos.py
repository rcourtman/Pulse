#!/usr/bin/env python3
"""macOS removal must unload the launchd job before it kills the agent."""

from pathlib import Path
import subprocess
import unittest


INSTALLER = Path(__file__).resolve().parents[2] / "scripts/install.sh"


class AgentUninstallMacOSTest(unittest.TestCase):
    def test_launchd_is_unloaded_before_the_agent_is_killed(self):
        source = INSTALLER.read_text()
        start = source.index("    # Launchd (macOS). Unload before")
        end = source.index("    # Systemd - unified agent\n", start)
        doubles = """
set -euo pipefail
uninstall_nas_platform=""
uname() { echo Darwin; }
launchctl() { echo "launchctl $1"; }
pkill() { echo "pkill $1"; }
rm() { echo "rm $*"; }
sleep() { :; }
"""
        result = subprocess.run(
            ["bash", "-c", doubles + source[start:end]],
            capture_output=True, text=True, timeout=15,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines(), [
            "launchctl unload",
            "rm -f /Library/LaunchDaemons/com.pulse.agent.plist",
            "pkill -f",
            "pkill -x",
        ])


if __name__ == "__main__":
    unittest.main()
