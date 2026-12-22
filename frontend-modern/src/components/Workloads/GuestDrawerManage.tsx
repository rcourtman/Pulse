import type { Component } from 'solid-js';

import type { GuestIgnoredMetric } from '@/api/guestMetadata';
import { ResourceOperatorStateSection } from '@/components/Infrastructure/ResourceOperatorStateSection';
import { WebInterfaceUrlField } from '@/components/shared/WebInterfaceUrlField';
import type { WorkloadGuest } from '@/types/workloads';
import { GuestIgnoredMetricsField } from './GuestIgnoredMetricsField';
import { isGuestDrawerVM, type GuestDrawerProps } from './guestDrawerModel';

interface GuestDrawerManageProps {
  guest: WorkloadGuest;
  resourceId: string;
  metadataId: string;
  targetLabel: string;
  customUrl?: string;
  ignoredMetrics?: readonly GuestIgnoredMetric[];
  onCustomUrlChange?: GuestDrawerProps['onCustomUrlChange'];
  onIgnoredMetricsChange?: GuestDrawerProps['onIgnoredMetricsChange'];
}

export const GuestDrawerManage: Component<GuestDrawerManageProps> = (props) => (
  <div class="space-y-2.5" data-testid="guest-manage-tab">
    <ResourceOperatorStateSection
      resourceId={props.resourceId}
      resourceType={isGuestDrawerVM(props.guest) ? 'vm' : 'system-container'}
      platformType={props.guest.platformType || 'proxmox'}
    />
    <GuestIgnoredMetricsField
      metadataId={props.metadataId}
      targetLabel={props.targetLabel}
      ignoredMetrics={props.ignoredMetrics}
      onIgnoredMetricsChange={props.onIgnoredMetricsChange}
    />
    <WebInterfaceUrlField
      metadataKind="guest"
      metadataId={props.metadataId}
      targetLabel={props.targetLabel}
      customUrl={props.customUrl}
      onCustomUrlChange={(url) => props.onCustomUrlChange?.(props.metadataId, url)}
    />
  </div>
);
