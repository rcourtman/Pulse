import { logger } from '@/utils/logger';

export function copyToClipboardFallback(text: string): boolean {
  if (typeof document === 'undefined') {
    return false;
  }

  const focused = document.activeElement;
  const textArea = document.createElement('textarea');
  textArea.value = text;
  textArea.style.position = 'fixed';
  textArea.style.left = '-999999px';
  textArea.style.top = '-999999px';
  document.body.appendChild(textArea);
  textArea.focus();
  textArea.select();

  try {
    return document.execCommand('copy');
  } catch (error) {
    logger.error('Fallback copy failed', error);
    return false;
  } finally {
    document.body.removeChild(textArea);
    // Selecting the text took focus from the button that was pressed.
    if (focused instanceof HTMLElement && focused !== document.body) {
      focused.focus({ preventScroll: true });
    }
  }
}

export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      try {
        await navigator.clipboard.writeText(text);
        return true;
      } catch (error) {
        logger.warn('Clipboard API copy failed, attempting fallback copy.', error);
      }
    }

    return copyToClipboardFallback(text);
  } catch (err) {
    logger.error('Failed to copy to clipboard', err);
    return false;
  }
}
