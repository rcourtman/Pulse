import { Component } from 'solid-js';
import { FeatureGateSection } from '@/components/shared/FeatureGateSection';
import type { useRBACFeatureGateState } from './useRBACFeatureGateState';

interface RBACFeatureGateSectionProps {
  gate: ReturnType<typeof useRBACFeatureGateState>;
}

export const RBACFeatureGateSection: Component<RBACFeatureGateSectionProps> = (props) => (
  <div class="bg-surface-alt p-4 sm:p-6 transition-colors border-b border-border-subtle">
    <FeatureGateSection
      title={props.gate.featureGateCopy().title}
      body={props.gate.featureGateCopy().body}
      upgradeLabel={props.gate.upgradeLabel()}
      onUpgrade={props.gate.rememberTask}
      upgradeDestination={props.gate.upgradeDestination()}
      showUpgradePrompts={props.gate.showUpgradePrompts()}
    />
  </div>
);
