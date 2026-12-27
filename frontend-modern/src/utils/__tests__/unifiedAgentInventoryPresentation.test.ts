import { describe, expect, it } from 'vitest';
import {
  getUnifiedAgentClipboardCopyErrorMessage,
  getUnifiedAgentClipboardCopySuccessMessage,
  getUnifiedAgentCommandAccessOptionLabel,
} from '@/utils/unifiedAgentInventoryPresentation';

describe('unifiedAgentInventoryPresentation', () => {
  it('returns canonical unified-agent operational action copy', () => {
    expect(getUnifiedAgentCommandAccessOptionLabel()).toBe(
      'Allow Pulse to run commands on this host',
    );
    expect(getUnifiedAgentClipboardCopySuccessMessage()).toBe('Copied to clipboard');
    expect(getUnifiedAgentClipboardCopyErrorMessage()).toBe('Failed to copy');
  });
});
