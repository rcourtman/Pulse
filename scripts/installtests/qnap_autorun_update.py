#!/usr/bin/env python3
"""Run production QNAP boot-file and process code in private ordinary-user fixtures.

No boot text, mount, service or NAS command runs. The caller test substitutes
only the fixed flash paths and models its manager's result. The process tests
read a private copy of the /proc layout and model kill, so no host process is
listed or signalled.
"""
from pathlib import Path
import os
import shlex
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
SOURCE = ROOT / 'scripts/install.sh'
NAMES = ('portable_path_uid', 'portable_path_mode', 'nas_agent_removal_file_safe',
         'filter_nas_agent_boot_file', 'render_qnap_autorun_block', 'append_qnap_autorun_block',
         'list_proc_processes', 'read_nas_agent_removal_processes', 'stop_qnap_agents')

# Copied from the released v5 installers, not rendered by the current one.
V5_DEFERRED = r"""# Pulse Agent
(
    _pulse_wrapper="@WRAPPER@"
    _pulse_log="@LOG@"
    _pulse_waited=0
    _pulse_wait_max=1800
@MKDIR@    while [ ! -x "$_pulse_wrapper" ] && [ "$_pulse_waited" -lt "$_pulse_wait_max" ]; do
        sleep 2
        _pulse_waited=$((_pulse_waited + 2))
    done
    if [ -x "$_pulse_wrapper" ]; then
        [ "$_pulse_waited" -gt 0 ] && echo "$(date '+%Y-%m-%d %H:%M:%S') [pulse-agent-autorun] data volume available after ${_pulse_waited}s" >> "$_pulse_log"
        "$_pulse_wrapper" >> "$_pulse_log" 2>&1
    else
        echo "$(date '+%Y-%m-%d %H:%M:%S') [pulse-agent-autorun] timed out after ${_pulse_wait_max}s waiting for $_pulse_wrapper" >> "$_pulse_log"
    fi
) &
"""


def v5_entries(wrapper):
    deferred = V5_DEFERRED.replace('@WRAPPER@', str(wrapper))
    return {
        'v5.1.15': '# Pulse Agent\n' + str(wrapper) + ' >> /var/log/pulse-agent.log 2>&1 &\n',
        'v5.1.29': deferred.replace('@LOG@', '/var/log/pulse-agent.log').replace('@MKDIR@', ''),
        'v5.1.32': deferred.replace('@LOG@', str(wrapper.parent / 'logs/pulse-agent.log')).replace(
            '@MKDIR@', '    mkdir -p "$(dirname "$_pulse_log")" 2>/dev/null || true\n'),
    }


def definitions(source):
    result = []
    for name in NAMES:
        marker = name + '() {'
        if source.count(marker) != 1:
            raise ValueError('missing or ambiguous production function: ' + name)
        result.append(marker + source.split(marker, 1)[1].split('\n}\n', 1)[0] + '\n}\n')
    return '\n'.join(result)


class QNAPAutorunUpdate(unittest.TestCase):
    source = SOURCE.read_text()

    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix='pulse-qnap-boot-')
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        for name in ('flash', 'state', 'tools'):
            (self.root / name).mkdir(mode=0o700)
        self.boot = self.root / 'flash/autorun.sh'
        self.wrapper = self.root / 'state/start-pulse-agent.sh'
        self.state = self.wrapper.parent
        (self.state / 'token').write_text('synthetic-secret-not-for-logs')
        self.functions = definitions(self.source)
        self.environment = dict(os.environ, PATH=str(self.root / 'tools') + ':' + os.environ['PATH'])

    def invoke(self, override=''):
        setup = 'AGENT_NAME=pulse-agent BINARY_NAME=pulse-agent INSTALL_DIR=/usr/local/bin\n'
        code = 'set -euo pipefail\n' + setup + self.functions + '\n' + override + '\nappend_qnap_autorun_block "$1" "$2" "$3"\n'
        result = subprocess.run(['bash', '-c', code, '_', str(self.boot), str(self.wrapper), str(self.state)],
                                env=self.environment, capture_output=True, text=True, timeout=10)
        self.assertNotIn('synthetic-secret-not-for-logs', result.stdout + result.stderr)
        self.assertEqual((self.state / 'token').read_text(), 'synthetic-secret-not-for-logs')
        self.assertFalse((self.root / 'executed').exists(), 'boot text must never execute')
        return result

    def write(self, content):
        self.boot.write_bytes(content if isinstance(content, bytes) else content.encode())
        self.boot.chmod(0o640)

    def stub(self, name, code):
        path = self.root / 'tools' / name
        path.write_text('#!/bin/sh\n' + code + '\n')
        path.chmod(0o700)

    def test_first_install_then_replacement_is_idempotent(self):
        self.assertEqual(self.invoke().returncode, 0)
        first = self.boot.read_bytes()
        self.assertEqual(first.count(b'# Pulse Agent bootstrap begin\n'), 1)
        self.assertEqual(self.invoke().returncode, 0)
        self.assertEqual(self.boot.read_bytes(), first)
        self.assertTrue(os.access(self.boot, os.X_OK))
        self.assertEqual(list(self.boot.parent.glob('*.pulse-setup.*')), [])

    def test_unowned_comments_and_similarly_named_boot_jobs_survive(self):
        original = '#!/bin/sh\n# Archive start-pulse-agent.sh before running other jobs\ncp /private/start-pulse-agent.sh.bak /backup/pulse-wrapper\nprintf synthetic-secret-not-for-logs\ntouch ' + shlex.quote(str(self.root / 'executed')) + '\n'
        self.write(original)
        result = self.invoke()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(self.boot.read_text().startswith(original))
        self.assertEqual(self.boot.stat().st_mode & 0o666, 0o640)
        self.assertTrue(self.boot.stat().st_mode & 0o100)
        self.assertEqual(self.invoke().returncode, 0)
        self.assertTrue(self.boot.read_text().startswith(original))

    def test_exact_legacy_and_duplicate_generated_entries_become_one(self):
        self.write('#!/bin/sh\necho before\n# Pulse Agent\n"' + str(self.wrapper) + '" &\necho after\n')
        self.assertEqual(self.invoke().returncode, 0)
        emitted = self.boot.read_text()
        block = '# Pulse Agent bootstrap begin' + emitted.split('# Pulse Agent bootstrap begin', 1)[1]
        self.write(emitted + block)
        self.assertEqual(self.invoke().returncode, 0)
        self.assertEqual(self.boot.read_text().count('# Pulse Agent bootstrap begin\n'), 1)
        self.assertIn('echo before\necho after\n', self.boot.read_text())

    def test_every_v5_entry_is_replaced_and_an_edited_one_is_kept(self):
        for release, entry in v5_entries(self.wrapper).items():
            with self.subTest(release=release):
                self.boot = self.boot.with_name(release + '.sh')
                self.write('#!/bin/sh\necho before\n\n' + entry + '\necho after\n')
                result = self.invoke()
                self.assertEqual(result.returncode, 0, result.stderr)
                emitted = self.boot.read_text()
                self.assertTrue(emitted.startswith('#!/bin/sh\necho before\n\n\necho after\n# Pulse Agent bootstrap begin\n'), emitted)
                self.assertEqual(emitted.count(str(self.wrapper)), 1)
            with self.subTest(release=release, edited=True):
                self.boot = self.boot.with_name(release + '-edited.sh')
                edited = '#!/bin/sh\n' + entry.replace('2>&1', '2>&1; echo mine', 1)
                self.write(edited)
                self.assertNotEqual(self.invoke().returncode, 0)
                self.assertEqual(self.boot.read_text(), edited)

    def test_malformed_unknown_and_incomplete_boot_content_is_not_rewritten(self):
        cases = ('#!/bin/sh\n# Pulse Agent bootstrap begin\necho unrelated-nightly-job\n',
                 '#!/bin/sh\n# Pulse Agent\necho unrelated-job\n',
                 '#!/bin/sh\nsh /foreign/start-pulse-agent.sh &\n',
                 '#!/bin/sh\necho start-pulse-agent.sh\n',
                 '#!/bin/sh\necho no-final-newline',
                 '#!/bin/sh\nif true; then\n', b'#!/bin/sh\necho before\0\n',
                 '#!/bin/sh\n#' + 'x' * 1048577 + '\n')
        for original in cases:
            with self.subTest(size=len(original), prefix=repr(original[:50])):
                # Retained stages deliberately bar a blind retry. Each case
                # gets an independent path, not a removed recovery directory.
                self.boot = self.boot.with_name('case-' + str(len(list(self.boot.parent.iterdir()))) + '.sh')
                self.write(original)
                before = self.boot.read_bytes()
                result = self.invoke()
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(self.boot.read_bytes(), before)

    def test_changed_generated_block_is_preserved_for_reconciliation(self):
        self.assertEqual(self.invoke().returncode, 0)
        before = self.boot.read_text().replace('_pulse_wait_max=1800', '_pulse_wait_max=999')
        self.write(before)
        self.assertNotEqual(self.invoke().returncode, 0)
        self.assertEqual(self.boot.read_text(), before)

    def test_linked_files_directories_and_parent_links_are_not_replaced(self):
        other = self.root / 'other'; other.write_text('untouched\n')
        self.boot.symlink_to(other)
        self.assertNotEqual(self.invoke().returncode, 0)
        self.assertTrue(self.boot.is_symlink()); self.assertEqual(other.read_text(), 'untouched\n')
        self.boot.unlink(); self.boot.mkdir()
        self.assertNotEqual(self.invoke().returncode, 0)
        self.assertTrue(self.boot.is_dir())
        self.boot.rmdir(); (self.root / 'flash').rmdir()
        foreign = self.root / 'foreign'; foreign.mkdir()
        (foreign / 'autorun.sh').write_text('untouched\n')
        (self.root / 'flash').symlink_to(foreign)
        self.assertNotEqual(self.invoke().returncode, 0)
        self.assertEqual(self.boot.read_text(), 'untouched\n')

    def test_existing_setup_or_removal_recovery_prevents_overwrite(self):
        self.write('#!/bin/sh\necho kept\n')
        for suffix in ('.pulse-setup.retained', '.pulse-removal.retained'):
            with self.subTest(suffix=suffix):
                recovery = Path(str(self.boot) + suffix); recovery.mkdir()
                before = self.boot.read_bytes()
                self.assertNotEqual(self.invoke().returncode, 0)
                self.assertEqual(self.boot.read_bytes(), before)
                recovery.rmdir()

    def test_copy_mode_rename_and_validation_failures_leave_original_intact(self):
        for command in ('cp', 'chmod', 'mv', 'sh'):
            with self.subTest(command=command):
                self.boot = self.boot.with_name(command + '.sh')
                self.write('#!/bin/sh\necho kept\n'); before = self.boot.read_bytes()
                self.stub(command, 'exit 1')
                self.assertNotEqual(self.invoke().returncode, 0)
                self.assertEqual(self.boot.read_bytes(), before)
                (self.root / 'tools' / command).unlink()

    def test_partial_renderer_cannot_truncate_active_boot_file(self):
        self.write('#!/bin/sh\necho kept\n'); before = self.boot.read_bytes()
        result = self.invoke("render_qnap_autorun_block() { if [[ -n \"${staging:-}\" && -s \"$staging/updated\" ]]; then printf partial; return 1; fi; return 0; }")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.boot.read_bytes(), before)
        self.assertTrue(list(self.boot.parent.glob('*.pulse-setup.*/original')))

    def test_source_change_while_staging_is_not_clobbered(self):
        self.write('#!/bin/sh\necho kept\n'); before = self.boot.read_bytes()
        self.stub('cp', shlex.quote(shutil.which('cp')) + ' "$@" || exit $?\nif [ "$2" = ' + shlex.quote(str(self.boot)) + ' ]; then printf "# concurrent change\\n" >> "$2"; fi')
        self.assertNotEqual(self.invoke().returncode, 0)
        self.assertEqual(self.boot.read_bytes(), before + b'# concurrent change\n')

    def test_concurrent_first_file_or_link_is_not_overwritten(self):
        other = self.root / 'other'; other.write_text('foreign target\n')
        for kind in ('file', 'link'):
            with self.subTest(kind=kind):
                self.boot = self.boot.with_name(kind + '.sh')
                create = ('ln -s ' + shlex.quote(str(other)) + ' ' + shlex.quote(str(self.boot)) if kind == 'link'
                          else 'printf "foreign file\\n" > ' + shlex.quote(str(self.boot)))
                self.stub('cp', shlex.quote(shutil.which('cp')) + ' "$@" || exit $?\ncase "$3" in */ready) ' + create + ';; esac')
                self.assertNotEqual(self.invoke().returncode, 0)
                if kind == 'link':
                    self.assertTrue(self.boot.is_symlink())
                    self.assertEqual(other.read_text(), 'foreign target\n')
                else:
                    self.assertEqual(self.boot.read_text(), 'foreign file\n')
                self.assertTrue(list(self.boot.parent.glob(self.boot.name + '.pulse-setup.*/updated')))

    def test_unsafe_wrapper_interpolation_is_refused_without_execution(self):
        self.write('#!/bin/sh\necho kept\n'); before = self.boot.read_bytes()
        for name in ('dollar$dir', 'tick`dir', 'quote"dir', 'back\\dir', 'line\ndir'):
            with self.subTest(name=name):
                self.state = self.root / name
                self.state.mkdir(); (self.state / 'token').write_text('synthetic-secret-not-for-logs')
                self.wrapper = self.state / 'start-pulse-agent.sh'
                self.assertNotEqual(self.invoke().returncode, 0)
                self.assertEqual(self.boot.read_bytes(), before)

    def test_real_registration_caller_checks_append_and_unmount_before_success(self):
        entry = '    AUTORUN_CONFIGURED=false\n' + self.source.split('    AUTORUN_CONFIGURED=false\n', 1)[1].split('    if [[ "$AUTORUN_CONFIGURED" != true ]]; then', 1)[0]
        mount = self.root / 'tools/init-disk'
        entry = entry.replace('/etc/init.d/init_disk.sh', str(mount)).replace('/tmp/nasconfig_tmp', str(self.boot.parent))
        events = self.root / 'events'
        for fault, expected, failed in (
                ('none', ['mount_flash_config', 'append', 'umount_flash_config', 'configured'], False),
                ('append', ['mount_flash_config', 'append', 'umount_flash_config', 'failed'], True),
                ('umount', ['mount_flash_config', 'append', 'umount_flash_config', 'failed'], True)):
            with self.subTest(fault=fault):
                events.write_text('')
                mount.write_text('#!/bin/sh\nprintf "%s\\n" "$1" >> ' + shlex.quote(str(events)) + '\n' + ('[ "$1" != umount_flash_config ]\n' if fault == 'umount' else 'exit 0\n'))
                mount.chmod(0o700)
                setup = 'set -euo pipefail\nSTATE_DIR=' + shlex.quote(str(self.state)) + '\nWRAPPER_SCRIPT=' + shlex.quote(str(self.wrapper)) + '\nEXIT_GENERAL=1\n'
                setup += 'event() { printf "%s\\n" "$1" >> ' + shlex.quote(str(events)) + '; }\n'
                setup += 'append_qnap_autorun_block() { event append; ' + ('return 1' if fault == 'append' else 'return 0') + '; }\n'
                setup += 'fail() { event failed; exit 1; }\nlog_info() { event configured; }\n'
                result = subprocess.run(['bash', '-c', setup + entry], capture_output=True, text=True, timeout=5)
                self.assertEqual(result.returncode != 0, failed, result.stderr)
                self.assertEqual(events.read_text().splitlines(), expected)


class QNAPProcesses(unittest.TestCase):
    """QTS has a BusyBox ps without -o and no working pkill (#1317)."""

    source = SOURCE.read_text()

    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix='pulse-qnap-proc-')
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.wrapper = '/share/CACHEDEV1_DATA/.pulse-agent/start-pulse-agent.sh'
        self.binary = '/share/CACHEDEV1_DATA/.pulse-agent/pulse-agent'
        (self.root / 'tools').mkdir()
        ps = self.root / 'tools/ps'
        ps.write_text('#!/bin/sh\necho "BusyBox v1.24.1 multi-call binary." >&2\nexit 1\n')
        ps.chmod(0o700)
        self.process(1, 0, 'init', '/sbin/init')
        self.process(2, 0, 'kthreadd')

    def process(self, pid, parent, name, *args):
        entry = self.root / 'proc' / str(pid)
        entry.mkdir(parents=True)
        (entry / 'status').write_text('Name:\t%s\nState:\tS (sleeping)\nPid:\t%d\nPPid:\t%d\n' % (name, pid, parent))
        (entry / 'cmdline').write_bytes(b''.join(arg.encode() + b'\0' for arg in args))

    def run_function(self, call, ignored=''):
        # A process that exits takes its /proc entry with it.
        setup = ('set -euo pipefail\nAGENT_NAME=pulse-agent BINARY_NAME=pulse-agent\nROOT=' + shlex.quote(str(self.root))
                 + '\nSTATE_DIR=/share/CACHEDEV1_DATA/.pulse-agent INSTALL_DIR=/share/CACHEDEV1_DATA/.pulse-agent\n'
                 + 'sleep() { :; }\nkill() {\n    printf "%s\\n" "$*" >> "$ROOT/signals"\n'
                 + '    case " ' + ignored + ' " in *" $1:$2 "*) return 0 ;; esac\n    rm -r "$ROOT/proc/$2"\n}\n')
        code = setup + definitions(self.source).replace('/proc/[1-9]*', '"$ROOT"/proc/[1-9]*') + '\n' + call + '\n'
        result = subprocess.run(['bash', '-c', code], capture_output=True, text=True, timeout=20,
                                env=dict(os.environ, PATH=str(self.root / 'tools') + ':' + os.environ['PATH']))
        signals = self.root / 'signals'
        return result, signals.read_text().splitlines() if signals.exists() else []

    def agents(self):
        # The four processes in the #1317 report: one pair per install location.
        self.process(3339, 1, 'start-pulse-age', '/bin/sh', self.wrapper)
        self.process(3791, 3339, 'pulse-agent', '/usr/local/bin/pulse-agent', '--token', 'synthetic-secret')
        self.process(27692, 1, 'bash', 'bash', self.wrapper)
        self.process(27698, 27692, 'pulse-agent', self.binary, '--token', 'synthetic-secret')

    def bystanders(self):
        self.process(400, 1, 'vi', 'vi', self.wrapper)
        self.process(401, 1, 'sh', 'sh', self.wrapper + '.bak')
        self.process(402, 1, 'pulse-agent-pro', '/opt/pulse-agent-prod')
        self.process(403, 1, 'sh', 'sh', '/opt/start-pulse-agent-prod.sh')

    def test_removal_reads_roles_from_proc_when_ps_is_busybox(self):
        self.process(100, 1, 'sh', 'sh', self.wrapper)
        self.process(101, 100, 'pulse-agent', self.binary, '--token', 'synthetic-secret')
        self.process(102, 1, 'my tool', 'my tool', 'two\nlines')
        self.bystanders()
        result, _ = self.run_function('read_nas_agent_removal_processes QNAP')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(sorted(result.stdout.splitlines()), sorted([
            '1 0 other', '2 0 other', '100 1 watchdog', '101 100 collector', '102 1 other',
            '400 1 other', '401 1 other', '402 1 other', '403 1 other']))

    def test_removal_refuses_an_unreadable_process(self):
        self.process(100, 1, 'sh', 'sh', self.wrapper)
        (self.root / 'proc/100/status').write_text('State:\tS (sleeping)\n')
        result, _ = self.run_function('read_nas_agent_removal_processes QNAP')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(result.stdout, '')

    def test_install_stops_agents_from_both_locations_wrappers_first(self):
        self.agents(); self.bystanders()
        result, signals = self.run_function('stop_qnap_agents')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(sorted(signals[:2]), ['-TERM 27692', '-TERM 3339'])
        self.assertEqual(sorted(signals[2:]), ['-TERM 27698', '-TERM 3791'])
        self.assertEqual(result.stdout + result.stderr, '')

    def test_install_kills_an_agent_that_ignores_term_and_reports_one_that_stays(self):
        self.agents()
        result, signals = self.run_function('stop_qnap_agents', ignored='-TERM:3791')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(signals[-1], '-KILL 3791')
        self.process(3791, 1, 'pulse-agent', '/usr/local/bin/pulse-agent')
        result, signals = self.run_function('stop_qnap_agents', ignored='-TERM:3791 -KILL:3791')
        self.assertNotEqual(result.returncode, 0)

    def test_install_signals_nothing_when_no_agent_runs(self):
        self.bystanders()
        result, signals = self.run_function('stop_qnap_agents')
        self.assertEqual((result.returncode, signals), (0, []), result.stderr)

    def test_failed_stop_ends_the_install_before_a_new_wrapper_is_written(self):
        entry = self.source.split('    log_info "Stopping any existing pulse agents..."\n    if ! stop_qnap_agents', 1)[1].split('    AUTORUN_CONFIGURED=false\n', 1)[0]
        setup = ('set -euo pipefail\nEXIT_GENERAL=1 WRAPPER_SCRIPT=w RUNTIME_BINARY=r QNAP_STORED_BINARY=s QNAP_LOG_DIR=l STATE_DIR=d\n'
                 'fail() { printf "failed: %s\\n" "$1"; exit "$2"; }\nwrite_qnap_wrapper_script() { echo written; }\n')
        for stopped, code in ((0, 0), (1, 1)):
            with self.subTest(stopped=stopped):
                script = setup + 'stop_qnap_agents() { return ' + str(stopped) + '; }\nif ! stop_qnap_agents' + entry
                result = subprocess.run(['bash', '-c', script], capture_output=True, text=True, timeout=5)
                self.assertEqual(result.returncode, code, result.stderr)
                self.assertEqual('written' in result.stdout, stopped == 0)
                self.assertEqual('Restart the NAS' in result.stdout, stopped == 1)


if __name__ == '__main__':
    unittest.main()
