import { Show, createMemo, createSignal, type Component } from 'solid-js';
import { getDockerHostRowName, useDockerHostIdentities } from './dockerHostIdentity';
import ExternalLinkIcon from 'lucide-solid/icons/external-link';

import type { HistoryTimeRange } from '@/api/charts';
import { getDrawerHeaderActionButtonClass } from '@/components/shared/buttonModel';
import { DrawerSubjectHeading } from '@/components/shared/DrawerSubjectHeading';
import { ObjectDrawerCollapseButton } from '@/components/shared/ObjectDrawerHeader';
import { Subtabs } from '@/components/shared/Subtabs';
import { WebInterfaceLink } from '@/components/shared/WebInterfaceLink';
import { getSimpleStatusIndicator } from '@/utils/status';
import { GUEST_DRAWER_HISTORY_DEFAULT_RANGE } from '@/components/Workloads/guestDrawerModel';
import {
  createHistoryWindowControl,
  GuestDrawerHistoryRangeSelect,
} from '@/components/Workloads/GuestDrawerHistoryRangeSelect';
import { ResourceOperatorStateSection } from '@/components/Infrastructure/ResourceOperatorStateSection';
import { WebInterfaceUrlField } from '@/components/shared/WebInterfaceUrlField';
import type { Resource } from '@/types/resource';
import { asTrimmedString } from '@/utils/stringUtils';

import { DockerHostActionHistory } from './DockerHostActionHistory';
import { DockerHostDrawerManagement, DockerHostDrawerOverview } from './DockerHostDrawerOverview';
import { DockerHostNameField } from './DockerHostNameField';
import {
  getDockerHostDrawerCurrentMetrics,
  getDockerHostDrawerHistoryGroups,
  getDockerHostDrawerHistoryTarget,
} from './dockerHostDrawerModel';
import { applyDockerSourceFreshness } from './dockerPageModel';

interface DockerHostDrawerProps {
  host: Resource;
  customUrl?: string;
  onCustomUrlChange?: (url: string) => void;
  onClose?: () => void;
}

type DockerHostDrawerTab = 'overview' | 'manage';

export const DockerHostDrawer: Component<DockerHostDrawerProps> = (props) => {
  const [activeTab, setActiveTab] = createSignal<DockerHostDrawerTab>('overview');
  const [historyRange, setHistoryRange] = createSignal<HistoryTimeRange>(
    GUEST_DRAWER_HISTORY_DEFAULT_RANGE,
  );

  const headingId = () => `docker-host-drawer-heading-${props.host.id}`;
  const hostIdentities = useDockerHostIdentities();
  const displayName = createMemo(() => getDockerHostRowName(props.host, hostIdentities()).label);
  const historyTarget = createMemo(() => getDockerHostDrawerHistoryTarget(props.host));
  const historyGroups = createMemo(() => getDockerHostDrawerHistoryGroups(props.host));
  const currentMetrics = createMemo(() => getDockerHostDrawerCurrentMetrics(props.host));
  const headerIndicator = createMemo(() =>
    applyDockerSourceFreshness(props.host, getSimpleStatusIndicator(props.host.status)),
  );
  const metadataId = createMemo(
    () => asTrimmedString(props.host.docker?.hostSourceId) || asTrimmedString(props.host.id),
  );
  const customUrl = () => props.customUrl ?? props.host.customUrl ?? '';
  const historyWindow = createHistoryWindowControl();

  return (
    <section class="space-y-2.5" aria-labelledby={headingId()} data-testid="docker-host-drawer">
      <Subtabs
        ariaLabel="Docker host drawer sections"
        listClass="sm:gap-4"
        tabClass="sm:min-h-8 sm:py-1.5 sm:text-[13px]"
        value={activeTab()}
        onChange={(value) => setActiveTab(value as DockerHostDrawerTab)}
        tabs={[
          { value: 'overview', label: 'Overview' },
          { value: 'manage', label: 'Manage' },
        ]}
        leading={
          <DrawerSubjectHeading
            headingId={headingId()}
            title={displayName()}
            statusVariant={headerIndicator().variant}
            statusLabel={headerIndicator().label}
          />
        }
        trailing={
          <Show when={activeTab() === 'overview' && historyTarget()}>
            <GuestDrawerHistoryRangeSelect
              range={historyRange()}
              onRangeChange={setHistoryRange}
              windowControl={historyWindow}
            />
          </Show>
        }
        actions={
          <Show when={props.onClose || customUrl().trim()}>
            <>
              <Show when={customUrl().trim()}>
                <WebInterfaceLink
                  url={customUrl()}
                  ariaLabel={`Open web interface for ${displayName()}`}
                  class={getDrawerHeaderActionButtonClass()}
                >
                  <ExternalLinkIcon class="h-3.5 w-3.5" aria-hidden="true" />
                  <span>Open</span>
                </WebInterfaceLink>
              </Show>
              <Show when={props.onClose}>
                {(onClose) => (
                  <ObjectDrawerCollapseButton
                    collapseLabel={`Collapse ${displayName()} details`}
                    onCollapse={onClose()}
                  />
                )}
              </Show>
            </>
          </Show>
        }
      />

      {/* Use CSS hidden instead of Show to avoid mount/unmount which causes scroll jumps.
          overflow-anchor: none prevents browser scroll anchoring from jumping when display toggles. */}
      <div class={`[overflow-anchor:none] ${activeTab() === 'overview' ? '' : 'hidden'}`}>
        <DockerHostDrawerOverview
          host={props.host}
          historyTarget={historyTarget()}
          historyRange={historyRange()}
          historyWindow={historyWindow}
          historyGroups={historyGroups()}
          currentMetrics={currentMetrics()}
          historyEnabled={activeTab() === 'overview'}
        />
      </div>

      <div class={`[overflow-anchor:none] ${activeTab() === 'manage' ? '' : 'hidden'}`}>
        <Show when={activeTab() === 'manage'}>
          {/* The guest drawer's Manage order: operator state first, then this
              platform's own controls, the host's name and web interface URL, then
              action history. */}
          <div class="space-y-3" data-testid="docker-host-manage-tab">
            <ResourceOperatorStateSection
              resourceId={props.host.id}
              resourceType="docker-host"
              platformType={props.host.platformType || 'docker'}
              capabilities={props.host.capabilities}
            />
            <DockerHostDrawerManagement host={props.host} />
            <DockerHostNameField host={props.host} />
            <WebInterfaceUrlField
              metadataKind="docker-host"
              metadataId={metadataId()}
              targetLabel={displayName()}
              customUrl={customUrl()}
              onCustomUrlChange={props.onCustomUrlChange}
            />
            <DockerHostActionHistory resourceId={props.host.id} />
          </div>
        </Show>
      </div>
    </section>
  );
};

export default DockerHostDrawer;
