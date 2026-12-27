import { Show, createMemo } from 'solid-js';
import {
  FeatureIntroduction,
  type IntroductionPoint,
} from '@/components/shared/FeatureIntroduction';
import { UpdateSetup } from './UpdateSetup';
import { sectionFor, updateCoverage, type UpdateRow } from './model';

/** Says once what the page checks already, and what waits for a choice. */
export function SoftwareUpdatesIntroduction(props: { rows: readonly UpdateRow[] }) {
  const coverage = createMemo(() => updateCoverage(props.rows));
  const count = (kind: UpdateRow['kind']) => {
    const { pending, reported, unknown } = coverage()[kind];
    return {
      // The same count as the page's own coverage, below.
      checked: pending + reported,
      total: pending + reported + unknown,
      any: props.rows.some((row) => row.kind === kind),
    };
  };
  const canTurnOnMore = createMemo(() =>
    props.rows.some((row) => ['disabled', 'missingPackages'].includes(sectionFor(row))),
  );
  const machines = createMemo(() => count('machines'));
  const images = createMemo(() => count('images'));
  const point = (
    name: string,
    { checked, total }: { checked: number; total: number },
    text: string,
  ): IntroductionPoint => ({
    name,
    state:
      checked > 0
        ? `${checked.toLocaleString()} of ${total.toLocaleString()} checked`
        : 'None checked yet',
    on: checked > 0,
    text,
  });
  const points = createMemo((): IntroductionPoint[] => [
    ...(images().any
      ? [point('Container images', images(), 'Pulse compares them with their registry by itself.')]
      : []),
    ...(machines().any
      ? [
          point(
            'Machine packages',
            machines(),
            'You turn this on for each Debian, Ubuntu or Proxmox machine with one command, and can turn it off again.',
          ),
        ]
      : []),
    {
      name: 'Installing updates',
      state: 'You choose',
      on: false,
      text: 'Pulse installs nothing unless you confirm it, or give Patrol a schedule.',
    },
  ]);
  return (
    <FeatureIntroduction
      feature="softwareUpdates"
      title="Every waiting update in one place"
      lead="See which machines and containers are behind, with security fixes marked, without signing in to each one."
      points={points()}
      action={
        <Show when={canTurnOnMore()}>
          <UpdateSetup kind="machines" label="Choose machines to check" />
        </Show>
      }
    />
  );
}
