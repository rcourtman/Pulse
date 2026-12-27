import { Show, Suspense, createSignal, lazy } from 'solid-js';
import BookOpen from 'lucide-solid/icons/book-open';
import { Button } from '@/components/shared/Button';
import { FilterActionButton } from '@/components/shared/FilterToolbar';
import type { UpdateKind } from './model';

const UpdateSetupDialog = lazy(() => import('./UpdateSetupDialog'));

export function UpdateSetup(props: {
  kind?: UpdateKind;
  defaultKind?: UpdateKind;
  /** Makes it the main button of its place, with these words. */
  label?: string;
}) {
  const [kind, setKind] = createSignal<UpdateKind>();
  let trigger: HTMLButtonElement | undefined;
  const close = () => setKind(undefined);
  const open = () => setKind(props.kind ?? props.defaultKind ?? 'machines');
  return (
    <>
      <Show
        when={props.label}
        fallback={
          <FilterActionButton ref={trigger} aria-haspopup="dialog" onClick={open}>
            <BookOpen class="size-4" aria-hidden="true" />
            {props.kind === 'machines'
              ? 'Package setup'
              : props.kind === 'images'
                ? 'Image setup'
                : 'Setup guide'}
          </FilterActionButton>
        }
      >
        <Button
          ref={trigger}
          variant="primary"
          size="sm"
          class="min-h-11 sm:min-h-0"
          aria-haspopup="dialog"
          onClick={open}
        >
          {props.label}
        </Button>
      </Show>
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
