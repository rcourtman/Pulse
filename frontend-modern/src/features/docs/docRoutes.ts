// Shipped documentation lives at /docs/<path>.md as a static asset. The
// rendered viewer is the same path without the .md suffix, which cannot
// collide because every shipped file ends in .md and anything else falls
// through to the SPA.
export const DOC_ROUTE_PREFIX = '/docs';

export const docRouteForPath = (docPath: string): string =>
  `${DOC_ROUTE_PREFIX}/${normalizeDocPath(docPath)}`;

export const docAssetUrlForPath = (docPath: string): string =>
  `${DOC_ROUTE_PREFIX}/${normalizeDocPath(docPath)}.md`;

/** Strips a leading slash, a docs prefix, and a trailing .md suffix. */
export function normalizeDocPath(raw: string): string {
  let value = (raw ?? '').trim();
  value = value.replace(/^\/+/, '');
  if (value.toLowerCase().startsWith('docs/')) value = value.slice('docs/'.length);
  value = value.replace(/\.md$/i, '');
  value = value.replace(/^\/+|\/+$/g, '');
  return value;
}
