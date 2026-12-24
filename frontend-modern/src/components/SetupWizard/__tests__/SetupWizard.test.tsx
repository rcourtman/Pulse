import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';
import { SetupWizard } from '../SetupWizard';

vi.mock('../steps/WelcomeStep', () => ({
  WelcomeStep: (props: { onNext: () => void }) => (
    <button onClick={props.onNext}>Welcome next</button>
  ),
}));

vi.mock('../steps/SecurityStep', () => ({
  SecurityStep: (props: { onComplete: () => void; onBack: () => void }) => (
    <div>
      <button onClick={props.onBack}>Security back</button>
      <button onClick={props.onComplete}>Security complete</button>
    </div>
  ),
}));

vi.mock('../SetupCompletionPanel', () => ({
  SetupCompletionPanel: (props: { onComplete: (nextPath?: string) => void }) => (
    <button onClick={() => props.onComplete('/settings/infrastructure?add=linux-host')}>
      Completion finish
    </button>
  ),
}));

vi.mock('../StepIndicator', () => ({
  StepIndicator: (props: { steps: string[]; currentStep: number }) => (
    <div>
      Step indicator {props.currentStep}:{props.steps.join(' > ')}
    </div>
  ),
}));

describe('SetupWizard', () => {
  beforeEach(() => {
    sessionStorage.clear();
  });

  afterEach(() => {
    setActiveLocale(DEFAULT_LOCALE);
    cleanup();
  });

  it('opens each step at its top instead of where the last one was left', () => {
    const scrollIntoView = vi.fn();
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scrollIntoView;
    try {
      render(() => <SetupWizard onComplete={vi.fn()} />);
      expect(scrollIntoView).not.toHaveBeenCalled();

      fireEvent.click(screen.getByRole('button', { name: 'Welcome next' }));
      expect(scrollIntoView).toHaveBeenCalledTimes(1);
      expect(scrollIntoView.mock.contexts[0]).toBe(screen.getByRole('main'));

      fireEvent.click(screen.getByRole('button', { name: 'Security complete' }));
      expect(scrollIntoView).toHaveBeenCalledTimes(2);
    } finally {
      Element.prototype.scrollIntoView = original;
    }
  });

  it('routes first-run setup through the completion handoff before infrastructure install', () => {
    const onComplete = vi.fn();

    render(() => <SetupWizard onComplete={onComplete} />);

    expect(
      screen.getByText('Step indicator 0:Unlock server > Security > First source'),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Welcome next' }));
    expect(
      screen.getByText('Step indicator 1:Unlock server > Security > First source'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Security complete' }));
    expect(
      screen.getByText('Step indicator 2:Unlock server > Security > First source'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Completion finish' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Completion finish' }));

    expect(onComplete).toHaveBeenCalledWith('/settings/infrastructure?add=linux-host');
  });

  it('passes localized first-session step labels into the shared progress indicator', () => {
    setActiveLocale('de');

    render(() => <SetupWizard onComplete={vi.fn()} />);

    expect(
      screen.getByText('Step indicator 0:Server entsperren > Sicherheit > Erste Quelle'),
    ).toBeInTheDocument();
  });
});
