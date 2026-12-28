import { createMemo } from 'solid-js';
import { FeatureIntroduction } from '@/components/shared/FeatureIntroduction';
import type { UpdateRow } from './model';

export function SoftwareUpdatesIntroduction(props: { rows: readonly UpdateRow[] }) {
  const machines = createMemo(() => props.rows.some((row) => row.kind === 'machines'));
  const images = createMemo(() => props.rows.some((row) => row.kind === 'images'));
  const lead = () =>
    [
      images() && 'Container images are checked for you.',
      machines() && 'You choose which machines to check.',
      'Pulse installs nothing unless you confirm or schedule it.',
    ]
      .filter(Boolean)
      .join(' ');
  return (
    <FeatureIntroduction
      feature="softwareUpdates"
      title="Every waiting update in one place"
      lead={lead()}
    />
  );
}
