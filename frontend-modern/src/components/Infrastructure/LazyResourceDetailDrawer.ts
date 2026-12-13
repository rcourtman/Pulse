import { lazy } from 'solid-js';

export const LazyResourceDetailDrawer = lazy(() =>
  import('./ResourceDetailDrawer').then(({ ResourceDetailDrawer }) => ({
    default: ResourceDetailDrawer,
  })),
);
