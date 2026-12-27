import { describe, expect, it } from 'vitest';
import { apiErrorCode, apiErrorDetailField, readAPIErrorMessage } from '@/api/responseUtils';

describe('responseUtils structured API errors', () => {
  it('reads canonical code and detail fields from shared API errors', () => {
    const error = {
      code: 'vmware_connection_failed',
      details: {
        category: 'unsupported_version',
        error: 'VMware vCenter 6.7 is below the supported VI JSON release floor',
      },
    };

    expect(apiErrorCode(error)).toBe('vmware_connection_failed');
    expect(apiErrorDetailField(error, 'category')).toBe('unsupported_version');
    expect(apiErrorDetailField(error, 'error')).toBe(
      'VMware vCenter 6.7 is below the supported VI JSON release floor',
    );
  });
});

describe('readAPIErrorMessage', () => {
  const read = (body: string) =>
    readAPIErrorMessage(new Response(body, { status: 502 }), 'Failed with status 502');

  it('never shows the HTML page a reverse proxy sends', async () => {
    expect(await read('<html><body><h1>502 Bad Gateway</h1></body></html>')).toBe(
      'Failed with status 502',
    );
  });

  it('never shows a raw JSON body or a very long one', async () => {
    expect(await read('{"ok":false}')).toBe('Failed with status 502');
    expect(await read('x'.repeat(5000))).toBe('Failed with status 502');
  });

  it('keeps a message from Pulse', async () => {
    expect(await read('{"error":"Agent not found"}')).toBe('Agent not found');
    expect(await read('Agent not found\n')).toBe('Agent not found');
  });
});
