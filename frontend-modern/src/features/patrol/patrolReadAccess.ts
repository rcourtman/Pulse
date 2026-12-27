const UNAVAILABLE = new Set([401, 402, 403, 404]);

/**
 * True where a read failed because this session may not make it or the server is
 * too old to answer it. Those parts of the page stay hidden. Any other failure is
 * one to say, because an absent part reads as nothing to report.
 */
export const isPatrolReadUnavailable = (cause: unknown): boolean =>
  UNAVAILABLE.has((cause as { status?: number } | null)?.status ?? 0);
