import { Show, createEffect, createSignal, type JSX } from 'solid-js';
import Loader2Icon from 'lucide-solid/icons/loader-2';
import Trash2Icon from 'lucide-solid/icons/trash-2';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { Button } from '@/components/shared/Button';
import { ActionReviewDialog } from '@/features/actions/ActionReviewDialog';
import { notificationStore } from '@/stores/notifications';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanApproveActions } from '@/stores/sessionSettingsCapabilities';
import type { ActionDetailResponse } from '@/types/actionAudit';
import type { Resource } from '@/types/resource';
import { dockerResourceName } from './DockerNativeTableShared';

const REMOVE_IMAGE = 'remove_image';

const newRequestId = (): string =>
  typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
    ? crypto.randomUUID()
    : `docker-image-action-${Date.now()}-${Math.random().toString(16).slice(2)}`;

// The server offers removal only for an unused image whose agent supports it.
// Live rows keep a refused capability and name the refusal beside it.
const canRemoveDockerImage = (image: Resource): boolean =>
  !presentationPolicyIsReadOnly() &&
  sessionCanApproveActions() &&
  (image.capabilities ?? []).some((capability) => capability.name === REMOVE_IMAGE) &&
  !(image.actionReadiness ?? []).some((item) => item.name === REMOVE_IMAGE && !item.available);

const removalConfirmed = (detail: ActionDetailResponse): boolean =>
  detail.audit.state === 'completed' &&
  detail.audit.result?.actionResultV2?.verification.status === 'confirmed';

/**
 * The table keeps the review, not the row: the row goes away with its image,
 * and the result has to stay on screen.
 */
export function useDockerImageRemoval(options: {
  images: () => Resource[];
  onSettled?: () => void | Promise<void>;
}) {
  const [preparing, setPreparing] = createSignal<string | null>(null);
  const [review, setReview] = createSignal<ActionDetailResponse | null>(null);
  const [removed, setRemoved] = createSignal<ReadonlySet<string>>(new Set<string>());
  let trigger: HTMLElement | undefined;

  // The next host report drops a removed image. Until then it is hidden here,
  // and after that the same image may be pulled and listed again.
  createEffect(() => {
    const listed = new Set(options.images().map((image) => image.id));
    setRemoved((current) => {
      const waiting = [...current].filter((id) => listed.has(id));
      return waiting.length === current.size ? current : new Set(waiting);
    });
  });

  const prepare = async (image: Resource, from: HTMLElement) => {
    const imageId = image.docker?.imageId;
    if (preparing() || !imageId || !canRemoveDockerImage(image)) return;
    trigger = from;
    setPreparing(image.id);
    try {
      const plan = await ResourceActionsAPI.planAction({
        requestId: newRequestId(),
        resourceId: image.id,
        capabilityName: REMOVE_IMAGE,
        params: { imageId },
        reason: `Remove unused image ${dockerResourceName(image)} from the Docker page.`,
        requestedBy: 'ui:docker-page',
      });
      if (!plan.allowed) throw new Error(plan.message || 'Pulse refused to remove this image.');
      setReview(await ResourceActionsAPI.getAction(plan.actionId));
    } catch (error) {
      notificationStore.error(
        error instanceof Error && error.message.trim()
          ? error.message.trim()
          : 'The image removal could not be prepared.',
      );
    } finally {
      setPreparing(null);
    }
  };

  const onChanged = async (detail: ActionDetailResponse) => {
    setReview(detail);
    if (!['completed', 'failed'].includes(detail.audit.state)) return;
    if (removalConfirmed(detail)) {
      setRemoved((current) => new Set(current).add(detail.audit.request.resourceId));
    }
    try {
      await options.onSettled?.();
    } catch {
      notificationStore.warning('Refresh the page to see the latest images.');
    }
  };

  const RemoveButton = (props: { image: Resource; label: string; iconOnly?: boolean }) => (
    <Show when={canRemoveDockerImage(props.image)}>
      <Button
        type="button"
        variant="secondary"
        size={props.iconOnly ? 'icon' : 'sm'}
        class={props.iconOnly ? '-my-1 h-7 w-7 shrink-0 p-0!' : 'gap-1.5'}
        disabled={preparing() !== null}
        aria-label={`Remove image ${props.label}`}
        title={`Remove image ${props.label}`}
        data-docker-image-remove={props.image.id}
        onClick={(event: MouseEvent & { currentTarget: HTMLButtonElement }) => {
          event.stopPropagation();
          void prepare(props.image, event.currentTarget);
        }}
      >
        <Show
          when={preparing() === props.image.id}
          fallback={<Trash2Icon class="h-3.5 w-3.5" aria-hidden="true" />}
        >
          <Loader2Icon class="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
        </Show>
        <Show when={!props.iconOnly}>Remove image</Show>
      </Button>
    </Show>
  );

  const ReviewDialog = (): JSX.Element => (
    <ActionReviewDialog
      detail={review()}
      onClose={() => setReview(null)}
      onChanged={onChanged}
      returnFocus={() => (trigger?.isConnected ? trigger : undefined)}
      confirmLabel="Remove image"
    />
  );

  return {
    isReviewing: () => review() !== null,
    isRemoved: (image: Resource) => removed().has(image.id),
    RemoveButton,
    ReviewDialog,
  };
}
