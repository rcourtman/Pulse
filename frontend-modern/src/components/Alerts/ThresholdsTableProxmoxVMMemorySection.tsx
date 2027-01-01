import { Show, createMemo, createSignal } from 'solid-js';

import { Card } from '@/components/shared/Card';
import { HelpNote } from '@/components/shared/HelpNote';
import Toggle from '@/components/shared/Toggle';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import { GUEST_MEMORY_HELP_DOC_URL } from '@/utils/docsLinks';

const NAMES_SHOWN = 3;

// Shown only to someone it affects: a VM has no memory figure without cache, or
// alerts on such figures were turned on.
export function ThresholdsTableProxmoxVMMemorySection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;
  const names = createMemo(() => state.cachedMemoryVMNames());
  const included = () => tableProps.vmMemoryAlertsIncludeCache();
  const isReadOnly = () => tableProps.canWritePolicy?.() === false;

  const [showAll, setShowAll] = createSignal(false);
  // One name more takes no more room than saying that there is one more.
  const isShortened = () => !showAll() && names().length > NAMES_SHOWN + 1;
  const nameList = () => {
    const all = names();
    if (isShortened()) return all.slice(0, NAMES_SHOWN).join(', ');
    return all.length < 2 ? all.join('') : `${all.slice(0, -1).join(', ')} and ${all.at(-1)}`;
  };

  const title = () => {
    if (included()) return 'VM memory alerts include cached memory';
    return names().length === 1
      ? '1 VM sends no memory alerts'
      : `${names().length} VMs send no memory alerts`;
  };

  return (
    <Show when={!tableProps.disableAllGuests() && (names().length > 0 || included())}>
      <Card padding="md" tone="card" class="mb-6">
        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <h3 class="text-sm font-semibold text-base-content">{title()}</h3>
            <HelpNote
              class="mt-1 text-xs text-muted"
              title="VM memory alerts"
              docUrl={GUEST_MEMORY_HELP_DOC_URL}
              more="Proxmox may count cached memory as used, so a high reading can be harmless. For alerts without cache, set up the QEMU guest agent on a Linux VM or install a Pulse agent in it."
            >
              <Show
                when={names().length > 0}
                fallback="This applies to VMs whose only memory reading comes from Proxmox."
              >
                Proxmox may count cache as used for {nameList()}
                <Show when={isShortened()}>
                  {' and '}
                  <button
                    type="button"
                    class="underline hover:text-base-content"
                    onClick={() => setShowAll(true)}
                  >
                    {names().length - NAMES_SHOWN} more
                  </button>
                </Show>
                .
              </Show>
            </HelpNote>
          </div>
          <Toggle
            checked={included()}
            disabled={isReadOnly()}
            onToggle={() => {
              if (isReadOnly()) return;
              tableProps.setVmMemoryAlertsIncludeCache(!included());
              tableProps.setHasUnsavedChanges(true);
            }}
            label={
              <span class="text-sm font-medium text-base-content">Alert on Proxmox's reading</span>
            }
            description={
              <span class="text-xs text-muted">Cached memory alone can then cause an alert.</span>
            }
            size="sm"
            containerClass="sm:shrink-0"
          />
        </div>
      </Card>
    </Show>
  );
}
