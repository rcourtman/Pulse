/** Routes AppLayout redirects in kiosk and monitoring-only sessions. */
export function requiresSettingsAccess(route: string): boolean {
  const [, page, tab] = route.split(/[?#]/, 1)[0].replace(/\/+$/, '').split('/');
  if (page === 'alerts') return tab !== undefined && tab !== 'overview' && tab !== 'history';
  return page === 'settings' || page === 'patrol';
}
