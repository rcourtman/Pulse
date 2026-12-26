import { createEffect, createMemo, createSignal, onCleanup, type Accessor } from 'solid-js';
import type { StorageSummaryChartsResponse, TimeRange } from '@/api/charts';
import type { SummaryTimeRange } from '@/components/shared/summaryTimeRange';
import { eventBus } from '@/stores/events';
import { fetchStorageSummaryAndCache, readStorageSummaryCache } from '@/utils/storageSummaryCache';

const POLL_INTERVAL_MS = 30_000;

type UseStorageSummaryChartsOptions = {
  timeRange: Accessor<SummaryTimeRange>;
  nodeId?: Accessor<string | null | undefined>;
  enabled?: Accessor<boolean>;
  caller?: string;
  deferInitialLoad?: boolean;
};

export const useStorageSummaryCharts = (options: UseStorageSummaryChartsOptions) => {
  const [data, setData] = createSignal<StorageSummaryChartsResponse | null>(null);
  const [loaded, setLoaded] = createSignal(false);
  const [fetchFailed, setFetchFailed] = createSignal(false);
  const [orgVersion, setOrgVersion] = createSignal(0);
  const [initialLoadReady, setInitialLoadReady] = createSignal(options.deferInitialLoad !== true);

  const unsubscribeOrgSwitch = eventBus.on('org_switched', () => {
    setOrgVersion((value) => value + 1);
  });

  let activeFetchController: AbortController | null = null;
  let activeFetchRequest = 0;

  const selectedRange = createMemo<TimeRange>(() => (options.timeRange() as TimeRange) || '1h');
  const selectedNodeId = createMemo(() => {
    const raw = options.nodeId?.()?.trim();
    return raw && raw !== 'all' ? raw : undefined;
  });

  // Storage can mount behind another tab. Defer each activation until the
  // route has supplied the requested node and the browser is ready.
  createEffect(() => {
    if (!options.deferInitialLoad) return;
    if (options.enabled?.() === false) {
      setInitialLoadReady(false);
      return;
    }
    if (typeof window === 'undefined') {
      setInitialLoadReady(true);
      return;
    }

    if ('requestIdleCallback' in window) {
      const idleHandle = window.requestIdleCallback(() => setInitialLoadReady(true), {
        timeout: 500,
      });
      onCleanup(() => window.cancelIdleCallback(idleHandle));
      return;
    }

    const timer = globalThis.setTimeout(() => setInitialLoadReady(true), 0);
    onCleanup(() => globalThis.clearTimeout(timer));
  });

  const awaitAbortable = <T>(promise: Promise<T>, signal: AbortSignal): Promise<T> => {
    if (signal.aborted) {
      return Promise.reject(new DOMException('Aborted', 'AbortError'));
    }
    return new Promise<T>((resolve, reject) => {
      const onAbort = () => reject(new DOMException('Aborted', 'AbortError'));
      signal.addEventListener('abort', onAbort, { once: true });
      promise.then(
        (value) => {
          signal.removeEventListener('abort', onAbort);
          resolve(value);
        },
        (error) => {
          signal.removeEventListener('abort', onAbort);
          reject(error);
        },
      );
    });
  };

  const fetchData = async () => {
    if (activeFetchController) return;

    const requestedRange = selectedRange();
    const requestedNodeId = selectedNodeId();
    const controller = new AbortController();
    const requestId = ++activeFetchRequest;
    activeFetchController = controller;

    try {
      const response = await awaitAbortable(
        fetchStorageSummaryAndCache(requestedRange, {
          caller: options.caller ?? 'useStorageSummaryCharts',
          nodeId: requestedNodeId,
        }),
        controller.signal,
      );
      if (requestId !== activeFetchRequest) return;
      setData(response);
      setFetchFailed(false);
    } catch (error: unknown) {
      if (error instanceof DOMException && error.name === 'AbortError') return;
      if (requestId !== activeFetchRequest) return;
      setFetchFailed(true);
      const cached = readStorageSummaryCache(requestedRange, requestedNodeId);
      if (cached) {
        setData(cached);
      }
    } finally {
      if (activeFetchController === controller) {
        activeFetchController = null;
      }
      if (requestId === activeFetchRequest) {
        setLoaded(true);
      }
    }
  };

  createEffect(() => {
    if (!initialLoadReady() || options.enabled?.() === false) {
      setData(null);
      setLoaded(false);
      setFetchFailed(false);
      return;
    }
    const range = selectedRange();
    const nodeId = selectedNodeId();
    const _org = orgVersion();
    void _org;

    const cached = readStorageSummaryCache(range, nodeId);
    if (cached) {
      setData(cached);
      setLoaded(true);
    } else {
      setData(null);
      setLoaded(false);
    }
    setFetchFailed(false);

    const refreshTimer = setInterval(() => void fetchData(), POLL_INTERVAL_MS);
    void fetchData();

    onCleanup(() => {
      clearInterval(refreshTimer);
      // The cache may still be fulfilling this request for another reader.
      activeFetchRequest++;
      activeFetchController?.abort();
      activeFetchController = null;
    });
  });

  onCleanup(unsubscribeOrgSwitch);

  return {
    data,
    loaded,
    fetchFailed,
  };
};

export default useStorageSummaryCharts;
