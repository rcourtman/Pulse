import { Component, createEffect, createMemo, createSignal, on, onMount, Show } from 'solid-js';
import { t } from '@/i18n';
import { updateStore } from '@/stores/updates';
import { WelcomeStep } from './steps/WelcomeStep';
import { SecurityStep } from './steps/SecurityStep';
import { SetupCompletionPanel } from './SetupCompletionPanel';
import { StepIndicator } from './StepIndicator';

type WizardStep = 'welcome' | 'security' | 'completion';

export interface WizardState {
  username: string;
  password: string;
  /** Pulse made up the password, so this screen is the only place to read it. */
  passwordGenerated?: boolean;
  apiToken: string;
}

interface SetupWizardProps {
  onComplete: (nextPath?: string) => void;
  bootstrapToken?: string;
  isUnlocked?: boolean;
}

export const SetupWizard: Component<SetupWizardProps> = (props) => {
  const defaultWizardState: WizardState = {
    username: 'admin',
    password: '',
    apiToken: '',
  };
  const [currentStep, setCurrentStep] = createSignal<WizardStep>('welcome');
  const [wizardState, setWizardState] = createSignal<WizardState>(defaultWizardState);
  const [bootstrapToken, setBootstrapToken] = createSignal(props.bootstrapToken || '');
  const [isUnlocked, setIsUnlocked] = createSignal(props.isUnlocked || false);

  const steps: WizardStep[] = ['welcome', 'security', 'completion'];

  const currentStepIndex = () => steps.indexOf(currentStep());

  const nextStep = () => {
    const idx = currentStepIndex();
    if (idx < steps.length - 1) {
      setCurrentStep(steps[idx + 1]);
    }
  };

  const prevStep = () => {
    const idx = currentStepIndex();
    if (idx > 0) {
      setCurrentStep(steps[idx - 1]);
    }
  };

  // The steps share one page, so a new step would otherwise open wherever the
  // button on the previous one was, below its own heading. That button is gone
  // with its step, so keyboard focus moves to the heading too.
  let stepRegion: HTMLDivElement | undefined;
  createEffect(
    on(
      currentStep,
      () => {
        window.scrollTo({ top: 0 });
        const heading = stepRegion?.querySelector<HTMLElement>('h1, h2');
        if (!heading || stepRegion?.contains(document.activeElement)) return;
        heading.tabIndex = -1;
        heading.classList.add('focus:outline-hidden');
        heading.focus({ preventScroll: true });
      },
      { defer: true },
    ),
  );

  // The last step depends on which features this build has.
  onMount(() => void updateStore.loadVersionInfo());

  const updateState = (updates: Partial<WizardState>) => {
    setWizardState((prev) => ({ ...prev, ...updates }));
  };

  const handleComplete = (nextPath?: string) => {
    props.onComplete(nextPath);
  };

  const finishSecurityStep = () => {
    setCurrentStep('completion');
  };

  const stepLabels = createMemo(() => [
    t('setup.step.unlockServer'),
    t('setup.step.security'),
    t('setup.step.firstSource'),
  ]);

  return (
    <div class="min-h-screen flex flex-col" role="main" aria-label={t('setup.wizard.ariaLabel')}>
      {/* Background decoration */}
      <div class="fixed inset-0 overflow-hidden pointer-events-none" aria-hidden="true"></div>

      <div
        class="relative z-10 pt-8 px-4"
        role="navigation"
        aria-label={t('setup.progress.ariaLabel')}
      >
        <StepIndicator steps={stepLabels()} currentStep={currentStepIndex()} />
      </div>

      {/* Main content */}
      <div class="flex-1 flex items-center justify-center p-4 relative z-10">
        <div ref={stepRegion} class="w-full max-w-2xl" role="region" aria-live="polite">
          <Show when={currentStep() === 'welcome'}>
            <WelcomeStep
              onNext={nextStep}
              bootstrapToken={bootstrapToken()}
              setBootstrapToken={setBootstrapToken}
              isUnlocked={isUnlocked()}
              setIsUnlocked={setIsUnlocked}
            />
          </Show>

          <Show when={currentStep() === 'security'}>
            <SecurityStep
              state={wizardState()}
              updateState={updateState}
              bootstrapToken={bootstrapToken()}
              onComplete={finishSecurityStep}
              onBack={prevStep}
            />
          </Show>

          <Show when={currentStep() === 'completion'}>
            <SetupCompletionPanel state={wizardState()} onComplete={handleComplete} />
          </Show>
        </div>
      </div>
    </div>
  );
};
