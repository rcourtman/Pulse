"""Exercise the hosted memory watch's stable source selection without network access."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github/workflows/memory-regression.yml"
REPO, TAG, SHA, TAG_SHA = "rcourtman/Pulse", "v6.8.0", "a" * 40, "b" * 40
LATEST = f"repos/{REPO}/releases/latest"
REF = f"repos/{REPO}/git/ref/tags/{TAG}"
OBJECT = f"repos/{REPO}/git/tags/{TAG_SHA}"
RELEASE = {"tag_name": TAG, "draft": False, "prerelease": False, "immutable": True}
LIGHTWEIGHT = {"ref": f"refs/tags/{TAG}", "object": {"type": "commit", "sha": SHA}}
ANNOTATED = {"ref": f"refs/tags/{TAG}", "object": {"type": "tag", "sha": TAG_SHA}}
RELEASES = f"repos/{REPO}/releases?per_page=100"
PEELED = {"tag": TAG, "sha": TAG_SHA, "object": {"type": "commit", "sha": SHA}}
CANONICAL_MAIN = "github.repository == 'rcourtman/Pulse' && github.ref == 'refs/heads/main'"
ESTATE_JOBS = (("compare", "memory"), ("compare-agents", "memory-agents"),
               ("compare-agent-modules", "memory-agent-modules"), ("compare-proxmox", "memory-proxmox"))


class MemoryWatchSources(unittest.TestCase):
    def setUp(self):
        self.workflow = yaml.safe_load(WORKFLOW.read_text())
        self.jobs = self.workflow["jobs"]

    def run_resolver(self, responses, job="resolve-stable"):
        with tempfile.TemporaryDirectory() as tmp:
            scratch = Path(tmp)
            fixture = scratch / "gh"
            fixture.write_text(
                '#!/bin/bash\nset -eu\n'
                '[[ $# == 2 && "$1" == api ]]\n'
                'printf "%s\\n" "$2" >> "$CALLS"\n'
                'if [[ ! -f "$FIXTURES/$2" ]]; then echo "gh: HTTP 403" >&2; exit 1; fi\n'
                'cat "$FIXTURES/$2"\n'
            )
            fixture.chmod(0o700)
            fixtures = scratch / "fixtures"
            for endpoint, response in responses.items():
                path = fixtures / endpoint
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(json.dumps(response))
            github_output, calls = scratch / "github-output", scratch / "calls"
            result = subprocess.run(
                ["bash", "-c", self.jobs[job]["steps"][0]["run"]],
                env={"BASELINE_TAG": TAG, "GITHUB_STEP_SUMMARY": str(scratch / "summary"), "PATH": f"{scratch}:{os.environ['PATH']}", "GITHUB_REPOSITORY": REPO,
                     "GITHUB_OUTPUT": str(github_output), "FIXTURES": str(fixtures), "CALLS": str(calls)},
                capture_output=True, text=True, timeout=10,
            )
            return result, calls.read_text().splitlines(), (
                github_output.read_text() if github_output.exists() else None
            )

    def test_resolves_one_exact_stable_reference_for_both_git_tag_types(self):
        for tag_ref, object_reads in ((LIGHTWEIGHT, []), (ANNOTATED, [OBJECT])):
            with self.subTest(type=tag_ref["object"]["type"]):
                result, calls, output = self.run_resolver({LATEST: RELEASE, REF: tag_ref, OBJECT: PEELED})
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(calls, [LATEST, REF, *object_reads])
                self.assertEqual(output, f"tag={TAG}\nsha={SHA}\n")

    def test_invalid_stable_identity_and_refusal_never_yield_a_baseline(self):
        for responses, expected_calls in (
            ({}, [LATEST]),
            ({LATEST: RELEASE}, [LATEST, REF]),
            ({LATEST: RELEASE, REF: ANNOTATED}, [LATEST, REF, OBJECT]),
            ({LATEST: RELEASE | {"draft": True}}, [LATEST]),
            ({LATEST: RELEASE | {"prerelease": True}}, [LATEST]),
            ({LATEST: RELEASE | {"tag_name": "dev"}}, [LATEST]),
            ({LATEST: RELEASE, REF: LIGHTWEIGHT | {"ref": "refs/heads/main"}}, [LATEST, REF]),
            ({LATEST: RELEASE, REF: ANNOTATED | {"object": {"type": "tag", "sha": "bad"}}}, [LATEST, REF]),
            ({LATEST: RELEASE, REF: ANNOTATED, OBJECT: PEELED | {"tag": "v6.7.0"}}, [LATEST, REF, OBJECT]),
            ({LATEST: RELEASE, REF: ANNOTATED, OBJECT: PEELED | {"sha": SHA}}, [LATEST, REF, OBJECT]),
            ({LATEST: RELEASE, REF: ANNOTATED, OBJECT: PEELED | {"object": {"type": "tree", "sha": SHA}}},
             [LATEST, REF, OBJECT]),
        ):
            with self.subTest(responses=responses):
                result, calls, output = self.run_resolver(responses)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(calls, expected_calls)
                self.assertIsNone(output)

    def test_mutable_or_unverified_stable_never_reaches_tag_lookup(self):
        unverified = {key: value for key, value in RELEASE.items() if key != "immutable"}
        for release in (RELEASE | {"immutable": False}, unverified):
            with self.subTest(release=release):
                result, calls, output = self.run_resolver({LATEST: release, REF: LIGHTWEIGHT})
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(calls, [LATEST])
                self.assertIsNone(output)
                self.assertIn("published immutable stable release", result.stderr)

    def test_builds_and_scheduled_reporter_cannot_select_a_different_ref(self):
        resolver_if = " ".join(self.jobs["resolve-stable"].get("if", "").split())
        self.assertEqual(resolver_if, CANONICAL_MAIN +
                         " && (github.event_name == 'schedule' || github.event_name == 'workflow_dispatch')")
        self.assertEqual(self.workflow["permissions"], {"contents": "read"})
        reporter = self.jobs["report-scheduled-result"]
        self.assertEqual(" ".join(reporter["if"].split()),
                         "${{ always() && " + CANONICAL_MAIN + " && github.event_name == 'schedule' }}")
        self.assertEqual(reporter["permissions"], {"contents": "read", "issues": "write"})

    def test_all_estate_uploads_keep_raw_worker_wait_evidence(self):
        for job_name, resource in ESTATE_JOBS:
            with self.subTest(job=job_name):
                upload, = [step for step in self.jobs[job_name]["steps"]
                           if step.get("uses", "").startswith("actions/upload-artifact@")]
                self.assertEqual(upload["if"], "${{ !cancelled() }}")
                paths = upload["with"]["path"].splitlines()
                self.assertIn(f"${{{{ runner.temp }}}}/{resource}/worker-waits.json", paths)
                for side in ("baseline", "candidate"):
                    self.assertIn(f"${{{{ runner.temp }}}}/{resource}/run-{side}-wait.json", paths)

    def test_all_estates_retain_binary_compilers_even_without_a_measurement_summary(self):
        for job_name, resource in ESTATE_JOBS:
            with self.subTest(job=job_name), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                (root / "candidate").symlink_to(ROOT, target_is_directory=True)
                fixture = root / "go"
                fixture.write_text(
                    '#!/bin/bash\nset -eu\n'
                    '[[ "$GOTOOLCHAIN" == local && "$1" == version && $# == 2 && -f "$2" ]]\n'
                    'case "$2" in\n'
                    '  */pulse-baseline) printf "%s: go1.26.11\\n" "$2";;\n'
                    '  */pulse-candidate) printf "%s: go1.26.12\\n" "$2";;\n'
                    '  *) exit 80;;\n'
                    'esac\n'
                )
                fixture.chmod(0o700)
                publish, = [step for step in self.jobs[job_name]["steps"]
                            if step["name"] == "Publish the comparison"]
                self.assertEqual(publish["if"], "${{ !cancelled() }}")
                upload, = [step for step in self.jobs[job_name]["steps"]
                           if step.get("uses", "").startswith("actions/upload-artifact@")]
                self.assertIn(f"${{{{ runner.temp }}}}/{resource}/build-toolchains.md",
                              upload["with"]["path"].splitlines())

                work = root / resource
                work.mkdir()
                (work / "pulse-baseline").touch()
                summary = root / "job-summary"
                env = {**os.environ, "PATH": f"{root}:{os.environ['PATH']}", "GOTOOLCHAIN": "auto",
                       "RUNNER_TEMP": tmp, "GITHUB_STEP_SUMMARY": str(summary)}
                for observed in ("unavailable", "go1.26.12"):
                    if observed != "unavailable":
                        (work / "pulse-candidate").touch()
                    summary.write_text("")
                    result = subprocess.run(["bash", "-e", "-c", publish["run"]], cwd=root,
                                            env=env, text=True, capture_output=True, timeout=5)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    artifact = (work / "build-toolchains.md").read_text()
                    self.assertIn("- baseline: go1.26.11\n", artifact)
                    self.assertIn(f"- candidate: {observed}\n", artifact)
                    self.assertIn("did not finish", summary.read_text())
                    self.assertTrue(summary.read_text().endswith(artifact))

    def test_report_does_not_treat_non_binary_or_unexpected_output_as_version(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "pulse-baseline").touch()
            (root / "pulse-candidate").touch()
            fixture = root / "go"
            fixture.write_text(
                '#!/bin/bash\n'
                'case "$2" in\n'
                '  */pulse-baseline) printf "%s: not a Go executable\\n" "$2";;\n'
                '  */pulse-candidate) printf "%s: go1.26.12\\nnot-a-version\\n" "$2";;\n'
                'esac\n'
            )
            fixture.chmod(0o700)
            result = subprocess.run(
                ["bash", str(ROOT / "scripts/memory/report_build_toolchains.sh"), tmp],
                env={**os.environ, "PATH": f"{root}:{os.environ['PATH']}"},
                text=True, capture_output=True, timeout=5,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("- baseline: unavailable\n- candidate: unavailable\n", result.stdout)
            self.assertNotIn("go1.26.12", result.stdout)

    def test_parent_retains_waits_when_worker_and_summary_end_before_reporting(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            baseline, candidate, output, tools = (root / name for name in ("baseline", "candidate", "out", "bin"))
            for directory in (baseline, candidate, tools):
                directory.mkdir()
            for name, body in {
                "git": f'''case "$*" in
                    *" rev-parse --verify HEAD") case "$2" in
                        */baseline) echo {SHA} ;; */candidate) echo {TAG_SHA} ;; *) exit 80 ;; esac ;;
                    *" diff --quiet HEAD --") ;;
                    *) exit 80 ;;
                esac''',
                "go": '''[[ "$1" == build && "$2" == -o ]] || exit 81
                    printf '#!/bin/bash\nexec sleep 60\n' > "$3"
                    chmod +x "$3"''',
                "mkdir": '''[[ "$*" != */data-candidate ]] || exit 17
                    exec /usr/bin/mkdir "$@"''',
                "curl": "exit 1",
                "python3": '''[[ "$1" == */summarize_release_memory.py ]] || exit 82
                    [[ "$4" == 1 && "$5" == 0 && "$6" == 17 ]] || exit 83
                    [[ -s "$2/worker-waits.json" ]] || exit 84
                    exit 23''',
            }.items():
                shim = tools / name
                shim.write_text("#!/bin/bash\n" + body + "\n")
                shim.chmod(0o700)
            result = subprocess.run(
                ["bash", str(ROOT / "scripts/memory/compare_release_memory.sh"),
                 str(baseline), str(candidate), str(output), TAG, SHA, TAG_SHA],
                env={**os.environ, "PATH": f"{tools}:{os.environ['PATH']}",
                     "PULSE_FOOTPRINT_ESTATE": "mock", "PULSE_MEMORY_DURATION": "2", "PULSE_MEMORY_INTERVAL": "1"},
                capture_output=True, text=True, timeout=15,
            )
            self.assertEqual(result.returncode, 23, result.stdout + result.stderr)
            self.assertFalse((output / "result.json").exists())
            self.assertEqual((output / "run-candidate-wait.json").read_bytes(), b"")
            self.assertEqual(json.loads((output / "worker-waits.json").read_text()), {
                "baseline_worker_wait_status": 0,
                "candidate_worker_wait_status": 17,
                "sources": {"baseline": {"tag": TAG, "sha": SHA}, "candidate": {"sha": TAG_SHA}},
            })

    def test_all_estates_use_the_same_pair_and_require_its_identity(self):
        stable_sha = "${{ needs.resolve-stable.outputs.sha }}"
        stable_tag = "${{ needs.resolve-stable.outputs.tag }}"
        for job_name, resource in ESTATE_JOBS:
            with self.subTest(job=job_name), tempfile.TemporaryDirectory() as tmp:
                job = self.jobs[job_name]
                self.assertEqual(job["needs"], "resolve-stable")
                self.assertNotIn("if", job)  # A non-successful resolver skips every comparison.
                self.assertNotIn("permissions", job)
                checkouts = [step["with"] for step in job["steps"] if step.get("uses", "").startswith("actions/checkout@")]
                self.assertEqual([(step["path"], step["ref"]) for step in checkouts],
                                 [("candidate", "${{ github.sha }}")])
                self.assertTrue(all(step.get("persist-credentials") is False for step in checkouts))
                setup_go_index, setup_go = next(
                    (idx, step) for idx, step in enumerate(job["steps"])
                    if step.get("uses", "").startswith("actions/setup-go@")
                )
                self.assertIs(setup_go["with"].get("cache"), False)
                baseline_index, baseline_step = next(
                    (idx, step) for idx, step in enumerate(job["steps"])
                    if step.get("name") == "Checkout verified stable baseline"
                )
                self.assertLess(setup_go_index, baseline_index)
                self.assertEqual(baseline_step["env"]["BASELINE_TAG"], stable_tag)
                self.assertEqual(baseline_step["env"]["BASELINE_SHA"], stable_sha)
                step, = [step for step in job["steps"] if step["name"].startswith("Measure both builds")]
                self.assertEqual(step["env"]["BASELINE_TAG"], stable_tag)
                self.assertEqual(step["env"]["BASELINE_SHA"], stable_sha)

                root = Path(tmp)
                launcher = root / "candidate/scripts/memory/compare_release_memory.sh"
                launcher.parent.mkdir(parents=True)
                launcher.write_text('printf "%s\\n" "$@"\n')
                env = {"PATH": os.environ["PATH"], "RUNNER_TEMP": tmp, "BASELINE_TAG": TAG,
                       "BASELINE_SHA": SHA, "GITHUB_SHA": TAG_SHA}
                result = subprocess.run(["bash", "-c", step["run"]], cwd=root, env=env, text=True,
                                        capture_output=True, timeout=5)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.stdout.splitlines(),
                                 ["baseline", "candidate", str(root / resource), TAG, SHA, TAG_SHA])
                for key in ("BASELINE_TAG", "BASELINE_SHA", "GITHUB_SHA"):
                    result = subprocess.run(["bash", "-c", step["run"]], cwd=root, env=env | {key: ""},
                                            capture_output=True, timeout=5)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertEqual(result.stdout, b"")

    def test_verified_baseline_checkout_checks_identity_and_canonical_tag(self):
        baseline_step, = [
            step for step in self.jobs["compare"]["steps"]
            if step.get("name") == "Checkout verified stable baseline"
        ]
        for job_name in ("compare-agents", "compare-agent-modules", "compare-proxmox"):
            other, = [
                step for step in self.jobs[job_name]["steps"]
                if step.get("name") == "Checkout verified stable baseline"
            ]
            self.assertEqual(other["run"], baseline_step["run"])

        def run_baseline_checkout(tag, expected_sha, *, resolved_sha=SHA, precreate_baseline=False):
            with tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                bin_dir = root / "bin"
                bin_dir.mkdir()
                calls = root / "git-calls"
                git_stub = bin_dir / "git"
                git_stub.write_text(
                    '#!/bin/bash\nset -eu\n'
                    'printf "%s\\n" "$*" >> "$CALLS"\n'
                    'if [[ "$*" == *" init baseline" ]]; then mkdir -p baseline; exit 0; fi\n'
                    'if [[ "$*" == *" rev-parse --verify "* ]]; then printf "%s\\n" "$RESOLVED_SHA"; exit 0; fi\n'
                    'exit 0\n'
                )
                git_stub.chmod(0o700)
                workdir = root / "work"
                workdir.mkdir()
                if precreate_baseline:
                    (workdir / "baseline").mkdir()
                result = subprocess.run(
                    ["bash", "-c", baseline_step["run"]],
                    cwd=workdir,
                    env={
                        "PATH": f"{bin_dir}:{os.environ['PATH']}",
                        "CALLS": str(calls),
                        "RESOLVED_SHA": resolved_sha,
                        "BASELINE_TAG": tag,
                        "BASELINE_SHA": expected_sha,
                    },
                    capture_output=True, text=True, timeout=10,
                )
                recorded = calls.read_text().splitlines() if calls.exists() else []
                return result, recorded

        result, calls = run_baseline_checkout(TAG, SHA, resolved_sha=SHA)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls, [
            "-c init.defaultBranch=main init baseline",
            f"-C baseline fetch --no-tags --no-recurse-submodules --depth=1 https://github.com/rcourtman/Pulse.git refs/tags/{TAG}:refs/remotes/baseline/{TAG}",
            f"-C baseline rev-parse --verify refs/remotes/baseline/{TAG}^{{commit}}",
            f"-C baseline checkout --detach {SHA}",
        ])

        result, calls = run_baseline_checkout(TAG, SHA, resolved_sha=TAG_SHA)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("resolved to", result.stderr)
        self.assertFalse(any("checkout" in call for call in calls))

        for case, tag, expected_sha, precreate in (
            ("invalid_tag_branch", "refs/heads/main", SHA, False),
            ("invalid_tag_prerelease", "v6.9.0-rc.1", SHA, False),
            ("invalid_sha", TAG, "not-a-sha", False),
            ("existing_baseline", TAG, SHA, True),
        ):
            with self.subTest(rejected=case):
                result, calls = run_baseline_checkout(tag, expected_sha, precreate_baseline=precreate)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(calls, [])

    def test_only_the_module_job_builds_stable_source_with_mains_modules(self):
        for job_name, _ in ESTATE_JOBS:
            with self.subTest(job=job_name):
                step, = [step for step in self.jobs[job_name]["steps"] if step["name"].startswith("Measure both builds")]
                build = step["env"].get("PULSE_MEMORY_CANDIDATE_BUILD")
                if job_name != "compare-agent-modules":
                    self.assertIsNone(build)
                    continue
                self.assertEqual(build, "modules")
                agents, = [step for step in self.jobs["compare-agents"]["steps"]
                           if step["name"].startswith("Measure both builds")]
                # Same estate, duration and non-gating report as compare-agents.
                self.assertEqual({key: value for key, value in step["env"].items()
                                  if key != "PULSE_MEMORY_CANDIDATE_BUILD"}, agents["env"])
                upload, = [step for step in self.jobs[job_name]["steps"]
                           if step.get("uses", "").startswith("actions/upload-artifact@")]
                self.assertIn("${{ runner.temp }}/memory-agent-modules/candidate-build",
                              upload["with"]["path"].splitlines())
        self.assertNotIn("compare-agent-modules", self.jobs["report-scheduled-result"]["needs"])

    def test_newest_published_candidate_above_stable_is_measured(self):
        def release(tag, day, **changes):
            return {"tag_name": tag, "draft": False, "prerelease": True, "immutable": True,
                    "published_at": f"2026-12-{day:02}T00:00:00Z"} | changes

        def tag_ref(tag):
            return {f"repos/{REPO}/git/ref/tags/{tag}":
                    {"ref": f"refs/tags/{tag}", "object": {"type": "commit", "sha": SHA}}}

        ignored = [
            release("v6.8.0-rc.4", 20),  # Already promoted to the current stable.
            release("v6.7.9-rc.1", 21),
            release("v6.9.0-beta.3", 22),
            release("v6.9.0-rc.8", 23, draft=True),
            release("v6.9.0-rc.8", 24, immutable=False),
            release("v6.9.0", 25, prerelease=False),
        ]
        for candidates, expected in (
            ([], None),
            ([release("v6.9.0-rc.1", 1)], "v6.9.0-rc.1"),
            ([release("v6.9.0-rc.10", 3), release("v6.9.0-rc.9", 2)], "v6.9.0-rc.10"),
            ([release("v6.10.0-rc.1", 4)], "v6.10.0-rc.1"),
            ([release("v6.9.0-rc.2", 5), release("v6.8.1-rc.1", 6)], "v6.8.1-rc.1"),
        ):
            with self.subTest(expected=expected):
                responses = {RELEASES: ignored + candidates} | (tag_ref(expected) if expected else {})
                result, _, output = self.run_resolver(responses, "resolve-release-candidate")
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(output, f"tag={expected}\nsha={SHA}\n" if expected else None)

        rc = "v6.9.0-rc.1"
        for responses in ({}, {RELEASES: [release(rc, 1)]},
                          {RELEASES: [release(rc, 1)],
                           f"repos/{REPO}/git/ref/tags/{rc}": {"ref": "refs/heads/main", "object": LIGHTWEIGHT["object"]}}):
            with self.subTest(refused=responses):
                result, _, output = self.run_resolver(responses, "resolve-release-candidate")
                self.assertNotEqual(result.returncode, 0)
                self.assertIsNone(output)

    def test_every_nightly_estate_keeps_the_disk_write_budget(self):
        for name in ("compare", "compare-agents", "compare-agent-modules", "compare-proxmox"):
            with self.subTest(job=name):
                measure, = [step for step in self.jobs[name]["steps"] if "compare_release_memory.sh" in step.get("run", "")]
                self.assertFalse([key for key in measure["env"] if key.startswith("PULSE_WRITE_")])

    def test_candidate_comparison_reports_on_every_estate_and_holds_nothing(self):
        job = self.jobs["compare-release-candidate"]
        self.assertEqual(job["needs"], ["resolve-stable", "resolve-release-candidate"])
        self.assertEqual(job["if"], "needs.resolve-release-candidate.outputs.tag != ''")
        self.assertEqual(job["strategy"], {"fail-fast": False, "matrix": {"estate": ["mock", "agents", "proxmox"]}})
        for name, other in self.jobs.items():
            if name != "compare-release-candidate":
                self.assertFalse({"resolve-release-candidate", "compare-release-candidate"} & set(
                    [other["needs"]] if isinstance(other.get("needs"), str) else other.get("needs", [])))
        # PyYAML reads the bare `on` key as True.
        self.assertEqual(set(self.workflow[True]), {"schedule", "workflow_dispatch"})

        steps = {step["name"]: step for step in job["steps"]}
        self.assertEqual(steps["Checkout measurement harness"]["with"]["ref"], "${{ github.sha }}")
        measure = steps["Measure both releases"]
        self.assertEqual(measure["env"]["PULSE_MEMORY_GATE"], "0")
        self.assertEqual(measure["env"]["PULSE_WRITE_GATE"], "0")
        self.assertEqual(measure["env"]["PULSE_FOOTPRINT_ESTATE"], "${{ matrix.estate }}")
        with tempfile.TemporaryDirectory() as tmp:
            launcher = Path(tmp) / "harness/scripts/memory/compare_release_memory.sh"
            launcher.parent.mkdir(parents=True)
            launcher.write_text('printf "%s\n" "$@"\n')
            env = {"PATH": os.environ["PATH"], "RUNNER_TEMP": tmp, "BASELINE_TAG": TAG,
                   "BASELINE_SHA": SHA, "CANDIDATE_SHA": TAG_SHA}
            result = subprocess.run(["bash", "-c", measure["run"]], cwd=tmp, env=env,
                                    capture_output=True, text=True, timeout=5)
            self.assertEqual(result.stdout.splitlines(),
                             ["baseline", "candidate", f"{tmp}/memory-rc", TAG, SHA, TAG_SHA])

    def test_candidate_sources_must_match_their_resolved_commits(self):
        checkout, = [step for step in self.jobs["compare-release-candidate"]["steps"]
                     if step["name"] == "Checkout verified release sources"]
        rc, rc_sha = "v6.9.0-rc.1", "c" * 40
        for resolved, accepted in ((rc_sha, True), (TAG_SHA, False)):
            with self.subTest(resolved=resolved), tempfile.TemporaryDirectory() as tmp:
                git, calls = Path(tmp) / "git", Path(tmp) / "calls"
                git.write_text(
                    '#!/bin/bash\nprintf "%s\\n" "$*" >> "$CALLS"\n'
                    f'case "$*" in *rev-parse*{rc}*) echo {resolved} ;; *rev-parse*) echo {SHA} ;; esac\n')
                git.chmod(0o700)
                result = subprocess.run(
                    ["bash", "-c", checkout["run"]], cwd=tmp, capture_output=True, text=True, timeout=5,
                    env={"PATH": f"{tmp}:{os.environ['PATH']}", "CALLS": str(calls), "BASELINE_TAG": TAG,
                         "BASELINE_SHA": SHA, "CANDIDATE_TAG": rc, "CANDIDATE_SHA": rc_sha})
                self.assertEqual(result.returncode == 0, accepted, result.stderr)
                checked_out = [line for line in calls.read_text().splitlines() if " checkout " in line]
                self.assertEqual(checked_out, [f"-C baseline checkout --detach {SHA}"] + (
                    [f"-C candidate checkout --detach {rc_sha}"] if accepted else []))

    def test_resolution_failure_remains_a_scheduled_watch_failure(self):
        reporter = self.jobs["report-scheduled-result"]
        self.assertEqual(reporter["needs"], ["resolve-stable", "compare"])
        self.assertEqual(reporter["steps"][-1]["env"]["RESULT"],
                         "${{ needs.resolve-stable.result == 'success' && needs.compare.result || needs.resolve-stable.result }}")


if __name__ == "__main__":
    unittest.main()
