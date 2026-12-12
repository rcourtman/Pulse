import { useIsRouting, useLocation, useNavigate } from '@solidjs/router';
import { createEffect, createMemo } from 'solid-js';
import type { MapInspectTarget } from './infrastructureMapLayout';
import type { MapInspectorPanel } from './InfrastructureMapDrawer';

export const MAP_DOCKED_QUERY = '(min-width: 1024px)';

interface MapVisit {
  id: number;
  scrollTop: number;
  filters?: {
    attentionOnly: boolean;
    activeTrafficOnly: boolean;
    searchQuery: string;
    networkFilter: string | null;
    namesHidden: boolean;
  };
  panels: MapInspectorPanel[];
}

interface MapEntry {
  mapVisit?: number;
  mapPanel?: number;
}

// Only opaque numbers travel in history. Searches and network names belong
// to the current signed-in shell, never a URL, persistent preference or a
// subsequent login. Keep a bounded number of recent visits per shell.
const visits = new WeakMap<Element, Map<number, MapVisit>>();
// A reload retains the browser entries but discards this document's memory.
let nextId = Date.now();

export function useMapNavigation() {
  const location = useLocation<MapEntry>();
  const navigate = useNavigate();
  const routing = useIsRouting();
  const path = location.pathname;
  const shell = document.querySelector<HTMLElement>('.app-scroll-shell');
  const recent = (shell && visits.get(shell)) ?? new Map<number, MapVisit>();
  if (shell) visits.set(shell, recent);

  const visit = createMemo<MapVisit>((previous) => {
    if (previous && location.pathname !== path) return previous;
    const saved = recent.get(location.state?.mapVisit ?? -1);
    if (saved) return saved;
    const fresh: MapVisit = { id: ++nextId, scrollTop: 0, panels: [] };
    recent.set(fresh.id, fresh);
    if (recent.size > 32) recent.delete(recent.keys().next().value!);
    return fresh;
  });

  const write = (depth: number, replace: boolean) => {
    navigate(path + location.search + location.hash, {
      resolve: false,
      replace,
      scroll: false,
      state: { ...(replace ? location.state : undefined), mapVisit: visit().id, mapPanel: depth },
    });
  };
  // Wait for the incoming navigation to commit before annotating its entry.
  createEffect(() => {
    if (!routing() && location.pathname === path && location.state?.mapVisit !== visit().id) {
      write(0, true);
    }
  });

  const depth = () =>
    location.state?.mapVisit === visit().id ? (location.state?.mapPanel ?? 0) : 0;
  const panel = createMemo(() => visit().panels[depth() - 1]);
  const inspect = (target: MapInspectTarget) => {
    const level = depth();
    if (!level && window.matchMedia?.(MAP_DOCKED_QUERY).matches !== false) return false;
    if (level === 2 && target.kind === 'all-networks') {
      navigate(-1);
      return true;
    }
    // Opening a network from the list adds a step. A direct tap on a
    // network has no intervening list, so All networks replaces that step.
    const nested = panel()?.target.kind === 'all-networks' && target.kind === 'network';
    const next = nested ? 2 : 1;
    visit().panels.splice(next - 1, Infinity, { target, scrollTop: 0 });
    write(next, next === level);
    return true;
  };

  return {
    visit,
    shell,
    panel,
    inspect,
    close: () => {
      if (depth()) navigate(-depth());
    },
  };
}

export type MapNavigation = ReturnType<typeof useMapNavigation>;
