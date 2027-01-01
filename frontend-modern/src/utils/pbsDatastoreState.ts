const CLOSED_PBS_DATASTORE_LABELS: Record<string, string> = {
  not_mounted: 'Not mounted',
  maintenance: 'In maintenance',
};

export const isClosedPBSDatastoreLabel = (label: string): boolean =>
  Object.values(CLOSED_PBS_DATASTORE_LABELS).includes(label);

/** Why PBS refuses to read a datastore it still lists, or undefined when it does not. */
export const getClosedPBSDatastoreLabel = (status?: string | null): string | undefined =>
  CLOSED_PBS_DATASTORE_LABELS[(status ?? '').trim().toLowerCase()];
