import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { ResourceActionsAPI } from '@/api/resourceActions';
import type { ActionDetailResponse } from '@/types/actionAudit';
import type { Resource } from '@/types/resource';
import { DockerImagesTable } from '../DockerImagesTable';
import { getDockerImageOperationalPresentation } from '../dockerImagePresentation';

const session = vi.hoisted(() => ({ readOnly: false, canApprove: true }));
const dialog = vi.hoisted(() => ({
  settle: undefined as undefined | ((detail: unknown) => void | Promise<void>),
}));

vi.mock('@/stores/sessionPresentationPolicy', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/stores/sessionPresentationPolicy')>()),
  presentationPolicyIsReadOnly: () => session.readOnly,
}));
vi.mock('@/stores/sessionSettingsCapabilities', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/stores/sessionSettingsCapabilities')>()),
  sessionCanApproveActions: () => session.canApprove,
}));
vi.mock('@/api/resourceActions', () => ({
  ResourceActionsAPI: { getAction: vi.fn(), planAction: vi.fn() },
}));
vi.mock('@/features/actions/ActionReviewDialog', () => ({
  ActionReviewDialog: (props: {
    detail: ActionDetailResponse | null;
    confirmLabel?: string;
    onChanged?: (detail: ActionDetailResponse) => void;
  }) => {
    dialog.settle = props.onChanged as never;
    return (
      <div role="dialog" aria-label={props.detail ? props.confirmLabel : 'closed'}>
        {props.detail?.audit.state}
      </div>
    );
  },
}));
vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts: {} }),
}));
vi.mock('@solidjs/router', () => ({
  A: (props: { children?: unknown }) => <a>{props.children as never}</a>,
  useNavigate: () => vi.fn(),
  useLocation: () => ({ pathname: '/docker/images', search: '' }),
  useSearchParams: () => [{}, vi.fn()],
}));

const IMAGE_ID = `sha256:${'a'.repeat(64)}`;

const image = (overrides: Partial<Resource> = {}): Resource => ({
  id: 'docker-image:1',
  type: 'docker-image',
  name: 'nginx:1.27',
  displayName: 'nginx:1.27',
  platformId: 'host-1',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'online',
  lastSeen: Date.now(),
  docker: { hostname: 'docker-1', hostSourceId: 'host-1', imageId: IMAGE_ID, sizeBytes: 1 },
  capabilities: [{ name: 'remove_image', type: 'common' }],
  ...overrides,
});

const other = image({
  id: 'docker-image:2',
  name: 'redis:7',
  displayName: 'redis:7',
  capabilities: [],
});

const settled = (state: string, verification: string): ActionDetailResponse =>
  ({
    audit: {
      id: 'act_1',
      state,
      request: { resourceId: 'docker-image:1', capabilityName: 'remove_image' },
      result: { actionResultV2: { verification: { status: verification } } },
    },
  }) as unknown as ActionDetailResponse;

const removeButton = () => screen.queryByRole('button', { name: 'Remove image nginx:1.27' });

describe('removing an unused Docker image', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    session.readOnly = false;
    session.canApprove = true;
  });

  const renderTable = (initial: Resource[] = [image(), other]) => {
    const [resources, setResources] = createSignal(initial);
    const onSettled = vi.fn();
    render(() => (
      <DockerImagesTable
        resources={resources()}
        onImageRemovalSettled={onSettled}
        emptyIcon={<span />}
        emptyTitle="No images"
        emptyDescription="None"
      />
    ));
    return { setResources, onSettled };
  };

  it('asks for a review of the exact image and does not remove it by itself', async () => {
    vi.mocked(ResourceActionsAPI.planAction).mockResolvedValue({
      allowed: true,
      actionId: 'act_1',
    } as never);
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValue(
      settled('pending_approval', 'not_run'),
    );
    renderTable();
    fireEvent.click(removeButton()!);
    await screen.findByRole('dialog', { name: 'Remove image' });
    expect(ResourceActionsAPI.planAction).toHaveBeenCalledWith(
      expect.objectContaining({
        resourceId: 'docker-image:1',
        capabilityName: 'remove_image',
        params: { imageId: IMAGE_ID },
      }),
    );
    expect(screen.getByText('nginx:1.27')).toBeInTheDocument();
  });

  it('hides the row only after a confirmed removal, and shows the image if it comes back', async () => {
    const { setResources, onSettled } = renderTable();
    for (const detail of [
      settled('failed', 'contradicted'),
      settled('completed', 'inconclusive'),
    ]) {
      await dialog.settle?.(detail);
      expect(screen.getByText('nginx:1.27')).toBeInTheDocument();
    }
    await dialog.settle?.(settled('completed', 'confirmed'));
    await waitFor(() => expect(screen.queryByText('nginx:1.27')).not.toBeInTheDocument());
    expect(screen.getByText('redis:7')).toBeInTheDocument();
    expect(onSettled).toHaveBeenCalledTimes(3);
    setResources([other]);
    setResources([image(), other]);
    expect(await screen.findByText('nginx:1.27')).toBeInTheDocument();
  });

  it('has no button without the capability, after a refusal, or without permission', () => {
    renderTable([image({ capabilities: [] })]);
    expect(removeButton()).toBeNull();
    renderTable([
      image({
        actionReadiness: [
          { name: 'remove_image', available: false, reasonCode: 'agent_capability_unavailable' },
        ],
      }),
    ]);
    expect(removeButton()).toBeNull();
    session.canApprove = false;
    renderTable();
    expect(removeButton()).toBeNull();
    session.canApprove = true;
    session.readOnly = true;
    renderTable();
    expect(removeButton()).toBeNull();
  });

  it('counts only containers on the same host as users of an image', () => {
    const container = (hostSourceId: string) =>
      image({
        id: `app-container:${hostSourceId}`,
        name: 'web',
        docker: { hostSourceId, image: 'nginx:1.27' },
      });
    expect(
      getDockerImageOperationalPresentation(image(), [container('host-2')]).consumerSummary,
    ).toBe('Unused');
    expect(
      getDockerImageOperationalPresentation(image(), [container('host-1')]).consumerSummary,
    ).toBe('web');
  });
});
