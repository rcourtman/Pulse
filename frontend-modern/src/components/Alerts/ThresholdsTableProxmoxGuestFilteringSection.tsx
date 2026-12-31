import { For } from 'solid-js';
import Monitor from 'lucide-solid/icons/monitor';

import { Card } from '@/components/shared/Card';
import { TagInput } from '@/components/shared/TagInput';
import { CollapsibleSection } from './Thresholds/sections/CollapsibleSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

export function ThresholdsTableProxmoxGuestFilteringSection(props: ThresholdsTableSectionProps) {
  const { state, tableProps } = props;
  const isReadOnly = () => tableProps.canWritePolicy?.() === false;
  const filterCards = [
    {
      copy: state.guestFilterPresentation.ignoredPrefixes,
      tags: tableProps.ignoredGuestPrefixes,
      setTags: tableProps.setIgnoredGuestPrefixes,
    },
    {
      copy: state.guestFilterPresentation.tagWhitelist,
      tags: tableProps.guestTagWhitelist,
      setTags: tableProps.setGuestTagWhitelist,
    },
    {
      copy: state.guestFilterPresentation.tagBlacklist,
      tags: tableProps.guestTagBlacklist,
      setTags: tableProps.setGuestTagBlacklist,
    },
  ];

  return (
    <CollapsibleSection
      id="guest-filtering"
      title={state.sectionTitles.guestFiltering}
      collapsed={state.isCollapsed('guest-filtering')}
      onToggle={() => state.toggleSection('guest-filtering')}
      icon={<Monitor class="w-5 h-5" />}
      emptyMessage={state.GUEST_FILTERING_EMPTY_STATE}
    >
      <div class="grid grid-cols-1 gap-6 p-4 xl:grid-cols-3">
        <For each={filterCards}>
          {(card) => (
            <Card padding="md" tone="card">
              <div class="mb-2">
                <h3 class="text-sm font-semibold text-base-content">{card.copy.title}</h3>
                <p class="text-xs text-muted">{card.copy.description}</p>
              </div>
              <TagInput
                tags={card.tags()}
                label={card.copy.title}
                disabled={isReadOnly()}
                onChange={(tags) => {
                  if (isReadOnly()) return;
                  card.setTags(tags);
                  tableProps.setHasUnsavedChanges(true);
                }}
                placeholder={card.copy.placeholder}
              />
            </Card>
          )}
        </For>
      </div>
    </CollapsibleSection>
  );
}
