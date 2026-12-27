import { createMemo } from 'solid-js';
import { FeatureIntroduction } from '@/components/shared/FeatureIntroduction';
import type { UpdateRow } from './model';

export function SoftwareUpdatesIntroduction(props: { rows: readonly UpdateRow[] }) {
  const lead = createMemo(() =>
    [
      props.rows.some((row) => row.kind === 'machines') &&
        'Choose which machines report packages. You can turn checks off at any time.',
      props.rows.some((row) => row.kind === 'images') &&
        'Pulse automatically checks container images against their registries.',
      'Pulse installs nothing unless you confirm it or schedule it with Patrol.',
    ]
      .filter(Boolean)
      .join(' '),
  );
  return (
    <FeatureIntroduction feature="softwareUpdates" title="How update checks work" lead={lead()} />
  );
}
