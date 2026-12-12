import { lazy } from 'solid-js';

// Keep one asynchronous chart entry for storage drawers. Each caller still
// owns its range, request and Suspense boundary.
export const LazyGuestDrawerHistory = lazy(() =>
  import('./GuestDrawerHistory').then(({ GuestDrawerHistory }) => ({
    default: GuestDrawerHistory,
  })),
);
