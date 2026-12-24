import { Show, type Component } from 'solid-js';
import { InlineNotice } from './InlineNotice';

const LOCAL_ADDRESS_PATTERN = /https?:\/\/(?:localhost|127(?:\.\d+){3}|\[::1\])(?![\w.-])/i;

/**
 * Shown beside a generated command, or the address it was built from, when that
 * address only means something on the machine running Pulse.
 */
export const LocalAddressCommandNote: Component<{ text: string | undefined }> = (props) => (
  <Show when={LOCAL_ADDRESS_PATTERN.test(props.text ?? '')}>
    <InlineNotice tone="warning" role="status">
      <p>
        This command points to localhost, so it only works on the machine running Pulse. To run it
        anywhere else, set the Pulse URL in{' '}
        <a
          href="/settings/system-network"
          class="font-semibold underline underline-offset-2 whitespace-nowrap"
        >
          Settings &gt; Network
        </a>{' '}
        first.
      </p>
    </InlineNotice>
  </Show>
);
