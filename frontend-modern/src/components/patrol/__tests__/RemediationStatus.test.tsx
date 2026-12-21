import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';

import { RemediationStatus } from '../RemediationStatus';

describe('RemediationStatus', () => {
  afterEach(cleanup);

  it('wires aria-expanded and aria-controls to keyboard-scrollable command output', () => {
    const { container } = render(() => (
      <RemediationStatus
        result={{
          approved: true,
          executed: true,
          finding_id: 'finding-1',
          message: 'Restarted service',
          success: true,
          exit_code: 0,
          output: 'restarted nginx.service cleanly',
        }}
      />
    ));

    const icon = container.querySelector('svg');
    expect(icon).toHaveAttribute('aria-hidden', 'true');

    const toggle = screen.getByRole('button', { name: 'Show output' });
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    const outputId = toggle.getAttribute('aria-controls');
    expect(outputId).toBeTruthy();

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    expect(toggle).toHaveTextContent('Hide output');

    const output = screen.getByLabelText('Command output');
    expect(output).toHaveAttribute('id', outputId);
    expect(output).toHaveAttribute('tabindex', '0');
    expect(output).toHaveTextContent('restarted nginx.service cleanly');
  });
});
