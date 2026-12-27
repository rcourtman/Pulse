import { Index, Show, createUniqueId, type JSX } from 'solid-js';
import { useKioskMode } from '@/hooks/useKioskMode';
import { closeIntroduction, introductionPending } from '@/stores/featureIntroductions';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { isFeatureAvailable } from '@/utils/featureReleases';
import type { IntroducedFeature } from '@/utils/newFeatures';
import { Button } from './Button';
import { Card } from './Card';
import { MetadataBadge } from './MetadataBadge';

export interface IntroductionPoint {
  name: string;
  /** Whether it already works or waits for a choice, in a word or two. */
  state: string;
  on: boolean;
  text: string;
}

/** True while the page's introduction is on screen, for wording it would repeat. */
export function useIntroductionShown(feature: IntroducedFeature): () => boolean {
  const kioskMode = useKioskMode();
  return () =>
    isFeatureAvailable(feature) &&
    !kioskMode() &&
    !presentationPolicyIsReadOnly() &&
    introductionPending(feature);
}

/**
 * Introduces a new page on the page itself, once in each browser: what it is
 * for, what already works, what waits for a choice, and one thing to do first.
 */
export function FeatureIntroduction(props: {
  feature: IntroducedFeature;
  title: string;
  /** What the page does, with what it has already found here. */
  lead: string;
  points?: readonly IntroductionPoint[];
  /** The one thing to do first. */
  action?: JSX.Element;
}) {
  const shown = useIntroductionShown(props.feature);
  const titleId = createUniqueId();
  return (
    <Show when={shown()}>
      <Card
        padding="md"
        class="space-y-3"
        role="region"
        aria-labelledby={titleId}
        data-testid={`introduction-${props.feature}`}
      >
        <div class="space-y-1">
          <h2 id={titleId} class="text-base font-semibold text-base-content">
            {props.title}
          </h2>
          <p class="max-w-3xl text-sm text-muted">{props.lead}</p>
        </div>
        <Show when={props.points?.length}>
          <ul class="grid gap-3 sm:grid-cols-3 sm:gap-4">
            {/* Counted again with every reading. By place, only the changed text is drawn. */}
            <Index each={props.points}>
              {(point) => (
                <li class="min-w-0 space-y-0.5 text-sm">
                  <p class="flex flex-wrap items-center gap-x-2 gap-y-1 font-medium text-base-content">
                    {point().name}
                    <MetadataBadge
                      tone={point().on ? 'success' : 'muted'}
                      size="xs"
                      shape="rounded"
                    >
                      {point().state}
                    </MetadataBadge>
                  </p>
                  <p class="text-muted">{point().text}</p>
                </li>
              )}
            </Index>
          </ul>
        </Show>
        <div class="flex flex-wrap items-center gap-2">
          {props.action}
          <Button
            variant="secondary"
            size="sm"
            class="min-h-11 sm:min-h-0"
            onClick={() => closeIntroduction(props.feature)}
          >
            Got it
          </Button>
        </div>
      </Card>
    </Show>
  );
}
