import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { getNodeModalTestResultPresentation } from '@/utils/nodeModalPresentation';
import type { NodeModalProps } from '../nodeModalModel';
import { NodeModalStatusFooter } from '../NodeModalStatusFooter';
import type { NodeModalState } from '../useNodeModalState';

const renderResult = (testResult: NonNullable<ReturnType<NodeModalState['testResult']>>) => {
  const state = {
    testResult: () => testResult,
    testResultPresentation: () => getNodeModalTestResultPresentation(testResult.status),
    guidedSetupMode: () => null,
    isEditingExistingNode: () => false,
    isTesting: () => false,
    handleTestConnection: vi.fn(),
  } as unknown as NodeModalState;
  const modalProps = {
    nodeType: 'pve',
    isOpen: true,
    onClose: vi.fn(),
  } as unknown as NodeModalProps;
  render(() => <NodeModalStatusFooter modalProps={modalProps} state={state} />);
};

describe('NodeModalStatusFooter', () => {
  afterEach(cleanup);

  it('links the certificate guide from a certificate error, without leaving the form', () => {
    renderResult({
      status: 'error',
      message: "This server's certificate does not match the SSL Fingerprint.",
    });
    const link = screen.getByRole('link', { name: 'How to fix certificate errors' });
    expect(link).toHaveAttribute(
      'href',
      '/docs/TROUBLESHOOTING#proxmox-or-pbs-certificate-validation-failed',
    );
    expect(link).toHaveAttribute('target', '_blank');
  });

  it('shows no certificate link for another error or a success', () => {
    renderResult({ status: 'error', message: 'Connection refused.' });
    renderResult({ status: 'success', message: 'Connected. The certificate was checked.' });
    expect(screen.getAllByRole('status')).toHaveLength(2);
    expect(screen.queryByRole('link')).toBeNull();
  });
});
