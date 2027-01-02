import { lazy as solidLazy, type Component } from 'solid-js';
import { isPageDownloadError, retryDroppedRead } from '@/utils/retryDroppedRead';

/** Solid's `lazy`, for a view whose file is asked for again if its download is dropped. */
export const lazy = <T extends Component<any>>(load: () => Promise<{ default: T }>) =>
  solidLazy<T>(() => retryDroppedRead(load, isPageDownloadError));
