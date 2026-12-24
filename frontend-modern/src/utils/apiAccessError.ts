/** Only final HTTP status establishes an access failure, never transport text. */
export function getAPIReadAccessErrorMessage(error: unknown): string | null {
  if (!error || typeof error !== 'object' || !('status' in error)) return null;
  switch (error.status) {
    case 401:
      return 'Sign in again or check your API token.';
    case 403:
      return 'Access denied. Check your permissions and license plan.';
    default:
      return null;
  }
}

/**
 * The server's reason for turning a write down, or null when the outcome is not
 * known. A client-error status is the server's answer before it changes
 * anything; a server error, a timeout or a lost reply may follow an accepted
 * write.
 */
export function getAPIWriteRefusalReason(error: unknown): string | null {
  if (!(error instanceof Error) || !('status' in error)) return null;
  const { status } = error;
  if (typeof status !== 'number' || status < 400 || status >= 500 || status === 408) return null;
  return error.message.trim() || null;
}
