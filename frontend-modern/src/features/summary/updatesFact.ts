import { sectionFor, type UpdateRow } from '@/features/softwareUpdates/model';
import type { SummaryTone } from './summaryModel';

interface UpdatesFact {
  tone: SummaryTone;
  text: string;
  exceptions: { text: string; tone: SummaryTone }[];
}

/** How the software stands, in the words of one fact. Undefined with nothing to check. */
export function updatesFact(rows: readonly UpdateRow[]): UpdatesFact | undefined {
  if (rows.length === 0) return undefined;
  const count = (matches: (row: UpdateRow) => boolean) => rows.filter(matches).length;
  const waiting = count((row) => row.state === 'pending');
  const security = count((row) => row.security > 0);
  const unchecked = count((row) => sectionFor(row) === 'verify');
  const checked = rows.some((row) => row.state !== 'unknown');
  return {
    // Waiting updates are upkeep. Only a security fix is worth a warning.
    tone: security > 0 ? 'warning' : waiting > 0 || !checked ? 'quiet' : 'ok',
    text: waiting > 0 ? `${waiting} waiting` : checked ? 'None waiting' : 'Not checked yet',
    exceptions: [
      ...(security > 0
        ? [{ text: `With security fixes: ${security}`, tone: 'warning' as const }]
        : []),
      ...(checked && unchecked > 0
        ? [{ text: `Couldn’t check: ${unchecked}`, tone: 'quiet' as const }]
        : []),
    ],
  };
}
