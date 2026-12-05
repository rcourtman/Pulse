#!/usr/bin/env python3
"""Create and verify immutable Pulse release-candidate manifests."""

from __future__ import annotations

import argparse
import hashlib
import json
import re
import sys
from pathlib import Path, PurePosixPath
from typing import Any


SCHEMA_VERSION = 1
VERSION_PATTERN = re.compile(
    r"^[0-9]+\.[0-9]+\.[0-9]+(?:-(?:rc|alpha|beta)\.[0-9]+)?$"
)
RELEASE_NOTE_VISUAL_PATTERN = re.compile(
    r"^release-note-[a-z0-9]+(?:-[a-z0-9]+)*-(?:before|now)\.png$"
)
MAX_RELEASE_NOTE_VISUAL_ASSETS = 20
_MD_INLINE_DEST_RE = re.compile(
    r"!?\[(?:[^\[\]]|\[[^\]]*\])*\]\(\s*(?:<([^>\n]+)>|([^\s)\n]+))(?:\s+(?:\"[^\"]*\"|'[^']*'|\([^)]*\)))?\s*\)"
)
_HTML_LINK_ATTR_RE = re.compile(
    r"<(?:a|img)\b[^>]*?\b(?:href|src)\s*=\s*(?:\"([^\"]*)\"|'([^']*)'|([^\s>]+))",
    re.IGNORECASE,
)
_MD_REF_DEF_DEST_RE = re.compile(r"^\s*\[[^\]]+\]:\s*<?([^\s>]+)>?", re.MULTILINE)
_MD_AUTOLINK_DEST_RE = re.compile(r"<((?:https?:)?//[^>\s]+)>", re.IGNORECASE)
_MD_BARE_DEST_RE = re.compile(r"(?<![\w@])((?:https?:)?//[^\s<>()\[\]\"\']+)", re.IGNORECASE)
_GITHUB_RELEASE_DOWNLOAD_PATH_RE = re.compile(
    r"^/(?P<repo>[^/]+/[^/]+)/releases/download/(?P<tag>[^/]+)/(?P<name>release-note-[^/]+)$"
)
_ISO8601_TIMESTAMP_RE = re.compile(
    r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|(?P<tz_sign>[+-])(?P<tz_h>\d{2}):(?P<tz_m>\d{2}))$"
)


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def collect_assets(release_dir: Path) -> list[dict[str, Any]]:
    if not release_dir.is_dir():
        raise ValueError(f"release directory does not exist: {release_dir}")

    assets: list[dict[str, Any]] = []
    for path in sorted(release_dir.rglob("*")):
        if path.is_symlink():
            raise ValueError(f"release candidate must not contain symlinks: {path}")
        if not path.is_file():
            continue
        relative = path.relative_to(release_dir).as_posix()
        assets.append(
            {
                "name": relative,
                "size": path.stat().st_size,
                "sha256": sha256_file(path),
            }
        )

    if not assets:
        raise ValueError(f"release candidate is empty: {release_dir}")
    return assets


def validate_version(version: str) -> None:
    if not VERSION_PATTERN.fullmatch(version):
        raise ValueError(f"invalid release version: {version!r}")


def create_manifest(release_dir: Path, version: str, source_sha: str) -> dict[str, Any]:
    validate_version(version)
    if not re.fullmatch(r"[0-9a-f]{40}", source_sha):
        raise ValueError("source SHA must be a full lowercase Git commit SHA")
    return {
        "schema_version": SCHEMA_VERSION,
        "version": version,
        "tag": f"v{version}",
        "source_sha": source_sha,
        "assets": collect_assets(release_dir),
    }


def load_manifest(path: Path) -> dict[str, Any]:
    try:
        payload = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ValueError(f"cannot read release candidate manifest {path}: {exc}") from exc
    if not isinstance(payload, dict):
        raise ValueError("release candidate manifest must be a JSON object")
    if payload.get("schema_version") != SCHEMA_VERSION:
        raise ValueError(
            f"unsupported release candidate manifest schema: {payload.get('schema_version')!r}"
        )
    if not isinstance(payload.get("assets"), list) or not payload["assets"]:
        raise ValueError("release candidate manifest must contain assets")
    return payload


def manifest_assets_by_name(manifest: dict[str, Any]) -> dict[str, dict[str, Any]]:
    result: dict[str, dict[str, Any]] = {}
    for index, asset in enumerate(manifest["assets"]):
        if not isinstance(asset, dict):
            raise ValueError(f"manifest asset {index} must be an object")
        name = asset.get("name")
        size = asset.get("size")
        digest = asset.get("sha256")
        if not isinstance(name, str) or not name:
            raise ValueError(f"manifest asset {index} has invalid name: {name!r}")
        relative_name = PurePosixPath(name)
        if (
            relative_name.is_absolute()
            or relative_name.as_posix() != name
            or "\\" in name
            or any(part in {"", ".", ".."} for part in relative_name.parts)
        ):
            raise ValueError(f"manifest asset {index} has invalid name: {name!r}")
        if not isinstance(size, int) or isinstance(size, bool) or size < 0:
            raise ValueError(f"manifest asset {name!r} has invalid size: {size!r}")
        if not isinstance(digest, str) or not re.fullmatch(r"[0-9a-f]{64}", digest):
            raise ValueError(f"manifest asset {name!r} has invalid SHA-256 digest")
        if name in result:
            raise ValueError(f"manifest contains duplicate asset: {name}")
        result[name] = asset
    return result


def verify_manifest_identity(
    manifest: dict[str, Any], expected_version: str, expected_source_sha: str
) -> None:
    if manifest.get("version") != expected_version:
        raise ValueError(
            f"candidate version {manifest.get('version')!r} does not match {expected_version!r}"
        )
    if manifest.get("tag") != f"v{expected_version}":
        raise ValueError(f"candidate tag does not match v{expected_version}")
    if manifest.get("source_sha") != expected_source_sha:
        raise ValueError(
            f"candidate source SHA {manifest.get('source_sha')!r} does not match "
            f"{expected_source_sha!r}"
        )


def verify_local(
    release_dir: Path,
    manifest: dict[str, Any],
    expected_version: str,
    expected_source_sha: str,
) -> None:
    verify_manifest_identity(manifest, expected_version, expected_source_sha)

    expected = manifest_assets_by_name(manifest)
    actual = {asset["name"]: asset for asset in collect_assets(release_dir)}
    if set(actual) != set(expected):
        missing = sorted(set(expected) - set(actual))
        extra = sorted(set(actual) - set(expected))
        raise ValueError(f"candidate asset set mismatch: missing={missing}, extra={extra}")
    for name, expected_asset in expected.items():
        actual_asset = actual[name]
        if actual_asset["size"] != expected_asset["size"]:
            raise ValueError(f"candidate asset size mismatch: {name}")
        if actual_asset["sha256"] != expected_asset["sha256"]:
            raise ValueError(f"candidate asset digest mismatch: {name}")


def load_release_assets(path: Path) -> list[dict[str, Any]]:
    try:
        payload = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ValueError(f"cannot read release asset metadata {path}: {exc}") from exc
    if not isinstance(payload, list):
        raise ValueError("release asset metadata must be a JSON array")
    if payload and any(isinstance(item, list) for item in payload):
        if not all(isinstance(item, list) for item in payload):
            raise ValueError("paginated release asset metadata contains a non-array page")
        payload = [asset for page in payload for asset in page]
    if not all(isinstance(item, dict) for item in payload):
        raise ValueError("release asset metadata contains a non-object entry")
    return payload


def inventory_signatures(
    assets: list[dict[str, Any]],
    label: str,
    *,
    allow_missing_digest: bool = False,
) -> list[tuple[int, str, int, str, str]]:
    """Validate every asset row strictly (id, name, size, ISO-8601 updated_at, sha256 digest)."""
    if not assets:
        raise ValueError(f"{label} release asset inventory is empty")
    seen_ids: set[int] = set()
    rows: list[tuple[int, str, int, str, str]] = []
    for index, asset in enumerate(assets):
        if not isinstance(asset, dict):
            raise ValueError(f"{label} asset row {index} is not an object")
        aid = asset.get("id")
        if not isinstance(aid, int) or isinstance(aid, bool) or aid <= 0:
            raise ValueError(
                f"{label} asset row {index} ({asset.get('name')!r}) has missing or invalid positive integer id {aid!r}"
            )
        if aid in seen_ids:
            raise ValueError(f"{label} asset inventory contains duplicate id {aid}")
        seen_ids.add(aid)
        name = asset.get("name")
        if not isinstance(name, str) or not name:
            raise ValueError(f"{label} asset {aid} has invalid name {name!r}")
        size = asset.get("size")
        if not isinstance(size, int) or isinstance(size, bool) or size < 0:
            raise ValueError(f"{label} asset {aid} has invalid size {size!r}")
        updated_at = asset.get("updated_at")
        ts_match = _ISO8601_TIMESTAMP_RE.fullmatch(updated_at) if isinstance(updated_at, str) else None
        if ts_match is None:
            raise ValueError(f"{label} asset {aid} has missing or invalid updated_at {updated_at!r}")
        if ts_match.group("tz_h") is not None:
            tz_h = int(ts_match.group("tz_h"))
            tz_m = int(ts_match.group("tz_m"))
            if tz_h > 23 or tz_m > 59:
                raise ValueError(
                    f"{label} asset {aid} has invalid timezone offset in updated_at {updated_at!r}"
                )
        from datetime import datetime
        try:
            datetime.fromisoformat(updated_at.replace("Z", "+00:00"))
        except ValueError as exc:
            raise ValueError(
                f"{label} asset {aid} has invalid calendar timestamp {updated_at!r}: {exc}"
            ) from exc
        digest = asset.get("digest")
        if digest is None and allow_missing_digest:
            digest_val = ""
        elif not isinstance(digest, str) or not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
            raise ValueError(f"{label} asset {aid} has missing or invalid SHA-256 digest {digest!r}")
        else:
            digest_val = digest
        rows.append((aid, name, size, updated_at, digest_val))
    return sorted(rows)


def compare_inventories(
    expected_path: Path,
    actual_path: Path,
    *,
    allow_missing_digest: bool = False,
    allow_added_assets: dict[str, str] | None = None,
) -> list[tuple[int, str, int, str, str]]:
    expected_rows = inventory_signatures(
        load_release_assets(expected_path),
        "Validated",
        allow_missing_digest=allow_missing_digest,
    )
    actual_rows = inventory_signatures(
        load_release_assets(actual_path),
        "Current",
        allow_missing_digest=allow_missing_digest,
    )
    if not allow_added_assets:
        if expected_rows != actual_rows:
            raise ValueError("release asset inventory changed after validation")
        return expected_rows

    expected_set = set(expected_rows)
    remaining_actual = [row for row in actual_rows if row not in expected_set]
    matched_actual = [row for row in actual_rows if row in expected_set]
    if sorted(matched_actual) != expected_rows:
        raise ValueError("release asset inventory changed after validation")
    if len(remaining_actual) != len(allow_added_assets):
        raise ValueError(
            f"unexpected added asset count: expected {len(allow_added_assets)}, got {len(remaining_actual)}"
        )
    seen_added: set[str] = set()
    for _aid, name, size, _updated_at, digest in remaining_actual:
        if name not in allow_added_assets or name in seen_added:
            raise ValueError(f"unexpected added asset {name!r} after validation")
        expected_digest = allow_added_assets[name]
        if size <= 0 or digest != expected_digest:
            raise ValueError(
                f"added asset {name!r} failed verification: size={size}, digest={digest!r}, expected={expected_digest!r}"
            )
        seen_added.add(name)
    return expected_rows


_MD_REF_DEF_KV_RE = re.compile(r"^\s*\[([^\]]+)\]:\s*(?:<([^>\n]+)>|([^\s\n]+))", re.MULTILINE)
_MD_REF_USAGE_RE = re.compile(r"!?\[([^\]]+)\]\[([^\]]*)\]")
_MD_SHORTCUT_REF_RE = re.compile(r"!?\[([^\]]+)\](?![\(\[])")


def _leading_columns(line: str) -> int:
    cols = 0
    for ch in line:
        if ch == " ":
            cols += 1
        elif ch == "\t":
            cols += 4 - (cols % 4)
        else:
            break
    return cols


def _strip_invisible_markdown(body: str) -> str:
    """Remove fenced code blocks, CommonMark indented code blocks (respecting headings & loose lists), and HTML comments."""
    lines_out: list[str] = []
    in_fence = False
    fence_char = ""
    fence_len = 0
    can_start_indented_code = True
    list_content_indent: int | None = None
    for raw_line in body.replace("\r\n", "\n").replace("\r", "\n").splitlines():
        stripped = raw_line.lstrip()
        indent = _leading_columns(raw_line)
        fence_match = re.match(r"^(`{3,}|~{3,})", stripped)
        if fence_match and indent < (list_content_indent + 4 if list_content_indent is not None else 4):
            marker = fence_match.group(1)
            if not in_fence:
                in_fence = True
                fence_char = marker[0]
                fence_len = len(marker)
                lines_out.append("")
                can_start_indented_code = True
                continue
            if marker[0] == fence_char and len(marker) >= fence_len and stripped[len(marker):].strip() == "":
                in_fence = False
                lines_out.append("")
                can_start_indented_code = True
                continue
        if in_fence:
            lines_out.append("")
            continue
        if not stripped:
            lines_out.append("")
            can_start_indented_code = True
            # Blank lines preserve list_content_indent for loose list continuations!
            continue
        # If we were in a list item and see a non-blank line at lower indent, exit list context
        # unless it opens a new list item below.
        if list_content_indent is not None and indent < list_content_indent:
            list_content_indent = None
        code_threshold = (list_content_indent + 4) if list_content_indent is not None else 4
        if indent >= code_threshold and can_start_indented_code:
            lines_out.append("")
            can_start_indented_code = True
            continue
        # ATX headings and thematic breaks terminate blocks (the next line MAY start an indented code block!).
        if indent < 4 and (
            re.match(r"^#{1,6}(?:\s|$)", stripped)
            or re.match(r"^(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$", stripped)
        ):
            list_content_indent = None
            can_start_indented_code = True
            lines_out.append(raw_line)
            continue
        list_match = re.match(r"^([ ]{0,3})([-*+]|\d+[.)])([ ]+)", raw_line)
        if list_match:
            list_content_indent = len(list_match.group(1)) + len(list_match.group(2)) + len(list_match.group(3))
            can_start_indented_code = False
            lines_out.append(raw_line)
            continue
        can_start_indented_code = False
        lines_out.append(raw_line)
    without_code = "\n".join(lines_out)
    return re.sub(r"<!--.*?-->", " ", without_code, flags=re.DOTALL)


def _extract_body_destinations(body: str) -> list[tuple[str, bool]]:
    """Return rendered (destination, is_bare_url) pairs, excluding comments, code, and unused ref defs."""
    visible = _strip_invisible_markdown(body)
    ref_defs: dict[str, str] = {}
    non_def_lines: list[str] = []
    vis_lines = visible.splitlines()
    idx = 0
    while idx < len(vis_lines):
        line = vis_lines[idx]
        m = _MD_REF_DEF_KV_RE.match(line)
        if m:
            key = " ".join(m.group(1).strip().lower().split())
            dest = (m.group(2) or m.group(3) or "").strip()
            if key and dest:
                ref_defs.setdefault(key, dest)
            idx += 1
            continue
        m_hdr = re.match(r"^[ \t]{0,3}\[([^\]]+)\]:[ \t]*$", line)
        if m_hdr and idx + 1 < len(vis_lines):
            m_next = re.match(r"^[ \t]*(?:<([^>\n]+)>|([^\s\n]+))", vis_lines[idx + 1])
            if m_next:
                key = " ".join(m_hdr.group(1).strip().lower().split())
                dest = (m_next.group(1) or m_next.group(2) or "").strip()
                if key and dest:
                    ref_defs.setdefault(key, dest)
                idx += 2
                continue
        non_def_lines.append(line)
        idx += 1
    # Strip inline code spans (`...`) before extracting rendered destinations.
    prose = re.sub(r"(`+)(?:(?!\1).)*?\1", " ", "\n".join(non_def_lines), flags=re.DOTALL)

    destinations: list[tuple[str, bool]] = []
    for match in _MD_INLINE_DEST_RE.finditer(prose):
        dest = (match.group(1) or match.group(2) or "").strip()
        if dest:
            destinations.append((dest, False))
    without_inline = _MD_INLINE_DEST_RE.sub(" ", prose)
    for match in _MD_REF_USAGE_RE.finditer(without_inline):
        label = (match.group(2) or match.group(1)).strip()
        key = " ".join(label.lower().split())
        if key in ref_defs:
            destinations.append((ref_defs[key], False))
    without_ref_pairs = _MD_REF_USAGE_RE.sub(" ", without_inline)
    for match in _MD_SHORTCUT_REF_RE.finditer(without_ref_pairs):
        key = " ".join(match.group(1).strip().lower().split())
        if key in ref_defs:
            destinations.append((ref_defs[key], False))
    for match in _MD_AUTOLINK_DEST_RE.finditer(prose):
        destinations.append((match.group(1).strip(), False))
    for match in _HTML_LINK_ATTR_RE.finditer(prose):
        dest = (match.group(1) or match.group(2) or match.group(3) or "").strip()
        if dest:
            destinations.append((dest, False))
    stripped = _HTML_LINK_ATTR_RE.sub(" ", _MD_AUTOLINK_DEST_RE.sub(" ", _MD_INLINE_DEST_RE.sub(" ", prose)))
    for match in _MD_BARE_DEST_RE.finditer(stripped):
        destinations.append((match.group(1).strip(), True))
    return destinations


def release_note_visual_assets(
    body: str,
    expected_tag: str,
    expected_repo: str | None = None,
) -> set[str]:
    import posixpath
    from urllib.parse import unquote, urlsplit

    assets: set[str] = set()
    for raw_dest, is_bare in _extract_body_destinations(body):
        cleaned = raw_dest.strip().rstrip(".,;:!?'\"") if is_bare else raw_dest.strip()
        if not cleaned:
            continue
        parsed = urlsplit(cleaned)
        is_relative_github = False
        if not parsed.scheme and not parsed.netloc:
            if not cleaned.startswith("/"):
                continue
            is_relative_github = True
            parsed = urlsplit("https://github.com" + cleaned)
        elif not parsed.scheme and parsed.netloc:
            parsed = urlsplit("https:" + cleaned)
        scheme = parsed.scheme.lower()
        if scheme not in ("http", "https"):
            continue
        hostname = (parsed.hostname or "").lower()
        if hostname not in ("github.com", "www.github.com"):
            continue
        port_invalid = False
        port: int | None = None
        try:
            port = parsed.port
        except ValueError:
            port_invalid = True
        decoded_path = unquote(parsed.path or "")
        norm_path = posixpath.normpath(decoded_path) if decoded_path.startswith("/") else decoded_path
        if norm_path.startswith("//"):
            norm_path = "/" + norm_path.lstrip("/")
        match = _GITHUB_RELEASE_DOWNLOAD_PATH_RE.fullmatch(norm_path)
        if not match:
            continue
        repo = match.group("repo")
        tag = match.group("tag")
        name = match.group("name")
        if is_relative_github:
            raise BodyVisualMismatchError(
                f"release-note visual URL must be an absolute https://github.com URL, got {raw_dest!r}"
            )
        if port_invalid or scheme != "https" or port not in (None, 443):
            raise BodyVisualMismatchError(
                f"release-note visual URL must use https on the default GitHub port, got {raw_dest!r}"
            )
        if expected_repo is not None and repo.lower() != expected_repo.lower():
            raise BodyVisualMismatchError(
                f"release-note visual URL points to unexpected repository {repo!r}; "
                f"expected {expected_repo!r}"
            )
        if tag != expected_tag:
            raise BodyVisualMismatchError(
                f"release-note visual URL points to tag {tag!r}; expected {expected_tag!r}"
            )
        if not RELEASE_NOTE_VISUAL_PATTERN.fullmatch(name):
            raise BodyVisualMismatchError(
                f"invalid release-note visual sidecar name in URL: {name!r}"
            )
        assets.add(name)
    if len(assets) > MAX_RELEASE_NOTE_VISUAL_ASSETS:
        raise ValueError(
            "release body references too many release-note visual sidecars: "
            f"{len(assets)} > {MAX_RELEASE_NOTE_VISUAL_ASSETS}"
        )
    return assets


class AssetMismatchError(ValueError):
    """Raised ONLY when stored GitHub release assets fail comparison against a valid manifest."""


class BodyVisualMismatchError(ValueError):
    """Raised when release-body visual sidecar links disagree with uploaded sidecars.

    Derived from editable release body text, so this NEVER authorizes deleting candidate binaries.
    """


def verify_release(
    manifest: dict[str, Any],
    release_assets: list[dict[str, Any]],
    auxiliary_assets: set[str] | None = None,
) -> None:
    expected = manifest_assets_by_name(manifest)
    expected_auxiliary = set(auxiliary_assets or ())
    overlap = sorted(set(expected) & expected_auxiliary)
    if overlap:
        raise ValueError(f"auxiliary assets overlap candidate manifest: {overlap}")
    invalid_auxiliary = sorted(
        name
        for name in expected_auxiliary
        if not RELEASE_NOTE_VISUAL_PATTERN.fullmatch(name)
    )
    if invalid_auxiliary:
        raise ValueError(
            f"invalid release-note visual sidecar name(s): {invalid_auxiliary}"
        )
    if len(expected_auxiliary) > MAX_RELEASE_NOTE_VISUAL_ASSETS:
        raise ValueError(
            "published release contains too many release-note visual sidecars: "
            f"{len(expected_auxiliary)} > {MAX_RELEASE_NOTE_VISUAL_ASSETS}"
        )
    actual: dict[str, dict[str, Any]] = {}
    for index, asset in enumerate(release_assets):
        if not isinstance(asset, dict):
            raise ValueError(f"release asset {index} must be an object")
        name = asset.get("name")
        if not isinstance(name, str) or not name:
            raise ValueError(f"release asset {index} has no valid name")
        if name in actual:
            raise ValueError(f"release contains duplicate asset: {name}")
        actual[name] = asset

    # 1. Validate metadata completeness for EVERY actual release asset (expected, extra,
    #    and visual sidecar) BEFORE any comparison that can raise AssetMismatchError.
    #    Incomplete or malformed GitHub API inventory MUST fail as operational ValueError
    #    so healthy draft assets are never deleted.
    for name, actual_asset in actual.items():
        actual_size = actual_asset.get("size")
        if not isinstance(actual_size, int) or isinstance(actual_size, bool) or actual_size < 0:
            raise ValueError(f"release asset {name!r} has missing or invalid size: {actual_size!r}")
        if name in expected_auxiliary and actual_size == 0:
            raise BodyVisualMismatchError(f"published auxiliary asset is empty: {name}")
        actual_digest = actual_asset.get("digest")
        if not isinstance(actual_digest, str) or not re.fullmatch(
            r"sha256:[0-9a-f]{64}", actual_digest
        ):
            raise ValueError(
                f"release asset {name!r} has missing or invalid SHA-256 digest: {actual_digest!r}"
            )

    # 2. Validate core manifest asset set & non-visual extras.
    #    Visual sidecars matching RELEASE_NOTE_VISUAL_PATTERN are checked separately below
    #    so editing a screenshot URL in the release body never authorizes deleting binaries.
    missing_manifest = sorted(set(expected) - set(actual))
    extra_non_visual = sorted(
        name
        for name in (set(actual) - set(expected))
        if not RELEASE_NOTE_VISUAL_PATTERN.fullmatch(name)
    )
    if missing_manifest or extra_non_visual:
        raise AssetMismatchError(
            f"published asset set mismatch: missing={missing_manifest}, extra={extra_non_visual}"
        )

    for name, expected_asset in expected.items():
        actual_asset = actual[name]
        if actual_asset["size"] != expected_asset["size"]:
            raise AssetMismatchError(f"published asset size mismatch: {name}")
        expected_digest = f"sha256:{expected_asset['sha256']}"
        if actual_asset["digest"] != expected_digest:
            raise AssetMismatchError(
                f"published asset digest mismatch: {name}; "
                f"expected {expected_digest}, got {actual_asset['digest']!r}"
            )

    # 3. Validate editable-body visual sidecars separately (never authorizes binary deletion).
    actual_visuals = {
        name
        for name in (set(actual) - set(expected))
        if RELEASE_NOTE_VISUAL_PATTERN.fullmatch(name)
    }
    if actual_visuals != expected_auxiliary:
        missing_visuals = sorted(expected_auxiliary - actual_visuals)
        extra_visuals = sorted(actual_visuals - expected_auxiliary)
        raise BodyVisualMismatchError(
            f"published release-note visual sidecar mismatch: "
            f"missing={missing_visuals}, extra={extra_visuals}"
        )


def verify_visual_assets(
    release_assets: list[dict[str, Any]],
    auxiliary_assets: set[str],
) -> None:
    """Verify release-body visual sidecar links against stored GitHub release assets.

    Used on the legacy/standalone validation path so published release edits with broken or
    orphaned screenshot links cannot receive a green validation status.
    """
    expected_auxiliary = set(auxiliary_assets or ())
    invalid_auxiliary = sorted(
        name
        for name in expected_auxiliary
        if not RELEASE_NOTE_VISUAL_PATTERN.fullmatch(name)
    )
    if invalid_auxiliary:
        raise ValueError(
            f"invalid release-note visual sidecar name(s): {invalid_auxiliary}"
        )
    if len(expected_auxiliary) > MAX_RELEASE_NOTE_VISUAL_ASSETS:
        raise ValueError(
            "published release contains too many release-note visual sidecars: "
            f"{len(expected_auxiliary)} > {MAX_RELEASE_NOTE_VISUAL_ASSETS}"
        )
    actual: dict[str, dict[str, Any]] = {}
    for index, asset in enumerate(release_assets):
        if not isinstance(asset, dict):
            raise ValueError(f"release asset {index} must be an object")
        name = asset.get("name")
        if not isinstance(name, str) or not name:
            raise ValueError(f"release asset {index} has no valid name")
        if name in actual:
            raise ValueError(f"release contains duplicate asset: {name}")
        actual[name] = asset

    actual_visuals = {
        name for name in actual if RELEASE_NOTE_VISUAL_PATTERN.fullmatch(name)
    }
    for name in sorted(actual_visuals):
        asset = actual[name]
        size = asset.get("size")
        if not isinstance(size, int) or isinstance(size, bool) or size < 0:
            raise ValueError(f"published auxiliary asset has invalid size: {name}")
        if size == 0:
            raise BodyVisualMismatchError(f"published auxiliary asset is empty: {name}")
        digest = asset.get("digest")
        if not isinstance(digest, str) or not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
            raise ValueError(f"published auxiliary asset has no SHA-256 digest: {name}")

    if actual_visuals != expected_auxiliary:
        missing_visuals = sorted(expected_auxiliary - actual_visuals)
        extra_visuals = sorted(actual_visuals - expected_auxiliary)
        raise BodyVisualMismatchError(
            f"published release-note visual sidecar mismatch: "
            f"missing={missing_visuals}, extra={extra_visuals}"
        )


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)

    create = subparsers.add_parser("create")
    create.add_argument("--release-dir", type=Path, required=True)
    create.add_argument("--version", required=True)
    create.add_argument("--source-sha", required=True)
    create.add_argument("--output", type=Path, required=True)

    local = subparsers.add_parser("verify-local")
    local.add_argument("--release-dir", type=Path, required=True)
    local.add_argument("--manifest", type=Path, required=True)
    local.add_argument("--version", required=True)
    local.add_argument("--source-sha", required=True)

    release = subparsers.add_parser("verify-release")
    release.add_argument("--manifest", type=Path, required=True)
    release.add_argument("--assets-json", type=Path, required=True)
    release.add_argument("--version", required=True)
    release.add_argument("--source-sha", required=True)
    release.add_argument("--release-body-file", type=Path)
    release.add_argument("--repo")
    release.add_argument("--require-row-metadata", action="store_true")
    release.add_argument("--result-file", type=Path)

    visuals = subparsers.add_parser("verify-visuals")
    visuals.add_argument("--assets-json", type=Path, required=True)
    visuals.add_argument("--release-body-file", type=Path, required=True)
    visuals.add_argument("--version", required=True)
    visuals.add_argument("--repo", required=True)
    visuals.add_argument("--result-file", type=Path)

    compare = subparsers.add_parser("compare-inventories")
    compare.add_argument("--expected", type=Path, required=True)
    compare.add_argument("--actual", type=Path, required=True)
    compare.add_argument("--print-ids", action="store_true")
    compare.add_argument("--allow-missing-digest", action="store_true")
    compare.add_argument("--allow-added-asset", action="append", default=[])
    return parser.parse_args()


def _write_verify_result(result_file: Path | None, category: str, message: str = "") -> None:
    if result_file is None:
        return
    try:
        result_file.write_text(
            json.dumps({"category": category, "message": message}) + "\n",
            encoding="utf-8",
        )
    except OSError:
        pass


def main() -> int:
    args = parse_args()
    result_file = getattr(args, "result_file", None)
    try:
        if args.command == "create":
            manifest = create_manifest(args.release_dir, args.version, args.source_sha)
            args.output.parent.mkdir(parents=True, exist_ok=True)
            args.output.write_text(
                json.dumps(manifest, indent=2, sort_keys=True) + "\n",
                encoding="utf-8",
            )
            print(
                f"Release candidate manifest created: assets={len(manifest['assets'])} "
                f"version={args.version} source_sha={args.source_sha}"
            )
        elif args.command == "verify-local":
            manifest = load_manifest(args.manifest)
            verify_local(args.release_dir, manifest, args.version, args.source_sha)
            print(
                f"Release candidate verified locally: assets={len(manifest['assets'])} "
                f"version={args.version} source_sha={args.source_sha}"
            )
        elif args.command == "verify-visuals":
            validate_version(args.version)
            if not isinstance(args.repo, str) or "/" not in args.repo.strip():
                raise ValueError("--repo must be a non-empty owner/repo string")
            release_assets = load_release_assets(args.assets_json)
            body = args.release_body_file.read_text(encoding="utf-8")
            auxiliary_assets = release_note_visual_assets(
                body, f"v{args.version}", expected_repo=args.repo.strip()
            )
            verify_visual_assets(release_assets, auxiliary_assets)
            _write_verify_result(result_file, "ok")
            print(
                f"Published release visuals match body: auxiliary_assets={len(auxiliary_assets)} "
                f"version={args.version}"
            )
        elif args.command == "compare-inventories":
            if args.print_ids and args.allow_missing_digest:
                raise ValueError("--allow-missing-digest cannot be combined with --print-ids")
            if args.print_ids and args.allow_added_asset:
                raise ValueError("--allow-added-asset cannot be combined with --print-ids")
            allowed_added: dict[str, str] = {}
            for spec in args.allow_added_asset:
                if "=" not in spec:
                    raise ValueError(f"invalid --allow-added-asset spec {spec!r}; expected NAME=sha256:...")
                a_name, a_digest = spec.split("=", 1)
                if not a_name or not re.fullmatch(r"sha256:[0-9a-f]{64}", a_digest):
                    raise ValueError(f"invalid --allow-added-asset spec {spec!r}")
                allowed_added[a_name] = a_digest
            rows = compare_inventories(
                args.expected,
                args.actual,
                allow_missing_digest=args.allow_missing_digest,
                allow_added_assets=allowed_added or None,
            )
            if args.print_ids:
                for row in rows:
                    print(row[0])
        else:
            manifest = load_manifest(args.manifest)
            verify_manifest_identity(manifest, args.version, args.source_sha)
            release_assets = load_release_assets(args.assets_json)
            if args.require_row_metadata:
                inventory_signatures(release_assets, "Published")
            auxiliary_assets: set[str] = set()
            if args.release_body_file is not None:
                if not isinstance(args.repo, str) or "/" not in args.repo.strip():
                    raise ValueError("--repo is required when --release-body-file is provided")
                body = args.release_body_file.read_text(encoding="utf-8")
                auxiliary_assets = release_note_visual_assets(
                    body, f"v{args.version}", expected_repo=args.repo.strip()
                )
            verify_release(manifest, release_assets, auxiliary_assets)
            _write_verify_result(result_file, "ok")
            print(
                f"Published release matches candidate: assets={len(manifest['assets'])} "
                f"auxiliary_assets={len(auxiliary_assets)} "
                f"version={manifest['version']} source_sha={manifest['source_sha']}"
            )
    except AssetMismatchError as exc:
        _write_verify_result(result_file, "asset_mismatch", str(exc))
        print(f"release candidate verification failed: {exc}", file=sys.stderr)
        return 1
    except BodyVisualMismatchError as exc:
        _write_verify_result(result_file, "body_visual_mismatch", str(exc))
        print(f"release candidate verification failed: {exc}", file=sys.stderr)
        return 1
    except (OSError, ValueError) as exc:
        _write_verify_result(result_file, "operational_error", str(exc))
        print(f"release candidate verification failed: {exc}", file=sys.stderr)
        return 1
    except Exception as exc:
        _write_verify_result(result_file, "operational_error", f"{type(exc).__name__}: {exc}")
        print(f"release candidate verification operational error: {type(exc).__name__}: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
