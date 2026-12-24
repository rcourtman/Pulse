import { createContext, createSignal, lazy, Show, Suspense, type ParentComponent } from 'solid-js';
import type { ActionDetailResponse } from '@/types/actionAudit';

const ActionReviewDialog = lazy(() =>
  import('@/features/actions/ActionReviewDialog').then((m) => ({ default: m.ActionReviewDialog })),
);

type OpenReview = (
  detail: ActionDetailResponse,
  changed: (next: ActionDetailResponse) => void,
  returnFocus?: () => HTMLElement | undefined,
) => void;
export const ContainerUpdateReviewContext = createContext<OpenReview>();

// An update replaces the container, so it removes its own row, and a group
// update may temporarily empty the whole table.
// Keep the approved action in the signed-in shell until the operator dismisses it.
export const ContainerUpdateReviewProvider: ParentComponent = (props) => {
  const [review, setReview] = createSignal<{
    detail: () => ActionDetailResponse;
    changed: (next: ActionDetailResponse) => void;
    returnFocus?: () => HTMLElement | undefined;
  }>();
  const open: OpenReview = (initial, changed, returnFocus) => {
    // Each dialog owns its response. A late receipt cannot reopen a dismissed
    // review or replace a different action the operator has since opened.
    const [detail, setDetail] = createSignal(initial);
    setReview({
      detail,
      returnFocus,
      changed(next) {
        setDetail(next);
        changed(next);
      },
    });
  };
  return (
    <ContainerUpdateReviewContext.Provider value={open}>
      {props.children}
      <Show when={review()} keyed>
        {(current) => (
          <Suspense>
            <ActionReviewDialog
              detail={current.detail()}
              onChanged={current.changed}
              returnFocus={current.returnFocus}
              onClose={() => setReview(undefined)}
            />
          </Suspense>
        )}
      </Show>
    </ContainerUpdateReviewContext.Provider>
  );
};
