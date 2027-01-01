import { For, Show } from 'solid-js';
import {
  getZfsPoolErrorOverlayClass,
  getZfsPoolStateTextClass,
} from '@/features/storageBackups/zfsPresentation';
import {
  getZfsErrorTextClass,
  getZfsScanTextClass,
} from '@/features/storageBackups/storagePoolDetailPresentation';
import {
  STORAGE_BAR_LABEL_TEXT_CLASS,
  STORAGE_BAR_LABEL_WRAP_CLASS,
  STORAGE_BAR_PROGRESS_CLASS,
  STORAGE_BAR_PULSE_OVERLAY_CLASS,
  STORAGE_BAR_ROOT_CLASS,
  STORAGE_BAR_STALE_CLASS,
  STORAGE_BAR_TOOLTIP_LABEL_CLASS,
  STORAGE_BAR_TOOLTIP_STALE_CLASS,
  STORAGE_BAR_TOOLTIP_TITLE_CLASS,
  STORAGE_BAR_TOOLTIP_VALUE_CLASS,
  STORAGE_BAR_TOOLTIP_WRAP_CLASS,
  STORAGE_BAR_ZFS_HEADING_CLASS,
  STORAGE_BAR_ZFS_SECTION_CLASS,
  STORAGE_BAR_ZFS_STATE_LABEL_CLASS,
  STORAGE_BAR_ZFS_STATE_ROW_CLASS,
  getStorageBarTooltipRowClass,
  getStorageBarTooltipTitle,
  getStorageBarZfsHeadingLabel,
} from '@/features/storageBackups/storageBarPresentation';
import { PlatformResponsiveTableLabel } from '@/features/platformPage/sharedPlatformPage';
import { useTooltip } from '@/hooks/useTooltip';
import { ProgressBar } from '@/components/shared/ProgressBar';
import { TooltipPortal } from '@/components/shared/TooltipPortal';
import { useAlertsActivation } from '@/stores/alertsActivation';
import type { StorageUsageReading } from '@/features/storageBackups/groupPresentation';
import type { ZFSPool } from '@/types/api';
import { useEnhancedStorageBarModel } from './useEnhancedStorageBarModel';

interface EnhancedStorageBarProps {
  used: number;
  total: number;
  free: number;
  reportedPercent?: number | null;
  /** The figures are an S3 datastore's local cache disk, not its bucket. */
  localCache?: boolean;
  zfsPool?: ZFSPool;
  reading?: StorageUsageReading;
  staleDetail?: string;
  alertResourceIds?: string[];
}

export function EnhancedStorageBar(props: EnhancedStorageBarProps) {
  const tip = useTooltip();
  const reading = () => props.reading ?? 'current';
  const alertsActivation = useAlertsActivation();
  const { usagePercent, barColor, label, compactLabel, tooltipRows, zfsSummary } =
    useEnhancedStorageBarModel({
      used: () => props.used,
      total: () => props.total,
      free: () => props.free,
      reportedPercent: () => props.reportedPercent,
      localCache: () => props.localCache,
      zfsPool: () => props.zfsPool,
      thresholds: () =>
        alertsActivation.getMetricThresholds('storage', 'disk', props.alertResourceIds),
    });

  const scanning = () => zfsSummary()?.isScrubbing || zfsSummary()?.isResilvering;

  return (
    <div
      class={`${STORAGE_BAR_ROOT_CLASS} ${reading() === 'last-known' ? STORAGE_BAR_STALE_CLASS : ''}`.trim()}
      data-usage-reading={reading()}
    >
      <ProgressBar
        value={usagePercent()}
        class={STORAGE_BAR_PROGRESS_CLASS}
        fillClass={barColor()}
        onMouseEnter={tip.onMouseEnter}
        onMouseLeave={tip.onMouseLeave}
        overlays={
          <>
            <Show when={reading() === 'current' && scanning()}>
              <div class={STORAGE_BAR_PULSE_OVERLAY_CLASS} />
            </Show>

            <Show when={zfsSummary()?.hasErrors}>
              <div class={getZfsPoolErrorOverlayClass(Boolean(zfsSummary()?.hasErrors))} />
            </Show>
          </>
        }
        label={
          <span class={STORAGE_BAR_LABEL_WRAP_CLASS}>
            <span class={STORAGE_BAR_LABEL_TEXT_CLASS}>
              {/* The phone projection of the table container keeps the
                  percentage only; the used/total sublabel returns with the
                  wider container and always lives in the tooltip. */}
              <PlatformResponsiveTableLabel compact={compactLabel()} full={label()} />
              <Show when={reading() === 'last-known'}>
                <span class="sr-only">, last known</span>
              </Show>
            </span>
          </span>
        }
      />

      {/* Tooltip */}
      <TooltipPortal when={tip.show()} x={tip.pos().x} y={tip.pos().y}>
        <div class={STORAGE_BAR_TOOLTIP_WRAP_CLASS}>
          <div class={STORAGE_BAR_TOOLTIP_TITLE_CLASS}>
            {getStorageBarTooltipTitle(props.localCache)}
          </div>

          <For each={tooltipRows()}>
            {(row) => (
              <div class={getStorageBarTooltipRowClass(row.bordered)}>
                <span class={STORAGE_BAR_TOOLTIP_LABEL_CLASS}>{row.label}</span>
                <span class={STORAGE_BAR_TOOLTIP_VALUE_CLASS}>{row.value}</span>
              </div>
            )}
          </For>

          <Show when={reading() !== 'current'}>
            <div class={STORAGE_BAR_TOOLTIP_STALE_CLASS} data-testid="storage-bar-stale-note">
              {props.staleDetail?.trim() || 'Retained last-known storage values.'}
            </div>
          </Show>

          <Show when={zfsSummary()}>
            <div class={STORAGE_BAR_ZFS_SECTION_CLASS}>
              <div class={STORAGE_BAR_ZFS_HEADING_CLASS}>{getStorageBarZfsHeadingLabel()}</div>
              <div class={STORAGE_BAR_ZFS_STATE_ROW_CLASS}>
                <span class={STORAGE_BAR_ZFS_STATE_LABEL_CLASS}>State</span>
                <span
                  class={getZfsPoolStateTextClass(
                    Boolean(zfsSummary()?.hasErrors),
                    zfsSummary()?.state,
                  )}
                >
                  {zfsSummary()?.state}
                </span>
              </div>
              <Show when={zfsSummary()?.scan}>
                <div class={`${getZfsScanTextClass()} mt-0.5 max-w-[200px] wrap-break-word`}>
                  {zfsSummary()?.scan}
                </div>
              </Show>
              <Show when={zfsSummary()?.errorSummary}>
                <div class={`${getZfsErrorTextClass()} mt-0.5 max-w-[240px] wrap-break-word`}>
                  {zfsSummary()?.errorSummary}
                </div>
              </Show>
            </div>
          </Show>
        </div>
      </TooltipPortal>
    </div>
  );
}
