import { createSignal } from 'solid-js';
import { render } from 'solid-js/web';
import { Route, Router } from '@solidjs/router';
import { DarkModeContext, WebSocketContext } from '../src/contexts/appRuntime';
import { ProxmoxNodesTable } from '../src/features/proxmox/ProxmoxNodesTable';
import { useUnifiedResources } from '../src/hooks/useUnifiedResources';
import { markSystemSettingsLoadedWithDefaults } from '../src/stores/systemSettings';
import '../src/index.css';

markSystemSettingsLoadedWithDefaults();
const dark = matchMedia('(prefers-color-scheme: dark)').matches;
document.documentElement.classList.toggle('dark', dark);
const ws = {
  state: { resources: [], nodes: [], vms: [], containers: [], pbs: [], pmg: [], lastUpdate: 0 },
  connected: () => false,
  initialDataReceived: () => true,
  activeAlerts: {},
  shutdown: () => {},
};
function Overview() {
  const rows = useUnifiedResources({ query: '', cacheKey: 'memory-breakdown' });
  const [selected, setSelected] = createSignal<string | null>(null);
  Object.assign(window, { refreshReadings: () => rows.refetch() });
  return (
    <main class="min-h-screen bg-surface p-2 text-base-content sm:p-5">
      <ProxmoxNodesTable
        nodes={rows.resources().filter((r) => r.type === 'agent')}
        guests={rows.resources().filter((r) => r.type !== 'agent')}
        guestFilterNodeId={selected}
        onShowGuests={(r) => setSelected(selected() === r.id ? null : r.id)}
        emptyIcon={<span />}
        emptyTitle="No nodes"
        emptyDescription="No readings"
      />
    </main>
  );
}
render(
  () => (
    <WebSocketContext.Provider value={ws as never}>
      <DarkModeContext.Provider value={() => dark}>
        <Router>
          <Route path="/*" component={Overview} />
        </Router>
      </DarkModeContext.Provider>
    </WebSocketContext.Provider>
  ),
  document.getElementById('root')!,
);
