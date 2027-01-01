import { createEffect, createSignal, on, onCleanup } from 'solid-js';

/**
 * Says how many alerts are left once a search or filter settles. It stays
 * quiet when live updates change the count.
 */
export function AlertFilterResultStatus(props: { filters: string; count: number }) {
  const [message, setMessage] = createSignal('');
  let timer: ReturnType<typeof setTimeout> | undefined;
  createEffect(
    on(
      () => props.filters,
      () => {
        clearTimeout(timer);
        setMessage('');
        timer = setTimeout(
          () => setMessage(props.count === 1 ? '1 alert shown' : `${props.count} alerts shown`),
          700,
        );
      },
      { defer: true },
    ),
  );
  onCleanup(() => clearTimeout(timer));

  return (
    <span role="status" class="sr-only">
      {message()}
    </span>
  );
}
