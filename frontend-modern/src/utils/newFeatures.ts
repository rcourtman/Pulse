import { type FeatureId, isFeatureAvailable } from './featureReleases';

export type IntroducedFeature = Extract<
  FeatureId,
  'softwareUpdates' | 'patrolWithoutAI' | 'summary'
>;

export interface NewFeature {
  id: IntroducedFeature;
  name: string;
  /** What it does for the person reading, in one sentence. */
  summary: string;
  route: string;
}

/**
 * Pages somebody finds in Pulse after an update. What's New lists them ahead of
 * the release notes, and each page introduces itself once with
 * `FeatureIntroduction`. A new page belongs here from its first pull request;
 * `newFeatures.test.ts` fails for a feature that is in neither list.
 */
export const NEW_FEATURES: readonly NewFeature[] = [
  {
    id: 'softwareUpdates',
    name: 'Software updates',
    summary: 'See which machines and containers have updates waiting, security fixes first.',
    route: '/software-updates',
  },
  {
    id: 'patrolWithoutAI',
    name: 'Patrol',
    summary: 'Can look over everything Pulse monitors every few minutes, without AI.',
    route: '/patrol',
  },
  {
    id: 'summary',
    name: 'Summary',
    summary: 'One page that says what needs you, and how everything else is doing.',
    route: '/summary',
  },
];

/** The new pages this build can open. */
export const openableNewFeatures = (): NewFeature[] =>
  NEW_FEATURES.filter((feature) => isFeatureAvailable(feature.id));
