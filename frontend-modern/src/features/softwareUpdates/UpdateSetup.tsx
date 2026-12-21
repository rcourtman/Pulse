import { Show, Suspense, createSignal, lazy } from 'solid-js';
import BookOpen from 'lucide-solid/icons/book-open';
import { FilterActionButton } from '@/components/shared/FilterToolbar';
import type { UpdateKind } from './model';

const UpdateSetupDialog = lazy(() => import('./UpdateSetupDialog'));

export function UpdateSetup(props: { kind?: UpdateKind; defaultKind?: UpdateKind }) {
  const [kind, setKind] = createSignal<UpdateKind>();
  let trigger: HTMLButtonElement | undefined;
  const close = () => setKind(undefined);
  return (
    <>
      <FilterActionButton
        ref={trigger}
        aria-haspopup="dialog"
        onClick={() => setKind(props.kind ?? props.defaultKind ?? 'machines')}
      >
        <BookOpen class="size-4" aria-hidden="true" />
        {props.kind === 'machines'
          ? 'Package setup'
          : props.kind === 'images'
            ? 'Image setup'
            : 'Setup guide'}
      </FilterActionButton>
      <Show when={kind()}>
        {(initial) => (
          <Suspense
            fallback={
              <span role="status" class="text-xs text-muted">
                Loading setup guide…
              </span>
            }
          >
            <UpdateSetupDialog
              initialKind={initial()}
              onClose={close}
              returnFocus={() => trigger}
            />
          </Suspense>
        )}
      </Show>
    </>
  );
}
