import { render } from 'solid-js/web';
import { Route, Router } from '@solidjs/router';
import { DarkModeContext, WebSocketContext } from '../src/contexts/appRuntime';
import { ProxmoxPageSurface } from '../src/features/proxmox/ProxmoxPageSurface';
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
  recentlyResolved: {},
  reconnecting: () => false,
  reconnect: () => {},
  resourceChange: () => ({ version: 0, changedIds: null, changedKeys: null }),
  shutdown: () => {},
};
function Overview() {
  return (
    <main class="min-h-screen bg-surface p-2 text-base-content sm:p-5">
      <ProxmoxPageSurface />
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
