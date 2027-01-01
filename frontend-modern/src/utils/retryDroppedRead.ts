// A phone that changes network, or a browser that loses a connection, drops
// whatever was being read at that moment. The next try nearly always works.
const RETRY_DELAYS_MS = import.meta.env.MODE === 'test' ? [0, 0] : [300, 1200];

/** Runs a read again, twice at most, when it was dropped rather than answered. */
export async function retryDroppedRead<T>(
  read: () => Promise<T>,
  wasDropped: (error: unknown) => boolean,
): Promise<T> {
  for (const delay of RETRY_DELAYS_MS) {
    try {
      return await read();
    } catch (error) {
      if (!wasDropped(error)) throw error;
      await new Promise((resolve) => setTimeout(resolve, delay));
    }
  }
  return read();
}

/** The API client's word for a request Pulse never answered. */
export const isUnansweredByPulse = (error: unknown): boolean =>
  error instanceof Error && error.name === 'PulseUnreachableError';

// A tab left open across a Pulse update still asks for the old build's page
// files, which are gone. Each browser words the failed import differently.
export const isPageDownloadError = (error: unknown): boolean =>
  error instanceof Error &&
  /dynamically imported module|importing a module script failed|unable to preload css/i.test(
    error.message,
  );
