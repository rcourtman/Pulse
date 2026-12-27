import { Show } from 'solid-js';
import {
  buildInfrastructureOnboardingPath,
  type InfrastructurePanelStep,
} from '@/components/Settings/infrastructureWorkspaceModel';
import { ButtonLink } from '@/components/shared/Button';
import { useKioskMode } from '@/hooks/useKioskMode';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanReadInfrastructureSettings } from '@/stores/sessionSettingsCapabilities';

/** The way on from an empty platform page, for sessions that can open its setup. */
export function PlatformConnectAction(props: { step: InfrastructurePanelStep; label: string }) {
  const kioskMode = useKioskMode();
  return (
    <Show
      when={
        !kioskMode() && !presentationPolicyIsReadOnly() && sessionCanReadInfrastructureSettings()
      }
    >
      <ButtonLink href={buildInfrastructureOnboardingPath(props.step)} variant="primary" size="sm">
        {props.label}
      </ButtonLink>
    </Show>
  );
}
