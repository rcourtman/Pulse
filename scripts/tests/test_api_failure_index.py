#!/usr/bin/env python3
"""Shard artifacts expose bounded source identities, never assertion payloads."""

import copy
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock
from datetime import datetime, timedelta, timezone

import yaml


ROOT = Path(__file__).resolve().parents[2]
RECORDER = ROOT / '.github/scripts/record-internal-api-test-seconds.py'


def fixture_env():
    # These synthetic producers finish all subtests before exit. Keep race
    # instrumentation, but don't idle a second after each successful run.
    return {**os.environ, 'GOWORK': 'off', 'GOPROXY': 'off',
            'GOTOOLCHAIN': 'local', 'GORACE': 'atexit_sleep_ms=0'}


def event(action, test=None, output=None, elapsed=None, time=None):
    value = {'Action': action, 'Package': 'example/internal/api'}
    if time is not None:
        value['Time'] = time
    if test is not None:
        value['Test'] = test
    if output is not None:
        value['Output'] = output
    if elapsed is not None:
        value['Elapsed'] = elapsed
    return json.dumps(value) + '\n'


class APIFailureIndexTest(unittest.TestCase):
    def record(self, stream, selected=None, package='example/internal/api'):
        with tempfile.TemporaryDirectory() as directory:
            seconds = Path(directory) / 'api-2.txt'
            command = [sys.executable, str(RECORDER), str(seconds)]
            if selected is not None:
                selection = Path(directory) / 'api-2.selected'
                selection.write_text('\n'.join(selected) + '\n')
                command.extend([str(selection), package])
            result = subprocess.run(command,
                                    input=stream, text=True, capture_output=True,
                                    timeout=10)
            raw = Path(str(seconds) + '.failures.json').read_text()
            return result, seconds.read_text(), json.loads(raw), raw

    def test_first_report_phases_stay_visible_without_exposing_passing_logs(self):
        root = 'TestPulseAgentStateDirLifecycleIntegration'
        package = 'github.com/rcourtman/pulse-go-rewrite/scripts/installtests'
        prefix = '    agent_state_dir_lifecycle_test.go:589: '
        good = ('FIRST_REPORT_PHASES start_unix_ms=1796288400000 enrollment_ms=90 '
                'config_200_ms=100 attempt_ms=4012 observed_ms=4050 predicate=true')
        timeout = ('FIRST_REPORT_PHASES start_unix_ms=1796288400000 enrollment_ms=90 '
                   'config_200_ms=100 attempt_ms=missing observed_ms=20300 predicate=false')
        child_good = ('FIRST_REPORT_CHILD_PHASES assembly_enter_unix_ms=1796288400101 '
                      'assembly_return_unix_ms=1796288403999 transport_enter_unix_ms=1796288404010')
        child_partial = ('FIRST_REPORT_CHILD_PHASES assembly_enter_unix_ms=1796288400101 '
                         'assembly_return_unix_ms=missing transport_enter_unix_ms=missing')
        assembly_good = ('FIRST_REPORT_ASSEMBLY_PHASES metrics_ms=0 local_sensors_ms=90 '
                         'topology_ms=105 smart_ms=142 peer_sensors_ms=150 packages_ms=180 '
                         'cleanup_ms=3800 finalize_ms=3880')
        assembly_partial = ('FIRST_REPORT_ASSEMBLY_PHASES metrics_ms=0 local_sensors_ms=90 '
                            'topology_ms=105 smart_ms=142 peer_sensors_ms=150 packages_ms=180 '
                            'cleanup_ms=missing finalize_ms=missing')
        default = 'default_state_commands_disabled'
        custom = 'custom_state_commands_enabled'
        for verdict in ('pass', 'fail'):
            with self.subTest(verdict=verdict):
                def row(action, test=None, output=None):
                    return event(action, test, output).replace('example/internal/api', package)

                stream = row('run', root)
                expected = []
                for arm, phases, child, assembly in (
                    (default, good, child_good, assembly_good),
                    (custom, good, child_good, assembly_good) if verdict == 'pass'
                    else (custom, timeout, child_partial, assembly_partial),
                ):
                    test = f'{root}/{arm}'
                    stream += row('run', test)
                    for marker in (phases, child, assembly):
                        stream += row('output', test, prefix + marker + '\n') * 2
                        expected.append(f'{arm}: {marker}')
                    stream += row(verdict, test)
                stream += (row('output', f'{root}/foreign-arm', prefix + child_good + '\n') +
                           row('output', root + '/' + default, prefix + good + ' trailing-text\n') +
                           row('output', root + '/' + default,
                               prefix + assembly_good.replace('packages_ms=180', 'packages_ms=secret') + '\n') +
                           row(verdict, root) + row(verdict))
                result, _, index, raw = self.record(stream, [root], package)
                self.assertEqual(result.returncode, int(verdict == 'fail'), result.stderr)
                self.assertEqual(index['package_terminal_action'], verdict)
                self.assertNotIn('start_unix_ms', raw)
                self.assertNotIn('assembly_enter_unix_ms', raw)
                self.assertNotIn('metrics_ms', raw)
                promoted = [line for line in result.stdout.splitlines() if line.startswith((default, custom))]
                self.assertEqual(promoted, expected)
                if verdict == 'pass':
                    self.assertNotIn('trailing-text', result.stdout)
                else:
                    self.assertIn('trailing-text', result.stdout)  # Existing failure output is intact.

    def test_first_report_marker_is_not_promoted_from_another_package_or_arm(self):
        root = 'TestPulseAgentStateDirLifecycleIntegration'
        marker = ('    agent_state_dir_lifecycle_test.go:589: FIRST_REPORT_CHILD_PHASES '
                  'assembly_enter_unix_ms=missing assembly_return_unix_ms=missing transport_enter_unix_ms=missing\n')
        for package, path, payload in (
            ('example/internal/api', root + '/default_state_commands_disabled', marker),
            ('github.com/rcourtman/pulse-go-rewrite/scripts/installtests', root + '/private-arm', marker),
            ('github.com/rcourtman/pulse-go-rewrite/scripts/installtests',
             root + '/custom_state_commands_enabled', marker.rstrip() + ' not-a-phase\n'),
        ):
            stream = (event('run', root) + event('output', path, payload) +
                      event('pass', root) + event('pass')).replace('example/internal/api', package)
            result, _, _, _ = self.record(stream, [root], package)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout, '')

    def test_spilled_output_keeps_interleaved_unicode_and_unfinished_order(self):
        names = ['TestBroken', 'TestQuiet', 'TestSkipped', 'TestZPending', 'TestAPending']
        output = {name: ''.join(f'{i}: λ雪 {name}/private-case\n' for i in range(4096))
                  for name in names}
        stream = ''.join(event('run', name) for name in names)
        for i in range(0, max(map(len, output.values())), 1024):
            for name in names:
                stream += event('output', name + '/private-case', output[name][i:i + 1024])
        stream += (event('fail', 'TestBroken', elapsed=.1) +
                   event('pass', 'TestQuiet', elapsed=.2) +
                   event('skip', 'TestSkipped', elapsed=.3) + event('fail', elapsed=.4))
        result, seconds, index, raw = self.record(stream, names)
        self.assertEqual(result.returncode, 1, result.stderr)
        expected = output['TestBroken']
        for name in ['TestAPending', 'TestZPending']:
            expected += f'--- {name} did not finish; its output follows\n' + output[name]
        self.assertEqual(result.stdout, expected)
        self.assertEqual(seconds, '# package-seconds 0.40\nTestBroken 0.10\n'
                         'TestQuiet 0.20\nTestSkipped 0.30\n')
        self.assertEqual(index['failed_top_level_tests']['names'], ['TestBroken'])
        self.assertEqual(index['unfinished_top_level_tests']['names'],
                         ['TestAPending', 'TestZPending'])
        self.assertEqual(index['skipped_top_level_tests']['names'], ['TestSkipped'])
        self.assertNotIn('private-case', raw)

    def noisy_record(self, *, interrupted):
        # Stream 96 MiB from disk in small events: the recorder, not the test
        # driver, must retain all four active roots. No application/Go test or
        # excluded crash scenario is involved. A fixed address-space budget
        # catches output-sized retention without a timing/RSS threshold.
        import resource
        names = ['TestBroken', 'TestQuiet', 'TestSkipped', 'TestPending']
        chunks = {name: (name + '/private-case λ\r\n').ljust(8192, '.') for name in names}
        repeats = 3072
        expected = hashlib.sha256()
        if interrupted:
            for _ in range(repeats):
                expected.update(chunks['TestBroken'].encode())
            expected.update(b'--- TestPending did not finish; its output follows\n')
            for _ in range(repeats):
                expected.update(chunks['TestPending'].encode())
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source, seconds, log = (root / name for name in ['events.jsonl', 'seconds.txt', 'log'])
            spool = root / 'spool'
            spool.mkdir()
            selection = root / 'selected'
            selection.write_text('\n'.join(names) + '\n')
            with source.open('w', encoding='utf-8', newline='') as stream:
                stream.write(''.join(event('run', name) for name in names))
                rows = ''.join(event('output', name + '/private-case', chunks[name]) for name in names)
                for _ in range(repeats):
                    stream.write(rows)
                stream.write(event('fail' if interrupted else 'pass', names[0], elapsed=.1))
                stream.write(event('pass', names[1], elapsed=.2))
                stream.write(event('skip', names[2], elapsed=.3))
                if not interrupted:
                    stream.write(event('pass', names[3], elapsed=.4))
                stream.write(event('fail' if interrupted else 'pass', elapsed=.5))

            def memory_budget():
                resource.setrlimit(resource.RLIMIT_AS, (64 * 1024**2, 64 * 1024**2))

            with source.open('rb') as stream, log.open('wb') as output:
                result = subprocess.run(
                    [sys.executable, str(RECORDER), str(seconds), str(selection), 'example/internal/api'],
                    stdin=stream, stdout=output, stderr=subprocess.PIPE, timeout=60,
                    env={**os.environ, 'TMPDIR': str(spool)}, preexec_fn=memory_budget)
            self.assertEqual(result.returncode, int(interrupted), result.stderr.decode())
            self.assertNotIn(b'Traceback', result.stderr)
            actual = hashlib.sha256()
            with log.open('rb') as output:
                for block in iter(lambda: output.read(64 * 1024), b''):
                    actual.update(block)
            self.assertEqual(actual.hexdigest(), expected.hexdigest())
            raw = Path(str(seconds) + '.failures.json').read_text()
            index = json.loads(raw)
            self.assertEqual(index['recorder_exit_code'], int(interrupted))
            self.assertEqual(index['completed_top_level_test_count'], 3 if interrupted else 4)
            self.assertEqual(index['unfinished_top_level_tests']['names'],
                             ['TestPending'] if interrupted else [])
            self.assertEqual(index['skipped_top_level_tests']['names'], ['TestSkipped'])
            self.assertNotIn('private-case', raw)
            self.assertEqual(list(spool.iterdir()), [])

    @unittest.skipUnless(sys.platform == 'linux', 'Linux CI address-space control')
    def test_noisy_passing_and_skipped_roots_fit_fixed_memory(self):
        self.noisy_record(interrupted=False)

    @unittest.skipUnless(sys.platform == 'linux', 'Linux CI address-space control')
    def test_noisy_failed_and_unfinished_roots_fit_fixed_memory_without_log_loss(self):
        self.noisy_record(interrupted=True)

    def test_pass_preserves_timing_and_quiet_output(self):
        result, seconds, index, _ = self.record(
            event('run', 'TestGood') + event('output', 'TestGood', 'private output\n') +
            event('pass', 'TestGood', elapsed=1.25) + event('pass', elapsed=2))
        self.assertEqual(result.returncode, 0)
        self.assertEqual(result.stdout, '')
        self.assertEqual(seconds, '# package-seconds 2.00\nTestGood 1.25\n')
        self.assertEqual(index['failed_top_level_tests'],
                         {'names': [], 'observed_count': 0, 'omitted_count': 0})
        self.assertEqual(index['package_terminal_action'], 'pass')
        self.assertEqual(index['package_terminal_count'], 1)

    def test_failure_names_root_without_subtest_or_assertion_data(self):
        secret = 'customer@example.invalid'
        result, seconds, index, raw = self.record(
            event('run', 'TestBroken') +
            event('output', 'TestBroken/' + secret, secret + '\n') +
            event('fail', 'TestBroken/' + secret, elapsed=0.2) +
            event('fail', 'TestBroken', elapsed=0.3) + event('fail', elapsed=0.4))
        self.assertEqual(result.returncode, 1)
        self.assertIn(secret, result.stdout)  # Existing diagnostic log stays intact.
        self.assertEqual(seconds, '# package-seconds 0.40\nTestBroken 0.30\n')
        self.assertEqual(index['failed_top_level_tests']['names'], ['TestBroken'])
        self.assertEqual(index['unfinished_top_level_tests']['names'], [])
        self.assertEqual(index['package_terminal_action'], 'fail')
        self.assertNotIn(secret, raw)
        self.assertNotIn('Package', raw)

    def test_unfinished_root_is_not_a_completed_failure_or_pass(self):
        result, seconds, index, raw = self.record(
            event('run', 'TestInterrupted') +
            event('output', 'TestInterrupted/private-label', 'private log\n'))
        self.assertEqual(result.returncode, 1)
        self.assertIn('TestInterrupted did not finish', result.stdout)
        self.assertEqual(seconds, '')
        self.assertEqual(index['failed_top_level_tests']['names'], [])
        self.assertEqual(index['unfinished_top_level_tests']['names'], ['TestInterrupted'])
        self.assertIsNone(index['package_terminal_action'])
        self.assertEqual(index['package_terminal_count'], 0)
        self.assertNotIn('private', raw)

    def test_package_only_failure_does_not_invent_a_test_identity(self):
        result, _, index, raw = self.record(
            event('output', output='private compiler diagnostic\n') + event('fail'))
        self.assertEqual(result.returncode, 1)
        self.assertIn('compiler diagnostic', result.stdout)
        self.assertEqual(index['failed_top_level_tests']['names'], [])
        self.assertEqual(index['package_terminal_action'], 'fail')
        self.assertNotIn('diagnostic', raw)

    def test_non_json_and_empty_streams_remain_unknown(self):
        for stream, count in [('', 0), ('private non-json line\n[]\n', 2)]:
            with self.subTest(stream=bool(stream)):
                result, _, index, raw = self.record(stream)
                # Unknown completion cannot become a passing workflow verdict,
                # even if a producer happens to return zero.
                self.assertEqual(result.returncode, 1)
                self.assertEqual(index['non_json_line_count'], count)
                self.assertIsNone(index['package_terminal_action'])
                self.assertNotIn('private', raw)

    def test_unsafe_and_long_source_names_are_counted_but_not_exported(self):
        for name in ['TestUnsafe\n::error::private', 'TestUnsafe\x1b[31m',
                     'TestÜnicode', 'not-a-source-test', 'Test' + 'A' * 257]:
            with self.subTest(name=name[:12]):
                result, _, index, raw = self.record(event('fail', name))
                self.assertEqual(result.returncode, 1)
                self.assertEqual(index['failed_top_level_tests'],
                                 {'names': [], 'observed_count': 1, 'omitted_count': 1})
                self.assertNotIn(name, raw)

    def test_lists_are_deduplicated_sorted_and_bounded_separately(self):
        stream = ''.join(event('fail', f'TestFailed{i:04d}') for i in range(300, -1, -1))
        stream += event('fail', 'TestFailed0000')
        stream += ''.join(event('run', f'TestPending{i:04d}') for i in range(300, -1, -1))
        result, _, index, raw = self.record(stream)
        self.assertEqual(result.returncode, 1)
        for field in ['failed_top_level_tests', 'unfinished_top_level_tests']:
            value = index[field]
            self.assertEqual(len(value['names']), 256)
            self.assertEqual(value['observed_count'], 301)
            self.assertEqual(value['omitted_count'], 45)
            self.assertEqual(value['names'], sorted(set(value['names'])))
        self.assertLess(len(raw.encode()), 150_000)

    def test_package_actions_preserve_contrary_observations_without_green_claim(self):
        result, _, index, _ = self.record(event('fail') + event('pass'))
        self.assertEqual(result.returncode, 1)
        self.assertEqual(index['package_terminal_action'], 'pass')
        self.assertEqual(index['package_terminal_count'], 2)
        self.assertNotIn('success', index)
        self.assertEqual(index['recorder_exit_code'], 1)

    def test_skip_and_supported_source_name_forms(self):
        stream = ''.join(event('fail', name) for name in
                         ['Test', 'TestUnder_score123', 'Example', 'ExampleThing', 'FuzzThing'])
        result, _, index, _ = self.record(stream + event('skip'))
        self.assertEqual(result.returncode, 1)
        self.assertEqual(index['failed_top_level_tests']['observed_count'], 5)
        self.assertEqual(index['failed_top_level_tests']['omitted_count'], 0)
        self.assertEqual(index['package_terminal_action'], 'skip')

    def test_sidecar_is_ignored_by_the_existing_timing_refresh(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            seconds = root / 'api-2.txt'
            (root / 'api-2.selected').write_text('TestTimed\nTestSelectionIsNotATiming\n')
            result = subprocess.run([sys.executable, str(RECORDER), str(seconds)],
                                    input=event('run', 'TestTimed') +
                                          event('pass', 'TestTimed', elapsed=1.25) +
                                          event('pass', elapsed=2),
                                    text=True, capture_output=True, timeout=10)
            self.assertEqual(result.returncode, 0, result.stderr)
            weights = root / 'weights.out'
            result = subprocess.run(
                [sys.executable, str(ROOT / '.github/scripts/refresh-internal-api-test-seconds.py'),
                 '--dir', str(root), '--output', str(weights)],
                text=True, capture_output=True, timeout=10)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn('TestTimed 1.25', weights.read_text())
            self.assertNotIn('failures.json', result.stdout)

    def test_pipefail_preserves_an_upstream_failure_with_no_json(self):
        with tempfile.TemporaryDirectory() as directory:
            seconds = Path(directory) / 'api-2.txt'
            result = subprocess.run(
                ['bash', '-c', 'set -o pipefail; (printf "compile diagnostic\\n"; exit 17) | '
                 'python3 "$1" "$2"', 'recorder-proof', str(RECORDER), str(seconds)],
                text=True, capture_output=True, timeout=10)
            # Both producer and recorder fail; pipefail returns the last
            # failing stage rather than manufacturing success.
            self.assertEqual(result.returncode, 1)
            index = json.loads(Path(str(seconds) + '.failures.json').read_text())
            self.assertIsNone(index['package_terminal_action'])
            self.assertEqual(index['recorder_exit_code'], 1)
            self.assertEqual(index['non_json_line_count'], 1)

    def test_existing_upload_collects_sidecar_on_a_failed_shard(self):
        workflow = (ROOT / '.github/workflows/build-and-test.yml').read_text()
        job = workflow.split('\n  backend-api:\n', 1)[1].split('\n  backend-api-verdict:', 1)[0]
        self.assertIn('| python3 .github/scripts/record-internal-api-test-seconds.py', job)
        self.assertIn('if: always() && needs.changes.outputs.code ==', job)
        self.assertIn('path: ${{ runner.temp }}/internal-api-test-seconds/', job)
        self.assertIn('name: internal-api-test-seconds-${{ matrix.index }}', job)
        self.assertIn('set -euo pipefail', job)
        parsed_job = yaml.safe_load(workflow)['jobs']['backend-api']
        self.assert_api_validation_remains_fatal(parsed_job)
        self.assertIn('printf \'%s\\n\' "$selected" > "$timings/api-${API_SHARD_INDEX}.selected"', job)
        self.assertIn('package=$(go list ./internal/api)', job)
        self.assertIn('"$timings/api-${API_SHARD_INDEX}.selected" "$package"', job)

    def assert_api_validation_remains_fatal(self, job):
        # Optional object transport is not a validation result. Keep job,
        # compile admission, runtime pipeline and sidecar upload failures fatal;
        # allow only the exact pinned, read-only cache restore, not its name.
        self.assertNotIn('continue-on-error', job)
        toolchain_prefix = (
            "backend-race-objects-v1-${{ runner.os }}-${{ runner.arch }}-ubuntu24-"
            "${{ steps.go-setup.outputs.go-version }}-"
        )
        prefix = toolchain_prefix + "${{ hashFiles('go.mod', 'go.sum') }}-"
        optional_restore = {
            'name': 'Restore backend race build objects',
            'if': "needs.changes.outputs.code == 'true'",
            'id': 'race-cache',
            'continue-on-error': True,
            'uses': 'actions/cache/restore@55cc8345863c7cc4c66a329aec7e433d2d1c52a9',
            'with': {'path': '${{ steps.go-build-cache.outputs.path }}',
                     'key': prefix + '${{ github.sha }}',
                     'restore-keys': f'{prefix}\n{toolchain_prefix}\n'},
        }
        optional_steps = [step for step in job['steps'] if 'continue-on-error' in step]
        self.assertLessEqual(len(optional_steps), 1)
        for step in optional_steps:
            self.assertEqual(step, optional_restore)

    def test_optional_cache_cannot_make_validation_or_sidecar_failure_nonfatal(self):
        job = yaml.safe_load((ROOT / '.github/workflows/build-and-test.yml').read_text())['jobs']['backend-api']
        self.assert_api_validation_remains_fatal(job)
        no_cache = copy.deepcopy(job)
        no_cache['steps'] = [step for step in no_cache['steps'] if step.get('id') != 'race-cache']
        self.assert_api_validation_remains_fatal(no_cache)
        for name in ('Require compiled backend tests',
                     'Go unit tests (internal/api shard ${{ matrix.index }})',
                     'Upload internal/api test timings'):
            with self.subTest(masked_step=name):
                changed = copy.deepcopy(job)
                step = next(step for step in changed['steps'] if step['name'] == name)
                step['continue-on-error'] = True
                with self.assertRaises(AssertionError):
                    self.assert_api_validation_remains_fatal(changed)
        changed = copy.deepcopy(job)
        changed['continue-on-error'] = True
        with self.assertRaises(AssertionError):
            self.assert_api_validation_remains_fatal(changed)
        # A lookalike cache step must not smuggle arbitrary execution, artifact
        # transport, paths or conditions through the narrowly optional boundary.
        for field, value in (
                ('uses', 'actions/cache/restore@main'),
                ('uses', 'actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9'),
                ('run', 'exit 0'), ('if', 'always()'),
                ('with', {'path': '${{ github.workspace }}'})):
            with self.subTest(cache_drift=(field, value)):
                changed = copy.deepcopy(job)
                step = next(step for step in changed['steps'] if step.get('id') == 'race-cache')
                step[field] = value
                with self.assertRaises(AssertionError):
                    self.assert_api_validation_remains_fatal(changed)

    def test_selected_pass_and_explicit_skip_complete_coverage(self):
        stream = (event('run', 'TestGood') + event('pass', 'TestGood', elapsed=0.2) +
                  event('run', 'TestNative') + event('skip', 'TestNative', elapsed=0) +
                  event('pass', elapsed=0.3))
        result, _, index, _ = self.record(stream, ['TestGood', 'TestNative'])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(index['selected_test_count'], 2)
        self.assertEqual(index['completed_top_level_test_count'], 2)
        self.assertEqual(index['missing_selected_tests']['observed_count'], 0)
        self.assertEqual(index['unexpected_top_level_tests']['observed_count'], 0)
        self.assertIn('skipped_top_level_tests', index)
        self.assertEqual(index['skipped_top_level_tests'],
                         {'names': ['TestNative'], 'observed_count': 1, 'omitted_count': 0})
        self.assertEqual(index['top_level_tests_with_skipped_subtests']['observed_count'], 0)
        self.assertEqual(index['skipped_subtest_event_count'], 0)

    def test_skipped_subtests_do_not_disappear_under_a_passing_parent(self):
        private = 'customer@example.invalid/secret-case'
        stream = (event('run', 'TestPartial') +
                  event('run', 'TestPartial/' + private) +
                  event('output', 'TestPartial/' + private, 'private skip reason\n') +
                  event('skip', 'TestPartial/' + private) +
                  event('run', 'TestPartial/another-private-case') +
                  event('skip', 'TestPartial/another-private-case') +
                  event('pass', 'TestPartial', elapsed=0.5) + event('pass', elapsed=0.6))
        result, seconds, index, raw = self.record(stream, ['TestPartial'])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, '')
        self.assertEqual(seconds, '# package-seconds 0.60\nTestPartial 0.50\n')
        self.assertIn('top_level_tests_with_skipped_subtests', index)
        self.assertEqual(index['top_level_tests_with_skipped_subtests'],
                         {'names': ['TestPartial'], 'observed_count': 1, 'omitted_count': 0})
        self.assertEqual(index['skipped_top_level_tests']['observed_count'], 0)
        self.assertEqual(index['skipped_subtest_event_count'], 2)
        for hidden in [private, 'another-private-case', 'private skip reason']:
            self.assertNotIn(hidden, raw)

    def test_skip_observations_survive_failure_and_missing_completion(self):
        partial = (event('run', 'TestPartial') +
                   event('skip', 'TestPartial/private-case') +
                   event('run', 'TestUnavailable') + event('skip', 'TestUnavailable'))
        for terminal in ['', event('fail', 'TestPartial') + event('fail')]:
            with self.subTest(completed=bool(terminal)):
                result, _, index, raw = self.record(
                    partial + terminal, ['TestPartial', 'TestUnavailable'])
                self.assertEqual(result.returncode, 1)
                self.assertIn('skipped_top_level_tests', index)
                self.assertEqual(index['skipped_top_level_tests']['names'], ['TestUnavailable'])
                self.assertEqual(index['top_level_tests_with_skipped_subtests']['names'],
                                 ['TestPartial'])
                self.assertEqual(index['skipped_subtest_event_count'], 1)
                self.assertNotIn('private-case', raw)
                field = 'failed_top_level_tests' if terminal else 'unfinished_top_level_tests'
                self.assertEqual(index[field]['names'], ['TestPartial'])

    def test_skip_identifiers_are_bounded_and_private_labels_are_not_exported(self):
        names = [f'TestSkip{i:04d}' for i in range(300, -1, -1)]
        names += ['TestÜnicode', 'Test' + 'A' * 257, 'not-a-source-test']
        stream = ''.join(event('run', name) + event('skip', name + '/private-child') +
                         event('skip', name) for name in names) + event('pass')
        result, _, index, raw = self.record(stream)
        self.assertEqual(result.returncode, 0, result.stderr)
        for field in ['skipped_top_level_tests', 'top_level_tests_with_skipped_subtests']:
            self.assertIn(field, index)
            observed = index[field]
            self.assertEqual(observed['observed_count'], 304)
            self.assertEqual(len(observed['names']), 256)
            self.assertEqual(observed['omitted_count'], 48)
            self.assertEqual(observed['names'], sorted(set(observed['names'])))
        self.assertEqual(index['skipped_subtest_event_count'], 304)
        for hidden in ['private-child', 'Ünicode', 'not-a-source-test', 'A' * 257]:
            self.assertNotIn(hidden, raw)
        self.assertLess(len(raw.encode()), 150_000)

    def test_successful_producer_cannot_substitute_incomplete_execution(self):
        good = event('run', 'TestGood') + event('pass', 'TestGood', elapsed=0.2)
        for stream in ['', event('pass'), good, 'malformed\n' + good + event('pass'),
                       good + event('pass') + event('pass'),
                       event('pass', 'TestGood') + event('pass'),
                       good + good + event('pass'), good + event('skip')]:
            with self.subTest(stream=stream):
                result, _, index, _ = self.record(stream, ['TestGood'])
                self.assertEqual(result.returncode, 1)
                self.assertEqual(index['recorder_exit_code'], 1)
                self.assertIn('no passing verdict', result.stderr)

    def test_selected_tests_must_not_be_dropped_or_replaced(self):
        good = event('run', 'TestGood') + event('pass', 'TestGood', elapsed=0.2)
        result, _, index, _ = self.record(good + event('pass'), ['TestGood', 'TestMissing'])
        self.assertEqual(result.returncode, 1)
        self.assertEqual(index['missing_selected_tests']['names'], ['TestMissing'])
        other = event('run', 'TestOther') + event('pass', 'TestOther', elapsed=0.2)
        result, _, index, _ = self.record(other + event('pass'), ['TestGood'])
        self.assertEqual(result.returncode, 1)
        self.assertEqual(index['missing_selected_tests']['names'], ['TestGood'])
        self.assertEqual(index['unexpected_top_level_tests']['names'], ['TestOther'])

    def test_unfinished_selected_test_retains_both_coverage_and_original_log(self):
        stream = event('run', 'TestHung') + event('output', 'TestHung/private', 'private log\n')
        result, _, index, raw = self.record(stream, ['TestHung'])
        self.assertEqual(result.returncode, 1)
        self.assertIn('private log', result.stdout)
        self.assertEqual(index['unfinished_top_level_tests']['names'], ['TestHung'])
        self.assertEqual(index['missing_selected_tests']['names'], ['TestHung'])
        self.assertNotIn('private', raw)

    def test_wrong_or_multiple_packages_cannot_satisfy_selection(self):
        good = event('run', 'TestGood') + event('pass', 'TestGood') + event('pass')
        for stream, package in [(good, 'other/private-package'),
                                (good.replace('example/internal/api', 'other/private-package', 1),
                                 'example/internal/api')]:
            result, _, index, raw = self.record(stream, ['TestGood'], package)
            self.assertEqual(result.returncode, 1)
            self.assertGreater(index['unexpected_package_event_count'], 0)
            self.assertNotIn('private-package', raw)

    def test_invalid_event_shapes_are_non_passing_not_recorder_crashes(self):
        for changed in [{'Action': 'invented'}, {'Package': None}, {'Test': []}, {'Output': 1}]:
            value = {'Action': 'output', 'Package': 'example/internal/api'}
            value.update(changed)
            stream = (json.dumps(value) + '\n' + event('run', 'TestGood') +
                      event('pass', 'TestGood') + event('pass'))
            result, _, index, _ = self.record(stream, ['TestGood'])
            self.assertEqual(result.returncode, 1)
            self.assertGreater(index['invalid_event_count'], 0)
            self.assertNotIn('Traceback', result.stderr)

    def test_go_build_diagnostics_remain_visible_without_test_package_identity(self):
        good = event('run', 'TestGood') + event('pass', 'TestGood') + event('pass')
        for action, code in [('build-output', 0), ('build-fail', 1)]:
            build = json.dumps({'Action': action, 'ImportPath': 'private/dependency',
                                'Output': 'retained build diagnostic\n'}) + '\n'
            result, _, index, raw = self.record(build + good, ['TestGood'])
            self.assertEqual(result.returncode, code)
            self.assertIn('retained build diagnostic', result.stdout)
            self.assertEqual(index['package_identity_count'], 1)
            self.assertNotIn('private/dependency', raw)
            self.assertNotIn('diagnostic', raw)

    def test_coverage_names_stay_bounded_without_rejecting_unicode_source(self):
        missing = [f'TestMissing{i:04d}' for i in range(301)]
        missing.extend(['TestÜnicode', 'Test' + 'A' * 257])
        stream = event('run', 'TestGood') + event('pass', 'TestGood') + event('pass')
        result, _, index, raw = self.record(stream, ['TestGood'] + missing)
        self.assertEqual(result.returncode, 1)
        observation = index['missing_selected_tests']
        self.assertEqual(observation['observed_count'], 303)
        self.assertEqual(len(observation['names']), 256)
        self.assertEqual(observation['omitted_count'], 47)
        self.assertNotIn('Ünicode', raw)
        result, _, _, _ = self.record(
            event('run', 'TestÜnicode') + event('pass', 'TestÜnicode') + event('pass'),
            ['TestÜnicode'])
        self.assertEqual(result.returncode, 0)

    def test_invalid_selection_is_rejected_before_observation(self):
        with tempfile.TemporaryDirectory() as directory:
            seconds = Path(directory) / 'api.txt'
            selected = Path(directory) / 'api.selected'
            for names in ['', 'TestA\nTestA\n', 'TestA/subtest\n', 'TestBad-name\n']:
                selected.write_text(names)
                result = subprocess.run([sys.executable, str(RECORDER), str(seconds),
                                         str(selected), 'example/internal/api'],
                                        input='', text=True, capture_output=True, timeout=10)
                self.assertEqual(result.returncode, 2)
                self.assertFalse(seconds.exists())
            selected.unlink()
            result = subprocess.run([sys.executable, str(RECORDER), str(seconds),
                                     str(selected), 'example/internal/api'],
                                    input='', text=True, capture_output=True, timeout=10)
            self.assertEqual(result.returncode, 2)
            self.assertIn('unavailable', result.stderr)

    @unittest.skipUnless(shutil.which('go'), 'real Go JSON requires the declared compiler')
    def test_real_race_json_pass_skip_fuzz_example_failure_and_missing_coverage(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            package = 'example.invalid/shardfixture'
            (root / 'go.mod').write_text(f'module {package}\n\ngo 1.24\n')
            (root / 'fixture_test.go').write_text('''package shardfixture
import ("fmt"; "testing")
type Fixture struct{}
func TestGood(t *testing.T) { t.Log("passing fixture output") }
func TestSkip(t *testing.T) { t.Skip("explicit native fixture exclusion") }
func TestPartial(t *testing.T) {
    t.Run("working", func(t *testing.T) {})
    t.Run("private-child", func(t *testing.T) { t.Skip("private native fixture reason") })
}
func TestFailure(t *testing.T) { t.Fatal("retained fixture failure") }
func FuzzSeed(f *testing.F) { f.Add(1); f.Fuzz(func(t *testing.T, n int) {}) }
func ExampleFixture() { fmt.Println("fixture")
// Output: fixture
}
''')
            env = fixture_env()
            listing = subprocess.run(['go', 'test', '-race', '-list', '.', '.'],
                                     cwd=root, env=env, text=True, capture_output=True, timeout=120)
            self.assertEqual(listing.returncode, 0, listing.stderr)
            names = [name for name in listing.stdout.splitlines()
                     if name.startswith(('Test', 'Fuzz', 'Example'))]
            selected = [name for name in names if name != 'TestFailure']
            self.assertEqual(set(selected), {'TestGood', 'TestSkip', 'TestPartial', 'FuzzSeed', 'ExampleFixture'})
            command = ['go', 'test', '-race', '-count=1', '-timeout', '30s', '-json']
            # Exercise the same shorter-side -skip path used by large CI shards.
            passing = subprocess.run(command + ['-skip', '^TestFailure$', '.'],
                                     cwd=root, env=env, text=True, capture_output=True, timeout=120)
            self.assertEqual(passing.returncode, 0, passing.stderr)
            result, _, index, _ = self.record(passing.stdout, selected, package)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(index['completed_top_level_test_count'], 5)
            self.assertIn('skipped_top_level_tests', index)
            self.assertEqual(index['skipped_top_level_tests']['names'], ['TestSkip'])
            self.assertEqual(index['top_level_tests_with_skipped_subtests']['names'], ['TestPartial'])
            self.assertEqual(index['skipped_subtest_event_count'], 1)
            self.assertNotIn('private-child', json.dumps(index))
            self.assertNotIn('private native fixture reason', json.dumps(index))
            self.assertNotIn('passing fixture output', result.stdout)

            # Real Go exits zero while selecting fewer tests than the source
            # list expects. Neither pipefail nor a package pass detects that.
            omitted = subprocess.run(command + ['-run', '^TestGood$', '.'],
                                     cwd=root, env=env, text=True, capture_output=True, timeout=120)
            self.assertEqual(omitted.returncode, 0, omitted.stderr)
            result, _, index, _ = self.record(omitted.stdout, selected, package)
            self.assertEqual(result.returncode, 1)
            self.assertEqual(index['missing_selected_tests']['observed_count'], 4)

            # Completed tests without the final package event are not a pass.
            events = [json.loads(line) for line in passing.stdout.splitlines()]
            truncated = ''.join(json.dumps(value) + '\n' for value in events
                                if not (value.get('Action') == 'pass' and 'Test' not in value))
            result, _, index, _ = self.record(truncated, selected, package)
            self.assertEqual(result.returncode, 1)
            self.assertIsNone(index['package_terminal_action'])

            failing = subprocess.run(command + ['-run', '^TestFailure$', '.'],
                                     cwd=root, env=env, text=True, capture_output=True, timeout=120)
            self.assertEqual(failing.returncode, 1, failing.stderr)
            result, _, index, _ = self.record(failing.stdout, ['TestFailure'], package)
            self.assertEqual(result.returncode, 1)
            self.assertIn('retained fixture failure', result.stdout)
            self.assertEqual(index['failed_top_level_tests']['names'], ['TestFailure'])
            self.assertEqual(index['missing_selected_tests']['observed_count'], 0)
            print('Real Go race JSON: complete pass/skip/fuzz/example accepted; '
                  'producer-zero omission, truncated completion and actual failure rejected.')

    def test_parallel_subtests_record_fractional_active_wall_seconds(self):
        # Non-parallel parent whose parallel subtests run for 10s while Go
        # reports parent Elapsed=0.00, plus two concurrent parallel parents
        # splitting a 12s window with nested subtests and a sequential sibling.
        t = lambda s: f'2026-11-27T05:00:{s:09.6f}Z'
        stream = (
            event('start', time=t(0)) +
            # Sequential test: keeps Go Elapsed verbatim (not wall delta).
            event('run', 'TestSeq', time=t(0)) +
            event('pass', 'TestSeq', elapsed=2.50, time=t(3)) +
            # Non-parallel parent with 2 parallel subtests spanning 10s.
            event('run', 'TestSubParent', time=t(3)) +
            event('run', 'TestSubParent/a', time=t(3)) +
            event('pause', 'TestSubParent/a', time=t(3)) +
            event('run', 'TestSubParent/b', time=t(3)) +
            event('pause', 'TestSubParent/b', time=t(3)) +
            event('cont', 'TestSubParent/a', time=t(3)) +
            event('cont', 'TestSubParent/b', time=t(3)) +
            event('pass', 'TestSubParent/a', elapsed=6.0, time=t(9)) +
            event('pass', 'TestSubParent/b', elapsed=10.0, time=t(13)) +
            event('pass', 'TestSubParent', elapsed=0.00, time=t(13)) +
            # Two parallel parents sharing a 12s window: ParentA has 1 leaf
            # active (under an intermediate group), ParentB has 2 leaves active.
            # ParentA gets 12 * (1/3) = 4.00s; ParentB gets 12 * (2/3) = 8.00s.
            event('run', 'TestParA', time=t(13)) +
            event('pause', 'TestParA', time=t(13)) +
            event('run', 'TestParB', time=t(13)) +
            event('pause', 'TestParB', time=t(13)) +
            event('cont', 'TestParA', time=t(13)) +
            event('run', 'TestParA/group', time=t(13)) +
            event('run', 'TestParA/group/leaf', time=t(13)) +
            event('pause', 'TestParA/group/leaf', time=t(13)) +
            event('cont', 'TestParB', time=t(13)) +
            event('run', 'TestParB/x', time=t(13)) +
            event('pause', 'TestParB/x', time=t(13)) +
            event('run', 'TestParB/y', time=t(13)) +
            event('pause', 'TestParB/y', time=t(13)) +
            event('cont', 'TestParA/group/leaf', time=t(13)) +
            event('cont', 'TestParB/x', time=t(13)) +
            event('cont', 'TestParB/y', time=t(13)) +
            # Backward/malformed timestamps mid-window must not corrupt or crash.
            event('output', 'TestParB/x', 'log\n', time=t(10)) +
            event('output', 'TestParB/y', 'log\n', time='not-a-timestamp') +
            event('pass', 'TestParA/group/leaf', elapsed=12.0, time=t(25)) +
            event('pass', 'TestParA/group', elapsed=0.0, time=t(25)) +
            event('pass', 'TestParA', elapsed=0.00, time=t(25)) +
            event('pass', 'TestParB/x', elapsed=12.0, time=t(25)) +
            event('pass', 'TestParB/y', elapsed=12.0, time=t(25)) +
            event('pass', 'TestParB', elapsed=0.00, time=t(25)) +
            event('pass', elapsed=25.0, time=t(25))
        )
        result, seconds, index, _ = self.record(
            stream, ['TestSeq', 'TestSubParent', 'TestParA', 'TestParB'])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(index['completed_top_level_test_count'], 4)
        self.assertEqual(
            seconds,
            '# package-seconds 25.00\n'
            'TestSeq 2.50\n'
            'TestSubParent 10.00\n'
            'TestParA 4.00\n'
            'TestParB 8.00\n',
        )

    def test_output_bursts_reuse_leaf_shares_and_untimed_pause_invalidates(self):
        spec = importlib.util.spec_from_file_location('timing_recorder', RECORDER)
        recorder = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(recorder)
        origin = datetime(2026, 11, 29, tzinfo=timezone.utc)
        t = lambda second: (origin + timedelta(seconds=second)).isoformat()
        stream = event('start', time=t(0))
        for root, children in (('TestA', ('x', 'y')), ('TestB', ('z',))):
            stream += event('run', root, time=t(0))
            for child in children:
                name = root + '/' + child
                stream += event('run', name, time=t(0)) + event('pause', name, time=t(0))
                stream += event('cont', name, time=t(0))
        # A has two execution slots and B one, then an untimed pause leaves
        # one slot each. Output still advances fractional wall-clock costs.
        stream += ''.join(event('output', 'TestA/x', 'fixture output\n', time=t(i))
                          for i in range(1, 101))
        stream += event('pause', 'TestA/y')
        stream += ''.join(event('output', 'TestB/z', 'fixture output\n', time=t(i))
                          for i in range(101, 201))
        for root, children in (('TestA', ('x', 'y')), ('TestB', ('z',))):
            for child in children:
                stream += event('pass', root + '/' + child, elapsed=0, time=t(200))
            stream += event('pass', root, elapsed=0, time=t(200))
        stream += event('pass', elapsed=200, time=t(200))
        with tempfile.TemporaryDirectory() as directory:
            seconds = Path(directory) / 'seconds.txt'
            selection = Path(directory) / 'selected'
            selection.write_text('TestA\nTestB\n')
            with mock.patch.object(sys, 'argv', [str(RECORDER), str(seconds), str(selection),
                                                 'example/internal/api']), \
                    mock.patch.object(sys, 'stdin', io.StringIO(stream)), \
                    mock.patch.object(sys, 'stdout', io.StringIO()), \
                    mock.patch.object(recorder, 'active_slot_weights',
                                      wraps=recorder.active_slot_weights) as weights:
                self.assertEqual(recorder.main(), 0)
            self.assertEqual(weights.call_count, 2,
                             'output-only events must not rescan the live subtest tree')
            self.assertEqual(seconds.read_text(),
                             '# package-seconds 200.00\nTestA 116.67\nTestB 83.33\n')
            index = json.loads(Path(str(seconds) + '.failures.json').read_text())
            self.assertEqual(index['completed_top_level_test_count'], 2)
            self.assertEqual(index['recorder_exit_code'], 0)

    def test_parallel_subtest_wall_time_is_clamped_to_package_seconds(self):
        stream = (
            event('start', time='2026-11-27T05:00:00.000000000Z') +
            event('run', 'TestSkew', time='2026-11-27T05:00:00.000000000Z') +
            event('run', 'TestSkew/sub', time='2026-11-27T05:00:00.000000000Z') +
            event('pause', 'TestSkew/sub', time='2026-11-27T05:00:00.000000000Z') +
            event('cont', 'TestSkew/sub', time='2026-11-27T05:00:00.000000000Z') +
            # Simulated 300s forward clock step during a 1.50s package run.
            event('pass', 'TestSkew/sub', elapsed=1.0, time='2026-11-27T05:05:00.000000000Z') +
            event('pass', 'TestSkew', elapsed=0.00, time='2026-11-27T05:05:00.000000000Z') +
            event('pass', elapsed=1.50, time='2026-11-27T05:05:00.000000000Z')
        )
        result, seconds, _, _ = self.record(stream, ['TestSkew'])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(seconds, '# package-seconds 1.50\nTestSkew 1.50\n')

    @unittest.skipUnless(shutil.which('go'), 'real Go JSON requires the declared compiler')
    def test_real_race_json_captures_parallel_subtest_wall_seconds(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            package = 'example.invalid/parallelsubfixture'
            (root / 'go.mod').write_text(f'module {package}\n\ngo 1.24\n')
            (root / 'fixture_test.go').write_text('''package parallelsubfixture
import ("testing"; "time")
func TestParallelSubtests(t *testing.T) {
    for _, name := range []string{"a", "b"} {
        t.Run(name, func(t *testing.T) {
            t.Parallel()
            time.Sleep(250 * time.Millisecond)
        })
    }
}
''')
            env = {**fixture_env(), 'GOMAXPROCS': '1'}
            run = subprocess.run(
                ['go', 'test', '-race', '-count=1', '-timeout', '30s', '-json', '.'],
                cwd=root, env=env, text=True, capture_output=True, timeout=120)
            self.assertEqual(run.returncode, 0, run.stderr)
            raw_parent = [
                json.loads(line)['Elapsed']
                for line in run.stdout.splitlines()
                if json.loads(line).get('Test') == 'TestParallelSubtests'
                and json.loads(line).get('Action') == 'pass'
            ][0]
            self.assertLess(raw_parent, 0.15)
            result, seconds, _, _ = self.record(run.stdout, ['TestParallelSubtests'], package)
            self.assertEqual(result.returncode, 0, result.stderr)
            parsed = {}
            pkg_seconds = None
            for line in seconds.splitlines():
                fields = line.split()
                if fields[:2] == ['#', 'package-seconds']:
                    pkg_seconds = float(fields[2])
                elif len(fields) == 2:
                    parsed[fields[0]] = float(fields[1])
            self.assertIsNotNone(pkg_seconds)
            self.assertGreaterEqual(parsed['TestParallelSubtests'], 0.40)
            self.assertLessEqual(parsed['TestParallelSubtests'], pkg_seconds)

    def test_top_level_parallel_tests_record_fractional_wall_seconds(self):
        # Two top-level t.Parallel() tests without subtests share a 10s window
        # while Go reports Elapsed=10.00 for each. The recorder must credit
        # each with its 5.00s fractional wall share so parallel-heavy shards
        # are not over-counted relative to sequential shards.
        t = lambda s: f'2026-12-21T18:00:{s:09.6f}Z'
        stream = (
            event('start', time=t(0)) +
            event('run', 'TestParOne', time=t(0)) +
            event('pause', 'TestParOne', time=t(0)) +
            event('run', 'TestParTwo', time=t(0)) +
            event('pause', 'TestParTwo', time=t(0)) +
            event('cont', 'TestParOne', time=t(0)) +
            event('cont', 'TestParTwo', time=t(0)) +
            event('pass', 'TestParOne', elapsed=10.0, time=t(10)) +
            event('pass', 'TestParTwo', elapsed=10.0, time=t(10)) +
            event('pass', elapsed=10.0, time=t(10))
        )
        result, seconds, index, _ = self.record(stream, ['TestParOne', 'TestParTwo'])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(index['completed_top_level_test_count'], 2)
        self.assertEqual(
            seconds,
            '# package-seconds 10.00\n'
            'TestParOne 5.00\n'
            'TestParTwo 5.00\n',
        )

    def test_top_level_parallel_without_timestamps_falls_back_to_elapsed(self):
        stream = (
            event('start') +
            event('run', 'TestParUntimed') +
            event('pause', 'TestParUntimed') +
            event('cont', 'TestParUntimed') +
            event('pass', 'TestParUntimed', elapsed=3.25) +
            event('pass', elapsed=3.25)
        )
        result, seconds, _, _ = self.record(stream, ['TestParUntimed'])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(seconds, '# package-seconds 3.25\nTestParUntimed 3.25\n')

    def test_top_level_parallel_wall_time_is_clamped_to_package_seconds(self):
        stream = (
            event('start', time='2026-12-21T18:00:00.000000000Z') +
            event('run', 'TestParSkew', time='2026-12-21T18:00:00.000000000Z') +
            event('pause', 'TestParSkew', time='2026-12-21T18:00:00.000000000Z') +
            event('cont', 'TestParSkew', time='2026-12-21T18:00:00.000000000Z') +
            event('pass', 'TestParSkew', elapsed=1.0, time='2026-12-21T18:05:00.000000000Z') +
            event('pass', elapsed=1.50, time='2026-12-21T18:05:00.000000000Z')
        )
        result, seconds, _, _ = self.record(stream, ['TestParSkew'])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(seconds, '# package-seconds 1.50\nTestParSkew 1.50\n')

    def test_refresh_normalizes_overcounted_parallel_shards_only(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            # Over-counted parallel shard: sum 20.00s > package-seconds 10.00s -> scale 0.5
            (root / 'api-0.txt').write_text(
                '# package-seconds 10.00\nTestParA 12.00\nTestParB 8.00\n',
                encoding='utf-8',
            )
            # Normal sequential shard with startup overhead: sum 4.00s < package-seconds 6.00s -> scale 1.0
            (root / 'api-1.txt').write_text(
                '# package-seconds 6.00\nTestSeqA 4.00\n',
                encoding='utf-8',
            )
            weights = root / 'weights.out'
            result = subprocess.run(
                [sys.executable, str(ROOT / '.github/scripts/refresh-internal-api-test-seconds.py'),
                 '--dir', str(root), '--output', str(weights)],
                text=True, capture_output=True, timeout=10)
            self.assertEqual(result.returncode, 0, result.stderr)
            text = weights.read_text(encoding='utf-8')
            self.assertIn('TestParA 6.00\n', text)
            self.assertIn('TestParB 4.00\n', text)
            self.assertIn('TestSeqA 4.00\n', text)

    def test_merge_combines_passing_sub_slices_and_rejects_failure_or_omission(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            pkg = 'github.com/rcourtman/pulse-go-rewrite/internal/api'

            def run_part(name: str, selected: list[str], events: list[dict]) -> Path:
                sec = root / f'{name}.txt'
                sel = root / f'{name}.selected'
                sel.write_text('\n'.join(selected) + '\n', encoding='utf-8')
                payload = '\n'.join(json.dumps(e) for e in events) + '\n'
                res = subprocess.run(
                    [sys.executable, str(RECORDER), str(sec), str(sel), pkg],
                    input=payload, text=True, capture_output=True, timeout=10)
                return sec, res.returncode

            p0, rc0 = run_part('sub0', ['TestAlpha'], [
                {'Action': 'start', 'Package': pkg},
                {'Action': 'run', 'Package': pkg, 'Test': 'TestAlpha'},
                {'Action': 'pass', 'Package': pkg, 'Test': 'TestAlpha', 'Elapsed': 1.25},
                {'Action': 'pass', 'Package': pkg, 'Elapsed': 1.50},
            ])
            p1, rc1 = run_part('sub1', ['TestBeta'], [
                {'Action': 'start', 'Package': pkg},
                {'Action': 'run', 'Package': pkg, 'Test': 'TestBeta'},
                {'Action': 'pass', 'Package': pkg, 'Test': 'TestBeta', 'Elapsed': 2.00},
                {'Action': 'pass', 'Package': pkg, 'Elapsed': 2.50},
            ])
            self.assertEqual((rc0, rc1), (0, 0))

            combined_sel = root / 'api-0.selected'
            combined_sel.write_text('TestAlpha\nTestBeta\n', encoding='utf-8')
            combined_sec = root / 'api-0.txt'
            merge_ok = subprocess.run(
                [sys.executable, str(RECORDER), '--merge',
                 str(combined_sec), str(combined_sel), str(p0), str(p1)],
                text=True, capture_output=True, timeout=10)
            self.assertEqual(merge_ok.returncode, 0, merge_ok.stderr)
            self.assertEqual(
                combined_sec.read_text(encoding='utf-8'),
                '# package-seconds 4.00\nTestAlpha 1.25\nTestBeta 2.00\n',
            )
            idx = json.loads(Path(str(combined_sec) + '.failures.json').read_text(encoding='utf-8'))
            self.assertEqual(idx['recorder_exit_code'], 0)
            self.assertEqual(idx['selected_test_count'], 2)
            self.assertEqual(idx['completed_top_level_test_count'], 2)
            self.assertEqual(idx['package_terminal_action'], 'pass')

            # Missing a selected test must fail closed.
            combined_sel.write_text('TestAlpha\nTestBeta\nTestGamma\n', encoding='utf-8')
            merge_missing = subprocess.run(
                [sys.executable, str(RECORDER), '--merge',
                 str(combined_sec), str(combined_sel), str(p0), str(p1)],
                text=True, capture_output=True, timeout=10)
            self.assertNotEqual(merge_missing.returncode, 0)
            idx_missing = json.loads(Path(str(combined_sec) + '.failures.json').read_text(encoding='utf-8'))
            self.assertEqual(idx_missing['missing_selected_tests']['names'], ['TestGamma'])

            # Duplicate test across sub-slices must fail closed.
            combined_sel.write_text('TestAlpha\n', encoding='utf-8')
            merge_dup = subprocess.run(
                [sys.executable, str(RECORDER), '--merge',
                 str(combined_sec), str(combined_sel), str(p0), str(p0)],
                text=True, capture_output=True, timeout=10)
            self.assertNotEqual(merge_dup.returncode, 0)

            # Failing sub-slice must fail closed and surface failed_top_level_tests.
            p_fail, rc_fail = run_part('sub_fail', ['TestBeta'], [
                {'Action': 'start', 'Package': pkg},
                {'Action': 'run', 'Package': pkg, 'Test': 'TestBeta'},
                {'Action': 'fail', 'Package': pkg, 'Test': 'TestBeta', 'Elapsed': 0.50},
                {'Action': 'fail', 'Package': pkg, 'Elapsed': 0.60},
            ])
            self.assertNotEqual(rc_fail, 0)
            combined_sel.write_text('TestAlpha\nTestBeta\n', encoding='utf-8')
            merge_fail = subprocess.run(
                [sys.executable, str(RECORDER), '--merge',
                 str(combined_sec), str(combined_sel), str(p0), str(p_fail)],
                text=True, capture_output=True, timeout=10)
            self.assertNotEqual(merge_fail.returncode, 0)
            idx_fail = json.loads(Path(str(combined_sec) + '.failures.json').read_text(encoding='utf-8'))
            self.assertEqual(idx_fail['failed_top_level_tests']['names'], ['TestBeta'])
            self.assertEqual(idx_fail['package_terminal_action'], 'fail')


if __name__ == '__main__':
    unittest.main()
