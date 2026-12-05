#!/usr/bin/env python3
"""Regression tests for publish-safe release body rendering."""

from __future__ import annotations

import re
import json
import os
import subprocess
import textwrap
import tempfile
import unittest
from pathlib import Path

import render_release_body

_REPO_ROOT = Path(__file__).resolve().parents[2]
_RC_DRAFT_PACKET_NAME_RE = re.compile(r"^RELEASE_NOTES_v6_RC(\d+)_DRAFT\.md$")


def _discover_rc_draft_packet_paths() -> tuple[str, ...]:
    """Return release_notes + changelog + support_pack relpaths for every in-repo RC draft packet."""
    paths: list[tuple[int, str]] = []
    for path in sorted((_REPO_ROOT / "docs" / "releases").glob("RELEASE_NOTES_v6_RC*_DRAFT.md")):
        match = _RC_DRAFT_PACKET_NAME_RE.match(path.name)
        if not match:
            continue
        n = int(match.group(1))
        paths.append((n, f"docs/releases/RELEASE_NOTES_v6_RC{n}_DRAFT.md"))
        paths.append((n, f"docs/releases/V6_CHANGELOG_RC{n}_DRAFT.md"))
        paths.append((n, f"docs/releases/V6_RC{n}_OPERATOR_SUPPORT_PACK_DRAFT.md"))
    return tuple(rel for _, rel in sorted(paths))


class RenderReleaseBodyTest(unittest.TestCase):
    def test_660_notes_scope_truenas_fixes_without_claiming_core_host_recovery(self) -> None:
        for version in ("6.6.0", "6.6.0-rc.6"):
            with self.subTest(version=version):
                notes = (_REPO_ROOT / f"docs/releases/RELEASE_NOTES_v{version}.md").read_text()
                render_release_body.validate_release_notes_shape(notes, version)
                changes = notes.split("## TrueNAS, vSphere and Docker\n", 1)[1].split("\n## ", 1)[0]
                self.assertIn("**TrueNAS disk history and SCALE CPU improve.**", changes)
                self.assertNotIn("**TrueNAS readings recover.**", notes)
                for retained in (
                    "Native disk-temperature history works again",
                    "limited fallback for empty reporting results",
                    "Fractional SCALE app CPU readings keep reporting connected",
                    "native aggregate CPU readings include idle zero",
                ):
                    self.assertIn(retained, changes)
                known_issues = notes.split("## Known issues\n", 1)[1].split("\n## ", 1)[0]
                self.assertIn("**TrueNAS CORE host readings remain unresolved.**", known_issues)
                self.assertIn("CPU and memory reporting can still fail", known_issues)
                self.assertIn("do not repair that CORE host-reporting request", known_issues)

    def test_beta_two_notes_describe_included_outcomes_not_the_fallback(self) -> None:
        notes = (_REPO_ROOT / "docs/releases/RELEASE_NOTES_v6.6.0-beta.2.md").read_text()
        render_release_body.validate_release_notes_shape(notes, "6.6.0-beta.2")
        improvements = notes.split("## What's improved\n", 1)[1].split("\n## ", 1)[0]
        bullets = [line for line in improvements.splitlines() if line.startswith("- ")]
        self.assertGreaterEqual(len(bullets), 33)
        self.assertNotIn("**Fixes and improvements since v6.5.0.**", improvements)
        for outcome in (
            "**Debian identity**", "**Off stays off**", "**Redirect privacy**",
            "**Removal recovery**", "**Unattended updates**", "**Token scope**",
        ):
            with self.subTest(outcome=outcome):
                self.assertIn(outcome, improvements)
        self.assertIn("not a confirmed fix for every reported guest freeze", notes)
        self.assertIn("not a confirmed fix for a higher resident-memory baseline", notes)

    def test_beta_two_notes_and_changelog_use_the_same_stable_based_range(self) -> None:
        notes = (_REPO_ROOT / "docs/releases/RELEASE_NOTES_v6.6.0-beta.2.md").read_text()
        changelog = (_REPO_ROOT / "docs/releases/V6_CHANGELOG_v6.6.0-beta.2.md").read_text()
        # The immutable tagged changelog still has a contradictory beta.1
        # introduction. Use the renderer's stable-based comparison instead of
        # suggesting that a later source edit changed that published document.
        self.assertNotIn("/blob/v6.6.0-beta.2/docs/releases/V6_CHANGELOG", notes)
        self.assertIn("not just the previous beta", notes)
        self.assertIn("source comparison below", notes)
        self.assertIn("since stable `v6.5.0`, not just", changelog)
        self.assertIn("## Changes since v6.5.0\n", changelog)
        self.assertNotIn("This changelog describes the changes since `v6.6.0-beta.1`.", changelog)
        self.assertIn("This beta follows `v6.6.0-beta.1`", notes)

    def test_beta_two_corrected_notes_keep_safe_install_and_rollback_rendering(self) -> None:
        notes = (_REPO_ROOT / "docs/releases/RELEASE_NOTES_v6.6.0-beta.2.md").read_text()
        args = type("Args", (), {
            "version": "6.6.0-beta.2", "rollback_target": "v6.5.0",
            "rollback_command": "sudo /bin/update --version v6.5.0",
            "candidate_tag": "v6.6.0-beta.2",
        })()
        body = "\n\n".join((
            render_release_body.sanitize_release_notes(notes, args.version).rstrip("\n"),
            render_release_body.build_installation_section(args.version),
            render_release_body.build_rollback_section(args),
            render_release_body.build_source_comparison(args),
        )) + "\n"
        self.assertEqual(render_release_body.validate_release_body_shape(body, args.version), body)
        self.assertIn("not Authenticode-signed", body)
        self.assertIn("Unknown Publisher warning", body)
        self.assertIn(
            "Pulse Mobile is being retired on 31 March 2027. It keeps working until then. "
            "For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover "
            "destination, and open Pulse in your phone's browser. Relay is no longer sold, "
            "and existing Relay subscribers now have Pro features at their current price.",
            body,
        )
        self.assertIn("does not require a companion mobile release", body)
        self.assertIn(
            "https://github.com/rcourtman/Pulse/compare/v6.5.0...v6.6.0-beta.2", body,
        )
        self.assertIn("GitHub shows at most 250 commits", body)
        self.assertIn("rollback target is stable `v6.5.0`", body)
        self.assertIn("PULSE_VERSION=v6.6.0-beta.2", body)
        self.assertIn("PULSE_VERSION=v6.5.0", body)
        self.assertIn("docker pull rcourtman/pulse:6.6.0-beta.2", body)
        self.assertIn("The community-scripts updater can ignore `--version`", body)

    def grouped_notes(self, version: str = "6.4.6-rc.1") -> str:
        return f"""# Pulse v{version} Release Notes

PBS History stays with the current host and update progress is clearer.

## Highlights

- Replaced PBS hosts no longer return in History.
- Update progress follows the work until it finishes.

## Proxmox, PBS and backups

- History no longer brings back a replaced PBS host (#2343).

## Updates and agents

- Update progress no longer stays on Downloading 10% after the update completes.

## Known issues

- Some combined API and agent PBS layouts still lack History. Use the API view.

## Before you upgrade

Back up your data directory and keep the backup until you have checked the update.
"""

    def test_next_patch_accepts_grouped_plain_language_notes(self) -> None:
        for version in ("6.4.6-rc.1", "6.4.6", "6.5.0-rc.1", "6.5.0"):
            with self.subTest(version=version):
                notes = self.grouped_notes(version)
                render_release_body.validate_release_notes_shape(notes, version)
                args = type("Args", (), {"version": version,
                    "rollback_target": "v6.4.5",
                    "rollback_command": "sudo /bin/update --version v6.4.5"})()
                body = "\n\n".join((notes.strip(),
                    render_release_body.build_installation_section(version),
                    render_release_body.build_rollback_section(args))) + "\n"
                render_release_body.validate_release_body_shape(body, version, expected_body=body)
                self.assertIn("## Proxmox, PBS and backups", body)
                self.assertEqual(body.count("## Roll back\n"), 1)
                self.assertIn("only when `/bin/update` was installed by the Pulse server installer", body)

    def test_grouped_notes_keep_structure_and_customer_safety(self) -> None:
        valid = self.grouped_notes()
        cases = {
            "wrong version": valid.replace("v6.4.6-rc.1", "v6.4.5"),
            "empty group": valid.replace("- History no longer brings back a replaced PBS host (#2343).", ""),
            "internal section": valid.replace("## Updates and agents", "## Release Qualification"),
            "internal prose": valid.replace("after the update completes.", "after exact-SHA release gates passed."),
            "long change": valid.replace("History no longer brings back a replaced PBS host (#2343).", "x" * 261),
            "duplicate section": valid + "\n## Updates and agents\n\n- Another change.\n",
            "duplicate change": valid.replace("Update progress no longer stays on Downloading 10% after the update completes.",
                "History no longer brings back a replaced PBS host (#2343)."),
            "flattened": valid.replace("\n\n## Updates and agents\n\n", " ## Updates and agents "),
            "highlights only": "# Pulse v6.4.6-rc.1 Release Notes\n\nHistory is clearer.\n\n## Highlights\n\n- History stays with its host.\n",
        }
        for name, notes in cases.items():
            with self.subTest(name=name):
                with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                    render_release_body.validate_release_notes_shape(notes, "6.4.6-rc.1")

    def test_metadata_and_renderer_change_group_names_stay_aligned(self) -> None:
        go_source = (_REPO_ROOT / "scripts/installtests/release_notes_contract_test.go").read_text()
        group_map = go_source.split("var releaseNoteChangeHeadings = map[string]bool{", 1)[1].split("}", 1)[0]
        groups = set(re.findall(r'"([^"]+)":\s*true', group_map))
        self.assertEqual(groups, render_release_body._CUSTOMER_CHANGE_GROUPS | {"what's improved", "what’s improved"})

    def test_generator_prompts_and_renderer_agree_on_grouped_notes(self) -> None:
        # Invoke the actual shell authoring path with a deterministic, local
        # model double. No model service, credentials or network are used.
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            scripts = root / "scripts/release_control"
            scripts.mkdir(parents=True)
            (scripts / "render_release_body.py").write_text(
                (_REPO_ROOT / "scripts/release_control/render_release_body.py").read_text())
            def git(*args: str) -> None:
                subprocess.run(["git", "-c", "user.name=Release Note Test",
                    "-c", "user.email=notes@example.invalid", *args], cwd=root,
                    check=True, capture_output=True)
            git("init", "-b", "main")
            git("commit", "--allow-empty", "--no-gpg-sign", "-m", "previous stable")
            git("tag", "v6.4.5")
            git("commit", "--allow-empty", "--no-gpg-sign", "-m", "candidate changes")
            bin_dir = root / "bin"
            bin_dir.mkdir()
            model = bin_dir / "codex"
            model.write_text("""#!/usr/bin/env python3
import json, os, pathlib, sys
args = sys.argv[1:]
assert 'OPENAI_API_KEY' not in os.environ
with open(os.environ['NOTE_TEST_PROMPTS'], 'a') as trace:
    trace.write(json.dumps(args[-1]) + '\\n')
pathlib.Path(args[args.index('-o') + 1]).write_text(pathlib.Path(os.environ['NOTE_TEST_NOTES']).read_text())
""")
            model.chmod(0o755)
            notes = root / "notes.md"
            notes.write_text(self.grouped_notes())
            prompts = root / "prompts.jsonl"
            env = {**os.environ, "PATH": str(bin_dir) + os.pathsep + os.environ["PATH"],
                "NOTE_TEST_NOTES": str(notes), "NOTE_TEST_PROMPTS": str(prompts),
                "OPENAI_API_KEY": "synthetic-value-must-be-scrubbed"}
            for key in ("SAVE_TO_FILE", "RELEASE_NOTES_TRACE_DIR", "RELEASE_NOTE_VISUAL_PLAN_FILE"):
                env.pop(key, None)
            result = subprocess.run(["bash", str(_REPO_ROOT / "scripts/generate-release-notes.sh"),
                "6.4.6-rc.1", "v6.4.5"], cwd=root, env=env,
                capture_output=True, text=True, timeout=30)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout, notes.read_text())
            recorded = [json.loads(line) for line in prompts.read_text().splitlines()]
            self.assertEqual(len(recorded), 4)  # research, draft, review, omission
            for prompt in recorded[1:]:
                self.assertIn("## Highlights", prompt)
                self.assertIn("## Proxmox, PBS and backups", prompt)
                self.assertIn("No internal verification status", prompt)

    def test_v642_security_packet_keeps_both_admin_boundaries_visible(self) -> None:
        notes = (
            _REPO_ROOT / "docs" / "releases" / "RELEASE_NOTES_v6.4.2.md"
        ).read_text(encoding="utf-8")

        for expected in (
            "Infrastructure actions honor role boundaries",
            "SSO access no longer implies administrator access",
            "Partial Proxmox cluster coverage is visible",
            "Agent Doctor reports privilege-helper degradation",
            "Privileged workflows stay bound to canonical code",
            "map at least one trusted IdP group to the built-in `admin` role before upgrading",
            "The rollback target is stable `v6.4.1`",
        ):
            self.assertIn(expected, notes)
        self.assertNotIn("## Fixes", notes)
        render_release_body.validate_release_notes_shape(notes, "6.4.2")

    def test_v640_stable_packet_keeps_release_boundaries_visible(self) -> None:
        notes = (
            _REPO_ROOT / "docs" / "releases" / "RELEASE_NOTES_v6.4.0.md"
        ).read_text(encoding="utf-8")

        for expected in (
            "Alerts that survive restarts",
            "More control over notifications",
            "Earlier resource warnings",
            "More accurate Proxmox and PBS coverage",
            "Pulse Mobile iOS build 12 and Android versionCode 9 remain compatible",
            "not Authenticode-signed",
            "Unknown Publisher warning",
            "The rollback target is stable `v6.3.2`",
        ):
            self.assertIn(expected, notes)
        self.assertNotIn("## Fixes", notes)
        render_release_body.validate_release_notes_shape(notes, "6.4.0")

    def test_rc13_packet_keeps_typed_truenas_smart_evidence_visible(self) -> None:
        notes = (
            _REPO_ROOT / "docs" / "releases" / "RELEASE_NOTES_v6.4.0-rc.13.md"
        ).read_text(encoding="utf-8")

        self.assertIn(
            "expose supported uncorrectable-error and spare-reserve values",
            notes,
        )
        render_release_body.validate_release_notes_shape(notes, "6.4.0-rc.13")

    def test_highlights_are_a_small_plain_language_overview(self) -> None:
        notes = """# Pulse v6.2.0 Release Notes

## Highlights

- Alerts now explain what went wrong and what to do next.
- Tables are easier to use on phones and small screens.
- Updates recover cleanly when an earlier installation was interrupted.

## Fixed

- Corrected a release issue.
"""

        render_release_body.validate_release_notes_shape(notes, "6.2.0")

    def test_generated_level_three_highlights_and_wrapped_bullets_are_supported(self) -> None:
        notes = """# Pulse v6.2.0 Release Notes

## v6.2.0

### Highlights

- Alerts now explain what went wrong and what to do
  next.
- Tables are easier to use on small screens.

### Bug Fixes

- Corrected a release issue.
"""

        render_release_body.validate_release_notes_shape(notes, "6.2.0")

    def test_highlights_reject_more_than_three_items(self) -> None:
        notes = """# Pulse v6.2.0 Release Notes

## Highlights

- One.
- Two.
- Three.
- Four.

## Fixed

- Corrected a release issue.
"""

        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "at most 3 bullets",
        ):
            render_release_body.validate_release_notes_shape(notes, "6.2.0")

    def test_highlights_reject_long_or_formatted_items(self) -> None:
        long_item = "A" * 141
        long_notes = f"""# Pulse v6.2.0 Release Notes

## Highlights

- {long_item}

## Fixed

- Corrected a release issue.
"""
        formatted_notes = """# Pulse v6.2.0 Release Notes

## Highlights

- Read the [upgrade guide](https://example.com) for details.

## Fixed

- Corrected a release issue.
"""

        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "140 characters or fewer",
        ):
            render_release_body.validate_release_notes_shape(long_notes, "6.2.0")
        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "must use plain text",
        ):
            render_release_body.validate_release_notes_shape(formatted_notes, "6.2.0")

    def test_highlights_reject_bare_and_parenthesized_issue_references(self) -> None:
        for reference in ("#123", "(#123)"):
            with self.subTest(reference=reference):
                notes = f"""# Pulse v6.2.0 Release Notes

## Highlights

- Alerts recover cleanly after an update {reference}.

## Fixed

- Corrected a release issue.
"""

                with self.assertRaisesRegex(
                    render_release_body.ReleaseBodyIntegrityError,
                    "issue references",
                ):
                    render_release_body.validate_release_notes_shape(notes, "6.2.0")

    def test_highlights_reject_common_github_issue_reference_variants(self) -> None:
        references = (
            "GH-123",
            "rcourtman/Pulse#123",
            "https://github.com/rcourtman/Pulse/issues/123",
            "https://github.com/rcourtman/Pulse/pull/123",
        )
        for reference in references:
            with self.subTest(reference=reference):
                notes = f"""# Pulse v6.2.0 Release Notes

## Highlights

- Alerts recover cleanly after an update {reference}.

## Fixed

- Corrected a release issue.
"""

                with self.assertRaisesRegex(
                    render_release_body.ReleaseBodyIntegrityError,
                    "issue references",
                ):
                    render_release_body.validate_release_notes_shape(notes, "6.2.0")

    def test_highlights_preserve_legitimate_plain_text_with_hash_characters(self) -> None:
        notes = """# Pulse v6.2.0 Release Notes

## Highlights

- C# service checks now recover cleanly after interrupted updates.
- F# applications keep their configured display names.

## Fixed

- Corrected a release issue.
"""

        render_release_body.validate_release_notes_shape(notes, "6.2.0")

    def test_release_notes_may_omit_highlights(self) -> None:
        notes = """# Pulse v6.2.1 Release Notes

## Fixed

- Corrected a maintenance issue.
"""

        render_release_body.validate_release_notes_shape(notes, "6.2.1")

    def test_future_release_notes_require_customer_facing_structure(self) -> None:
        notes = """# Pulse v6.4.0-rc.6 Release Notes

Pulse is faster and more predictable in larger environments.

## What's improved

- **Faster infrastructure views** — Tables stay responsive as estates grow.
- **Lighter realtime updates** — Pages do less work when resources change.
- **Safer API key handling** — Saved API keys are no longer returned to the browser.

## Before you upgrade

No manual migration is required.
"""

        render_release_body.validate_release_notes_shape(notes, "6.4.0-rc.6")

    def test_current_release_notes_reject_a_second_fixes_list(self) -> None:
        notes = """# Pulse v6.4.0-rc.6 Release Notes

Pulse is faster and more predictable in larger environments.

## What's improved

- **Faster infrastructure views** — Tables stay responsive as estates grow.

## Fixes

- Infrastructure tables no longer stall in larger estates.
"""

        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "features and fixes once",
        ):
            render_release_body.validate_release_notes_shape(notes, "6.4.0-rc.6")

    def test_customer_facing_standard_exempts_only_the_already_cut_rc1(self) -> None:
        self.assertFalse(
            render_release_body._requires_customer_facing_standard("6.4.0-rc.1")
        )
        self.assertTrue(
            render_release_body._requires_customer_facing_standard("6.4.0-beta.1")
        )
        self.assertTrue(
            render_release_body._requires_customer_facing_standard("v6.4.0-rc.2")
        )
        self.assertTrue(
            render_release_body._requires_customer_facing_standard("6.4.0")
        )

    def test_v640_rc1_packet_records_current_customer_fixes(self) -> None:
        notes = (
            _REPO_ROOT / "docs" / "releases" / "RELEASE_NOTES_v6.4.0-rc.1.md"
        ).read_text(encoding="utf-8")

        render_release_body.validate_release_notes_shape(notes, "6.4.0-rc.1")
        normalized_notes = re.sub(r"\s+", " ", notes)
        self.assertIn(
            "Stopped Docker and Podman containers no longer re-fire health alerts "
            "from the stale health-check result retained by the container runtime.",
            normalized_notes,
        )
        self.assertIn(
            "Backup-location filters distinguish PBS servers and datastores so "
            "local and off-site restore points can be reviewed independently.",
            normalized_notes,
        )

    def test_future_release_notes_reject_internal_release_control_sections(self) -> None:
        notes = """# Pulse v6.4.0-rc.2 Release Notes

Pulse is faster and more predictable in larger environments.

## What's improved

- **Faster infrastructure views** — Tables stay responsive as estates grow.

## Release Qualification

- All readiness assertions and release gates passed.
"""

        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "may only use",
        ):
            render_release_body.validate_release_notes_shape(notes, "6.4.0-rc.2")

    def test_future_release_notes_reject_internal_release_control_language(self) -> None:
        notes = """# Pulse v6.4.0 Release Notes

Pulse is faster and more predictable in larger environments.

## What's improved

- **Safer releases** - Every immutable candidate now crosses an exact-SHA gate.
"""

        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "internal release-control language",
        ):
            render_release_body.validate_release_notes_shape(notes, "6.4.0")

    def test_future_release_notes_require_scannable_improvement_bullets(self) -> None:
        notes = """# Pulse v6.4.0 Release Notes

Pulse is faster and more predictable in larger environments.

## What's improved

- Tables stay responsive as estates grow.
"""

        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "short bold outcome",
        ):
            render_release_body.validate_release_notes_shape(notes, "6.4.0")

    def test_customer_story_is_not_forced_into_a_fixed_item_count(self) -> None:
        bullets = "\n".join(
            f"- **Useful outcome {index}** - Users can understand change {index}."
            for index in range(1, 8)
        )
        notes = f"""# Pulse v6.4.0 Release Notes

Pulse has a concise set of improvements across the product.

## What's improved

{bullets}
"""

        render_release_body.validate_release_notes_shape(notes, "6.4.0")

    def test_new_release_notes_reject_semicolons(self) -> None:
        notes = """# Pulse v6.4.0 Release Notes

Pulse is faster; pages are steadier.

## What's improved

- **Faster pages** - Tables stay responsive as estates grow.
"""

        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "semicolons or em dashes",
        ):
            render_release_body.validate_release_notes_shape(notes, "6.4.0")

    def test_new_release_notes_reject_em_dashes(self) -> None:
        notes = """# Pulse v6.4.0-rc.7 Release Notes

Pulse is faster and pages are steadier.

## What's improved

- **Faster pages** — Tables stay responsive as estates grow.
"""

        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "semicolons or em dashes",
        ):
            render_release_body.validate_release_notes_shape(notes, "6.4.0-rc.7")

    def test_punctuation_rule_grandfathers_published_v640_rc_packets(self) -> None:
        self.assertFalse(
            render_release_body._requires_plain_release_punctuation("6.4.0-rc.6")
        )
        self.assertTrue(
            render_release_body._requires_plain_release_punctuation("6.4.0-rc.7")
        )
        self.assertTrue(
            render_release_body._requires_plain_release_punctuation("6.4.0")
        )
        self.assertTrue(
            render_release_body._requires_plain_release_punctuation("6.4.1")
        )

    def test_canonical_template_keeps_machine_process_out_of_customer_notes(self) -> None:
        template = (
            _REPO_ROOT / "docs/releases/RELEASE_NOTES_TEMPLATE.md"
        ).read_text(encoding="utf-8")

        self.assertIn("## What's improved", template)
        self.assertIn("## Before you upgrade", template)
        self.assertIn("For an RC, cover only changes since the immediately preceding RC", template)
        self.assertIn("For a stable GA release", template)
        self.assertIn("an unbounded factual investigation", template)
        self.assertIn("independent draft", template)
        self.assertIn("The models decide what to", template)
        self.assertIn("what matters, and how to tell", template)
        self.assertIn("the release story", template)
        self.assertIn("more than 260 characters", template)
        self.assertIn("must not contain semicolons or em", template)
        self.assertIn("dashes", template)
        self.assertNotIn(";", template)
        self.assertNotIn("—", template)
        self.assertIn("Do not add a separate `Fixes` section", template)
        self.assertNotIn("\n## Fixes\n", template)
        self.assertIn("pipeline appends the `Install` and `Roll back` sections", template)
        self.assertNotIn("## Release Qualification", template)
        self.assertNotIn("## Promotion Metadata", template)

    def test_v621_packet_documents_cached_update_verdict_age(self) -> None:
        release_notes = (
            _REPO_ROOT / "docs/releases/RELEASE_NOTES_v6.2.1.md"
        ).read_text(encoding="utf-8")
        changelog = (
            _REPO_ROOT / "docs/releases/V6_CHANGELOG_v6.2.1.md"
        ).read_text(encoding="utf-8")

        render_release_body.validate_release_notes_shape(release_notes, "6.2.1")
        self.assertIn('cached "Up to date" verdicts', release_notes)
        self.assertIn('cached "Up to date"', changelog)
        self.assertIn("#1601", release_notes)
        self.assertIn("#1601", changelog)

    def test_sanitize_release_notes_strips_draft_markers_duplicate_sections_and_draft_links(self) -> None:
        raw = """# Pulse v6.0.0-rc.2 Draft Release Notes

_Draft only. Do not treat this as published until the governed `v6.0.0-rc.2`
tag and GitHub prerelease exist._

Intro paragraph.

## Operator References

- `docs/releases/V6_RC2_OPERATOR_SUPPORT_PACK_DRAFT.md`
- `docs/UPGRADE_v6.md`

## Installation

Old install section.

## Promotion Metadata

Old metadata section.
"""
        sanitized = render_release_body.sanitize_release_notes(raw, "6.0.0-rc.2")
        self.assertIn("# Pulse v6.0.0-rc.2 Release Notes", sanitized)
        self.assertNotIn("Draft Release Notes", sanitized)
        self.assertNotIn("Draft only. Do not treat this as published", sanitized)
        self.assertNotIn("_DRAFT.md", sanitized)
        self.assertIn("- `docs/UPGRADE_v6.md`", sanitized)
        self.assertNotIn("## Installation", sanitized)
        self.assertNotIn("## Promotion Metadata", sanitized)

    def test_main_renders_concise_install_and_rollback_sections(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            notes_file = Path(tmp) / "notes.md"
            output_file = Path(tmp) / "body.md"
            notes_file.write_text(
                "# Pulse v6.0.0-rc.2 Draft Release Notes\n\n"
                "_Draft only. Do not treat this as published until the governed `v6.0.0-rc.2` tag and GitHub prerelease exist._\n\n"
                "Body.\n\n"
                "## Fixed\n\n"
                "- Corrected a release issue.\n",
                encoding="utf-8",
            )

            args = render_release_body.parse_args.__wrapped__ if hasattr(render_release_body.parse_args, "__wrapped__") else None
            del args  # satisfy linters if wrapped implementation changes later

            namespace = type(
                "Args",
                (),
                {
                    "version": "6.0.0-rc.2",
                    "release_notes_file": str(notes_file),
                    "output": str(output_file),
                    "promotion_channel": "rc",
                    "candidate_tag": "v6.0.0-rc.2",
                    "promoted_prerelease_tag": "",
                    "rollback_target": "v5.1.28",
                    "rollback_command": "sudo /bin/update --version v5.1.28",
                    "planned_ga_date": "",
                    "planned_v5_eos_date": "",
                    "hotfix_exception": "false",
                    "hotfix_reason": "",
                    "require_windows_signing": "false",
                    "unsigned_windows_exception": "false",
                    "unsigned_windows_reason": "",
                },
            )()

            raw_text = Path(namespace.release_notes_file).read_text(encoding="utf-8")
            sanitized = render_release_body.sanitize_release_notes(raw_text, namespace.version).rstrip("\n")
            sections = [
                sanitized,
                render_release_body.build_installation_section(namespace.version),
                render_release_body.build_rollback_section(namespace),
            ]
            Path(namespace.output).write_text("\n\n".join(sections) + "\n", encoding="utf-8")

            body = output_file.read_text(encoding="utf-8")
            self.assertEqual(body.count("## Install"), 1)
            self.assertEqual(body.count("## Roll back"), 1)
            self.assertNotIn("## Promotion Metadata", body)
            self.assertIn("sudo /bin/update --version v6.0.0-rc.2", body)
            self.assertIn("docker pull rcourtman/pulse:6.0.0-rc.2", body)
            self.assertIn("https://pulserelay.pro/download.html", body)
            self.assertIn("The rollback target is `v5.1.28`", body)
            self.assertIn("sudo /bin/update --version v5.1.28", body)
            for section, target in (
                (render_release_body.build_installation_section(namespace.version), "v6.0.0-rc.2"),
                (render_release_body.build_rollback_section(namespace), "v5.1.28"),
            ):
                self.assertLess(section.index("only when"), section.index("sudo /bin/update"))
                self.assertIn("installed by the Pulse server installer", section)
                self.assertIn("community-scripts updater can ignore `--version`", section)
                self.assertIn(f"`PULSE_VERSION={target}`", section)
                self.assertIn(
                    "/blob/v6.0.0-rc.2/docs/INSTALL.md#2-bare-metal--systemd", section,
                )
                self.assertNotIn("/blob/main/", section)
            self.assertIn(
                "For Docker Compose, set the Pulse image to the rollback target",
                body,
            )
            render_release_body.validate_release_body_shape(body, "6.0.0-rc.2")

    def test_release_body_accepts_visual_evidence_before_installation(self) -> None:
        notes = """# Pulse v6.4.0 Release Notes

Pulse is easier to use on the screens operators already carry.

## What's improved

- **Clearer small-screen controls** - Settings remain readable on phones.
"""
        visuals = """## See the difference

### Settings fit smaller screens

Controls remain readable without horizontal scrolling.

| Before | Now |
| --- | --- |
| ![Settings before](https://github.com/rcourtman/Pulse/releases/download/v6.4.0/release-note-settings-before.png) | ![Settings now](https://github.com/rcourtman/Pulse/releases/download/v6.4.0/release-note-settings-now.png) |
"""
        rollback_args = type(
            "Args",
            (),
            {
                "version": "6.4.0",
                "rollback_target": "v6.3.2",
                "rollback_command": "sudo /bin/update --version v6.3.2",
            },
        )()
        body = "\n\n".join(
            [
                notes.strip(),
                visuals.strip(),
                render_release_body.build_installation_section("6.4.0"),
                render_release_body.build_rollback_section(rollback_args),
            ]
        ) + "\n"

        self.assertEqual(
            render_release_body.validate_release_body_shape(body, "6.4.0"),
            body,
        )

    def test_updater_ownership_scope_cannot_be_borrowed_from_a_distant_warning(self) -> None:
        args = type("Args", (), {"version": "6.3.2", "rollback_target": "v6.3.1",
                                "rollback_command": "sudo /bin/update --version v6.3.1"})()
        authored = "# Pulse v6.3.2 Release Notes\n\nSummary.\n\n## Before you upgrade\n\n"
        install = render_release_body.build_installation_section("6.3.2")
        rollback = render_release_body.build_rollback_section(args)
        safe = authored + "Keep a backup.\n\n" + install + "\n\n" + rollback
        render_release_body.validate_release_body_shape(safe, "6.3.2")
        unsafe = (
            safe.replace("Use this CLI command only when `/bin/update` was installed by the Pulse server installer:",
                         "For systemd and Proxmox LXC installs, use:"),
            safe.replace("For systemd and Proxmox LXC servers, use this command only when "
                         "`/bin/update` was installed by the Pulse server installer:", "Run:"),
            safe.replace("Keep a backup.", "On systemd and Proxmox LXC installs, use "
                         "`sudo /bin/update --version v6.3.1`."),
            safe.replace("Keep a backup.", "Use this CLI command only when `/bin/update` was installed "
                         "by the Pulse server installer.\n\nA separate unrelated bullet.\n\n"
                         "```bash\nsudo /bin/update --version v6.3.1\n```"),
        )
        for body in unsafe:
            with self.subTest(body=body), self.assertRaisesRegex(
                    render_release_body.ReleaseBodyIntegrityError, "each /bin/update"):
                render_release_body.validate_release_body_shape(body, "6.3.2")
        render_release_body.validate_server_updater_guidance(
            "Use this command only when `/bin/update` was installed by\n"
            "the Pulse server installer: `sudo /bin/update --version v6.3.1`."
        )

    def test_flattened_release_notes_fail_closed(self) -> None:
        flattened = (
            "# Pulse v6.1.0-rc.2 Release Notes"
            "`v6.1.0-rc.2` is a release candidate."
            "## Highlights"
            "- Patrol findings stay governed."
            "## Upgrade Notes"
            "Use the RC channel."
        )

        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "standalone release title",
        ):
            render_release_body.validate_release_notes_shape(
                flattened,
                "6.1.0-rc.2",
            )

    def test_stored_release_body_must_match_expected_rendered_markdown(self) -> None:
        expected = """# Pulse v6.1.0-rc.2 Release Notes

Intro.

## Highlights

- Patrol findings stay governed.

## Install

Install details.

## Roll back

Rollback details.
"""
        validation_block = """<!-- VALIDATION_STATUS_START -->
## Release Asset Validation: PASSED

Assets passed.
<!-- VALIDATION_STATUS_END -->

"""
        stored = validation_block + expected

        clean = render_release_body.validate_release_body_shape(
            stored,
            "6.1.0-rc.2",
            expected_body=expected,
        )
        self.assertEqual(clean, expected)

        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "does not exactly match",
        ):
            render_release_body.validate_release_body_shape(
                stored,
                "6.1.0-rc.2",
                expected_body=expected.replace("Patrol", "Assistant"),
            )

    def test_stored_release_body_rejects_inline_headings(self) -> None:
        flattened = """# Pulse v6.1.0-rc.2 Release Notes

Intro.## Highlights- Patrol findings stay governed.

## Install

Install details.

## Roll back

Rollback details.
"""
        with self.assertRaisesRegex(
            render_release_body.ReleaseBodyIntegrityError,
            "flattened Markdown",
        ):
            render_release_body.validate_release_body_shape(
                flattened,
                "6.1.0-rc.2",
            )

    def test_current_release_packets_use_pulse_mobile_handoff_copy(self) -> None:
        repo_root = _REPO_ROOT
        # Stable release notes are hardcoded; every in-repo RC draft packet is
        # discovered from the filesystem so adding a new RC doesn't require
        # editing this tuple.
        packet_paths = ("docs/releases/RELEASE_NOTES_v6.md",) + _discover_rc_draft_packet_paths()

        for relative_path in packet_paths:
            with self.subTest(relative_path=relative_path):
                text = (repo_root / relative_path).read_text(encoding="utf-8")
                self.assertIn("Pulse Mobile pairing for handoff", text)
                self.assertNotIn("mobile app pairing", text)
                self.assertNotIn("remote access/mobile/push", text)

    def test_rc3_packet_records_commit_coverage_and_release_artifact_hardening(self) -> None:
        repo_root = Path(__file__).resolve().parents[2]
        release_notes = (repo_root / "docs/releases/RELEASE_NOTES_v6_RC3_DRAFT.md").read_text(
            encoding="utf-8"
        )
        changelog = (repo_root / "docs/releases/V6_CHANGELOG_RC3_DRAFT.md").read_text(
            encoding="utf-8"
        )
        support_pack = (
            repo_root / "docs/releases/V6_RC3_OPERATOR_SUPPORT_PACK_DRAFT.md"
        ).read_text(encoding="utf-8")

        self.assertIn("158d65ccdb81077c35b9237a1652b2774ddb5d5c", release_notes)
        self.assertIn("commit count: `605`", changelog)
        self.assertIn("broad hardening RC with a corrective maintenance core", changelog)
        self.assertIn("Community-tier capabilities", release_notes)
        self.assertIn("stable-channel release resolution", release_notes)
        self.assertIn("Release asset uploads use bounded retries", release_notes)
        self.assertIn(
            "release artifact validation, draft metadata preservation, upload retries",
            support_pack,
        )

    def test_rc4_packet_records_commit_coverage_and_identity_hardening(self) -> None:
        repo_root = Path(__file__).resolve().parents[2]
        release_notes = (repo_root / "docs/releases/RELEASE_NOTES_v6_RC4_DRAFT.md").read_text(
            encoding="utf-8"
        )
        changelog = (repo_root / "docs/releases/V6_CHANGELOG_RC4_DRAFT.md").read_text(
            encoding="utf-8"
        )
        support_pack = (
            repo_root / "docs/releases/V6_RC4_OPERATOR_SUPPORT_PACK_DRAFT.md"
        ).read_text(encoding="utf-8")

        self.assertIn("7cebe788590d0485f65bf4e04830356204657e86", release_notes)
        self.assertIn("commit count: `57`", changelog)
        self.assertIn("stable identity principals", support_pack)
        self.assertIn("API-first action planning", changelog)
        self.assertIn("monitored-system and child-resource volume unmetered", release_notes)
        self.assertIn("Pulse Mobile pairing for handoff", support_pack)
        self.assertIn("pin Docker install defaults to `6.0.0-rc.4`", changelog)
        self.assertIn("Docker Compose and turnkey Docker installer defaults", release_notes)
        self.assertIn("release-validation\ncommits", changelog)
        self.assertIn("Tenant monitor state broadcasts", release_notes)
        self.assertIn("tenant\nmonitor broadcast guard", changelog)
        self.assertIn("live auth-env watcher teardown", release_notes)
        self.assertIn("join live config watcher goroutines", changelog)

    def test_rc5_packet_records_commit_coverage_and_agent_substrate(self) -> None:
        repo_root = Path(__file__).resolve().parents[2]
        release_notes = (repo_root / "docs/releases/RELEASE_NOTES_v6_RC5_DRAFT.md").read_text(
            encoding="utf-8"
        )
        changelog = (repo_root / "docs/releases/V6_CHANGELOG_RC5_DRAFT.md").read_text(
            encoding="utf-8"
        )
        support_pack = (
            repo_root / "docs/releases/V6_RC5_OPERATOR_SUPPORT_PACK_DRAFT.md"
        ).read_text(encoding="utf-8")

        self.assertIn("e36945741e1db5d763ab63eeeda18a58acda23c5", release_notes)
        self.assertIn("commit count: `428`", changelog)
        self.assertIn("agent-substrate HTTP contract", release_notes)
        self.assertIn("/api/agent/capabilities", changelog)
        self.assertIn("Pulse Intelligence", support_pack)
        self.assertIn("operator-state", changelog)
        self.assertIn("Pulse Mobile pairing for handoff", support_pack)

    def test_shipped_rc1_notes_document_current_agent_upgrade_surface(self) -> None:
        repo_root = Path(__file__).resolve().parents[2]
        release_notes = (repo_root / "docs/releases/RELEASE_NOTES_v6_RC1.md").read_text(
            encoding="utf-8"
        )

        self.assertIn("Settings -> Infrastructure -> Install on a host", release_notes)
        self.assertIn("first installs and in-place upgrades", release_notes)
        self.assertIn("after an upgraded agent authenticates", release_notes)
        self.assertNotIn("Settings -> Agents -> Installation commands", release_notes)
        self.assertNotIn("Settings → Agents → Installation commands", release_notes)

    def test_agent_paradigm_release_notes_blurb_documents_distribution_path(self) -> None:
        """The agent-paradigm source draft must keep its honest scope:
        an integrator reading the blurb sees a published distribution
        path (the install-mcp script + GitHub Release binaries) when
        the work lands, not the earlier "build from source" wording.

        Pin the blurb's stable touchstones so a future edit that
        accidentally regresses the install story (e.g. swaps the
        one-line installer for "clone the repo" again) fails this
        test instead of shipping silently into a release.
        """
        repo_root = Path(__file__).resolve().parents[2]
        blurb = (repo_root / "docs/releases/AGENT_PARADIGM.md").read_text(encoding="utf-8")

        self.assertIn("install-mcp.sh", blurb, "blurb must reference the published install script")
        self.assertIn("/api/agent/capabilities", blurb)
        self.assertIn("cmd/pulse-mcp", blurb)
        self.assertIn("cmd/agent-probe", blurb)
        self.assertIn("OpenCode, other MCP clients", blurb)
        self.assertIn("client-ready MCP config snippets", blurb)
        self.assertIn("OpenCode's native", blurb)
        self.assertIn("common `mcpServers` shape", blurb)
        self.assertIn("Drivable from MCP clients in one command", blurb)
        self.assertIn("Wire it into any MCP-speaking client", blurb)
        self.assertIn("manifest `requiredScopes`", blurb)
        self.assertIn("read-only subset", blurb)
        self.assertNotIn("common MCP config snippet", blurb)
        self.assertNotIn("clients that accept\n  `mcpServers`", blurb)
        self.assertNotIn("Claude Desktop / Claude Code", blurb)
        self.assertNotIn("Drivable from Claude in one command", blurb)
        self.assertNotIn("adapter for Claude Desktop and Claude Code", blurb)
        self.assertNotIn("`monitoring:read` (and", blurb)
        # The four-axis frame is the substrate's load-bearing claim;
        # if any axis name drifts in the blurb, agents reading
        # release notes will look for a different surface than what
        # ships.
        self.assertIn("Discovery", blurb)
        self.assertIn("Read", blurb)
        self.assertIn("Write", blurb)
        self.assertIn("Push", blurb)


class AssetValidationWordingTest(unittest.TestCase):
    def render_banner(self, draft: bool) -> str:
        source = (_REPO_ROOT / ".github/workflows/validate-release-assets.yml").read_text(encoding="utf-8")
        # Execute only the actual local wording branch and banner heredoc,
        # never the workflow's GitHub reads/writes or release mutation code.
        branch = source.split('          if [ "$INITIAL_STATE" = "true" ]; then\n', 1)[1]
        branch = 'if [ "$INITIAL_STATE" = "true" ]; then\n' + branch.split(
            "\n          fi", 1
        )[0] + "\nfi\n"
        template = textwrap.dedent(source.split(
            "          read -r -d '' VALIDATION_BLOCK <<'EOF' || true\n", 1
        )[1].split("\n          EOF", 1)[0])
        result = subprocess.run(
            ["bash", "-eu", "-c", 'INITIAL_STATE="$1"\n' + branch
             + "printf '%s\\n' \"$HEADER_LINE\" \"$INTRO_LINE\" \"$STATUS_LINE\"",
             "wording-test", str(draft).lower()],
            check=True, capture_output=True, text=True, timeout=5,
        )
        header, intro, status = result.stdout.splitlines()
        return template.replace("HEADER_PLACEHOLDER", header).replace(
            "INTRO_PLACEHOLDER", intro
        ).replace("STATUS_PLACEHOLDER", status)

    def test_draft_reports_asset_checks_not_publication_readiness(self) -> None:
        banner = self.render_banner(True)
        self.assertIn("**Status**: Release asset checks passed", banner)
        self.assertNotIn("Ready for publication", banner)
        self.assertIn("## ✅ Release Asset Validation: PASSED", banner)

    def test_published_release_still_reports_revalidation(self) -> None:
        banner = self.render_banner(False)
        self.assertIn("Release Asset Validation (Post-Publish): PASSED", banner)
        self.assertIn("Live release assets re-validated", banner)
        self.assertNotIn("Ready for publication", banner)

    def test_both_banners_explain_limits_without_losing_check_summary(self) -> None:
        for draft in (True, False):
            with self.subTest(draft=draft):
                banner = self.render_banner(draft)
                self.assertIn("Asset validation alone does not establish installed-service health,", banner)
                self.assertIn("release convergence, clean soak or approval for stable publication.", banner)
                for check in ("All required assets present", "Checksums verified",
                              "Version strings correct", "Binary architectures validated"):
                    self.assertIn(check, banner)
                self.assertIn("<!-- VALIDATION_STATUS_START -->", banner)
                self.assertIn("<!-- VALIDATION_STATUS_END -->", banner)


class SourceComparisonTests(unittest.TestCase):
    """The advisory tag-bound pointer to GitHub's comparison, and its place in the rendered body."""

    NOTES = _REPO_ROOT / "docs" / "releases" / "RELEASE_NOTES_v6.5.0.md"

    @staticmethod
    def args(tag: str | None, base: str | None) -> "argparse.Namespace":
        import argparse

        return argparse.Namespace(candidate_tag=tag, rollback_target=base)

    def render(self, version: str, tag: str, base: str, notes: Path | None = None) -> subprocess.CompletedProcess:
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "body.md"
            result = subprocess.run(
                ["python3", str(_REPO_ROOT / "scripts/release_control/render_release_body.py"),
                 "--version", version, "--release-notes-file", str(notes or self.NOTES),
                 "--output", str(output), "--promotion-channel", "stable-rc-promotion",
                 "--candidate-tag", tag, "--promoted-prerelease-tag", "", "--rollback-target", base,
                 "--rollback-command", f"sudo /bin/update --version {base}",
                 "--planned-ga-date", "", "--planned-v5-eos-date", "", "--hotfix-exception", "false",
                 "--hotfix-reason", "", "--require-windows-signing", "false",
                 "--unsigned-windows-exception", "false", "--unsigned-windows-reason", ""],
                capture_output=True, text=True, cwd=_REPO_ROOT)
            result.body = output.read_text(encoding="utf-8") if output.exists() else ""
            return result

    def test_section_binds_the_exact_tag_and_stable_base(self) -> None:
        section = render_release_body.build_source_comparison(self.args("v6.6.0-beta.3", "v6.5.0"))
        self.assertIsNotNone(section)
        self.assertTrue(section.startswith("## Source comparison\n"))
        self.assertIn("https://github.com/rcourtman/Pulse/compare/v6.5.0...v6.6.0-beta.3)", section)
        # GitHub caps a comparison at 250 commits, so this must not claim to be a full list.
        self.assertIn("at most 250 commits", section)
        self.assertIn("may omit commits", section)
        self.assertNotIn("Full list", section)
        # Stable promotion compares the same stable base with the final tag.
        self.assertIn("compare/v6.5.0...v6.6.0)", render_release_body.build_source_comparison(self.args("v6.6.0", "v6.5.0")))

    def test_missing_or_unusable_context_renders_nothing_and_never_raises(self) -> None:
        huge = "v" + "1" * 5000 + ".0.0"
        for tag, base in [(None, "v6.5.0"), ("v6.6.0-beta.3", None), ("", ""), ("6.6.0", "v6.5.0"),
                          ("v6.6.0-beta.3", "6.5.0"), ("v6.6.0-beta.3", "v6.5.0-rc.1"),
                          ("v6.6.0-beta.3", "v6.6.0"), ("v6.5.0", "v6.5.0"), ("v6.5.0", "v6.6.0"),
                          ("v6.6.0-beta.0", "v6.5.0"), ("v6.6.0-beta.3\n#", "v6.5.0"),
                          # a final newline would put a line break inside the URL
                          ("v6.5.0\n", "v6.4.5"), ("v6.5.0", "v6.4.5\n"), ("v6.6.0-beta.3\n", "v6.5.0"),
                          # non-ASCII digits, and numbers too large to convert, must not raise
                          ("v\uff16.\uff15.\uff10", "v6.4.5"), ("v6.5.0", "v\uff16.\uff14.\uff15"),
                          (huge, "v6.4.5"), ("v6.5.0", huge), ("v6.5.0", "v6.4." + "9" * 7),
                          ("v6.6.0-beta." + "9" * 7, "v6.5.0")]:
            with self.subTest(tag=tag, base=base):
                self.assertIsNone(render_release_body.build_source_comparison(self.args(tag, base)))

    def test_rendered_body_ends_with_the_comparison_after_roll_back_and_validates(self) -> None:
        result = self.render("6.5.0", "v6.5.0", "v6.4.5")
        self.assertEqual(0, result.returncode, result.stderr)
        headings = re.findall(r"(?m)^## (.+)$", result.body)
        self.assertEqual(["Install", "Roll back", "Source comparison"], headings[-3:])
        self.assertEqual(1, result.body.count("## Source comparison"))
        self.assertIn("compare/v6.4.5...v6.5.0)", result.body)
        # The stored body round-trips through the validator the edit and recovery workflows use.
        render_release_body.validate_release_body_shape(result.body, "6.5.0")
        clean = render_release_body.validate_release_body_shape(result.body, "6.5.0", expected_body=result.body)
        self.assertIn("## Source comparison", clean)

    def test_the_base_is_the_supplied_stable_rollback_target_and_orders_numerically(self) -> None:
        build = render_release_body.build_source_comparison
        # Numeric, not lexical: patch 10 follows patch 9. Alpha and release candidate heads work like betas.
        self.assertIn("compare/v6.4.9...v6.4.10)", build(self.args("v6.4.10", "v6.4.9")))
        self.assertIsNone(build(self.args("v6.4.9", "v6.4.10")))
        self.assertIn("compare/v6.5.0...v6.6.0-rc.2)", build(self.args("v6.6.0-rc.2", "v6.5.0")))
        self.assertIn("compare/v6.5.0...v6.6.0-alpha.1)", build(self.args("v6.6.0-alpha.1", "v6.5.0")))
        # A hotfix and an older, non-immediate rollback target are used exactly as supplied.
        self.assertIn("compare/v6.4.1...v6.5.1)", build(self.args("v6.5.1", "v6.4.1")))

    def test_section_text_is_separated_by_one_blank_line_and_ends_with_one_newline(self) -> None:
        result = self.render("6.5.0", "v6.5.0", "v6.4.5")
        self.assertTrue(result.body.endswith("larger comparisons may omit commits.\n"), result.body[-120:])
        self.assertFalse(result.body.endswith("\n\n"))
        self.assertIn("\n\n## Source comparison\n\n[Browse source changes", result.body)
        # Exactly one blank line before the section, as between every other section.
        self.assertNotIn("\n\n\n## Source comparison", result.body)
        before = result.body.split("\n\n## Source comparison")[0]
        self.assertTrue(before.rstrip("\n").endswith("recreate the container."), before[-80:])
        self.assertFalse(before.endswith("\n"))
        self.assertIn(") on GitHub for more detail behind this summary.", result.body)

    def test_edit_and_annotation_cycles_preserve_the_section_exactly(self) -> None:
        # validate-release-assets.yml re-reads the stored body, strips its status block, prepends a
        # fresh one and checks equality with the cleaned body. Repeat that, with the extra newline
        # `jq -r` adds and with CRLF line endings, and the section must survive unchanged.
        result = self.render("6.5.0", "v6.5.0", "v6.4.5")
        block = ("<!-- VALIDATION_STATUS_START -->\n## Release Asset Validation: PASSED\n\n"
                 "**Validated**: 2026-10-13 00:00:00 UTC\n\n<!-- VALIDATION_STATUS_END -->\n\n")
        clean = render_release_body.validate_release_body_shape(result.body, "6.5.0")
        for cycle in range(10):
            stored = block + clean + ("\n" if cycle % 2 else "")
            clean = render_release_body.validate_release_body_shape(stored, "6.5.0", expected_body=None)
            crlf = render_release_body.validate_release_body_shape(stored.replace("\n", "\r\n"), "6.5.0")
            self.assertEqual(clean.rstrip("\n"), crlf.rstrip("\n"))
        self.assertEqual(result.body.rstrip("\n"), clean.rstrip("\n"))
        self.assertEqual(1, clean.count("## Source comparison"))

    def test_expected_body_equality_rejects_a_changed_or_deleted_section_but_not_its_absence(self) -> None:
        result = self.render("6.5.0", "v6.5.0", "v6.4.5")
        render_release_body.validate_release_body_shape(result.body, "6.5.0", expected_body=result.body)
        changed = result.body.replace("compare/v6.4.5...v6.5.0", "compare/v6.4.4...v6.5.0")
        deleted = result.body.split("\n\n## Source comparison")[0] + "\n"
        for label, stored in (("changed link", changed), ("deleted section", deleted)):
            with self.subTest(label=label):
                with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                    render_release_body.validate_release_body_shape(stored, "6.5.0", expected_body=result.body)
        # Shape-only validation, and equality against an expected body that also lacks it, still accept absence.
        render_release_body.validate_release_body_shape(deleted, "6.5.0")
        render_release_body.validate_release_body_shape(deleted, "6.5.0", expected_body=deleted)

    def test_a_base_that_smuggles_a_heading_is_still_stopped_by_the_existing_checks(self) -> None:
        # The helper itself skips this input and raises nothing, but the renderer's existing body
        # checks still apply to the whole render, and the rollback command and target are rendered
        # elsewhere in the body, so this fails there. The contract says exactly that.
        smuggled = "v6.4.5\n## Install\n"
        self.assertIsNone(render_release_body.build_source_comparison(self.args("v6.5.0", smuggled)))
        result = self.render("6.5.0", "v6.5.0", smuggled)
        self.assertNotEqual(0, result.returncode)
        self.assertNotIn("## Source comparison", result.body)

    def test_a_malformed_base_does_not_fail_the_render(self) -> None:
        result = self.render("6.5.0", "v6.5.0", "v6.5.0-rc.1")
        self.assertEqual(0, result.returncode, result.stderr)
        self.assertNotIn("## Source comparison", result.body)

    def test_bodies_without_the_section_still_validate(self) -> None:
        # Everything published before this section existed, and any frozen in-flight release,
        # has no such section. It is advisory: the absence must keep validating.
        result = self.render("6.5.0", "v6.5.0", "v6.4.5")
        legacy = result.body.split("\n\n## Source comparison")[0] + "\n"
        self.assertNotIn("Source comparison", legacy)
        render_release_body.validate_release_body_shape(legacy, "6.5.0")



    def test_unavailable_feature_mentions_blocked_with_fixture_registry(self) -> None:
        import json as _json
        import tempfile as _tempfile

        fixture = {
            "infrastructureMap": {
                "name": "Map",
                "stage": "preview",
                "approval": "Richard, 2026-11-24: ok",
                "guides": ["MAP.md"],
                "releaseNoteNames": [
                    "Infrastructure Map",
                    "Preview Map",
                    "Open Map",
                    "the Map page",
                    "Map tab",
                    "/map",
                ],
            },
            "standaloneVms": {
                "name": "Machines VMs",
                "stage": "preview",
                "approval": "Richard, 2026-11-24: ok",
                "guides": [],
                "releaseNoteNames": ["Machines VMs", "Machines -> VMs", "Machines → VMs", "/standalone/vms"],
            },
            "availabilityPushChecks": {
                "name": "Push checks",
                "stage": "build",
                "guides": [],
                "releaseNoteNames": ["Push checks"],
            },
            "cloudCompanion": {
                "name": "Cloud Companion",
                "stage": "preview",
                "approval": "Richard, 2026-12-02: ok",
                "guides": [],
                "releaseNoteNames": ["Cloud Companion", "/settings/system-cloud-companion"],
            },
        }
        with _tempfile.TemporaryDirectory() as tmp:
            reg_path = Path(tmp) / "featureReleases.json"
            reg_path.write_text(_json.dumps(fixture), encoding="utf-8")

            base_header = (
                "# Pulse v{version} Release Notes\n\n"
                "`v{version}` updates Pulse with monitoring and topology improvements.\n\n"
                "## What's improved\n\n"
            )
            preview_ui_bullets = [
                "- **Infrastructure Map has more ways to explore in Preview builds.** Open the first desktop tab.",
                "- **The Preview Map shows live traffic and resource usage.** See top talkers and disk I/O.",
                "- **The Preview Map shows how services connect.** Published & routed lists exposed ports.",
                "- **The Preview Map remembers your view.** Layout and density settings persist.",
                "- **Machines → VMs is available in Preview builds.** Browse reported Libvirt/KVM and XCP-ng guests.",
                "- **Machines -> VMs shows guest memory.** Filter by host or state.",
                "- **Cloud Companion adds remote watchdog links.**",
                "- **New layout.** Open Map from the navigation to inspect links.",
                "- **Wrapped phrase.** Infrastructure\n  Map stays responsive on large estates.",
                "- **URL link.** View [the diagram](https://pulse.example/map) directly.",
            ]
            for bullet in preview_ui_bullets:
                for target in ("6.11.0-rc.1", "6.11.0"):
                    with self.subTest(bullet=bullet[:40], target=target):
                        notes = base_header.format(version=target) + bullet + "\n"
                        with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                            render_release_body.validate_release_notes_shape(
                                notes, target, feature_releases_path=reg_path
                            )
                with self.subTest(bullet=bullet[:40], target="6.11.0-beta.1"):
                    notes = base_header.format(version="6.11.0-beta.1") + bullet + "\n"
                    render_release_body.validate_release_notes_shape(
                        notes, "6.11.0-beta.1", feature_releases_path=reg_path
                    )

            # Finding #3 & #8: held guides are forbidden in EVERY release (including beta),
            # including sentence-terminated `/docs/MAP.` and Markdown links.
            held_guide_bullets = [
                "- **Read docs/MAP for topology details.**",
                "- **See /docs/MAP.**",
                "- **Read [the guide](docs/MAP.md) for details.**",
            ]
            for bullet in held_guide_bullets:
                for target in ("6.11.0-beta.1", "6.11.0-rc.1", "6.11.0"):
                    with self.subTest(guide_bullet=bullet[:30], target=target):
                        notes = base_header.format(version=target) + bullet + "\n"
                        with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                            render_release_body.validate_release_notes_shape(
                                notes, target, feature_releases_path=reg_path
                            )

            # Build-stage features are rejected even in beta builds.
            build_bullet = "- **Push checks accept inbound heartbeats.** Configure push monitors."
            for target in ("6.11.0-beta.1", "6.11.0-rc.1", "6.11.0"):
                with self.subTest(build_target=target):
                    notes = base_header.format(version=target) + build_bullet + "\n"
                    with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                        render_release_body.validate_release_notes_shape(
                            notes, target, feature_releases_path=reg_path
                        )

            # Allowed bullets: independently shipped topology API/CLI/MCP, generic words,
            # and non-route assets like `/map.svg`.
            allowed_bullets = (
                "- **Live topology is available to scripts and tools.** Use `pulse topology`, the read-only API or MCP to filter relationships by resource, platform or network. Results label observed, configured and inferred links and offer anonymized output.\n"
                "- **SSO group mappings stay in sync.** Changes to group mappings remove old role grants.\n"
                "- **Proxmox VMs keep chart history.** Live migration preserves guest metrics.\n"
                "- **Community installations can opt into automatic Preview updates.** Use Settings to switch channels.\n"
                "- **ROADMAP.md stays separate from shipped docs.**\n"
                "- **Static icon updated.** Replaced `/map.svg` with a smaller SVG asset.\n"
            )
            for target in ("6.11.0-beta.1", "6.11.0-rc.1", "6.11.0"):
                with self.subTest(allowed_target=target):
                    notes = base_header.format(version=target) + allowed_bullets
                    render_release_body.validate_release_notes_shape(
                        notes, target, feature_releases_path=reg_path
                    )

            # Finding #5: validate_release_body_shape forwards explicit feature_releases_path
            # to validate_release_notes_shape (so released features in the target revision pass).
            released_fixture = _json.loads(_json.dumps(fixture))
            released_fixture["infrastructureMap"]["stage"] = "released"
            released_reg = Path(tmp) / "released.json"
            released_reg.write_text(_json.dumps(released_fixture), encoding="utf-8")
            released_body = (
                base_header.format(version="6.11.0")
                + preview_ui_bullets[0]
                + "\n\n## Install\n\nRun the installer.\n\n## Roll back\n\nRun rollback.\n"
            )
            render_release_body.validate_release_body_shape(
                released_body, "6.11.0", feature_releases_path=released_reg
            )

            # Finding #9: stored-body validation checks the complete body, including after ## Roll back.
            tail_injected_body = (
                base_header.format(version="6.11.0")
                + "- **Live topology works.** Use `pulse topology`.\n"
                + "\n## Install\n\nRun the installer.\n\n## Roll back\n\nRun rollback.\n\n"
                + "## Source comparison\n\n- Infrastructure Map added.\n"
            )
            with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                render_release_body.validate_release_body_shape(
                    tail_injected_body, "6.11.0", feature_releases_path=reg_path
                )

            # Finding #6: missing or malformed registry fails closed on governed targets > 6.10.0.
            clean_notes = base_header.format(version="6.11.0") + "- **Live topology works.** Use `pulse topology`.\n"
            missing_reg = Path(tmp) / "does-not-exist.json"
            with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                render_release_body.validate_release_notes_shape(
                    clean_notes, "6.11.0", feature_releases_path=missing_reg
                )
            bad_reg = Path(tmp) / "bad.json"
            bad_reg.write_text(_json.dumps({"x": {"stage": "preview", "guides": None}}), encoding="utf-8")
            with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                render_release_body.validate_release_notes_shape(
                    clean_notes, "6.11.0", feature_releases_path=bad_reg
                )

    def _sample_notes(self, version: str, bullet: str) -> str:
        return (
            f"# Pulse v{version} Release Notes\n\n"
            f"`v{version}` updates monitoring and API tooling.\n\n"
            "## What's improved\n\n"
            + bullet
        )

    def _sample_registry_dict(self) -> dict:
        return {
            "infrastructureMap": {
                "name": "Map",
                "stage": "preview",
                "approval": "Richard, 2026-11-24: fixture go",
                "guides": ["MAP.md"],
                "releaseNoteNames": [
                    "Infrastructure Map",
                    "Preview Map",
                    "Open Map",
                    "Open the Map",
                    "the Map page",
                    "Map tab",
                    "/map",
                ],
            },
            "cloudCompanion": {
                "name": "Cloud Companion",
                "stage": "preview",
                "approval": "Richard, 2026-12-02: fixture go",
                "guides": [],
                "releaseNoteNames": ["/settings/system-cloud-companion"],
            },
        }

    def test_production_feature_release_registry_loads_cleanly_for_renderer(self) -> None:
        registry = render_release_body._load_validated_feature_registry(
            render_release_body._DEFAULT_FEATURE_RELEASES_PATH
        )
        self.assertIsInstance(registry, dict)
        clean_notes = self._sample_notes(
            "6.11.0",
            "- **Live topology works in scripts.** Use `pulse topology`.\n",
        )
        render_release_body.validate_release_notes_shape(clean_notes, "6.11.0")

    def test_empty_registry_is_valid_after_stage_five_cleanup(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            empty_reg = Path(tmp) / "featureReleases.json"
            empty_reg.write_text("{}\n", encoding="utf-8")
            registry = render_release_body._load_validated_feature_registry(empty_reg)
            self.assertEqual(registry, {})
            render_release_body.validate_release_notes_shape(
                self._sample_notes("6.11.0-rc.1", "- **Network checks.** Faster polling.\n"),
                "6.11.0-rc.1",
                feature_releases_path=empty_reg,
            )

    def test_markdown_url_forms_and_external_link_distinction(self) -> None:
        import json as _json

        with tempfile.TemporaryDirectory() as tmp:
            reg = Path(tmp) / "featureReleases.json"
            reg.write_text(_json.dumps(self._sample_registry_dict()), encoding="utf-8")
            for label, bullet in [
                ("bare URL", "- **Topology view.** Open https://pulse.example/map for links.\n"),
                ("autolink", "- **Topology view.** Open <https://pulse.example/map> for links.\n"),
                ("scheme-relative link", "- **Topology view.** Click [Open](//pulse.example/map) for links.\n"),
                ("dot-segment URL", "- **Topology view.** Visit https://pulse.example/docs/../map for links.\n"),
                ("encoded dot-segment URL", "- **Topology view.** Visit https://pulse.example/docs/%2e%2e/map for links.\n"),
                ("relative parent guide link", "- **Topology view.** Read [Guide](../MAP.md) for links.\n"),
                ("reference link", "- **Topology view.** Open [the diagram][m] for links.\n\n[m]: https://pulse.example/map\n"),
                ("github repo held guide", "- **Topology view.** See [docs](https://github.com/rcourtman/Pulse/blob/main/docs/MAP.md).\n"),
                ("github public docs held guide", "- **Topology view.** See [docs](https://github.com/rcourtman/Pulse/blob/main/frontend-modern/public/docs/MAP.md).\n"),
                ("github raw ref held guide", "- **Topology view.** See [docs](https://github.com/rcourtman/Pulse/raw/refs/heads/main/docs/MAP.md).\n"),
                ("github raw slash-branch held guide", "- **Topology view.** See [docs](https://raw.githubusercontent.com/rcourtman/Pulse/refs/heads/feat/topology-telemetry/docs/MAP.md).\n"),
                ("github blob slash-branch held guide", "- **Topology view.** See [docs](https://github.com/rcourtman/Pulse/blob/feat/topology-telemetry/docs/MAP.md).\n"),
                ("bolded held guide in beta", "- **Topology view.** Read docs/**MAP**.\n"),
            ]:
                ver = "6.11.0-beta.1" if "beta" in label else "6.11.0-rc.1"
                with self.subTest(label=label):
                    with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                        render_release_body.validate_release_notes_shape(
                            self._sample_notes(ver, bullet),
                            ver,
                            feature_releases_path=reg,
                        )

            external = self._sample_notes(
                "6.11.0-rc.1",
                "- **Geo links.** View regional sites on [OpenStreetMap](https://openstreetmap.org/map), "
                "external docs at https://example.org/docs/MAP, and static /map.svg assets.\n",
            )
            render_release_body.validate_release_notes_shape(
                external,
                "6.11.0-rc.1",
                feature_releases_path=reg,
            )

    def test_direct_customer_instructions_caught_with_explicit_fixture_without_false_positives(self) -> None:
        import json as _json

        with tempfile.TemporaryDirectory() as tmp:
            held_reg = Path(tmp) / "held-featureReleases.json"
            held_reg.write_text(
                _json.dumps(
                    {
                        "infrastructureMap": {
                            "name": "Map",
                            "stage": "preview",
                            "guides": ["MAP.md"],
                            "releaseNoteNames": [
                                "Infrastructure Map",
                                "Open Map",
                                "Open the Map",
                                "Map from the sidebar",
                                "/map",
                            ],
                        },
                        "standaloneVms": {
                            "name": "Machines VMs",
                            "stage": "preview",
                            "guides": [],
                            "releaseNoteNames": [
                                "Machines VMs",
                                "Standalone VMs",
                                "Machines -> VMs",
                                "Machines > VMs",
                                "/standalone/vms",
                            ],
                        },
                        "availabilityPushChecks": {
                            "name": "Push checks",
                            "stage": "build",
                            "guides": [],
                            "releaseNoteNames": ["Push checks", "Push check"],
                        },
                    }
                ),
                encoding="utf-8",
            )
            for bullet in [
                "- **Sidebar.** Open the Map from the sidebar to see links.\n",
                "- **Traffic.** Map now shows traffic.\n",
                "- **Traffic.** Map can now show traffic between guests.\n",
                "- **Topology.** Map connects guests to their hosts.\n",
                "- **Search.** Map search now finds guests across clusters.\n",
                "- **Filters.** Map's new filters let you find a guest by name.\n",
                "- **Filters.** Map’s new filters let you find a guest by name.\n",
                "- **Navigation.** Select **Map** from the navigation to see traffic.\n",
                "- **Map.** Shows live connections across nodes.\n",
                "- **Hosts.** Navigate to Machines > VMs to filter guests.\n",
                "- **Hosts.** Open Standalone VMs to see your Libvirt guests.\n",
                "- **Monitoring.** Add a Push check for cron jobs.\n",
            ]:
                with self.subTest(bullet=bullet):
                    with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                        render_release_body.validate_release_notes_shape(
                            self._sample_notes("6.11.0-rc.1", bullet),
                            "6.11.0-rc.1",
                            feature_releases_path=held_reg,
                        )

            for target_ver in ("6.11.0-rc.1", "6.11.0"):
                safe = self._sample_notes(
                    target_ver,
                    "- **CLI topology.** Export connections with `pulse topology` over the API and map port bindings for ordinary VMs.\n"
                    "- **Networking.** Map port bindings by service to simplify reverse proxies.\n",
                )
                render_release_body.validate_release_notes_shape(
                    safe, target_ver, feature_releases_path=held_reg
                )
                for leak in [
                    "- **Search.** Map search now finds guests across clusters.\n",
                    "- **Filters.** Map's new filters let you find a guest by name.\n",
                    "- **Overview.** New in this release: Map search covers guests.\n",
                ]:
                    with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                        render_release_body.validate_release_notes_shape(
                            self._sample_notes(target_ver, leak),
                            target_ver,
                            feature_releases_path=held_reg,
                        )
                colon_summary = (
                    f"# Pulse v{target_ver}\n\n"
                    "New in this release: Map search covers guests.\n\n"
                    "## What's New\n\n"
                    "- **Updates.** Improved polling efficiency.\n"
                )
                with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                    render_release_body.validate_release_notes_shape(
                        colon_summary,
                        target_ver,
                        feature_releases_path=held_reg,
                    )

    def test_validation_status_block_cannot_hide_unavailable_feature_or_sit_after_rollback(self) -> None:
        import json as _json

        with tempfile.TemporaryDirectory() as tmp:
            reg = Path(tmp) / "featureReleases.json"
            reg.write_text(_json.dumps(self._sample_registry_dict()), encoding="utf-8")
            base_body = (
                "# Pulse v6.11.0-rc.1 Release Notes\n\n"
                "`v6.11.0-rc.1` improves alert delivery.\n\n"
                "## Highlights\n\n"
                "- Alerts: Faster notifications.\n\n"
                "## What's improved\n\n"
                "- **Alert delivery.** Faster webhook retries.\n\n"
                "## Install\n\nInstall text.\n\n"
                "## Roll back\n\nRollback text.\n"
            )
            injected_top = (
                "<!-- VALIDATION_STATUS_START -->\n"
                "## ✅ Release Asset Validation: PASSED\n\n"
                "Infrastructure Map is ready.\n"
                "<!-- VALIDATION_STATUS_END -->\n\n"
                + base_body
            )
            with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                render_release_body.validate_release_body_shape(
                    injected_top,
                    "6.11.0-rc.1",
                    expected_body=base_body,
                    feature_releases_path=reg,
                )

            injected_bottom = (
                base_body
                + "\n<!-- VALIDATION_STATUS_START -->\n"
                "## ✅ Release Asset Validation: PASSED\n"
                "<!-- VALIDATION_STATUS_END -->\n"
            )
            with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                render_release_body.validate_release_body_shape(
                    injected_bottom,
                    "6.11.0-rc.1",
                    expected_body=base_body,
                    feature_releases_path=reg,
                )

    def test_malformed_release_note_names_and_display_name_retention(self) -> None:
        import json as _json
        import sys

        with tempfile.TemporaryDirectory() as tmp:
            for label, payload in [
                ("null releaseNoteNames", {"f": {"name": "Cloud Companion", "stage": "preview", "guides": [], "releaseNoteNames": None}}),
                ("empty releaseNoteNames", {"f": {"name": "Cloud Companion", "stage": "preview", "guides": [], "releaseNoteNames": []}}),
                ("bad guide path", {"f": {"name": "Cloud Companion", "stage": "preview", "guides": ["../MAP.md"]}}),
                ("leading underscore guide", {"f": {"name": "Cloud Companion", "stage": "preview", "guides": ["_MAP.md"]}}),
                ("whitespace guide", {"f": {"name": "Cloud Companion", "stage": "preview", "guides": [" MAP.md "]}}),
                ("double dot guide", {"f": {"name": "Cloud Companion", "stage": "preview", "guides": ["MAP..md"]}}),
                ("empty name", {"f": {"name": "   ", "stage": "preview", "guides": []}}),
            ]:
                reg = Path(tmp) / f"{label.replace(' ', '_')}.json"
                reg.write_text(_json.dumps(payload), encoding="utf-8")
                with self.subTest(label=label):
                    with self.assertRaises(render_release_body.FeatureRegistryError):
                        render_release_body.validate_release_notes_shape(
                            self._sample_notes("6.11.0-rc.1", "- **Alerts.** Faster delivery.\n"),
                            "6.11.0-rc.1",
                            feature_releases_path=reg,
                        )

            # MAP.v2.md is valid under the shared filename rule; CLI exits 3 on registry errors vs 1 on notes errors.
            valid_v2 = Path(tmp) / "valid_v2.json"
            valid_v2.write_text(
                _json.dumps({"f": {"name": "Cloud Companion", "stage": "preview", "guides": ["MAP.v2.md"]}}),
                encoding="utf-8",
            )
            render_release_body.validate_release_notes_shape(
                self._sample_notes("6.11.0-rc.1", "- **Alerts.** Faster delivery.\n"),
                "6.11.0-rc.1",
                feature_releases_path=valid_v2,
            )
            notes_file = Path(tmp) / "notes.md"
            notes_file.write_text(self._sample_notes("6.11.0-rc.1", "- **Alerts.** Faster delivery.\n"), encoding="utf-8")
            bad_reg = Path(tmp) / "bad_cli.json"
            bad_reg.write_text(_json.dumps({"f": {"name": "X", "stage": "preview", "guides": ["_MAP.md"]}}), encoding="utf-8")
            proc = subprocess.run(
                [sys.executable, str(Path(__file__).resolve().with_name("render_release_body.py")),
                 "--version", "6.11.0-rc.1", "--validate-notes-file", str(notes_file),
                 "--feature-releases-file", str(bad_reg)],
                text=True, capture_output=True, check=False,
            )
            self.assertEqual(proc.returncode, 3)

            route_only = Path(tmp) / "route_only.json"
            route_only.write_text(_json.dumps(self._sample_registry_dict()), encoding="utf-8")
            with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                render_release_body.validate_release_notes_shape(
                    self._sample_notes("6.11.0-rc.1", "- **Settings.** Configure Cloud Companion easily.\n"),
                    "6.11.0-rc.1",
                    feature_releases_path=route_only,
                )

    def test_workflows_split_identity_verification_forward_registry_and_guard_asset_deletion(self) -> None:
        import json as _json
        import os
        import sys

        validate_yml = (Path(__file__).resolve().parents[2] / ".github/workflows/validate-release-assets.yml").read_text(encoding="utf-8")
        recover_yml = (Path(__file__).resolve().parents[2] / ".github/workflows/recover-release-activation.yml").read_text(encoding="utf-8")
        self.assertIn("--requires-feature-registry", validate_yml)
        self.assertIn("--requires-feature-registry", recover_yml)
        self.assertNotIn("2>/dev/null | base64 -d", validate_yml)
        self.assertNotIn("2>/dev/null | base64 -d", recover_yml)
        self.assertEqual(validate_yml.count("--validate-body-file"), 6)
        self.assertEqual(validate_yml.count('"${FEATURE_REGISTRY_ARGS[@]}"'), 6)
        create_yml = (Path(__file__).resolve().parents[2] / ".github/workflows/create-release.yml").read_text(encoding="utf-8")
        standalone_yml = (Path(__file__).resolve().parents[2] / ".github/workflows/validate-release-assets-standalone.yml").read_text(encoding="utf-8")
        # Finding #1: Reusable validator acquires NO concurrency lock (preventing caller/callee deadlock
        # with create-release.yml), while standalone entry points acquire the per-tag release lock.
        self.assertNotIn("\nconcurrency:", validate_yml)
        self.assertIn("group: release-v${{ github.event.inputs.version || github.ref || github.run_id }}", create_yml)
        self.assertIn("group: release-${{ inputs.tag || github.event.release.tag_name || github.run_id }}", standalone_yml)
        self.assertIn("uses: ./.github/workflows/validate-release-assets.yml", standalone_yml)
        # Identity verification runs in its own step (without continue-on-error) and gates quarantine & mutations.
        self.assertIn("id: release_identity", validate_yml)
        # Quarantine runs ONLY on failure_category == 'notes' (never on registry error exit 3 or operational crash).
        self.assertIn("steps.body_integrity.outputs.failure_category == 'notes'", validate_yml)
        # Finding #3: Fetch release feature registry runs AFTER release_identity outputs verified=true,
        # and Set commit status - Failure is AFTER both Fail the workflow and Fail malformed release body
        # so continue-on-error body failures (published release or draft registry/error) supersede green.
        self.assertLess(
            validate_yml.index("name: Verify release identity"),
            validate_yml.index("name: Fetch release feature registry"),
        )
        self.assertLess(
            validate_yml.index("name: Fail malformed release body"),
            validate_yml.index("name: Set commit status - Failure"),
        )
        self.assertIn(
            "name: Set commit status - Failure\n        if: failure() && steps.context.outputs.should_run == 'true' && steps.release_identity.outputs.verified == 'true'",
            validate_yml,
        )
        self.assertIn("failure() && steps.body_integrity.outcome == 'success' && steps.release_identity.outputs.verified == 'true' && steps.validate.outputs.validation_passed == 'false' && steps.validate.outputs.asset_mismatch == 'true'", validate_yml)
        # Finding #7: standalone manual dispatch does not offer an undownloadable cross-run manifest input.
        self.assertNotIn("candidate_manifest_artifact:\n        description:", standalone_yml)
        self.assertIn("candidate_manifest_artifact: ''", standalone_yml)
        self.assertNotIn("failure() || steps.validate.outputs.validation_passed == 'false'", validate_yml)
        # Asset cleanup binds to validated inventory, paginates, and reports cleanup_complete.
        self.assertIn("gh api --paginate --slurp", validate_yml)
        self.assertIn("gh api -X DELETE", validate_yml)
        self.assertIn("cleanup_complete=true", validate_yml)

        # Exercise the release_identity shell logic with a mocked gh binary for mismatched ID and stale draft flag.
        marker = "      - name: Verify release identity\n"
        start = validate_yml.index(marker)
        run_idx = validate_yml.index("        run: |\n", start) + len("        run: |\n")
        next_step = validate_yml.index("\n      - name: Fetch release feature registry", run_idx)
        raw_script = "\n".join(line[10:] for line in validate_yml[run_idx:next_step].splitlines())
        raw_script = raw_script.replace("${{ github.repository }}", "rcourtman/Pulse")

        for case, payload in [
            ("mismatched_id", {"id": 999, "tag_name": "v6.11.0-rc.1", "target_commitish": "a" * 40, "draft": True, "body": ""}),
            ("stale_draft_flag", {"id": 123, "tag_name": "v6.11.0-rc.1", "target_commitish": "a" * 40, "draft": False, "body": ""}),
        ]:
            with self.subTest(case=case), tempfile.TemporaryDirectory() as tmp:
                tdir = Path(tmp)
                gh_log = tdir / "gh.log"
                fake_gh = tdir / "gh"
                fake_gh.write_text(
                    f"#!/usr/bin/env bash\necho \"$*\" >> {gh_log}\n"
                    f"printf '%s\n' '{_json.dumps(payload)}'\n",
                    encoding="utf-8",
                )
                fake_gh.chmod(0o755)
                gh_out = tdir / "github_output"
                gh_out.write_text("", encoding="utf-8")
                env = {
                    **os.environ,
                    "PATH": f"{tdir}:{os.environ.get('PATH', '')}",
                    "RUNNER_TEMP": str(tdir),
                    "GITHUB_OUTPUT": str(gh_out),
                    "WORKFLOW_OUTPUT_1": "123",
                    "WORKFLOW_OUTPUT_2": "6.11.0-rc.1",
                    "WORKFLOW_OUTPUT_3": "v6.11.0-rc.1",
                    "WORKFLOW_OUTPUT_4": "a" * 40,
                    "WORKFLOW_OUTPUT_5": "true",
                }
                proc = subprocess.run(
                    ["bash", "-c", raw_script],
                    cwd=Path(__file__).resolve().parents[2],
                    env=env, text=True, capture_output=True, check=False,
                )
                self.assertNotEqual(proc.returncode, 0)
                self.assertNotIn("verified=true", gh_out.read_text(encoding="utf-8"))
                calls = gh_log.read_text(encoding="utf-8")
                self.assertNotIn("PATCH", calls)
                self.assertNotIn("DELETE", calls)

        # Exercise exit codes 1 (notes -> failure_category=notes) and 3 (registry -> failure_category=registry)
        # through the body_integrity step script.
        bi_marker = "      - name: Validate release body integrity\n"
        bi_start = validate_yml.index(bi_marker)
        bi_run = validate_yml.index("        run: |\n", bi_start) + len("        run: |\n")
        bi_next = validate_yml.index("\n      - name: Quarantine malformed release body", bi_run)
        bi_script = "\n".join(line[10:] for line in validate_yml[bi_run:bi_next].splitlines())

        with tempfile.TemporaryDirectory() as tmp:
            tdir = Path(tmp)
            bad_notes = tdir / "bad_notes.md"
            bad_notes.write_text(
                "# Pulse v6.11.0-rc.1 Release Notes\n\n`v6.11.0-rc.1`\n\n## What's improved\n\n"
                "- **Traffic.** Map now shows traffic.\n\n## Install\n\nInstall.\n\n## Roll back\n\nRoll back.\n",
                encoding="utf-8",
            )
            good_reg = tdir / "good.json"
            good_reg.write_text(
                _json.dumps({"infrastructureMap": {"name": "Map", "stage": "preview", "guides": ["MAP.md"]}}),
                encoding="utf-8",
            )
            bad_reg = tdir / "bad.json"
            bad_reg.write_text("{invalid json", encoding="utf-8")

            for label, body_path, reg_file, expected_rc, expected_cat in [
                ("notes_rejection", bad_notes, good_reg, 1, "failure_category=notes"),
                ("registry_error", bad_notes, bad_reg, 3, "failure_category=registry"),
                ("unreadable_body_crash", tdir, good_reg, 4, "failure_category=error"),
            ]:
                with self.subTest(body_integrity=label):
                    gh_out = tdir / f"out_{label}"
                    gh_out.write_text("", encoding="utf-8")
                    proc = subprocess.run(
                        ["bash", "-c", bi_script],
                        cwd=Path(__file__).resolve().parents[2],
                        env={
                            **os.environ,
                            "RUNNER_TEMP": str(tdir),
                            "GITHUB_OUTPUT": str(gh_out),
                            "WORKFLOW_OUTPUT_2": "6.11.0-rc.1",
                            "RELEASE_BODY_FILE": str(body_path),
                            "FEATURE_RELEASES_FILE": str(reg_file),
                        },
                        text=True, capture_output=True, check=False,
                    )
                    self.assertEqual(proc.returncode, expected_rc)
                    self.assertIn(expected_cat, gh_out.read_text(encoding="utf-8"))

        # Finding #3: existing tag resolving to SHA A while release target_commitish says SHA B must fail release_identity.
        with tempfile.TemporaryDirectory() as tmp:
            tdir = Path(tmp)
            sha_a = "a" * 40
            sha_b = "b" * 40
            fake_gh = tdir / "gh"
            fake_gh.write_text(
                "#!/usr/bin/env bash\n"
                "case \"$*\" in\n"
                "  */releases/123*) printf '%s\n' '"
                + _json.dumps({"id": 123, "tag_name": "v6.11.0-rc.1", "target_commitish": sha_b, "draft": True, "body": ""})
                + "' ;;\n"
                "  */commits/v6.11.0-rc.1*) printf '%s\n' '"
                + _json.dumps({"sha": sha_a})
                + "' ;;\n"
                "  *) exit 1 ;;\n"
                "esac\n",
                encoding="utf-8",
            )
            fake_gh.chmod(0o755)
            gh_out = tdir / "out"
            gh_out.write_text("", encoding="utf-8")
            proc = subprocess.run(
                ["bash", "-c", raw_script],
                cwd=Path(__file__).resolve().parents[2],
                env={
                    **os.environ,
                    "PATH": f"{tdir}:{os.environ.get('PATH', '')}",
                    "RUNNER_TEMP": str(tdir),
                    "GITHUB_OUTPUT": str(gh_out),
                    "WORKFLOW_OUTPUT_1": "123",
                    "WORKFLOW_OUTPUT_2": "6.11.0-rc.1",
                    "WORKFLOW_OUTPUT_3": "v6.11.0-rc.1",
                    "WORKFLOW_OUTPUT_4": sha_b,
                    "WORKFLOW_OUTPUT_5": "true",
                },
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(proc.returncode, 0)
            self.assertIn("disagrees with release target_commitish", proc.stderr)
            self.assertNotIn("verified=true", gh_out.read_text(encoding="utf-8"))

        # Exercise mutation-boundary TOCTOU guard: draft on initial GET, published on second GET -> zero PATCH/DELETE.
        for step_name, next_step_name, extra_env in [
            (
                "Quarantine malformed release body",
                "Download immutable candidate manifest",
                {"WORKFLOW_OUTPUT_1": "v6.11.0-rc.1", "WORKFLOW_OUTPUT_2": "a" * 40, "WORKFLOW_OUTPUT_3": "123"},
            ),
            (
                "Delete all release assets on failure",
                "Update release body - Failure",
                {"WORKFLOW_OUTPUT_1": "123", "WORKFLOW_OUTPUT_2": "v6.11.0-rc.1", "WORKFLOW_OUTPUT_3": "a" * 40},
            ),
        ]:
            with self.subTest(toctou_step=step_name), tempfile.TemporaryDirectory() as tmp:
                s_idx = validate_yml.index(f"      - name: {step_name}\n")
                r_idx = validate_yml.index("        run: |\n", s_idx) + len("        run: |\n")
                n_idx = validate_yml.index(f"\n      - name: {next_step_name}", r_idx)
                step_script = "\n".join(line[10:] for line in validate_yml[r_idx:n_idx].splitlines())
                step_script = step_script.replace("${{ github.repository }}", "rcourtman/Pulse")
                tdir = Path(tmp)
                gh_log = tdir / "gh.log"
                published_payload = _json.dumps(
                    {"id": 123, "tag_name": "v6.11.0-rc.1", "target_commitish": "a" * 40, "draft": False, "body": ""}
                )
                fake_gh = tdir / "gh"
                fake_gh.write_text(
                    f"#!/usr/bin/env bash\necho \"$*\" >> {gh_log}\n"
                    f"printf '%s\n' '{published_payload}'\n",
                    encoding="utf-8",
                )
                fake_gh.chmod(0o755)
                gh_out = tdir / "gh_out"
                gh_out.write_text("", encoding="utf-8")
                (tdir / "release-assets.json").write_text(
                    _json.dumps([[{"id": 10, "name": "a.tar.gz", "size": 5, "updated_at": "2026-12-01T00:00:00Z", "digest": "sha256:11"}]]),
                    encoding="utf-8",
                )
                proc = subprocess.run(
                    ["bash", "-c", step_script],
                    cwd=Path(__file__).resolve().parents[2],
                    env={
                        **os.environ,
                        "PATH": f"{tdir}:{os.environ.get('PATH', '')}",
                        "RUNNER_TEMP": str(tdir),
                        "GITHUB_OUTPUT": str(gh_out),
                        "GH_TOKEN": "tok",
                        **extra_env,
                    },
                    text=True, capture_output=True, check=False,
                )
                self.assertNotEqual(proc.returncode, 0)
                calls = gh_log.read_text(encoding="utf-8")
                self.assertNotIn("PATCH", calls)
                self.assertNotIn("DELETE", calls)

        # Findings #2 & #5: replacement asset uploaded after validation aborts with zero DELETEs,
        # and second DELETE failure leaves cleanup_complete=false (not reporting all assets deleted).
        del_idx = validate_yml.index("      - name: Delete all release assets on failure\n")
        del_run = validate_yml.index("        run: |\n", del_idx) + len("        run: |\n")
        del_next = validate_yml.index("\n      - name: Update release body - Failure", del_run)
        del_script = "\n".join(line[10:] for line in validate_yml[del_run:del_next].splitlines())
        del_script = del_script.replace("${{ github.repository }}", "rcourtman/Pulse")

        with tempfile.TemporaryDirectory() as tmp:
            tdir = Path(tmp)
            gh_log = tdir / "gh.log"
            gh_out = tdir / "gh_out"
            gh_out.write_text("", encoding="utf-8")
            validated_assets = [[{"id": 10, "name": "pulse.tar.gz", "size": 5, "updated_at": "2026-12-01T00:00:00Z", "digest": "sha256:old"}]]
            replaced_assets = [[{"id": 11, "name": "pulse.tar.gz", "size": 6, "updated_at": "2026-12-01T00:05:00Z", "digest": "sha256:new"}]]
            (tdir / "release-assets.json").write_text(_json.dumps(validated_assets), encoding="utf-8")
            draft_rel = _json.dumps({"id": 123, "tag_name": "v6.11.0-rc.1", "target_commitish": "a" * 40, "draft": True})
            fake_gh = tdir / "gh"
            fake_gh.write_text(
                f"#!/usr/bin/env bash\necho \"$*\" >> {gh_log}\n"
                "case \"$*\" in\n"
                f"  */releases/123/assets*) printf '%s\n' '{_json.dumps(replaced_assets)}' ;;\n"
                f"  */releases/123*) printf '%s\n' '{draft_rel}' ;;\n"
                "esac\n",
                encoding="utf-8",
            )
            fake_gh.chmod(0o755)
            proc = subprocess.run(
                ["bash", "-c", del_script],
                cwd=Path(__file__).resolve().parents[2],
                env={
                    **os.environ,
                    "PATH": f"{tdir}:{os.environ.get('PATH', '')}",
                    "RUNNER_TEMP": str(tdir),
                    "GITHUB_OUTPUT": str(gh_out),
                    "GH_TOKEN": "tok",
                    "WORKFLOW_OUTPUT_1": "123",
                    "WORKFLOW_OUTPUT_2": "v6.11.0-rc.1",
                    "WORKFLOW_OUTPUT_3": "a" * 40,
                },
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(proc.returncode, 0)
            self.assertNotIn("DELETE", gh_log.read_text(encoding="utf-8"))
            self.assertNotIn("cleanup_complete=true", gh_out.read_text(encoding="utf-8"))

        # Two assets where second DELETE fails -> cleanup_complete stays false.
        with tempfile.TemporaryDirectory() as tmp:
            tdir = Path(tmp)
            gh_log = tdir / "gh.log"
            gh_out = tdir / "gh_out"
            gh_out.write_text("", encoding="utf-8")
            two_assets = [[
                {"id": 10, "name": "a.tar.gz", "size": 5, "updated_at": "2026-12-01T00:00:00Z", "digest": "sha256:1"},
                {"id": 11, "name": "b.tar.gz", "size": 5, "updated_at": "2026-12-01T00:00:00Z", "digest": "sha256:2"},
            ]]
            (tdir / "release-assets.json").write_text(_json.dumps(two_assets), encoding="utf-8")
            draft_rel = _json.dumps({"id": 123, "tag_name": "v6.11.0-rc.1", "target_commitish": "a" * 40, "draft": True})
            fake_gh = tdir / "gh"
            fake_gh.write_text(
                f"#!/usr/bin/env bash\necho \"$*\" >> {gh_log}\n"
                "case \"$*\" in\n"
                f"  */releases/123/assets*) printf '%s\n' '{_json.dumps(two_assets)}' ;;\n"
                f"  */releases/123*) printf '%s\n' '{draft_rel}' ;;\n"
                "  *DELETE*/assets/10*) exit 0 ;;\n"
                "  *DELETE*/assets/11*) exit 1 ;;\n"
                "esac\n",
                encoding="utf-8",
            )
            fake_gh.chmod(0o755)
            proc = subprocess.run(
                ["bash", "-c", del_script],
                cwd=Path(__file__).resolve().parents[2],
                env={
                    **os.environ,
                    "PATH": f"{tdir}:{os.environ.get('PATH', '')}",
                    "RUNNER_TEMP": str(tdir),
                    "GITHUB_OUTPUT": str(gh_out),
                    "GH_TOKEN": "tok",
                    "WORKFLOW_OUTPUT_1": "123",
                    "WORKFLOW_OUTPUT_2": "v6.11.0-rc.1",
                    "WORKFLOW_OUTPUT_3": "a" * 40,
                },
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(proc.returncode, 0)
            self.assertNotIn("cleanup_complete=true", gh_out.read_text(encoding="utf-8"))
            self.assertIn("Automated asset cleanup did not complete.", validate_yml)
        # Finding #7: final Fail the workflow step also reflects cleanup_complete accurately.
        fail_idx = validate_yml.index("      - name: Fail the workflow\n")
        fail_run = validate_yml.index("        run: |\n", fail_idx) + len("        run: |\n")
        fail_next = validate_yml.index("\n      - name: Fail malformed release body", fail_run)
        fail_script = "\n".join(line[10:] for line in validate_yml[fail_run:fail_next].splitlines())
        partial_diag = subprocess.run(
            ["bash", "-c", fail_script],
            env={**os.environ, "IS_DRAFT": "true", "ASSET_MISMATCH": "true", "CLEANUP_COMPLETE": "false"},
            text=True, capture_output=True, check=False,
        )
        self.assertNotEqual(partial_diag.returncode, 0)
        self.assertIn("did not complete", partial_diag.stdout)
        self.assertNotIn("All validated draft assets were deleted", partial_diag.stdout)

        # Finding #6: Update release body - Success runs BEFORE Set commit status - Success.
        self.assertLess(
            validate_yml.index("      - name: Update release body - Success\n"),
            validate_yml.index("      - name: Set commit status - Success\n"),
        )
        # Finding #3: standalone wrapper passes an explicit Boolean for draft and optional version.
        self.assertIn("draft: ${{ github.event.release.draft == true || inputs.draft == true }}", standalone_yml)
        self.assertIn("version: ${{ inputs.version || '' }}", standalone_yml)
        # Simulate GitHub Actions expression evaluation for published edit and manual draft=true/false.
        for release_draft, input_draft, expected_bool in [
            (False, None, False),
            (True, None, True),
            (None, True, True),
            (None, False, False),
        ]:
            evaluated = (release_draft is True) or (input_draft is True)
            self.assertIs(evaluated, expected_bool)

        # Finding #2: unreadable manifest writes operational_error (asset_mismatch=false -> zero DELETEs)
        # and legacy curl uses --fail-with-body so HTTP errors fail download before validation.
        self.assertIn("curl --fail-with-body --silent --show-error -L", validate_yml)
        self.assertIn("steps.validate.outputs.asset_mismatch == 'true'", validate_yml)
        with tempfile.TemporaryDirectory() as tmp:
            tdir = Path(tmp)
            assets_file = tdir / "assets.json"
            assets_file.write_text("[]", encoding="utf-8")
            res_file = tdir / "res.json"
            proc = subprocess.run(
                [
                    sys.executable,
                    str(Path(__file__).resolve().parents[1] / "release_candidate_manifest.py"),
                    "verify-release",
                    "--manifest", str(tdir / "missing-manifest.json"),
                    "--assets-json", str(assets_file),
                    "--version", "6.11.0-rc.1",
                    "--source-sha", "a" * 40,
                    "--result-file", str(res_file),
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(proc.returncode, 0)
            self.assertEqual(_json.loads(res_file.read_text(encoding="utf-8"))["category"], "operational_error")

            # Finding #1: malformed checksum inside manifest is operational_error (NEVER asset_mismatch -> zero DELETEs).
            bad_manifest = tdir / "bad_manifest.json"
            bad_manifest.write_text(
                _json.dumps({
                    "schema_version": 1,
                    "version": "6.11.0-rc.1",
                    "tag": "v6.11.0-rc.1",
                    "source_sha": "a" * 40,
                    "assets": [{"name": "pulse.tar.gz", "size": 5, "sha256": "invalid"}],
                }),
                encoding="utf-8",
            )
            good_assets = tdir / "good_assets.json"
            good_assets.write_text(
                _json.dumps([{"id": 10, "name": "pulse.tar.gz", "size": 5, "updated_at": "2026-12-02T00:00:00Z", "digest": "sha256:" + "0" * 64}]),
                encoding="utf-8",
            )
            bad_res = tdir / "bad_res.json"
            proc_bad = subprocess.run(
                [
                    sys.executable,
                    str(Path(__file__).resolve().parents[1] / "release_candidate_manifest.py"),
                    "verify-release",
                    "--manifest", str(bad_manifest),
                    "--assets-json", str(good_assets),
                    "--version", "6.11.0-rc.1",
                    "--source-sha", "a" * 40,
                    "--result-file", str(bad_res),
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(proc_bad.returncode, 0)
            self.assertEqual(_json.loads(bad_res.read_text(encoding="utf-8"))["category"], "operational_error")

            # Confirmed digest mismatch against a valid manifest DOES emit asset_mismatch.
            valid_manifest = tdir / "valid_manifest.json"
            valid_manifest.write_text(
                _json.dumps({
                    "schema_version": 1,
                    "version": "6.11.0-rc.1",
                    "tag": "v6.11.0-rc.1",
                    "source_sha": "a" * 40,
                    "assets": [{"name": "pulse.tar.gz", "size": 5, "sha256": "f" * 64}],
                }),
                encoding="utf-8",
            )
            mismatch_res = tdir / "mismatch_res.json"
            proc_mm = subprocess.run(
                [
                    sys.executable,
                    str(Path(__file__).resolve().parents[1] / "release_candidate_manifest.py"),
                    "verify-release",
                    "--manifest", str(valid_manifest),
                    "--assets-json", str(good_assets),
                    "--version", "6.11.0-rc.1",
                    "--source-sha", "a" * 40,
                    "--result-file", str(mismatch_res),
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(proc_mm.returncode, 0)
            self.assertEqual(_json.loads(mismatch_res.read_text(encoding="utf-8"))["category"], "asset_mismatch")

            # Finding #1: incomplete GitHub asset metadata (null digest, missing size) and boolean
            # manifest size emit operational_error (NEVER asset_mismatch -> zero DELETEs).
            good_manifest = tdir / "good_manifest.json"
            good_manifest.write_text(
                _json.dumps({
                    "schema_version": 1,
                    "version": "6.11.0-rc.1",
                    "tag": "v6.11.0-rc.1",
                    "source_sha": "a" * 40,
                    "assets": [{"name": "pulse.tar.gz", "size": 5, "sha256": "0" * 64}],
                }),
                encoding="utf-8",
            )
            bool_manifest = tdir / "bool_manifest.json"
            bool_manifest.write_text(
                _json.dumps({
                    "schema_version": 1,
                    "version": "6.11.0-rc.1",
                    "tag": "v6.11.0-rc.1",
                    "source_sha": "a" * 40,
                    "assets": [{"name": "pulse.tar.gz", "size": True, "sha256": "0" * 64}],
                }),
                encoding="utf-8",
            )
            for label, mf_path, assets_payload in [
                ("null_digest", good_manifest, [{"name": "pulse.tar.gz", "size": 5, "digest": None}]),
                ("missing_size", good_manifest, [{"name": "pulse.tar.gz", "digest": "sha256:" + "0" * 64}]),
                ("bool_manifest_size", bool_manifest, [{"name": "pulse.tar.gz", "size": 1, "digest": "sha256:" + "0" * 64}]),
            ]:
                a_file = tdir / f"assets_{label}.json"
                r_file = tdir / f"res_{label}.json"
                a_file.write_text(_json.dumps(assets_payload), encoding="utf-8")
                p = subprocess.run(
                    [
                        sys.executable,
                        str(Path(__file__).resolve().parents[1] / "release_candidate_manifest.py"),
                        "verify-release",
                        "--manifest", str(mf_path),
                        "--assets-json", str(a_file),
                        "--version", "6.11.0-rc.1",
                        "--source-sha", "a" * 40,
                        "--result-file", str(r_file),
                    ],
                    text=True, capture_output=True, check=False,
                )
                self.assertNotEqual(p.returncode, 0, label)
                self.assertEqual(_json.loads(r_file.read_text(encoding="utf-8"))["category"], "operational_error", label)

            # Finding #2: editing a release-body visual screenshot link (removing or adding a URL)
            # emits body_visual_mismatch (NEVER asset_mismatch -> zero binary DELETEs).
            visual_name = "release-note-dashboard-now.png"
            assets_with_visual = tdir / "assets_with_visual.json"
            assets_with_visual.write_text(
                _json.dumps([
                    {"id": 10, "name": "pulse.tar.gz", "size": 5, "updated_at": "2026-12-02T00:00:00Z", "digest": "sha256:" + "0" * 64},
                    {"id": 11, "name": visual_name, "size": 128, "updated_at": "2026-12-02T00:00:00Z", "digest": "sha256:" + "1" * 64},
                ]),
                encoding="utf-8",
            )
            body_without_visual = tdir / "body_no_vis.md"
            body_without_visual.write_text("# Pulse v6.11.0-rc.1\n\nNo screenshots.\n", encoding="utf-8")
            body_with_visual = tdir / "body_with_vis.md"
            body_with_visual.write_text(
                f"# Pulse v6.11.0-rc.1\n\n![Shot](https://github.com/rcourtman/Pulse/releases/download/v6.11.0-rc.1/{visual_name})\n",
                encoding="utf-8",
            )
            for label, a_file, b_file in [
                ("removed_visual_url", assets_with_visual, body_without_visual),
                ("added_missing_visual_url", good_assets, body_with_visual),
            ]:
                r_file = tdir / f"res_{label}.json"
                p = subprocess.run(
                    [
                        sys.executable,
                        str(Path(__file__).resolve().parents[1] / "release_candidate_manifest.py"),
                        "verify-release",
                        "--manifest", str(good_manifest),
                        "--assets-json", str(a_file),
                        "--release-body-file", str(b_file),
                        "--repo", "rcourtman/Pulse",
                        "--version", "6.11.0-rc.1",
                        "--source-sha", "a" * 40,
                        "--result-file", str(r_file),
                    ],
                    text=True, capture_output=True, check=False,
                )
                self.assertNotEqual(p.returncode, 0, label)
                self.assertEqual(_json.loads(r_file.read_text(encoding="utf-8"))["category"], "body_visual_mismatch", label)

            # Mixed-inventory incomplete metadata cases (Round 9 Finding #1):
            two_manifest = tdir / "two_manifest.json"
            two_manifest.write_text(
                _json.dumps({
                    "schema_version": 1,
                    "version": "6.11.0-rc.1",
                    "tag": "v6.11.0-rc.1",
                    "source_sha": "a" * 40,
                    "assets": [
                        {"name": "pulse.tar.gz", "size": 5, "sha256": "0" * 64},
                        {"name": "checksums.txt", "size": 7, "sha256": "2" * 64},
                    ],
                }),
                encoding="utf-8",
            )
            extra_null_assets = tdir / "assets_extra_null.json"
            extra_null_assets.write_text(
                _json.dumps([
                    {"name": "pulse.tar.gz", "size": 5, "digest": "sha256:" + "0" * 64},
                    {"name": "unexpected.bin", "digest": None},
                ]),
                encoding="utf-8",
            )
            missing_and_null_assets = tdir / "assets_missing_and_null.json"
            missing_and_null_assets.write_text(
                _json.dumps([
                    {"name": "pulse.tar.gz", "size": 5, "digest": None},
                ]),
                encoding="utf-8",
            )

            # Workflow-level fixtures (Round 9 Findings #1, #3, #4):
            val_idx_w = validate_yml.index("      - name: Run validation script\n")
            val_run_w = validate_yml.index("        run: |\n", val_idx_w) + len("        run: |\n")
            val_next_w = validate_yml.index("\n      - name: Update release body - Success", val_run_w)
            val_script_w = "\n".join(line[10:] for line in validate_yml[val_run_w:val_next_w].splitlines())
            manifest_dir = tdir / "release-candidate-manifest"
            manifest_dir.mkdir(exist_ok=True)
            scripts_link = tdir / "scripts"
            if not scripts_link.exists():
                scripts_link.symlink_to(Path(__file__).resolve().parents[1])

            for label, mf_src, assets_src, body_src, exp_rc, exp_cat, exp_passed, exp_mismatch in [
                ("positive_control_ok", good_manifest, good_assets, body_without_visual, 0, "ok", "true", "false"),
                ("genuine_digest_mismatch", valid_manifest, good_assets, body_without_visual, 1, "asset_mismatch", "false", "true"),
                ("null_digest", good_manifest, tdir / "assets_null_digest.json", body_without_visual, 1, "operational_error", "false", "false"),
                ("missing_size", good_manifest, tdir / "assets_missing_size.json", body_without_visual, 1, "operational_error", "false", "false"),
                ("extra_null_metadata", good_manifest, extra_null_assets, body_without_visual, 1, "operational_error", "false", "false"),
                ("missing_binary_with_null_digest", two_manifest, missing_and_null_assets, body_without_visual, 1, "operational_error", "false", "false"),
                ("removed_visual_url", good_manifest, assets_with_visual, body_without_visual, 1, "body_visual_mismatch", "false", "false"),
                ("added_missing_visual_url", good_manifest, good_assets, body_with_visual, 1, "body_visual_mismatch", "false", "false"),
            ]:
                (manifest_dir / "release-candidate.json").write_text(
                    mf_src.read_text(encoding="utf-8"), encoding="utf-8"
                )
                (tdir / "release-assets.json").write_text(
                    assets_src.read_text(encoding="utf-8"), encoding="utf-8"
                )
                verified_body = tdir / "release-body.md"
                verified_body.write_text(
                    body_src.read_text(encoding="utf-8"), encoding="utf-8"
                )
                gh_out_w = tdir / f"gh_out_{label}"
                gh_out_w.write_text("", encoding="utf-8")
                pw = subprocess.run(
                    ["bash", "-c", val_script_w],
                    cwd=tdir,
                    env={
                        **os.environ,
                        "RUNNER_TEMP": str(tdir),
                        "GITHUB_OUTPUT": str(gh_out_w),
                        "CANDIDATE_MANIFEST_ARTIFACT": "release-candidate-manifest",
                        "WORKFLOW_OUTPUT_1": "6.11.0-rc.1",
                        "WORKFLOW_OUTPUT_2": "a" * 40,
                        "WORKFLOW_OUTPUT_3": "true",
                        "WORKFLOW_OUTPUT_4": "",
                        "RELEASE_BODY_FILE": str(verified_body),
                        "RELEASE_REPOSITORY": "rcourtman/Pulse",
                    },
                    text=True, capture_output=True, check=False,
                )
                self.assertEqual(pw.returncode, exp_rc, f"{label}: {pw.stdout}\n{pw.stderr}")
                res_payload = _json.loads((tdir / "asset-validation-result.json").read_text(encoding="utf-8"))
                self.assertEqual(res_payload["category"], exp_cat, label)
                out_text = gh_out_w.read_text(encoding="utf-8")
                self.assertIn(f"validation_passed={exp_passed}", out_text, label)
                self.assertIn(f"asset_mismatch={exp_mismatch}", out_text, label)

            # Finding #4: Legacy/standalone path (no manifest) ALSO validates visual sidecars!
            legacy_dir = tdir / "legacy_run"
            legacy_dir.mkdir(exist_ok=True)
            (legacy_dir / "scripts").mkdir(exist_ok=True)
            (legacy_dir / "scripts" / "release_candidate_manifest.py").symlink_to(
                Path(__file__).resolve().parents[1] / "release_candidate_manifest.py"
            )
            fake_val_sh = legacy_dir / "scripts" / "validate-release.sh"
            fake_val_sh.write_text("#!/usr/bin/env bash\nexit 0\n", encoding="utf-8")
            fake_val_sh.chmod(0o755)
            # Finding #4: wrong-repo URL, wrong-tag URL, and missing visual URL ALL emit
            # body_visual_mismatch (asset_mismatch=false) on BOTH manifest and legacy paths!
            body_wrong_repo = tdir / "body_wrong_repo.md"
            body_wrong_repo.write_text(
                f"# Pulse v6.11.0-rc.1\n\n![Shot](https://github.com/other/repo/releases/download/v6.11.0-rc.1/{visual_name})\n",
                encoding="utf-8",
            )
            body_wrong_tag = tdir / "body_wrong_tag.md"
            body_wrong_tag.write_text(
                f"# Pulse v6.11.0-rc.1\n\n![Shot](https://github.com/rcourtman/Pulse/releases/download/v6.10.0/{visual_name})\n",
                encoding="utf-8",
            )
            for label, assets_src, body_src in [
                ("manifest_wrong_repo", assets_with_visual, body_wrong_repo),
                ("manifest_wrong_tag", good_assets, body_wrong_tag),
            ]:
                (manifest_dir / "release-candidate.json").write_text(good_manifest.read_text(encoding="utf-8"), encoding="utf-8")
                (tdir / "release-assets.json").write_text(assets_src.read_text(encoding="utf-8"), encoding="utf-8")
                vb = tdir / "release-body.md"
                vb.write_text(body_src.read_text(encoding="utf-8"), encoding="utf-8")
                gh_out_wr = tdir / f"gh_out_{label}"
                gh_out_wr.write_text("", encoding="utf-8")
                pwr = subprocess.run(
                    ["bash", "-c", val_script_w],
                    cwd=tdir,
                    env={
                        **os.environ,
                        "RUNNER_TEMP": str(tdir),
                        "GITHUB_OUTPUT": str(gh_out_wr),
                        "CANDIDATE_MANIFEST_ARTIFACT": "release-candidate-manifest",
                        "WORKFLOW_OUTPUT_1": "6.11.0-rc.1",
                        "WORKFLOW_OUTPUT_2": "a" * 40,
                        "WORKFLOW_OUTPUT_3": "true",
                        "WORKFLOW_OUTPUT_4": "",
                        "RELEASE_BODY_FILE": str(vb),
                        "RELEASE_REPOSITORY": "rcourtman/Pulse",
                    },
                    text=True, capture_output=True, check=False,
                )
                self.assertNotEqual(pwr.returncode, 0, label)
                self.assertEqual(
                    _json.loads((tdir / "asset-validation-result.json").read_text(encoding="utf-8"))["category"],
                    "body_visual_mismatch",
                    label,
                )
                self.assertIn("asset_mismatch=false", gh_out_wr.read_text(encoding="utf-8"), label)

            for label, assets_src, body_src in [
                ("legacy_missing_visual", good_assets, body_with_visual),
                ("legacy_wrong_repo", assets_with_visual, body_wrong_repo),
                ("legacy_wrong_tag", good_assets, body_wrong_tag),
            ]:
                (tdir / "release-assets.json").write_text(assets_src.read_text(encoding="utf-8"), encoding="utf-8")
                vb = tdir / "release-body.md"
                vb.write_text(body_src.read_text(encoding="utf-8"), encoding="utf-8")
                gh_out_legacy_vis = tdir / f"gh_out_{label}"
                gh_out_legacy_vis.write_text("", encoding="utf-8")
                p_lv = subprocess.run(
                    ["bash", "-c", val_script_w],
                    cwd=legacy_dir,
                    env={
                        **os.environ,
                        "RUNNER_TEMP": str(tdir),
                        "GITHUB_OUTPUT": str(gh_out_legacy_vis),
                        "CANDIDATE_MANIFEST_ARTIFACT": "",
                        "WORKFLOW_OUTPUT_1": "6.11.0-rc.1",
                        "WORKFLOW_OUTPUT_2": "a" * 40,
                        "WORKFLOW_OUTPUT_3": "false",
                        "WORKFLOW_OUTPUT_4": "",
                        "RELEASE_BODY_FILE": str(vb),
                        "RELEASE_REPOSITORY": "rcourtman/Pulse",
                    },
                    text=True, capture_output=True, check=False,
                )
                self.assertNotEqual(p_lv.returncode, 0, label)
                self.assertEqual(
                    _json.loads((tdir / "asset-validation-result.json").read_text(encoding="utf-8"))["category"],
                    "body_visual_mismatch",
                    label,
                )
                self.assertIn("validation_passed=false", gh_out_legacy_vis.read_text(encoding="utf-8"), label)
                self.assertIn("asset_mismatch=false", gh_out_legacy_vis.read_text(encoding="utf-8"), label)

            # Round 11 Findings #3, #4, #5:
            # - compare-inventories rejects missing/duplicate/bool IDs, malformed paginated envelopes ([[asset], null]),
            #   and disappeared/replaced assets even when the body stayed identical!
            # - mixed-case GitHub.com host on wrong-repo or wrong-tag screenshot URL emits body_visual_mismatch.
            # - verify-release requires --repo when --release-body-file is provided; recover-release-activation passes --repo.
            manifest_cli = str(Path(__file__).resolve().parents[1] / "release_candidate_manifest.py")
            asset_10 = {"id": 10, "name": "healthy.tar.gz", "size": 5, "updated_at": "2026-12-02T00:00:00Z", "digest": "sha256:" + "0" * 64}
            asset_11 = {"id": 11, "name": "b.tar.gz", "size": 7, "updated_at": "2026-12-02T00:00:00Z", "digest": "sha256:" + "1" * 64}
            for label, exp_inv, act_inv in [
                ("missing_id_on_mismatched_binary", [asset_10, {"name": "mismatched.tar.gz", "size": 5, "updated_at": "2026-12-02T00:00:00Z", "digest": "sha256:" + "f" * 64}], [asset_10, {"name": "mismatched.tar.gz", "size": 5, "updated_at": "2026-12-02T00:00:00Z", "digest": "sha256:" + "f" * 64}]),
                ("duplicate_id", [asset_10, {**asset_11, "id": 10}], [asset_10, {**asset_11, "id": 10}]),
                ("bool_id", [{**asset_10, "id": True}], [{**asset_10, "id": True}]),
                ("malformed_null_page", [[asset_10]], [[asset_10], None]),
                ("disappeared_asset_same_body", [[asset_10, asset_11]], [[asset_10]]),
                ("missing_updated_at", [{**asset_10, "updated_at": None}], [{**asset_10, "updated_at": None}]),
                ("invalid_updated_at", [{**asset_10, "updated_at": "not-a-timestamp"}], [{**asset_10, "updated_at": "not-a-timestamp"}]),
                ("impossible_calendar_date", [{**asset_10, "updated_at": "2026-02-31T25:99:99Z"}], [{**asset_10, "updated_at": "2026-02-31T25:99:99Z"}]),
                ("invalid_tz_offset_60_min", [{**asset_10, "updated_at": "2026-11-30T12:00:00+00:60"}], [{**asset_10, "updated_at": "2026-11-30T12:00:00+00:60"}]),
                ("missing_digest", [{**asset_10, "digest": None}], [{**asset_10, "digest": None}]),
                ("invalid_digest", [{**asset_10, "digest": "sha256:bad"}], [{**asset_10, "digest": "sha256:bad"}]),
                ("malformed_dict_page", [[asset_10], {}], [[asset_10], {}]),
            ]:
                ef = tdir / f"inv_exp_{label}.json"
                af = tdir / f"inv_act_{label}.json"
                ef.write_text(_json.dumps(exp_inv), encoding="utf-8")
                af.write_text(_json.dumps(act_inv), encoding="utf-8")
                psel = subprocess.run(
                    [sys.executable, manifest_cli, "compare-inventories", "--expected", str(ef), "--actual", str(af), "--print-ids"],
                    text=True, capture_output=True, check=False,
                )
                self.assertNotEqual(psel.returncode, 0, label)
                self.assertEqual(psel.stdout.strip(), "", f"{label} must emit 0 IDs, got {psel.stdout!r}")

            ok_inv_file = tdir / "inv_ok.json"
            ok_inv_file.write_text(_json.dumps([[asset_10], [asset_11]]), encoding="utf-8")
            psel_ok = subprocess.run(
                [sys.executable, manifest_cli, "compare-inventories", "--expected", str(ok_inv_file), "--actual", str(ok_inv_file), "--print-ids"],
                text=True, capture_output=True, check=False,
            )
            self.assertEqual(psel_ok.returncode, 0, psel_ok.stderr)
            self.assertEqual(psel_ok.stdout.splitlines(), ["10", "11"])

            # Finding #5: GitHub.com mixed-case hostname + missing --repo check + recovery workflow passes --repo.
            body_upper_host_wrong_repo = tdir / "body_upper_host.md"
            body_upper_host_wrong_repo.write_text(
                f"# Pulse v6.11.0-rc.1\n\n![Shot](https://GitHub.com/other/repo/releases/download/v6.11.0-rc.1/{visual_name})\n",
                encoding="utf-8",
            )
            res_uh = tdir / "res_upper_host.json"
            p_uh = subprocess.run(
                [
                    sys.executable, manifest_cli, "verify-visuals",
                    "--assets-json", str(good_assets),
                    "--release-body-file", str(body_upper_host_wrong_repo),
                    "--version", "6.11.0-rc.1",
                    "--repo", "rcourtman/Pulse",
                    "--result-file", str(res_uh),
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(p_uh.returncode, 0)
            self.assertEqual(_json.loads(res_uh.read_text(encoding="utf-8"))["category"], "body_visual_mismatch")

            res_norepo = tdir / "res_norepo.json"
            p_norepo = subprocess.run(
                [
                    sys.executable, manifest_cli, "verify-release",
                    "--manifest", str(good_manifest),
                    "--assets-json", str(good_assets),
                    "--release-body-file", str(body_without_visual),
                    "--version", "6.11.0-rc.1",
                    "--source-sha", "a" * 40,
                    "--result-file", str(res_norepo),
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(p_norepo.returncode, 0)
            self.assertEqual(_json.loads(res_norepo.read_text(encoding="utf-8"))["category"], "operational_error")

            # Round 12 Finding #4: explicit :443 port (positive & wrong-repo controls) and root-relative URL
            body_port_ok = tdir / "body_port_ok.md"
            body_port_ok.write_text(
                f"# Pulse v6.11.0-rc.1\n\n![Shot](https://github.com:443/rcourtman/Pulse/releases/download/v6.11.0-rc.1/{visual_name})\n",
                encoding="utf-8",
            )
            res_pok = tdir / "res_port_ok.json"
            p_pok = subprocess.run(
                [
                    sys.executable, manifest_cli, "verify-visuals",
                    "--assets-json", str(assets_with_visual),
                    "--release-body-file", str(body_port_ok),
                    "--version", "6.11.0-rc.1",
                    "--repo", "rcourtman/Pulse",
                    "--result-file", str(res_pok),
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertEqual(p_pok.returncode, 0, p_pok.stderr)

            for label, bad_url in [
                ("explicit_port_wrong_repo", f"https://github.com:443/other/project/releases/download/v6.11.0-rc.1/{visual_name}"),
                ("root_relative_url", f"/other/project/releases/download/v6.11.0-rc.1/{visual_name}"),
                ("trailing_dot_inside_markdown_dest", f"https://github.com/rcourtman/Pulse/releases/download/v6.11.0-rc.1/{visual_name}."),
                ("overflow_port_65536", f"https://github.com:65536/rcourtman/Pulse/releases/download/v6.11.0-rc.1/{visual_name}"),
            ]:
                bf = tdir / f"body_{label}.md"
                bf.write_text(f"# Pulse v6.11.0-rc.1\n\n![Shot]({bad_url})\n", encoding="utf-8")
                rf = tdir / f"res_{label}.json"
                p_bad_url = subprocess.run(
                    [
                        sys.executable, manifest_cli, "verify-visuals",
                        "--assets-json", str(good_assets),
                        "--release-body-file", str(bf),
                        "--version", "6.11.0-rc.1",
                        "--repo", "rcourtman/Pulse",
                        "--result-file", str(rf),
                    ],
                    text=True, capture_output=True, check=False,
                )
                self.assertNotEqual(p_bad_url.returncode, 0, label)
                self.assertEqual(_json.loads(rf.read_text(encoding="utf-8"))["category"], "body_visual_mismatch", label)

            # Round 12 Finding #3: recover-release-activation passes unflattened paginated response to strict loader
            recover_yml = (Path(__file__).resolve().parents[2] / ".github/workflows/recover-release-activation.yml").read_text(encoding="utf-8")
            self.assertIn('--repo "${GITHUB_REPOSITORY}"', recover_yml)
            self.assertIn("--require-row-metadata", recover_yml)
            self.assertNotIn("| jq '[.[][]]' > \"${release_assets}\"", recover_yml)

            missing_meta_assets = tdir / "missing_meta_assets.json"
            missing_meta_assets.write_text(
                _json.dumps([{"name": "pulse.tar.gz", "size": 5, "digest": "sha256:" + "0" * 64}]),
                encoding="utf-8",
            )
            res_mm_meta = tdir / "res_missing_meta.json"
            p_mm_meta = subprocess.run(
                [
                    sys.executable, manifest_cli, "verify-release",
                    "--manifest", str(good_manifest),
                    "--assets-json", str(missing_meta_assets),
                    "--version", "6.11.0-rc.1",
                    "--source-sha", "a" * 40,
                    "--require-row-metadata",
                    "--result-file", str(res_mm_meta),
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(p_mm_meta.returncode, 0)
            self.assertEqual(_json.loads(res_mm_meta.read_text(encoding="utf-8"))["category"], "operational_error")

            upd_sec = validate_yml[validate_yml.index("name: Update release body - Success"):validate_yml.index("name: Set commit status - Success")]
            self.assertIn('--release-body-file "$NEW_BODY_FILE"', upd_sec)
            self.assertLess(
                upd_sec.index('--release-body-file "$NEW_BODY_FILE"'),
                upd_sec.index("-X PATCH"),
            )
            self.assertIn('--release-body-file "$ANNOTATED_BODY_FILE"', upd_sec)

            self.assertIn("recovered-release-assets.json", recover_yml)
            self.assertIn("recovered-release-body.md", recover_yml)
            self.assertIn('--allow-added-asset "release-activation.json=${expected_marker_digest}"', recover_yml)
            marker_asset = {
                "id": 99,
                "name": "release-activation.json",
                "size": 42,
                "updated_at": "2026-12-02T00:00:01Z",
                "digest": "sha256:" + "9" * 64,
            }
            exp_rec = tdir / "rec_exp.json"
            act_rec_ok = tdir / "rec_act_ok.json"
            act_rec_bad_marker = tdir / "rec_act_bad.json"
            exp_rec.write_text(_json.dumps([[asset_10]]), encoding="utf-8")
            act_rec_ok.write_text(_json.dumps([[asset_10, marker_asset]]), encoding="utf-8")
            act_rec_bad_marker.write_text(_json.dumps([[asset_10, {**marker_asset, "digest": "sha256:" + "8" * 64}]]), encoding="utf-8")
            p_rec_ok = subprocess.run(
                [
                    sys.executable, manifest_cli, "compare-inventories",
                    "--expected", str(exp_rec), "--actual", str(act_rec_ok),
                    "--allow-added-asset", f"release-activation.json={'sha256:' + '9' * 64}",
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertEqual(p_rec_ok.returncode, 0, p_rec_ok.stderr)
            p_rec_bad = subprocess.run(
                [
                    sys.executable, manifest_cli, "compare-inventories",
                    "--expected", str(exp_rec), "--actual", str(act_rec_bad_marker),
                    "--allow-added-asset", f"release-activation.json={'sha256:' + '9' * 64}",
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(p_rec_bad.returncode, 0)

            vis_url = f"https://github.com/rcourtman/Pulse/releases/download/v6.11.0-rc.1/{visual_name}"
            for label, hidden_body in [
                ("html_comment", f"# Pulse v6.11.0-rc.1\n\n<!-- ![Shot]({vis_url}) -->\n"),
                ("fenced_code", f"# Pulse v6.11.0-rc.1\n\n```md\n![Shot]({vis_url})\n```\n"),
                ("unused_ref_def", f"# Pulse v6.11.0-rc.1\n\nNo image here.\n\n[shot]: {vis_url}\n"),
                ("indented_code_block", f"# Pulse v6.11.0-rc.1\n\n    ![Shot]({vis_url})\n"),
                ("indented_after_heading", f"# Pulse v6.11.0-rc.1\n    ![Shot]({vis_url})\n"),
            ]:
                hb = tdir / f"body_{label}.md"
                hb.write_text(hidden_body, encoding="utf-8")
                hr = tdir / f"res_{label}.json"
                ph = subprocess.run(
                    [
                        sys.executable, manifest_cli, "verify-visuals",
                        "--assets-json", str(assets_with_visual),
                        "--release-body-file", str(hb),
                        "--version", "6.11.0-rc.1",
                        "--repo", "rcourtman/Pulse",
                        "--result-file", str(hr),
                    ],
                    text=True, capture_output=True, check=False,
                )
                self.assertNotEqual(ph.returncode, 0, label)
                self.assertEqual(_json.loads(hr.read_text(encoding="utf-8"))["category"], "body_visual_mismatch", label)

            used_ref_body = tdir / "body_used_ref.md"
            used_ref_body.write_text(
                f"# Pulse v6.11.0-rc.1\n\n![Dashboard][shot]\n\n[shot]: {vis_url}\n",
                encoding="utf-8",
            )
            p_used = subprocess.run(
                [
                    sys.executable, manifest_cli, "verify-visuals",
                    "--assets-json", str(assets_with_visual),
                    "--release-body-file", str(used_ref_body),
                    "--version", "6.11.0-rc.1",
                    "--repo", "rcourtman/Pulse",
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertEqual(p_used.returncode, 0, p_used.stderr)

            # Round 16 Finding #4 positive control: 4-space-indented image after blank line INSIDE a list item PASSES!
            list_img_body = tdir / "body_list_img.md"
            list_img_body.write_text(
                f"# Pulse v6.11.0-rc.1\n\n- Screenshot\n\n    ![Dashboard]({vis_url})\n",
                encoding="utf-8",
            )
            p_list_img = subprocess.run(
                [
                    sys.executable, manifest_cli, "verify-visuals",
                    "--assets-json", str(assets_with_visual),
                    "--release-body-file", str(list_img_body),
                    "--version", "6.11.0-rc.1",
                    "--repo", "rcourtman/Pulse",
                ],
                text=True, capture_output=True, check=False,
            )
            self.assertEqual(p_list_img.returncode, 0, p_list_img.stderr)

            # Round 16 Findings #5 & #6: use fixture registry (NEVER production featureReleases.json!)
            # so approved Stage 5 promotions never break tests; test all link variants (nested brackets,
            # raw HTML <a href>, parenthesized titles, multi-line ref def in a valid body) with exact
            # held-feature error assertion AND released-stage positive control!
            fixture_preview_reg = tdir / "fixture_preview_reg.json"
            fixture_released_reg = tdir / "fixture_released_reg.json"
            base_fixture = {
                "infrastructureMap": {
                    "name": "Map",
                    "stage": "preview",
                    "approval": "Richard, 2026-11-24: ok",
                    "guides": ["MAP.md"],
                    "releaseNoteNames": ["Infrastructure Map", "/map"],
                }
            }
            fixture_preview_reg.write_text(_json.dumps(base_fixture), encoding="utf-8")
            fixture_released_reg.write_text(
                _json.dumps({"infrastructureMap": {**base_fixture["infrastructureMap"], "stage": "released"}}),
                encoding="utf-8",
            )
            link_cases = [
                ("relative_route", self._sample_notes("6.11.0-rc.1", "- **Navigation.** [open](../../map) from settings.\n"), "unavailable route"),
                ("encoded_guide", self._sample_notes("6.11.0-rc.1", "- **Docs.** [reference](../%4dAP) for setup.\n"), "MAP.md"),
                ("paren_title", self._sample_notes("6.11.0-rc.1", "- **Docs.** [guide](../MAP (Guide)) for setup.\n"), "MAP.md"),
                ("nested_brackets", self._sample_notes("6.11.0-rc.1", "- **Docs.** [read [guide]](../MAP) for setup.\n"), "MAP.md"),
                ("html_anchor", self._sample_notes("6.11.0-rc.1", '- **Docs.** <a href="../MAP">guide</a> for setup.\n'), "MAP.md"),
                (
                    "multiline_ref_def",
                    "# Pulse v6.11.0-rc.1 Release Notes\n\nSee [docs][shot].\n\n[shot]:\n  ../MAP\n\n## What's improved\n\n- **API.** Improved polling efficiency.\n",
                    "MAP.md",
                ),
            ]
            for label, body_text, expected_err in link_cases:
                with self.assertRaisesRegex(render_release_body.ReleaseBodyIntegrityError, expected_err, msg=label):
                    render_release_body.validate_release_notes_shape(
                        body_text, "6.11.0-rc.1", feature_releases_path=fixture_preview_reg
                    )
                # Released-stage positive control: every single case MUST pass once stage == 'released'!
                render_release_body.validate_release_notes_shape(
                    body_text, "6.11.0-rc.1", feature_releases_path=fixture_released_reg
                )

            # Round 16 Findings #1, #2, #3:
            # - Recovery downloads source run's validated-release-snapshot artifact & derives expected_prerelease from VERSION.
            # - Both create-release & recover-release-activation compute expected_marker_digest BEFORE upload and pipe
            #   `gh api --paginate --slurp` to standalone `jq -r --arg d` (never `gh api --jq --arg`!).
            self.assertIn("name: validated-release-snapshot-${{ steps.context.outputs.tag }}", validate_yml)
            self.assertIn("name: validated-release-snapshot-${{ needs.prepare.outputs.tag }}", create_yml)
            self.assertIn('snapshot_artifact="validated-release-snapshot-${TAG}"', recover_yml)
            self.assertIn('expected_prerelease="true"', recover_yml)
            self.assertNotIn("--jq --arg", create_yml)
            self.assertNotIn("--jq --arg", recover_yml)
            self.assertLess(
                create_yml.index('expected_marker_digest="sha256:'),
                create_yml.index('gh release upload "${TAG}"'),
            )
            self.assertLess(
                recover_yml.index('expected_marker_digest="sha256:'),
                recover_yml.index('gh release upload "${TAG}"'),
            )
            self.assertIn('trap \'rc=$?; compensate_uncommitted_activation; exit $rc\' EXIT', create_yml)
            self.assertIn('trap \'rc=$?; compensate_uncommitted_activation; exit $rc\' EXIT', recover_yml)
            self.assertLess(
                recover_yml.index("stable_patch.py activation-check"),
                recover_yml.index("Draft release body changed after recovery verification"),
            )
            self.assertLess(
                recover_yml.index("Draft release body changed after recovery verification"),
                recover_yml.index('-X PATCH --input "${publish_payload}"'),
            )
            self.assertLess(
                create_yml.index("stable_patch.py activation-check"),
                create_yml.index("Draft release body changed after asset validation"),
            )
            self.assertLess(
                create_yml.index("Draft release body changed after asset validation"),
                create_yml.index('-X PATCH --input "$publish_payload"'),
            )

            # Extract and run the ACTUAL compensate_uncommitted_activation function from recover-release-activation.yml
            # with a realistic stub `gh` that rejects `--jq` + `--arg` and returns paginated JSON containing both
            # a matching digest (id=42) and a non-matching digest (id=99)!
            c_start = recover_yml.index("          compensate_uncommitted_activation() {\n")
            c_end = recover_yml.index("          trap 'rc=$?; compensate_uncommitted_activation; exit $rc' EXIT\n", c_start)
            actual_comp_fn = "\n".join(line[10:] for line in recover_yml[c_start:c_end].splitlines())
            comp_test_dir = tdir / "comp_test"
            comp_test_dir.mkdir(exist_ok=True)
            del_log = comp_test_dir / "deleted.log"
            matching_digest = "sha256:" + "9" * 64
            other_digest = "sha256:" + "8" * 64
            assets_pages = _json.dumps([
                [
                    {"id": 99, "name": "release-activation.json", "digest": other_digest},
                    {"id": 42, "name": "release-activation.json", "digest": matching_digest},
                ]
            ])
            fake_gh_comp = comp_test_dir / "gh"
            fake_gh_comp.write_text(
                f"""#!/usr/bin/env bash
for arg in "$@"; do
  if [[ "$arg" == "--arg" ]]; then
    echo "gh api does not accept --arg" >&2
    exit 2
  fi
done
if [[ "$1" == "api" && "$2" == "--paginate" && "$3" == "--slurp" ]]; then
  printf '%s\n' '{assets_pages}'
  exit 0
fi
if [[ "$1" == "api" && "$2" == "-X" && "$3" == "DELETE" ]]; then
  echo "$4" >> "{del_log}"
  exit 0
fi
exit 0
""",
                encoding="utf-8",
            )
            fake_gh_comp.chmod(0o755)
            comp_script = f"""
set -euo pipefail
export PATH="{comp_test_dir}:$PATH"
GITHUB_REPOSITORY="rcourtman/Pulse"
RELEASE_ID="123"
TAG="v6.11.0-rc.1"
quarantine_payload="/dev/null"
activated=false
committed=false
marker_staged=true
expected_marker_digest="{matching_digest}"
{actual_comp_fn}
trap 'rc=$?; compensate_uncommitted_activation; exit $rc' EXIT
exit 1
"""
            p_comp = subprocess.run(["bash", "-c", comp_script], text=True, capture_output=True, check=False)
            self.assertEqual(p_comp.returncode, 1)
            deleted = del_log.read_text(encoding="utf-8").splitlines()
            self.assertEqual(deleted, ["repos/rcourtman/Pulse/releases/assets/42"])
            self.assertIn("compare-inventories", validate_yml)
            download_sec = validate_yml[validate_yml.index("name: Download all release assets"):validate_yml.index("name: Install Docker")]
            self.assertIn('$RUNNER_TEMP/release-assets.json', download_sec)
            self.assertNotIn("gh api --paginate", download_sec)

            # Round 12 Finding #2: Set commit status - Success verifies live release identity & body
            # for BOTH drafts (against ANNOTATED_BODY_FILE) and published releases (against RELEASE_BODY_FILE).
            fetch_sec = validate_yml[validate_yml.index("name: Fetch release asset metadata"):validate_yml.index("name: Download all release assets")]
            self.assertNotIn("release-body.md", fetch_sec)
            self.assertIn('VERIFIED_BODY_FILE="${RUNNER_TEMP}/release-body.md"', validate_yml)
            self.assertIn('cmp -s "$CURRENT_BODY_FILE" "${RELEASE_BODY_FILE}"', validate_yml)
            self.assertIn('ANNOTATED_BODY_FILE="${RUNNER_TEMP}/annotated-release-body.md"', validate_yml)
            self.assertIn('cmp -s "$LIVE_BODY" "${EXPECTED_BODY_FILE}"', validate_yml)
            self.assertIn("Release body changed after structural and visual validation", validate_yml)

            # Finding #3: verify step-ordering & status-superseding semantics for same-SHA reruns:
            # (a) published release with malformed body (body_integrity continue-on-error fails ->
            #     Quarantine skipped -> Fail malformed release body fails -> failure() is true ->
            #     Set commit status - Failure runs and posts failure with "Release body integrity failed"),
            # (b) draft release with registry error (Quarantine skipped -> Fail malformed release body fails ->
            #     Set commit status - Failure runs),
            # (c) Fetch release feature registry fails after release_identity outputs verified=true ->
            #     Set commit status - Failure runs.
            step_names = [
                line.split("name:", 1)[1].strip()
                for line in validate_yml.splitlines()
                if line.startswith("      - name:")
            ]
            idx_ident = step_names.index("Verify release identity")
            idx_reg = step_names.index("Fetch release feature registry")
            idx_body = step_names.index("Validate release body integrity")
            idx_fail_wf = step_names.index("Fail the workflow")
            idx_fail_body = step_names.index("Fail malformed release body")
            idx_status_fail = step_names.index("Set commit status - Failure")
            self.assertLess(idx_ident, idx_reg)
            self.assertLess(idx_reg, idx_body)
            self.assertLess(idx_fail_wf, idx_status_fail)
            self.assertLess(idx_fail_body, idx_status_fail)
            self.assertEqual(idx_status_fail, len(step_names) - 1)
            self.assertIn('"description": "Release body integrity failed"', validate_yml[validate_yml.index("name: Set commit status - Failure"):])

            # Finding #2: legacy path (no manifest) with unavailable validator (exit 127) sets asset_mismatch=false.
            val_idx = validate_yml.index("      - name: Run validation script\n")
            val_run = validate_yml.index("        run: |\n", val_idx) + len("        run: |\n")
            val_next = validate_yml.index("\n      - name: Update release body - Success", val_run)
            val_script = "\n".join(line[10:] for line in validate_yml[val_run:val_next].splitlines())
            gh_out_leg = tdir / "gh_out_leg"
            gh_out_leg.write_text("", encoding="utf-8")
            proc_leg = subprocess.run(
                ["bash", "-c", val_script],
                cwd=tdir,
                env={
                    **os.environ,
                    "RUNNER_TEMP": str(tdir),
                    "GITHUB_OUTPUT": str(gh_out_leg),
                    "CANDIDATE_MANIFEST_ARTIFACT": "",
                    "WORKFLOW_OUTPUT_1": "6.11.0-rc.1",
                    "WORKFLOW_OUTPUT_2": "a" * 40,
                    "WORKFLOW_OUTPUT_3": "false",
                    "WORKFLOW_OUTPUT_4": "",
                },
                text=True, capture_output=True, check=False,
            )
            self.assertNotEqual(proc_leg.returncode, 0)
            self.assertIn("asset_mismatch=false", gh_out_leg.read_text(encoding="utf-8"))

    def test_conflicting_checkout_and_release_registries_through_annotation_step(self) -> None:
        import json as _json

        with tempfile.TemporaryDirectory() as tmp:
            checkout_reg = Path(tmp) / "checkout-featureReleases.json"
            checkout_reg.write_text(
                _json.dumps(
                    {
                        "infrastructureMap": {
                            "name": "Map",
                            "stage": "preview",
                            "approval": "Richard, 2026-11-24: fixture go",
                            "guides": ["MAP.md"],
                            "releaseNoteNames": ["Infrastructure Map", "/map"],
                        }
                    }
                ),
                encoding="utf-8",
            )
            release_reg = Path(tmp) / "release-featureReleases.json"
            release_reg.write_text(
                _json.dumps(
                    {
                        "infrastructureMap": {
                            "name": "Map",
                            "stage": "released",
                            "approval": "Richard, 2026-12-10: fixture go",
                            "guides": ["MAP.md"],
                            "releaseNoteNames": ["Infrastructure Map", "/map"],
                        }
                    }
                ),
                encoding="utf-8",
            )
            clean_body = (
                "# Pulse v6.11.0-rc.1 Release Notes\n\n"
                "`v6.11.0-rc.1` enables Infrastructure Map in release candidates.\n\n"
                "## Highlights\n\n"
                "- Infrastructure Map: Now available in release candidates.\n\n"
                "## What's improved\n\n"
                "- **Infrastructure Map.** Open /map to view your topology.\n\n"
                "## Install\n\nInstall text.\n\n"
                "## Roll back\n\nRollback text.\n"
            )
            annotated = (
                "<!-- VALIDATION_STATUS_START -->\n"
                "## ✅ Release Asset Validation: PASSED\n\n"
                "All required assets present ✓\n"
                "<!-- VALIDATION_STATUS_END -->\n\n"
                + clean_body
            )
            # Checkout registry still holding Map in preview rejects the notes.
            with self.assertRaises(render_release_body.ReleaseBodyIntegrityError):
                render_release_body.validate_release_body_shape(
                    annotated, "6.11.0-rc.1", feature_releases_path=checkout_reg
                )
            # Release commit's persisted registry where Map is released passes both clean and annotated checks.
            cleaned = render_release_body.validate_release_body_shape(
                clean_body, "6.11.0-rc.1", feature_releases_path=release_reg
            )
            render_release_body.validate_release_body_shape(
                annotated,
                "6.11.0-rc.1",
                expected_body=cleaned,
                feature_releases_path=release_reg,
            )


if __name__ == "__main__":
    unittest.main()
