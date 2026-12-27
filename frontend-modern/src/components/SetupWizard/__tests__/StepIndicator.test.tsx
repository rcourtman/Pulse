import { render, screen } from '@solidjs/testing-library';
import { expect, it } from 'vitest';
import { StepIndicator } from '../StepIndicator';

it('gives every step readable text, including on phones where only its number shows', () => {
  render(() => <StepIndicator steps={['Unlock server', 'Security']} currentStep={1} />);

  expect(screen.getByText('Step 1: Unlock server, completed')).toBeInTheDocument();
  const current = screen.getByText('Step 2: Security, current');
  expect(current.closest('[aria-current="step"]')).not.toBeNull();
});
