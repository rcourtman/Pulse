import { Show, Suspense, createContext, createSignal, lazy, useContext, type JSX } from 'solid-js';
import { updateActionsStore } from '@/stores/updateActions';
import type { ActionDetailResponse } from '@/types/actionAudit';

const ActionReviewDialog = lazy(() =>
  import('@/features/actions/ActionReviewDialog').then((module) => ({
    default: module.ActionReviewDialog,
  })),
);

type OpenReview = (detail: ActionDetailResponse, trigger?: HTMLElement) => void;

const UpdateReviewContext = createContext<OpenReview>(() => undefined);
export const useUpdateReview = () => useContext(UpdateReviewContext);

// The page keeps the review, not the row that asked for it. An installed
// machine moves to another section, and its result has to stay on screen.
export function UpdateReviewProvider(props: { children: JSX.Element }) {
  const [review, setReview] = createSignal<ActionDetailResponse | null>(null);
  let trigger: HTMLElement | undefined;
  return (
    <UpdateReviewContext.Provider
      value={(detail, from) => {
        trigger = from;
        setReview(detail);
      }}
    >
      {props.children}
      <Show when={review()}>
        <Suspense>
          <ActionReviewDialog
            detail={review()}
            onClose={() => setReview(null)}
            onChanged={(detail) => {
              setReview(detail);
              void updateActionsStore.refresh();
            }}
            returnFocus={() => (trigger?.isConnected ? trigger : undefined)}
            confirmLabel={
              review()?.audit.request.capabilityName === 'install_os_updates'
                ? 'Install updates'
                : 'Check now'
            }
          />
        </Suspense>
      </Show>
    </UpdateReviewContext.Provider>
  );
}
