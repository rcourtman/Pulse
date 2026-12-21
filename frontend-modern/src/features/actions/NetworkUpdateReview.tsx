import { For } from 'solid-js';
import { NetworkImageDetails, type Member } from '@/components/shared/NetworkImageDetails';

type ReviewMember = Required<Member>;

export function renderNetworkReview(params: Record<string, unknown>) {
  const rows = params.networkMembers;
  const clients = params.upgradeClients ?? '';
  if (
    typeof params.networkRevision !== 'string' ||
    !params.networkRevision ||
    typeof clients !== 'string'
  )
    return;
  if (!Array.isArray(rows) || rows.length < 2 || rows.length > 16) return;
  const members = rows.filter(
    (m): m is ReviewMember =>
      m &&
      typeof m.name === 'string' &&
      typeof m.running === 'boolean' &&
      typeof m.image === 'string' &&
      typeof m.imageId === 'string' &&
      typeof m.target === 'string',
  );
  if (
    members.length !== rows.length ||
    !members[0].running ||
    !members[0].target ||
    members.some((m) => !m.name || !m.image || !m.imageId) ||
    new Set(members.map((m) => m.name)).size !== members.length
  )
    return;
  const selected = clients.split(',');
  if (
    members
      .slice(1)
      .filter((m) => m.target && selected.includes(m.name))
      .map((m) => m.name)
      .join(',') !== clients
  )
    return;
  return (
    <section class="space-y-1 rounded-md border border-border bg-surface-alt p-3 text-sm">
      <h3 class="font-semibold">Update together</h3>
      <p>Running apps will be offline while the VPN restarts. Stopped apps stay stopped.</p>
      <For each={members}>
        {(m, i) => {
          const upgrade = () => i() === 0 || selected.includes(m.name);
          return <NetworkImageDetails member={m} upgrade={upgrade()} review />;
        }}
      </For>
      <p class="text-xs text-muted">
        If VPN health cannot be verified, clients stay stopped. Restoring containers cannot undo
        data changes.
      </p>
    </section>
  );
}
