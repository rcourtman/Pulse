import { Show, Suspense, createSignal, lazy } from 'solid-js';
import BookOpen from 'lucide-solid/icons/book-open';
import { Button } from '@/components/shared/Button';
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
      <Button
        ref={trigger}
        variant={props.label ? 'primary' : 'secondary'}
        size="sm"
        class="gap-1.5 sm:h-7"
        aria-haspopup="dialog"
        onClick={open}
      >
        <BookOpen class="size-4" aria-hidden="true" />
        {props.label ??
          (props.kind === 'machines'
            ? 'Package setup'
            : props.kind === 'images'
              ? 'Image setup'
              : 'Setup guide')}
      </Button>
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
