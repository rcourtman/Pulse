import { Show, type Component } from 'solid-js';
import type { ResourceDockerMeta } from '@/types/resource';

export const networkUpdateDowntime =
  'Running apps go offline until the VPN passes its health check. App checks can extend downtime by 15 minutes or more. Stopped apps stay stopped.';

export type Member = Omit<
  NonNullable<ResourceDockerMeta['networkUpdate']>['members'][number],
  'id'
>;
// Use the same image evidence in selection and approval. An unselected
// update is available at selection time but is not part of the approved plan.
export const NetworkImageDetails: Component<{
  member: Member;
  upgrade: boolean;
  review?: boolean;
}> = (props) => (
  <details class={props.review ? 'py-1' : 'mt-1 text-xs text-muted'}>
    <summary class="cursor-pointer break-all">
      <Show when={props.review} fallback={props.member.image}>
        <strong>
          {props.member.name}
          {!props.member.running && ' (stopped)'}
        </strong>{' '}
        · {props.upgrade ? 'Update image' : 'Reconnect only'}
      </Show>
    </summary>
    <div class="mt-1 break-all text-xs text-muted">
      <Show when={props.review}>
        <p>{props.member.image}</p>
      </Show>
      <p>Current image ID {props.member.imageId}</p>
      <Show when={props.member.target && (props.upgrade || !props.review)}>
        <p>
          {props.upgrade ? 'Proposed digest' : 'Available digest'} {props.member.target}
        </p>
      </Show>
    </div>
  </details>
);
