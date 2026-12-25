import { createSignal } from 'solid-js';

/**
 * True while the open webhook form holds edits. The form lives in one tab of the
 * Alerts page and is gone once that tab closes, so the page asks first.
 */
export const [hasUnsavedWebhookDraft, setHasUnsavedWebhookDraft] = createSignal(false);
