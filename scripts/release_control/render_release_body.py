#!/usr/bin/env python3
"""Render a publish-safe GitHub release body from the current RC packet."""

from __future__ import annotations

import argparse
import ipaddress
import json
import posixpath
import re
import sys
from pathlib import Path
from urllib.parse import unquote, urlsplit


class ReleaseBodyIntegrityError(ValueError):
    """Raised when release-note Markdown is not safe to publish."""


class FeatureRegistryError(ReleaseBodyIntegrityError):
    """Raised when featureReleases.json is missing, unreadable, or malformed."""


_VALIDATION_STATUS_BLOCK_RE = re.compile(
    r"(?:^|\n)<!-- VALIDATION_STATUS_START -->.*?"
    r"<!-- VALIDATION_STATUS_END -->(?:\n{0,2}|$)",
    re.DOTALL,
)

_HIGHLIGHTS_HEADING_RE = re.compile(r"^(#{2,6})[ \t]+Highlights[ \t]*$", re.IGNORECASE)
_HIGHLIGHT_BULLET_RE = re.compile(r"^-[ \t]+(.+)$")
_CUSTOMER_SECTION_HEADINGS = {
    "what's improved",
    "what’s improved",
    "fixes",
    "before you upgrade",
    "known issues",
}
_CUSTOMER_CHANGE_GROUPS = {
    "alerts and notifications", "disks and storage",
    "proxmox, pbs and backups", "truenas, vsphere and docker",
    "install, updates and agents", "updates and agents",
    "pulse pro, ai and hosted", "monitoring and service health",
    "security", "other improvements",
}
_INTERNAL_RELEASE_LANGUAGE_RE = re.compile(
    r"\b(?:"
    r"readiness assertions?"
    r"|release gates?"
    r"|candidate cutoff"
    r"|exact-sha"
    r"|immutable (?:release )?candidate"
    r"|promotion channel"
    r"|completion state"
    r"|lane follow-?ups?"
    r"|artifact identity"
    r"|self-contained checks"
    r")\b",
    re.IGNORECASE,
)
_CUSTOMER_FORMAT_MINIMUM = (6, 4, 0)
_CUSTOMER_FORMAT_EXEMPTIONS = {"6.4.0-rc.1"}
_ISSUE_REFERENCE_RE = re.compile(
    r"(?:"
    r"(?<![A-Za-z0-9])#[0-9]+\b"
    r"|\b[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+#[0-9]+\b"
    r"|\bGH-[0-9]+\b"
    r"|https?://(?:www\.)?github\.com/[^/\s]+/[^/\s]+/(?:issues|pull)/[0-9]+\b"
    r")",
    re.IGNORECASE,
)
_MAX_HIGHLIGHT_ITEMS = 3
_MAX_HIGHLIGHT_LENGTH = 140
_MAX_CUSTOMER_FIX_ITEMS = 12
_MAX_CUSTOMER_ITEM_LENGTH = 260
_MAX_CUSTOMER_SUMMARY_LENGTH = 600
_DEFAULT_FEATURE_RELEASES_PATH = (
    Path(__file__).resolve().parents[2]
    / "frontend-modern"
    / "src"
    / "utils"
    / "featureReleases.json"
)
_PREVIEW_ALPHA_BETA_RE = re.compile(r"-(alpha|beta)\.[1-9][0-9]*$", re.IGNORECASE)
_UNAVAILABLE_FEATURE_MINIMUM_CORE = (6, 10, 0)


def _normalize_newlines(text: str) -> str:
    return text.replace("\r\n", "\n").replace("\r", "\n")


def _canonical_body(text: str) -> str:
    return _normalize_newlines(text).rstrip("\n") + "\n"


def _find_inline_markdown_markers(text: str) -> list[str]:
    markers: list[str] = []
    for line_number, line in enumerate(_normalize_newlines(text).splitlines(), start=1):
        heading_markers = re.finditer(r"#{2,6}[ \t]+\S", line)
        if any(match.start() != 0 for match in heading_markers):
            markers.append(f"inline heading marker on line {line_number}")
        fence_markers = re.finditer(r"```(?:[A-Za-z0-9_-]+)?", line)
        if any(match.start() != 0 for match in fence_markers):
            markers.append(f"inline code-fence marker on line {line_number}")
    return markers


def _highlight_items(text: str) -> list[str] | None:
    """Return the optional in-app Highlights list after validating its shape."""

    lines = _normalize_newlines(text).splitlines()
    headings: list[tuple[int, int]] = []
    for index, line in enumerate(lines):
        match = _HIGHLIGHTS_HEADING_RE.fullmatch(line.strip())
        if match:
            headings.append((index, len(match.group(1))))

    if not headings:
        return None
    if len(headings) > 1:
        raise ReleaseBodyIntegrityError(
            "release notes must contain at most one Highlights section"
        )

    start_index, start_level = headings[0]
    section_lines: list[str] = []
    for line in lines[start_index + 1 :]:
        heading = re.fullmatch(r"(#{1,6})[ \t]+\S.*", line.strip())
        if heading and len(heading.group(1)) <= start_level:
            break
        section_lines.append(line)

    items: list[str] = []
    for line in section_lines:
        if not line.strip():
            continue
        bullet = _HIGHLIGHT_BULLET_RE.fullmatch(line)
        if bullet:
            items.append(bullet.group(1).strip())
            continue
        if line[:1].isspace() and items and not line.lstrip().startswith(("- ", "* ", "+ ")):
            items[-1] = f"{items[-1]} {line.strip()}"
            continue
        raise ReleaseBodyIntegrityError(
            "Highlights must be a flat list of short plain-text bullets"
        )

    if not items:
        raise ReleaseBodyIntegrityError("Highlights must contain at least one bullet")
    if len(items) > _MAX_HIGHLIGHT_ITEMS:
        raise ReleaseBodyIntegrityError(
            f"Highlights may contain at most {_MAX_HIGHLIGHT_ITEMS} bullets"
        )

    for item in items:
        if len(item) > _MAX_HIGHLIGHT_LENGTH:
            raise ReleaseBodyIntegrityError(
                "each Highlights bullet must be "
                f"{_MAX_HIGHLIGHT_LENGTH} characters or fewer"
            )
        if (
            "`" in item
            or "*" in item
            or "_" in item
            or re.search(r"!?\[[^\]]+\]\([^\)]+\)", item)
            or re.search(r"<[^>]+>", item)
            or _ISSUE_REFERENCE_RE.search(item)
        ):
            raise ReleaseBodyIntegrityError(
                "Highlights bullets must use plain text without links, code, HTML, "
                "or issue references"
            )

    return items


def _release_core(version: str) -> tuple[int, int, int] | None:
    match = re.fullmatch(
        r"v?(\d+)\.(\d+)\.(\d+)(?:-(?:rc|alpha|beta)\.\d+)?",
        version,
        re.IGNORECASE,
    )
    if not match:
        return None
    return tuple(int(match.group(index)) for index in range(1, 4))


def _requires_customer_facing_standard(version: str) -> bool:
    normalized = version.lower().removeprefix("v")
    if normalized in _CUSTOMER_FORMAT_EXEMPTIONS:
        return False
    core = _release_core(normalized)
    return core is not None and core >= _CUSTOMER_FORMAT_MINIMUM


def _requires_single_change_list(version: str) -> bool:
    """Return whether fixes must be folded into the one customer outcome list."""

    normalized = version.lower().removeprefix("v")
    core = _release_core(normalized)
    if core is None or core < (6, 4, 0):
        return False
    if core > (6, 4, 0):
        return True

    rc_match = re.fullmatch(r"6\.4\.0-rc\.(\d+)", normalized)
    return rc_match is None or int(rc_match.group(1)) >= 6


def _requires_plain_release_punctuation(version: str) -> bool:
    """Apply the punctuation rule after the already-published v6.4 RC packets."""

    normalized = version.lower().removeprefix("v")
    core = _release_core(normalized)
    if core is None or core < (6, 4, 0):
        return False
    if core > (6, 4, 0):
        return True
    rc_match = re.fullmatch(r"6\.4\.0-rc\.(\d+)", normalized)
    return rc_match is None or int(rc_match.group(1)) >= 7


def _section_lines(text: str, heading_index: int) -> list[str]:
    lines = _normalize_newlines(text).splitlines()
    section: list[str] = []
    for line in lines[heading_index + 1 :]:
        if re.fullmatch(r"##[ \t]+\S.*", line):
            break
        section.append(line)
    return section


def _flat_bullet_items(lines: list[str], section_name: str) -> list[str]:
    items: list[str] = []
    for line in lines:
        if not line.strip():
            continue
        bullet = _HIGHLIGHT_BULLET_RE.fullmatch(line)
        if bullet:
            items.append(bullet.group(1).strip())
            continue
        if line[:1].isspace() and items and not line.lstrip().startswith(("- ", "* ", "+ ")):
            items[-1] = f"{items[-1]} {line.strip()}"
            continue
        raise ReleaseBodyIntegrityError(
            f"{section_name} must be a flat Markdown bullet list"
        )
    return items


def _validate_customer_facing_release_notes(text: str, version: str) -> None:
    """Enforce concise public notes without release-control implementation prose."""

    lines = _normalize_newlines(text).strip().splitlines()
    if _requires_plain_release_punctuation(version) and any(
        character in text for character in (";", "—")
    ):
        raise ReleaseBodyIntegrityError(
            "customer-facing release notes must not contain semicolons or em dashes"
        )
    first_section_index = next(
        (index for index, line in enumerate(lines) if re.fullmatch(r"##[ \t]+\S.*", line)),
        None,
    )
    if first_section_index is None:
        raise ReleaseBodyIntegrityError("customer-facing release notes need sections")

    summary = " ".join(line.strip() for line in lines[1:first_section_index] if line.strip())
    if not summary or summary.startswith(('-', '*', '+')):
        raise ReleaseBodyIntegrityError(
            "customer-facing release notes need one plain-language summary paragraph"
        )
    if len(summary) > _MAX_CUSTOMER_SUMMARY_LENGTH:
        raise ReleaseBodyIntegrityError(
            f"the release summary must be {_MAX_CUSTOMER_SUMMARY_LENGTH} characters or fewer"
        )

    # New packets follow the grouped, plain-language release story. Retain the
    # historical validator for older packets without rewriting published prose.
    grouped = (_release_core(version) or (0, 0, 0)) >= (6, 4, 6)
    allowed_headings = _CUSTOMER_SECTION_HEADINGS | (
        _CUSTOMER_CHANGE_GROUPS | {"highlights"} if grouped else set()
    )
    headings: dict[str, int] = {}
    for index, line in enumerate(lines):
        heading = re.fullmatch(r"##[ \t]+(.+?)\s*", line)
        if not heading:
            continue
        normalized = re.sub(r"\s+", " ", heading.group(1)).lower()
        if normalized not in allowed_headings:
            raise ReleaseBodyIntegrityError(
                "customer-facing release notes may only use What's improved, "
                "supported customer change groups, Highlights, Before you upgrade, "
                "and Known issues sections"
            )
        if normalized in headings:
            raise ReleaseBodyIntegrityError(
                f"customer-facing release notes contain duplicate {heading.group(1)} sections"
            )
        headings[normalized] = index

    improvements_key = next(
        (key for key in ("what's improved", "what’s improved") if key in headings),
        None,
    )
    change_keys = [key for key in headings if key in _CUSTOMER_CHANGE_GROUPS] if grouped else []
    if improvements_key:
        change_keys.append(improvements_key)
    if not change_keys:
        raise ReleaseBodyIntegrityError(
            "customer-facing release notes must contain a What's improved section "
            "or a supported customer change group"
        )

    seen_changes: set[str] = set()
    for key in change_keys:
        improvements = _flat_bullet_items(_section_lines(text, headings[key]), key)
        if not improvements:
            raise ReleaseBodyIntegrityError(
                f"{key} must contain at least one bullet"
            )
        for item in improvements:
            if len(item) > _MAX_CUSTOMER_ITEM_LENGTH:
                raise ReleaseBodyIntegrityError(
                    f"customer-facing bullets must be {_MAX_CUSTOMER_ITEM_LENGTH} characters or fewer"
                )
            if not grouped and not re.match(r"^\*\*[^*]+\*\*[ \t]+(?:—|-)[ \t]+\S", item):
                raise ReleaseBodyIntegrityError(
                    "What's improved bullets must start with a short bold outcome followed by a dash"
                )
            normalized_item = re.sub(r"\s+", " ", item).casefold()
            if grouped and normalized_item in seen_changes:
                raise ReleaseBodyIntegrityError("customer change groups must not repeat a change")
            seen_changes.add(normalized_item)

    if "fixes" in headings:
        if _requires_single_change_list(version):
            raise ReleaseBodyIntegrityError(
                "customer-facing release notes must describe features and fixes once "
                "in What's improved instead of adding a separate Fixes section"
            )
        fixes = _flat_bullet_items(_section_lines(text, headings["fixes"]), "Fixes")
        if not fixes or len(fixes) > _MAX_CUSTOMER_FIX_ITEMS:
            raise ReleaseBodyIntegrityError(
                f"Fixes must contain between 1 and {_MAX_CUSTOMER_FIX_ITEMS} bullets"
            )
        if any(len(item) > _MAX_CUSTOMER_ITEM_LENGTH for item in fixes):
            raise ReleaseBodyIntegrityError(
                f"customer-facing bullets must be {_MAX_CUSTOMER_ITEM_LENGTH} characters or fewer"
            )

    if _INTERNAL_RELEASE_LANGUAGE_RE.search(text):
        raise ReleaseBodyIntegrityError(
            "customer-facing release notes contain internal release-control language"
        )


_FEATURE_RELEASE_STAGES = frozenset({"build", "preview", "released"})
_GUIDE_NAME_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]*\.md$")
_INLINE_LINK_RE = re.compile(
    r"""!?\[((?:[^\[\]]|\[[^\]]*\])*)\]\(\s*<?([^)\s>]+)>?(?:\s+(?:"[^"]*"|'[^']*'|\([^)]*\)))?\s*\)"""
)
_HTML_LINK_ATTR_RE = re.compile(
    r"""<(?:a|img)\b[^>]*?\b(?:href|src)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))""",
    re.IGNORECASE,
)
_REF_DEF_RE = re.compile(
    r"(?m)^[ \t]{0,3}\[([^\]]+)\]:[ \t]*<?([^\s>]+)>?(?:[ \t]+.*)?$"
)
_REF_LINK_RE = re.compile(r"!?\[([^\]]+)\]\[([^\]]*)\]")
_SHORTCUT_REF_RE = re.compile(r"(?<!!)\[([^\]\n]+)\](?![\(\[])")
_AUTOLINK_URL_RE = re.compile(r"<(https?://[^\s<>]+)>", re.IGNORECASE)
_BARE_URL_RE = re.compile(r"(?<![(<\w])(https?://[^\s<>()\[\]]+)", re.IGNORECASE)
_PULSE_LOCAL_TLDS = frozenset({"local", "lan", "home", "internal", "arpa"})
_PULSE_GITHUB_REPO_PREFIX_RE = re.compile(r"^/rcourtman/pulse(/.*)$", re.IGNORECASE)


def _requires_feature_registry(version: str) -> bool:
    core = _release_core(version)
    return core is not None and core > _UNAVAILABLE_FEATURE_MINIMUM_CORE


def _target_build_allows_feature_stage(version: str, stage: str) -> bool:
    if stage == "released":
        return True
    if stage == "preview":
        return bool(_PREVIEW_ALPHA_BETA_RE.search(version.strip()))
    return False


def _guide_reference_re(guide: str) -> re.Pattern[str]:
    file_pat = re.escape(guide)
    stem_pat = re.escape(re.sub(r"\.md$", "", guide, flags=re.IGNORECASE))
    # Match `MAP.md`, `/docs/MAP`, `docs/MAP.`, or `docs/MAP#anchor` without
    # matching `ROADMAP.md`, `docs/MAPPING`, or `docs/MAP.png`.
    return re.compile(
        rf"(?<![\w-]){file_pat}(?!\w)|(?<![\w-])docs/{stem_pat}(?![\w-]|\.[A-Za-z0-9])",
        re.IGNORECASE,
    )


def _route_token_re(route: str) -> re.Pattern[str]:
    escaped = re.escape(route.rstrip("/"))
    # Match `/map`, `/map/`, `/map?x`, `/map.`, without matching `/map.svg` or `/mapping`.
    return re.compile(
        rf"(?<![A-Za-z0-9_./-]){escaped}(?![A-Za-z0-9_-]|\.[A-Za-z0-9])",
        re.IGNORECASE,
    )


def _prose_phrase_re(phrase: str) -> re.Pattern[str]:
    parts = [re.escape(part) for part in phrase.strip().split()]
    body = r"\s+".join(parts)
    return re.compile(rf"(?<![A-Za-z0-9_]){body}(?![A-Za-z0-9_])", re.IGNORECASE)


def _decode_url_path(raw_path: str) -> str:
    decoded = (raw_path or "").strip()
    for _ in range(2):
        next_decoded = unquote(decoded)
        if next_decoded == decoded:
            break
        decoded = next_decoded
    return decoded


def _normalize_path_for_route_match(raw_path: str) -> str:
    raw = _decode_url_path(raw_path)
    if not raw:
        return ""
    if raw.startswith("/"):
        normalized = posixpath.normpath(raw)
        if normalized.startswith("//"):
            normalized = "/" + normalized.lstrip("/")
    else:
        normalized = posixpath.normpath(raw)
        if normalized == ".":
            return ""
    if normalized != "/":
        normalized = normalized.rstrip("/")
    return normalized.lower()


def _is_pulse_instance_hostname(hostname: str) -> bool:
    host = hostname.strip().lower().rstrip(".")
    if not host:
        return False
    if host == "localhost" or host.endswith(".ts.net"):
        return True
    try:
        ip = ipaddress.ip_address(host)
        return ip.is_private or ip.is_loopback or ip.is_link_local
    except ValueError:
        pass
    labels = host.split(".")
    if labels[-1] in _PULSE_LOCAL_TLDS:
        return True
    if host == "pulserelay.pro" or host.endswith(".pulserelay.pro"):
        return True
    for label in labels:
        if label == "pulse" or label.startswith("pulse-") or label.endswith("-pulse"):
            return True
    return False


def _classify_destination(dest: str) -> tuple[str, str]:
    """Classify a Markdown link or URL destination.

    Returns (scope, normalized_path) where scope is:
    - "pulse": relative path or Pulse instance URL (checked for UI routes and guides)
    - "pulse-repo": GitHub URL into rcourtman/Pulse (checked for held guides)
    - "external": unrelated external host (not matched against Pulse UI routes)
    """
    cleaned = dest.strip().rstrip(".,;:!?'\"")
    try:
        parsed = urlsplit(cleaned)
    except ValueError:
        return ("external", "")
    if not parsed.scheme and not parsed.netloc:
        return ("pulse", _normalize_path_for_route_match(parsed.path))
    if not parsed.scheme and parsed.netloc:
        try:
            parsed = urlsplit("https:" + cleaned)
        except ValueError:
            return ("external", "")
    if parsed.scheme.lower() not in ("http", "https"):
        return ("external", "")
    hostname = (parsed.hostname or "").lower()
    if hostname in ("github.com", "www.github.com", "raw.githubusercontent.com"):
        decoded_path = _decode_url_path(parsed.path or "")
        repo_match = _PULSE_GITHUB_REPO_PREFIX_RE.match(decoded_path)
        if repo_match:
            return ("pulse-repo", _normalize_path_for_route_match(repo_match.group(1)))
        return ("external", "")
    if _is_pulse_instance_hostname(hostname):
        return ("pulse", _normalize_path_for_route_match(parsed.path))
    return ("external", "")


_REF_DEF_HEADER_ONLY_RE = re.compile(r"^[ \t]{0,3}\[([^\]]+)\]:[ \t]*$")
_REF_DEF_CONT_DEST_RE = re.compile(r"^[ \t]*<?([^\s>]+)>?(?:[ \t]+.*)?$")


def _parse_reference_definitions(text: str) -> tuple[dict[str, str], list[tuple[int, str]]]:
    refs: dict[str, str] = {}
    def_entries: list[tuple[int, str]] = []
    in_fence = False
    lines = _normalize_newlines(text).splitlines()
    idx = 0
    while idx < len(lines):
        line_no = idx + 1
        raw_line = lines[idx]
        if raw_line.strip().startswith("```"):
            in_fence = not in_fence
            idx += 1
            continue
        if in_fence:
            idx += 1
            continue
        match = _REF_DEF_RE.match(raw_line)
        if match:
            key = " ".join(match.group(1).strip().lower().split())
            dest = match.group(2).strip()
            refs.setdefault(key, dest)
            def_entries.append((line_no, dest))
            idx += 1
            continue
        hdr = _REF_DEF_HEADER_ONLY_RE.match(raw_line)
        if hdr and idx + 1 < len(lines) and not lines[idx + 1].strip().startswith("```"):
            cont = _REF_DEF_CONT_DEST_RE.match(lines[idx + 1])
            if cont:
                key = " ".join(hdr.group(1).strip().lower().split())
                dest = cont.group(1).strip()
                refs.setdefault(key, dest)
                def_entries.append((line_no + 1, dest))
                idx += 2
                continue
        idx += 1
    return refs, def_entries


def _extract_block_destinations(block: str, ref_defs: dict[str, str]) -> list[str]:
    destinations: list[str] = []
    # 1. Inline links [text](dest)
    for match in _INLINE_LINK_RE.finditer(block):
        destinations.append(match.group(2))
    # 2. Reference links [text][label] and collapsed [label][]
    for match in _REF_LINK_RE.finditer(block):
        label = (match.group(2) or match.group(1)).strip()
        key = " ".join(label.lower().split())
        if key in ref_defs:
            destinations.append(ref_defs[key])
    # 3. Shortcut reference links [label]
    without_inline_and_ref = _REF_LINK_RE.sub(" ", _INLINE_LINK_RE.sub(" ", block))
    for match in _SHORTCUT_REF_RE.finditer(without_inline_and_ref):
        key = " ".join(match.group(1).strip().lower().split())
        if key in ref_defs:
            destinations.append(ref_defs[key])
    # 4. Angle-bracket autolinks <https://...>
    for match in _AUTOLINK_URL_RE.finditer(block):
        destinations.append(match.group(1))
    # 4b. Raw HTML <a href="..."> and <img src="...">
    for match in _HTML_LINK_ATTR_RE.finditer(block):
        dest = (match.group(1) or match.group(2) or match.group(3) or "").strip()
        if dest:
            destinations.append(dest)
    # 5. Bare URLs outside inline links, HTML attrs, and autolinks
    stripped_links = _HTML_LINK_ATTR_RE.sub(" ", _AUTOLINK_URL_RE.sub(" ", _INLINE_LINK_RE.sub(" ", block)))
    for match in _BARE_URL_RE.finditer(stripped_links):
        destinations.append(match.group(1))
    return destinations


def _iter_prose_blocks(text: str) -> list[tuple[int, str]]:
    """Collapse soft line breaks inside each Markdown paragraph or bullet."""
    blocks: list[tuple[int, str]] = []
    start_line = 0
    buf: list[str] = []
    in_fence = False

    def flush() -> None:
        nonlocal start_line, buf
        if buf:
            joined = " ".join(part.strip() for part in buf if part.strip())
            if joined:
                blocks.append((start_line, joined))
            buf = []
            start_line = 0

    lines = _normalize_newlines(text).splitlines()
    idx = 0
    while idx < len(lines):
        line_no = idx + 1
        raw_line = lines[idx]
        stripped = raw_line.strip()
        if stripped.startswith("```"):
            flush()
            in_fence = not in_fence
            idx += 1
            continue
        if in_fence:
            blocks.append((line_no, raw_line))
            idx += 1
            continue
        if _REF_DEF_RE.match(raw_line):
            flush()
            idx += 1
            continue
        if _REF_DEF_HEADER_ONLY_RE.match(raw_line) and idx + 1 < len(lines) and _REF_DEF_CONT_DEST_RE.match(lines[idx + 1]):
            flush()
            idx += 2
            continue
        if not stripped:
            flush()
            idx += 1
            continue
        if stripped.startswith(("#", "- ", "* ", "+ ")) or re.match(r"^\d+\.\s+", stripped):
            flush()
            start_line = line_no
            buf = [stripped]
            idx += 1
            continue
        if not buf:
            start_line = line_no
        buf.append(stripped)
        idx += 1
    flush()
    return blocks


_PROSE_DOTSEG_PATH_RE = re.compile(
    r"(?<![A-Za-z0-9_])/(?:[A-Za-z0-9_.-]+/)*\.{1,2}/[A-Za-z0-9_./-]*"
)


def _render_block_prose(block: str) -> str:
    """Render a Markdown block to plain visible text (link labels kept, URLs & emphasis stripped)."""
    cleaned = _INLINE_LINK_RE.sub(lambda m: m.group(1), block)
    cleaned = _REF_LINK_RE.sub(lambda m: m.group(1), cleaned)
    cleaned = _HTML_LINK_ATTR_RE.sub(" ", cleaned)
    cleaned = _AUTOLINK_URL_RE.sub(" ", cleaned)
    cleaned = _BARE_URL_RE.sub(" ", cleaned)
    cleaned = re.sub(r"[*_`~]+", "", cleaned)
    return _PROSE_DOTSEG_PATH_RE.sub(
        lambda m: _normalize_path_for_route_match(m.group(0)), cleaned
    )


def _is_valid_guide_name(guide: object) -> bool:
    return isinstance(guide, str) and bool(_GUIDE_NAME_RE.fullmatch(guide)) and ".." not in guide


def _load_validated_feature_registry(registry_path: Path) -> dict[str, dict[str, object]]:
    if not registry_path.is_file():
        raise FeatureRegistryError(
            f"missing feature release registry {registry_path}"
        )
    try:
        registry = json.loads(registry_path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as exc:
        raise FeatureRegistryError(
            f"unable to read feature release registry {registry_path}: {exc}"
        ) from exc
    if not isinstance(registry, dict):
        raise FeatureRegistryError(
            f"feature release registry {registry_path} must be a JSON object"
        )
    validated: dict[str, dict[str, object]] = {}
    for feature_id, entry in registry.items():
        if not isinstance(feature_id, str) or not feature_id.strip():
            raise FeatureRegistryError(
                f"feature release registry {registry_path} has an empty feature identifier"
            )
        if not isinstance(entry, dict):
            raise FeatureRegistryError(
                f"feature release registry {registry_path}: entry {feature_id!r} must be a JSON object"
            )
        name = entry.get("name")
        if not isinstance(name, str) or not name.strip():
            raise FeatureRegistryError(
                f"feature release registry {registry_path}: entry {feature_id!r} field 'name' must be a non-empty string"
            )
        stage = entry.get("stage")
        if not isinstance(stage, str) or stage not in _FEATURE_RELEASE_STAGES:
            raise FeatureRegistryError(
                f"feature release registry {registry_path}: entry {feature_id!r} has invalid stage {stage!r}"
            )
        guides = entry.get("guides")
        if not isinstance(guides, list) or any(not _is_valid_guide_name(g) for g in guides):
            raise FeatureRegistryError(
                f"feature release registry {registry_path}: entry {feature_id!r} field 'guides' must list Markdown filenames under docs/ such as 'MAP.md'"
            )
        if "releaseNoteNames" in entry:
            release_note_names = entry["releaseNoteNames"]
            if (
                not isinstance(release_note_names, list)
                or len(release_note_names) == 0
                or any(not isinstance(a, str) or not a.strip() for a in release_note_names)
            ):
                raise FeatureRegistryError(
                    f"feature release registry {registry_path}: entry {feature_id!r} field 'releaseNoteNames' must be a non-empty list of non-empty strings when set"
                )
        if "ownedPaths" in entry:
            owned_paths = entry["ownedPaths"]

            def _is_canonical_owned_path(p: object) -> bool:
                if not isinstance(p, str) or not p or p != p.strip():
                    return False
                if p.startswith("/") or "\\" in p or "//" in p:
                    return False
                stripped = p[:-1] if p.endswith("/") else p
                if not stripped:
                    return False
                parts = stripped.split("/")
                return all(part not in ("", ".", "..") for part in parts)

            if (
                not isinstance(owned_paths, list)
                or len(owned_paths) == 0
                or any(not _is_canonical_owned_path(p) for p in owned_paths)
            ):
                raise FeatureRegistryError(
                    f"feature release registry {registry_path}: entry {feature_id!r} field 'ownedPaths' must be a non-empty list of canonical repo-relative paths when set"
                )
        validated[feature_id] = entry
    return validated


def _feature_unavailable_aliases(feature_id: str, entry: dict[str, object]) -> list[str]:
    aliases: list[str] = []
    seen: set[str] = set()

    def add(value: str) -> None:
        cleaned = value.strip()
        if cleaned and cleaned.lower() not in seen:
            seen.add(cleaned.lower())
            aliases.append(cleaned)

    display = str(entry.get("name", "")).strip()
    if len(display) >= 6 or " " in display:
        add(display)
    raw_names = entry.get("releaseNoteNames")
    if isinstance(raw_names, list):
        for item in raw_names:
            add(str(item))
    return aliases


def _validate_unavailable_feature_mentions(
    text: str,
    version: str,
    *,
    feature_releases_path: Path | None = None,
) -> None:
    if not _requires_feature_registry(version):
        return
    registry_path = feature_releases_path or _DEFAULT_FEATURE_RELEASES_PATH
    registry = _load_validated_feature_registry(registry_path)

    ref_defs, ref_def_entries = _parse_reference_definitions(text)
    blocks = _iter_prose_blocks(text)
    block_data = [
        (
            line_number,
            re.sub(r"/(?:\./)+", "/", block),
            re.sub(r"/(?:\./)+", "/", _render_block_prose(block)),
            _extract_block_destinations(block, ref_defs),
        )
        for line_number, block in blocks
    ]

    for feature_id, entry in registry.items():
        stage = str(entry["stage"])
        guides = [str(g).strip() for g in entry["guides"]]  # type: ignore[index]
        ui_allowed = _target_build_allows_feature_stage(version, stage)

        # Held guides are forbidden in EVERY release note before stage == "released"
        # (including beta notes), matching frontend-modern/scripts/feature-release-audit.mjs.
        if stage != "released" and guides:
            guide_patterns = [(g, _guide_reference_re(g)) for g in guides]
            guide_stems = {
                re.sub(r"\.md$", "", g, flags=re.IGNORECASE).lower(): g for g in guides
            }

            def check_guide_dest(dest: str, line_number: int) -> None:
                scope, norm_path = _classify_destination(dest)
                if scope not in ("pulse", "pulse-repo"):
                    return
                candidates = {norm_path}
                if scope == "pulse" and norm_path and not norm_path.startswith("/"):
                    # Release notes live in docs/releases/ (e.g. ../MAP.md -> /docs/map.md).
                    resolved_from_releases = _normalize_path_for_route_match(
                        posixpath.join("/docs/releases", norm_path)
                    )
                    candidates.add(resolved_from_releases)
                for stem, guide in guide_stems.items():
                    held_paths = {
                        f"/docs/{stem}",
                        f"/docs/{stem}.md",
                        f"docs/{stem}",
                        f"docs/{stem}.md",
                        f"/frontend-modern/public/docs/{stem}",
                        f"/frontend-modern/public/docs/{stem}.md",
                        f"frontend-modern/public/docs/{stem}",
                        f"frontend-modern/public/docs/{stem}.md",
                        f"{stem}.md",
                    }
                    repo_suffixes = (
                        f"/docs/{stem}",
                        f"/docs/{stem}.md",
                        f"/frontend-modern/public/docs/{stem}",
                        f"/frontend-modern/public/docs/{stem}.md",
                    )
                    if (candidates & held_paths) or (
                        scope == "pulse-repo" and any(norm_path.endswith(sfx) for sfx in repo_suffixes)
                    ):
                        raise ReleaseBodyIntegrityError(
                            f"release notes for v{version} link held guide {guide} "
                            f"(feature {feature_id} is at stage {stage!r}) near line {line_number}"
                        )

            for line_number, _normalized_block, prose_block, destinations in block_data:
                for guide, pattern in guide_patterns:
                    if pattern.search(prose_block):
                        raise ReleaseBodyIntegrityError(
                            f"release notes for v{version} mention held guide {guide} "
                            f"(feature {feature_id} is at stage {stage!r}) near line {line_number}"
                        )
                for dest in destinations:
                    check_guide_dest(dest, line_number)
            for line_number, dest in ref_def_entries:
                check_guide_dest(dest, line_number)

        if ui_allowed:
            continue

        aliases = _feature_unavailable_aliases(feature_id, entry)
        route_aliases = [a.rstrip("/").lower() for a in aliases if a.startswith("/")]
        route_patterns = [(a, _route_token_re(a)) for a in aliases if a.startswith("/")]
        phrase_patterns = [
            (token, _prose_phrase_re(token))
            for token in [feature_id, *[a for a in aliases if not a.startswith("/")]]
            if token
        ]
        short_display = str(entry.get("name", "")).strip()
        short_raw_patterns: list[tuple[str, re.Pattern[str]]] = []
        if short_display and len(short_display) < 6 and " " not in short_display:
            esc_short = re.escape(short_display)
            # 1. Emphasized/quoted/linked UI label in raw Markdown (e.g. **Map**, `Map`, "Map", [Map](...))
            short_raw_patterns.append(
                (
                    short_display,
                    re.compile(
                        rf"(?:\*\*|\*|`|\"|'|\b\[){esc_short}(?:['’]s)?(?:[.!?])?(?:\*\*|\*|`|\"|'|\])"
                    ),
                )
            )
            # 2. Treat capitalized short display name as a feature mention by default:
            #    - Any section heading containing it
            #    - Any mid-sentence capitalized use ("Select Map from...", "Open the Map")
            #    - Any sentence/bullet-start use ("Map search...", "Map's new filters...",
            #      "Map connects...", "Map now..."), with a narrow exception ONLY for imperative
            #      verb-object phrasing like "Map port bindings by service." or "Map host ports to..."
            #    Ordinary lowercase prose ("map port bindings") is never matched.
            imperative_object_exception = (
                r"port\s+bindings?"
                r"|host\s+ports?"
                r"|container\s+ports?"
                r"|your\s+(?:ports?|drives?|volumes?|disks?|shares?|mounts?|groups?|roles?)"
                r"|(?:ports?|drives?|volumes?|disks?|hosts?|nodes?|ids|groups?|roles?|users?|keys?|paths?|shares?|mounts?|devices?|interfaces?)\s+(?:to|by|from|into|onto|across|with|and)\b"
            )
            phrase_patterns.extend(
                [
                    (
                        short_display,
                        re.compile(rf"^#{{1,6}}\s+.*\b{esc_short}\b"),
                    ),
                    (
                        short_display,
                        re.compile(
                            rf"(?<![A-Za-z0-9_]){esc_short}"
                            rf"(?:['’]s(?![A-Za-z0-9_])|(?![A-Za-z0-9_])(?!\s+(?:{imperative_object_exception})))"
                        ),
                    ),
                ]
            )

        def check_route_dest(dest: str, line_number: int) -> None:
            scope, norm_path = _classify_destination(dest)
            if scope != "pulse" or not norm_path:
                return
            candidates = [norm_path]
            if not norm_path.startswith("/"):
                resolved = posixpath.normpath("/docs/releases/" + norm_path).lower()
                if resolved != "/":
                    resolved = resolved.rstrip("/")
                candidates.append(resolved)
            for cand in candidates:
                for route in route_aliases:
                    if cand == route or cand.startswith(route + "/"):
                        raise ReleaseBodyIntegrityError(
                            f"release notes for v{version} link unavailable route {route!r} "
                            f"(feature {feature_id}, stage {stage!r}) near line {line_number}"
                        )

        for line_number, normalized_block, prose_block, destinations in block_data:
            for dest in destinations:
                check_route_dest(dest, line_number)
            for route, pattern in route_patterns:
                if pattern.search(prose_block):
                    raise ReleaseBodyIntegrityError(
                        f"release notes for v{version} mention unavailable feature "
                        f"{feature_id} ({route!r}, stage {stage!r}) near line {line_number}"
                    )
            for token, pattern in short_raw_patterns:
                if pattern.search(normalized_block):
                    raise ReleaseBodyIntegrityError(
                        f"release notes for v{version} mention unavailable feature "
                        f"{feature_id} ({token!r}, stage {stage!r}) near line {line_number}"
                    )
            for token, pattern in phrase_patterns:
                if pattern.search(prose_block):
                    raise ReleaseBodyIntegrityError(
                        f"release notes for v{version} mention unavailable feature "
                        f"{feature_id} ({token!r}, stage {stage!r}) near line {line_number}"
                    )
        for line_number, dest in ref_def_entries:
            check_route_dest(dest, line_number)


def validate_release_notes_shape(
    raw_text: str,
    version: str,
    *,
    feature_releases_path: Path | None = None,
) -> None:
    """Fail closed when authored release-note Markdown has lost its structure."""

    text = _normalize_newlines(raw_text).strip()
    if not text:
        raise ReleaseBodyIntegrityError("release notes are empty")

    lines = text.splitlines()
    expected_title = re.compile(
        rf"^# Pulse v{re.escape(version)} (?:Draft )?Release Notes$"
    )
    if not expected_title.fullmatch(lines[0]):
        raise ReleaseBodyIntegrityError(
            "the first line must be the standalone release title "
            f"'# Pulse v{version} Release Notes' (or its Draft form)"
        )

    level_two_headings = [
        line for line in lines if re.fullmatch(r"##[ \t]+\S.*", line)
    ]
    if not level_two_headings:
        raise ReleaseBodyIntegrityError(
            "release notes must contain at least one standalone level-two section"
        )

    inline_markers = _find_inline_markdown_markers(text)
    if inline_markers:
        raise ReleaseBodyIntegrityError(
            "release notes contain flattened Markdown: " + ", ".join(inline_markers)
        )

    _highlight_items(text)
    if _requires_customer_facing_standard(version):
        _validate_customer_facing_release_notes(text, version)
    _validate_unavailable_feature_mentions(
        text, version, feature_releases_path=feature_releases_path
    )

def strip_validation_status_block(text: str) -> str:
    """Remove the workflow-owned validation annotation from a release body."""

    stripped = _VALIDATION_STATUS_BLOCK_RE.sub("\n", _normalize_newlines(text), count=1)
    return _canonical_body(stripped.lstrip("\n"))


def validate_server_updater_guidance(text: str) -> None:
    """Every executable updater example needs its own nearby ownership scope.

    A warning in a distant highlight does not make an unqualified install or
    rollback command safe. This covers authored bullets as well as the generated
    sections, without rewriting the author's instructions or rollback target.
    """
    command = re.compile(r"(?<![\w/])/bin/update\s+--version\b")
    ownership = re.compile(
        r"only when\s+`?/bin/update`?\s+was installed by\s+the Pulse server installer",
        re.IGNORECASE,
    )
    for section in re.split(r"(?m)^#{1,6}[ \t]+.*$", _normalize_newlines(text)):
        for match in command.finditer(section):
            paragraphs = re.split(r"\n[ \t]*\n", section[:match.start()])
            context = paragraphs[-1]
            # The generated command is in a fence, immediately after the scoped
            # paragraph. Do not borrow a warning from an earlier bullet/section.
            if re.fullmatch(r"\s*```[A-Za-z0-9_-]*\s*(?:sudo\s+)?", context):
                context = paragraphs[-2] if len(paragraphs) > 1 else ""
            if not ownership.search(context):
                raise ReleaseBodyIntegrityError(
                    "each /bin/update --version command must say nearby that it is "
                    "only for the helper installed by the Pulse server installer"
                )


_LEADING_VALIDATION_BLOCK_RE = re.compile(
    r"^<!-- VALIDATION_STATUS_START -->\n(.*?)\n<!-- VALIDATION_STATUS_END -->(?:\n{0,2}|$)",
    re.DOTALL,
)
_VALIDATION_BLOCK_HEADER_RE = re.compile(
    r"^## (?:(?:✅|❌) )?Release Asset Validation\b"
)


def _validate_validation_status_block(body: str) -> None:
    normalized = _normalize_newlines(body)
    has_start = "<!-- VALIDATION_STATUS_START -->" in normalized
    has_end = "<!-- VALIDATION_STATUS_END -->" in normalized
    if not has_start and not has_end:
        return
    if normalized.count("<!-- VALIDATION_STATUS_START -->") != 1 or normalized.count("<!-- VALIDATION_STATUS_END -->") != 1:
        raise ReleaseBodyIntegrityError(
            "published release body contains malformed or duplicate validation status markers"
        )
    match = _LEADING_VALIDATION_BLOCK_RE.match(normalized.lstrip("\n"))
    if not match:
        raise ReleaseBodyIntegrityError(
            "validation status block must appear only at the top of the published release body"
        )
    first_non_empty = next(
        (line.strip() for line in match.group(1).splitlines() if line.strip()),
        "",
    )
    if not _VALIDATION_BLOCK_HEADER_RE.match(first_non_empty):
        raise ReleaseBodyIntegrityError(
            "validation status block must begin with the workflow-owned Release Asset Validation heading"
        )


def validate_release_body_shape(
    body: str,
    version: str,
    *,
    expected_body: str | None = None,
    feature_releases_path: Path | None = None,
) -> str:
    """Validate a stored GitHub release body and return its authored body."""

    _validate_validation_status_block(body)
    _validate_unavailable_feature_mentions(
        body, version, feature_releases_path=feature_releases_path
    )

    clean_body = strip_validation_status_block(body)

    if clean_body.count("## Install\n") != 1:
        raise ReleaseBodyIntegrityError(
            "published release body must contain exactly one Install section"
        )
    _validate_unavailable_feature_mentions(
        clean_body, version, feature_releases_path=feature_releases_path
    )
    if clean_body.count("## Roll back\n") != 1:
        raise ReleaseBodyIntegrityError(
            "published release body must contain exactly one Roll back section"
        )
    if "## Promotion Metadata\n" in clean_body:
        raise ReleaseBodyIntegrityError(
            "published release body must keep promotion metadata out of customer notes"
        )
    if "Draft Release Notes" in clean_body or "_DRAFT.md" in clean_body:
        raise ReleaseBodyIntegrityError(
            "published release body still contains draft-only framing"
        )

    installation_index = clean_body.index("## Install\n")
    rollback_index = clean_body.index("## Roll back\n")
    if installation_index >= rollback_index:
        raise ReleaseBodyIntegrityError(
            "Install must precede Roll back in the published body"
        )

    authored_prefix = clean_body[:installation_index]
    inline_markers = _find_inline_markdown_markers(authored_prefix)
    if inline_markers:
        raise ReleaseBodyIntegrityError(
            "release notes contain flattened Markdown: " + ", ".join(inline_markers)
        )
    authored_sections = re.findall(r"(?m)^##[ \t]+\S.*$", authored_prefix)
    if not authored_sections:
        raise ReleaseBodyIntegrityError(
            "published release body has no authored section before Install"
        )
    visual_heading = "\n## See the difference\n"
    if authored_prefix.count(visual_heading) > 1:
        raise ReleaseBodyIntegrityError(
            "published release body must contain at most one See the difference section"
        )
    authored_notes = authored_prefix.split(visual_heading, 1)[0]
    validate_release_notes_shape(
        authored_notes,
        version,
        feature_releases_path=feature_releases_path,
    )
    validate_server_updater_guidance(clean_body)

    if expected_body is not None:
        expected_clean = strip_validation_status_block(expected_body)
        if clean_body != expected_clean:
            raise ReleaseBodyIntegrityError(
                "GitHub's stored release body does not exactly match the expected "
                "rendered Markdown"
            )

    return clean_body


def _replace_draft_heading(text: str, version: str) -> str:
    lines = text.splitlines()
    for index, line in enumerate(lines):
        if line.startswith("# ") and "Draft Release Notes" in line:
            lines[index] = f"# Pulse v{version} Release Notes"
            return "\n".join(lines)
    return text


def _drop_draft_disclaimer(text: str) -> str:
    pattern = re.compile(
        r"(?:^|\n)_?Draft only\. Do not treat this as published.*?(?:\n{2,}|$)",
        re.DOTALL,
    )
    return pattern.sub("\n\n", text, count=1)


def _drop_level_two_sections(text: str, headings: set[str]) -> str:
    lines = text.splitlines()
    kept: list[str] = []
    skip = False

    for line in lines:
        stripped = line.strip()
        if stripped in headings:
            skip = True
            continue
        if skip and stripped.startswith("## "):
            skip = False
        if not skip:
            kept.append(line)

    return "\n".join(kept)


def _drop_draft_packet_links(text: str) -> str:
    return "\n".join(line for line in text.splitlines() if "_DRAFT.md" not in line)


def _collapse_blank_lines(text: str) -> str:
    text = _normalize_newlines(text).strip()
    text = re.sub(r"\n{3,}", "\n\n", text)
    return text + "\n"


def sanitize_release_notes(raw_text: str, version: str) -> str:
    text = _normalize_newlines(raw_text)
    text = _replace_draft_heading(text, version)
    text = _drop_draft_disclaimer(text)
    text = _drop_level_two_sections(
        text,
        {"## Installation", "## Install", "## Roll back", "## Promotion Metadata"},
    )
    text = _drop_draft_packet_links(text)
    return _collapse_blank_lines(text)


def server_installer_fallback(target: str, docs_version: str) -> str:
    return (
        "On Proxmox community-scripts containers, or if you cannot confirm who installed "
        "`/bin/update`, follow the "
        f"[signed server-installer instructions](https://github.com/rcourtman/Pulse/blob/v{docs_version}/docs/INSTALL.md#2-bare-metal--systemd) "
        f"with `PULSE_VERSION={target}`. The community-scripts updater can ignore `--version`."
    )


def build_installation_section(version: str) -> str:
    return "\n".join(
        [
            "## Install",
            "",
            "For systemd and Proxmox LXC server updates, use **Settings → System → Updates**. "
            "Use this CLI command only when `/bin/update` was installed by the Pulse server installer:",
            "",
            "```bash",
            f"sudo /bin/update --version v{version}",
            "```",
            "",
            server_installer_fallback(f"v{version}", version),
            "",
            "For Docker:",
            "",
            "```bash",
            f"docker pull rcourtman/pulse:{version}",
            "```",
            "",
            f"For Docker Compose, update the image to `rcourtman/pulse:{version}` and recreate the container.",
            "",
            "Pulse Pro and Relay customers should continue using the "
            "[private download page](https://pulserelay.pro/download.html) and private "
            "runtime image for paid features.",
        ]
    )


def build_rollback_section(args: argparse.Namespace) -> str:
    return "\n".join(
        [
            "## Roll back",
            "",
            f"The rollback target is `{args.rollback_target}`:",
            "",
            "For systemd and Proxmox LXC servers, use this command only when "
            "`/bin/update` was installed by the Pulse server installer:",
            "",
            "```bash",
            args.rollback_command,
            "```",
            "",
            server_installer_fallback(args.rollback_target, args.version),
            "",
            "For Docker Compose, set the Pulse image to the rollback target and recreate the container.",
        ]
    )


# ASCII digits only, bounded, and matched against the whole string: `$` would accept a final newline
# (which would land inside the URL), `\d` accepts non-ASCII digits, and an unbounded number would make
# the comparison below raise on conversion.
_COMPARISON_HEAD = re.compile(r"v([0-9]{1,6})\.([0-9]{1,6})\.([0-9]{1,6})(?:-(?:alpha|beta|rc)\.[1-9][0-9]{0,5})?")
_COMPARISON_BASE = re.compile(r"v([0-9]{1,6})\.([0-9]{1,6})\.([0-9]{1,6})")


def build_source_comparison(args: argparse.Namespace) -> str | None:
    """A pointer to GitHub's own comparison of this release with the stable rollback target it was given.

    This is a pointer, not a complete list: GitHub shows at most 250 commits in a comparison, so a
    release with more changes than that is only partly visible through it. It is also advisory. It
    exists so a reader can look up a change the summary does not name, and it renders nothing, and
    raises nothing, for a missing or malformed tag or for a base that is not a lower stable release.
    """
    head = _COMPARISON_HEAD.fullmatch(args.candidate_tag or "")
    base = _COMPARISON_BASE.fullmatch(args.rollback_target or "")
    if not head or not base:
        return None
    if tuple(map(int, base.groups())) >= tuple(map(int, head.groups())):
        return None
    return "\n".join(
        [
            "## Source comparison",
            "",
            f"[Browse source changes from `{args.rollback_target}` to `{args.candidate_tag}`]"
            f"(https://github.com/rcourtman/Pulse/compare/{args.rollback_target}...{args.candidate_tag}) "
            "on GitHub for more detail behind this summary.",
            "",
            "This comparison includes internal maintenance. GitHub shows at most 250 commits, "
            "so larger comparisons may omit commits.",
        ]
    )


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", required=True)
    parser.add_argument("--release-notes-file")
    parser.add_argument("--release-visuals-file")
    parser.add_argument("--validate-notes-file")
    parser.add_argument("--validate-body-file")
    parser.add_argument("--expected-body-file")
    parser.add_argument("--feature-releases-file")
    parser.add_argument(
        "--requires-feature-registry",
        action="store_true",
        help="Exit 0 when --version requires source-commit featureReleases.json validation, else 1",
    )
    parser.add_argument(
        "--result-file",
        help="Optional JSON file receiving structured validation outcome category (ok|notes|registry|error)",
    )
    parser.add_argument("--output")
    parser.add_argument("--promotion-channel")
    parser.add_argument("--candidate-tag")
    parser.add_argument("--promoted-prerelease-tag", default="")
    parser.add_argument("--rollback-target")
    parser.add_argument("--rollback-command")
    parser.add_argument("--planned-ga-date", default="")
    parser.add_argument("--planned-v5-eos-date", default="")
    parser.add_argument("--hotfix-exception")
    parser.add_argument("--hotfix-reason", default="")
    parser.add_argument("--require-windows-signing")
    parser.add_argument("--unsigned-windows-exception")
    parser.add_argument("--unsigned-windows-reason", default="")
    args = parser.parse_args()

    if args.requires_feature_registry:
        return args

    if args.validate_notes_file or args.validate_body_file:
        if args.release_notes_file:
            parser.error(
                "validation modes cannot be combined with --release-notes-file"
            )
        if args.validate_notes_file and args.validate_body_file:
            parser.error(
                "--validate-notes-file cannot be combined with --validate-body-file"
            )
        if args.validate_notes_file and (args.expected_body_file or args.output):
            parser.error(
                "--validate-notes-file cannot use --expected-body-file or --output"
            )
        return args

    required_render_args = {
        "--release-notes-file": args.release_notes_file,
        "--output": args.output,
        "--promotion-channel": args.promotion_channel,
        "--candidate-tag": args.candidate_tag,
        "--rollback-target": args.rollback_target,
        "--rollback-command": args.rollback_command,
        "--hotfix-exception": args.hotfix_exception,
        "--require-windows-signing": args.require_windows_signing,
        "--unsigned-windows-exception": args.unsigned_windows_exception,
    }
    missing = [name for name, value in required_render_args.items() if value is None]
    if missing:
        parser.error("render mode requires " + ", ".join(missing))
    if args.expected_body_file:
        parser.error("--expected-body-file requires --validate-body-file")
    return args


def main() -> int:
    args = parse_args()
    if args.requires_feature_registry:
        return 0 if _requires_feature_registry(args.version) else 1

    def _write_result(category: str, message: str = "") -> None:
        if not args.result_file:
            return
        try:
            Path(args.result_file).write_text(
                json.dumps({"category": category, "message": message}) + "\n",
                encoding="utf-8",
            )
        except OSError:
            pass

    try:
        feature_releases_path = (
            Path(args.feature_releases_file) if args.feature_releases_file else None
        )
        if args.validate_notes_file:
            raw_text = Path(args.validate_notes_file).read_text(encoding="utf-8")
            validate_release_notes_shape(
                raw_text,
                args.version,
                feature_releases_path=feature_releases_path,
            )
            _write_result("ok")
            return 0

        if args.validate_body_file:
            body = Path(args.validate_body_file).read_text(encoding="utf-8")
            expected_body = None
            if args.expected_body_file:
                expected_body = Path(args.expected_body_file).read_text(encoding="utf-8")
            clean_body = validate_release_body_shape(
                body,
                args.version,
                expected_body=expected_body,
                feature_releases_path=feature_releases_path,
            )
            if args.output:
                Path(args.output).write_text(clean_body, encoding="utf-8")
            _write_result("ok")
            return 0

        raw_text = Path(args.release_notes_file).read_text(encoding="utf-8")
        validate_release_notes_shape(
            raw_text,
            args.version,
            feature_releases_path=feature_releases_path,
        )
        sanitized = sanitize_release_notes(raw_text, args.version).rstrip("\n")
        sections = [sanitized]
        if args.release_visuals_file:
            release_visuals = Path(args.release_visuals_file).read_text(
                encoding="utf-8"
            ).strip()
            if release_visuals:
                if not release_visuals.startswith("## See the difference\n"):
                    raise ReleaseBodyIntegrityError(
                        "release visuals must begin with '## See the difference'"
                    )
                sections.append(release_visuals)
        sections.extend(
            [
                build_installation_section(args.version),
                build_rollback_section(args),
            ]
        )
        comparison = build_source_comparison(args)
        if comparison:
            sections.append(comparison)
        rendered = "\n\n".join(sections) + "\n"
        validate_release_body_shape(
            rendered,
            args.version,
            feature_releases_path=feature_releases_path,
        )
        Path(args.output).write_text(rendered, encoding="utf-8")
        _write_result("ok")
        return 0
    except FeatureRegistryError as exc:
        _write_result("registry", str(exc))
        print(f"feature release registry error: {exc}", file=sys.stderr)
        return 3
    except ReleaseBodyIntegrityError as exc:
        _write_result("notes", str(exc))
        print(f"release body integrity check failed: {exc}", file=sys.stderr)
        return 1
    except Exception as exc:
        _write_result("error", f"{type(exc).__name__}: {exc}")
        print(f"release body validator operational error: {type(exc).__name__}: {exc}", file=sys.stderr)
        return 4


if __name__ == "__main__":
    raise SystemExit(main())
