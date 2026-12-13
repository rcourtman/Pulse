import type { ResourceOperatorState } from './resourceOperatorState';

export type ResourceOperatorStateChangeListener = (
  resourceId: string,
  state: ResourceOperatorState | null,
) => void;

const operatorStateChangeListeners = new Set<ResourceOperatorStateChangeListener>();

export function notifyResourceOperatorStateChanged(
  resourceId: string,
  state: ResourceOperatorState | null,
): void {
  for (const listener of operatorStateChangeListeners) {
    listener(resourceId, state);
  }
}

export function onResourceOperatorStateChanged(
  listener: ResourceOperatorStateChangeListener,
): () => void {
  operatorStateChangeListeners.add(listener);
  return () => {
    operatorStateChangeListeners.delete(listener);
  };
}
