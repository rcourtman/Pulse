import { Component, For, Show, createMemo } from 'solid-js';
import { Card } from '@/components/shared/Card';
import CheckCircle from 'lucide-solid/icons/check-circle';
import XCircle from 'lucide-solid/icons/x-circle';
import {
  getSecurityFeatureCardPresentation,
  getSecurityNetworkAccessSubtitle,
  getSecurityPostureItems,
  getSecurityScoreIconComponent,
  getSecurityScorePresentation,
  type SecurityPostureStatus,
} from '@/utils/securityScorePresentation';

interface SecurityPostureSummaryProps {
  status: SecurityPostureStatus;
  embedded?: boolean;
}

export const SecurityPostureSummary: Component<SecurityPostureSummaryProps> = (props) => {
  const items = () => getSecurityPostureItems(props.status);

  // Calculate security score
  const securityScore = createMemo(() => {
    const list = items();
    const criticalItems = list.filter((i) => i.critical);
    const enabledCritical = criticalItems.filter((i) => i.enabled).length;
    const allItems = list.filter((i) => i.enabled).length;

    // Weight critical items more heavily
    const criticalWeight = 0.7;
    const optionalWeight = 0.3;

    const criticalScore =
      criticalItems.length > 0 ? (enabledCritical / criticalItems.length) * criticalWeight : 0;
    const optionalScore = list.length > 0 ? (allItems / list.length) * optionalWeight : 0;

    return Math.round((criticalScore + optionalScore) * 100);
  });

  const scorePresentation = createMemo(() => getSecurityScorePresentation(securityScore()));
  const scoreIcon = createMemo(() => getSecurityScoreIconComponent(securityScore()));

  return (
    <Card
      padding="none"
      class={`overflow-hidden border border-border ${props.embedded ? 'rounded-md bg-surface' : ''}`.trim()}
      border={false}
    >
      {/* Header with Security Score */}
      <div
        class={`px-4 py-4 sm:px-6 ${scorePresentation().tone.headerBg} ${scorePresentation().tone.headerBorder}`}
      >
        <div class="flex items-center justify-between gap-3">
          <div class="flex min-w-0 items-center gap-3 sm:gap-4">
            <div class={`shrink-0 p-3 rounded-md ${scorePresentation().tone.iconWrap}`}>
              {(() => {
                const Icon = scoreIcon();
                return (
                  <Icon class={`w-6 h-6 ${scorePresentation().tone.icon}`} aria-hidden="true" />
                );
              })()}
            </div>
            <div class="min-w-0">
              <h2 class="text-lg font-semibold text-base-content">Security Posture</h2>
              <p class={`text-sm ${scorePresentation().tone.subtitle}`}>
                {getSecurityNetworkAccessSubtitle(props.status)}
              </p>
            </div>
          </div>
          <div class="shrink-0 text-right">
            <div class={`text-3xl font-semibold ${scorePresentation().tone.score}`}>
              {securityScore()}%
            </div>
            <div
              class={`mt-1 inline-flex rounded-full px-2.5 py-0.5 text-xs font-medium ${scorePresentation().tone.badge}`}
            >
              {scorePresentation().label}
            </div>
          </div>
        </div>
      </div>

      <ul class="divide-y divide-border border-t border-border">
        <For each={items()}>
          {(item) => {
            const row = getSecurityFeatureCardPresentation({
              enabled: item.enabled,
              critical: item.critical,
            });
            return (
              <li class="flex flex-wrap items-center gap-x-3 gap-y-0.5 px-4 py-2.5 text-sm sm:px-6">
                <Show
                  when={item.enabled}
                  fallback={
                    <XCircle class={`h-4 w-4 shrink-0 ${row.iconClassName}`} aria-hidden="true" />
                  }
                >
                  <CheckCircle class={`h-4 w-4 shrink-0 ${row.iconClassName}`} aria-hidden="true" />
                </Show>
                <span class="font-medium text-base-content">{item.label}</span>
                <span class="sr-only">{row.statusLabel}</span>
                <Show when={item.critical && !item.enabled}>
                  <span class={`text-[10px] font-medium uppercase ${row.criticalLabelClassName}`}>
                    Critical
                  </span>
                </Show>
                <span class="ml-auto text-right text-xs text-muted">{item.description}</span>
              </li>
            );
          }}
        </For>
        <Show when={props.status.clientIP}>
          <li class="px-4 py-2.5 text-right text-xs text-muted sm:px-6">
            Your IP: {props.status.clientIP}
          </li>
        </Show>
      </ul>
    </Card>
  );
};
