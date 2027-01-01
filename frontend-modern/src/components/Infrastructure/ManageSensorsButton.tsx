import { Show, Suspense, createSignal, lazy, type Component } from 'solid-js';

import { Button } from '@/components/shared/Button';
import { sessionCanWriteMonitoringMetadata } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';

import type { NativeSensorChipGroup } from './resourceDetailMappers';

const ManageSensorsDialog = lazy(() =>
  import('./ManageSensorsDialog').then(({ ManageSensorsDialog }) => ({
    default: ManageSensorsDialog,
  })),
);

interface ManageSensorsButtonProps {
  /** Empty when the drawer's charts do not read this agent's history. */
  agentId?: string;
  groups: NativeSensorChipGroup[];
}

export const ManageSensorsButton: Component<ManageSensorsButtonProps> = (props) => {
  const [open, setOpen] = createSignal(false);
  const canEdit = () => !presentationPolicyIsReadOnly() && sessionCanWriteMonitoringMetadata();

  return (
    <Show when={canEdit() && props.agentId}>
      {(agentId) => (
        <>
          <Button variant="outline" size="xs" onClick={() => setOpen(true)}>
            Manage sensors
          </Button>
          <Show when={open()}>
            <Suspense>
              <ManageSensorsDialog
                agentId={agentId()}
                groups={props.groups}
                onClose={() => setOpen(false)}
              />
            </Suspense>
          </Show>
        </>
      )}
    </Show>
  );
};
