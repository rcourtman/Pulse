import { For, Show, createMemo, type Component } from 'solid-js';

import { detailValueToneClass } from '@/components/shared/DetailSectionTable';
import type { DetailRow } from '@/components/shared/detailSectionModel';

interface DrawerExceptionListProps {
  rows: DetailRow[];
  testId: string;
  /**
   * Active alert messages already shown immediately above in Needs attention.
   * State rows that repeat one of those messages verbatim are suppressed so
   * the same failure is not stacked twice above the charts.
   */
  coveredMessages?: string[];
}

const normalizeComparisonText = (value: string): string =>
  value.trim().toLowerCase().replace(/\s+/g, ' ');

const stripStatePrefix = (value: string): string =>
  value.replace(/^(degraded|error|failed|warning|critical|offline|unhealthy)\s*:\s*/i, '').trim();

const isRowCoveredByAlerts = (row: DetailRow, normalizedAlerts: string[]): boolean => {
  if (normalizedAlerts.length === 0) return false;
  if (normalizeComparisonText(row.label) !== 'state') return false;
  const raw = row.value?.trim();
  if (!raw) return false;
  const normalizedValue = normalizeComparisonText(stripStatePrefix(raw));
  if (normalizedValue.length < 16) return false;
  return normalizedAlerts.some(
    (alertMsg) =>
      alertMsg.length >= 16 &&
      (normalizedValue === alertMsg ||
        normalizedValue.includes(alertMsg) ||
        alertMsg.includes(normalizedValue)),
  );
};

// "Worth checking" sits directly under the alerts line: a single lifted fact
// renders as one inline strip so it does not push charts down the viewport;
// multiple facts use a compact table. The value keeps the shared detail-row
// tone, so a late backup reads as it does in Details.
export const DrawerExceptionList: Component<DrawerExceptionListProps> = (props) => {
  const visibleRows = createMemo(() => {
    const normalizedAlerts = (props.coveredMessages ?? [])
      .map(normalizeComparisonText)
      .filter((msg) => msg.length >= 16);
    if (normalizedAlerts.length === 0) return props.rows;
    return props.rows.filter((row) => !isRowCoveredByAlerts(row, normalizedAlerts));
  });

  return (
    <Show when={visibleRows().length > 0}>
      <section
        data-testid={props.testId}
        aria-label="Worth checking"
        class="rounded-md border border-amber-300 bg-amber-50/60 px-3 py-1.5 dark:border-amber-700/60 dark:bg-amber-900/15"
      >
        <Show
          when={visibleRows().length === 1}
          fallback={
            <>
              <h3 class="mb-0.5 text-[11px] font-semibold uppercase tracking-wide text-amber-800 dark:text-amber-200">
                Worth checking
              </h3>
              <table class="w-full border-collapse text-xs">
                <tbody>
                  <For each={visibleRows()}>
                    {(row) => (
                      <tr class="align-baseline">
                        <th
                          scope="row"
                          class="w-px whitespace-nowrap py-0.5 pr-3 text-left font-normal text-muted"
                        >
                          {row.label}
                        </th>
                        <td
                          class={`py-0.5 font-medium whitespace-normal! overflow-visible! text-clip! wrap-break-word [&>*]:mt-0 [&>*]:inline [&>*+*]:ml-1.5 ${detailValueToneClass(row.tone)}`}
                          title={row.title}
                        >
                          {row.valueContent ?? row.value}
                        </td>
                      </tr>
                    )}
                  </For>
                </tbody>
              </table>
            </>
          }
        >
          <div class="flex flex-col gap-y-0.5 text-xs sm:flex-row sm:items-baseline sm:gap-x-2.5">
            <h3 class="m-0 shrink-0 text-[10px] font-semibold uppercase tracking-wide text-amber-800 dark:text-amber-200">
              Worth checking
            </h3>
            <table class="min-w-0 flex-1 border-collapse text-xs">
              <tbody>
                <For each={visibleRows()}>
                  {(row) => (
                    <tr class="align-baseline">
                      <th
                        scope="row"
                        class="w-px whitespace-nowrap py-0 pr-2.5 text-left font-normal text-muted"
                      >
                        {row.label}
                      </th>
                      <td
                        class={`py-0 font-medium whitespace-normal! overflow-visible! text-clip! wrap-break-word [&>*]:mt-0 [&>*]:inline [&>*+*]:ml-1.5 ${detailValueToneClass(row.tone)}`}
                        title={row.title}
                      >
                        {row.valueContent ?? row.value}
                      </td>
                    </tr>
                  )}
                </For>
              </tbody>
            </table>
          </div>
        </Show>
      </section>
    </Show>
  );
};
