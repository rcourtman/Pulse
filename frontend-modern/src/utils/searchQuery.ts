import type { WorkloadGuest } from '@/types/workloads';
import { getWorkloadCPUPercent } from '@/utils/workloads';
import { getCurrentWorkloadDiskUsage } from '@/utils/workloadDiskUsage';
import { getCurrentWorkloadMemoryUsage } from '@/utils/memoryObservation';

// Exclusion-aware split of a free-text search. Terms prefixed with `-` hide
// matching rows ("-watchtower" hides anything whose haystack contains
// "watchtower"); everything else is kept intact, joined back together, and
// matched as a single case-insensitive substring so existing multi-word
// searches keep their meaning. Shared by every platform table search
// predicate so `-term` behaves identically on Docker, Kubernetes, workloads,
// and the generic platform tables.
export interface SearchTermSplit {
  needle: string;
  excludes: string[];
  alternatives?: string[];
}

export function splitSearchExclusions(search: string): SearchTermSplit {
  const excludes: string[] = [];
  const kept: string[] = [];
  for (const token of search.trim().split(/\s+/)) {
    if (!token) continue;
    if (token.length > 1 && token.startsWith('-')) {
      excludes.push(token.slice(1).toLowerCase());
    } else {
      kept.push(token);
    }
  }
  const needle = kept.join(' ').toLowerCase();
  const alternatives = needle
    .split(',')
    .map((term) => term.trim())
    .filter(Boolean);
  return alternatives.length > 1 ? { needle, excludes, alternatives } : { needle, excludes };
}

export function matchesSearchTermSplit(haystack: string, split: SearchTermSplit): boolean {
  for (const exclude of split.excludes) {
    if (haystack.includes(exclude)) return false;
  }
  if (!split.needle) return true;
  if (split.alternatives) {
    return split.alternatives.some((alternative) => haystack.includes(alternative));
  }
  return haystack.includes(split.needle);
}

// A bare number is a guest's ID or part of a name far more often than part of
// an address, and most guests on one network would match it.
export const isAddressSearch = (term: string): boolean => /[.:]/.test(term);

// "2001:db8::5" and "2001:db8" are addresses, not "field:value" filters. With a
// single colon the first group needs a digit, which no filter field has.
export const isIPv6Search = (term: string): boolean =>
  /^-?(?:[0-9a-f]{0,4}:[0-9a-f:.]*:[0-9a-f:.]*|(?=[a-f]*\d)[0-9a-f]{1,4}:[0-9a-f]{0,4})$/i.test(
    term,
  );

export const splitSearchTerms = (search: string): string[] =>
  search
    .split(',')
    .map((term) => term.trim())
    .filter(Boolean);

// Compare whole terms: "tags:web" is not part of "tags:webserver".
const isTagTerm = (term: string, tag: string): boolean =>
  term.toLowerCase() === `tags:${tag}`.toLowerCase();

export const searchHasTag = (search: string, tag: string): boolean =>
  splitSearchTerms(search).some((term) => isTagTerm(term, tag));

export const removeTagFromSearch = (search: string, tag: string): string =>
  splitSearchTerms(search)
    .filter((term) => !isTagTerm(term, tag))
    .join(', ');

export type ComparisonOperator = '>' | '<' | '>=' | '<=' | '=' | '==';
type LogicalOperator = 'AND' | 'OR';

export interface MetricCondition {
  field:
    'cpu' | 'memory' | 'disk' | 'diskRead' | 'diskWrite' | 'networkIn' | 'networkOut' | 'uptime';
  operator: ComparisonOperator;
  value: number;
}

interface TextCondition {
  field: 'name' | 'node' | 'vmid' | 'tags';
  value: string;
}

// New interfaces for stackable filters
export interface ParsedFilter {
  type: 'metric' | 'text' | 'raw';
  rawText?: string;
  field?: string;
  operator?: ComparisonOperator;
  value?: string | number;
}

export interface FilterStack {
  filters: ParsedFilter[];
  operators: LogicalOperator[]; // Operators between filters (length = filters.length - 1)
}

// Fields are matched whatever their capitals. These are the ones whose name in
// the data is not simply the lowercase word, plus the short names people type.
const FILTER_FIELD_NAMES: Record<string, string> = {
  mem: 'memory',
  tag: 'tags',
  diskread: 'diskRead',
  diskwrite: 'diskWrite',
  networkin: 'networkIn',
  networkout: 'networkOut',
};

const canonicalFilterField = (field: string): string => {
  const lower = field.toLowerCase();
  return FILTER_FIELD_NAMES[lower] ?? lower;
};

// Parse a single filter from a search term
export function parseFilter(term: string): ParsedFilter {
  term = term.trim();

  // Try to parse metric condition (e.g., "cpu>80", "size>1000000000")
  const metricMatch = term.match(/^(\w+)\s*(>|<|>=|<=|=|==)\s*(\d+(?:\.\d+)?)\s*%?$/i);
  if (metricMatch) {
    const [, field, operator, value] = metricMatch;
    const parsedValue = parseFloat(value);
    if (isNaN(parsedValue)) {
      return {
        type: 'raw',
        rawText: term,
      };
    }

    return {
      type: 'metric',
      field: canonicalFilterField(field),
      operator: operator as ComparisonOperator,
      value: parsedValue,
    };
  }

  // Try to parse text condition (e.g., "name:prod", "tags:production", "storage:local", "type:VM")
  const textMatch = term.match(/^(\w+)\s*:\s*(.+)$/i);
  if (textMatch) {
    const [, field, value] = textMatch;
    return {
      type: 'text',
      field: canonicalFilterField(field),
      value: value.trim(),
    };
  }

  // Otherwise treat as raw text search
  return {
    type: 'raw',
    rawText: term,
  };
}

// Parse multiple filters from a search string
export function parseFilterStack(searchString: string): FilterStack {
  const trimmed = searchString.trim();
  if (!trimmed) {
    return { filters: [], operators: [] };
  }

  // Split by AND/OR operators while preserving them
  const regex = /\s+(AND|OR)\s+/gi;
  const parts = trimmed.split(regex);
  const filters: ParsedFilter[] = [];
  const operators: LogicalOperator[] = [];

  // Process the parts
  for (let i = 0; i < parts.length; i++) {
    const part = parts[i].trim();
    if (!part) continue;

    if (i % 2 === 0) {
      // Even indices are filter expressions
      const filter = parseFilter(part);
      filters.push(filter);
    } else {
      // Odd indices are operators
      operators.push(part.toUpperCase() as LogicalOperator);
    }
  }

  return { filters, operators };
}

type FilterableItem = WorkloadGuest;

const ALWAYS_KNOWN_FILTER_FIELDS = new Set([
  'cpu',
  'memory',
  'disk',
  'uptime',
  'name',
  'node',
  'vmid',
  'tags',
  'status',
  'type',
]);

/**
 * Whether a search term holds a filter such as "cpu>80" or "tags:prod". A term
 * that only looks like one, such as the image "redis:7", is ordinary text.
 */
export function isFilterSearch(term: string, guests: readonly FilterableItem[]): boolean {
  if (isIPv6Search(term)) return false;
  return parseFilterStack(term).filters.some(
    ({ field }) =>
      field !== undefined &&
      (ALWAYS_KNOWN_FILTER_FIELDS.has(field) || guests.some((guest) => field in guest)),
  );
}

/** The same for a whole search, where a part may also leave guests out ("-tags:prod"). */
export const hasFilterSearch = (search: string, guests: readonly FilterableItem[]): boolean =>
  splitSearchTerms(search).some(
    (term) =>
      isFilterSearch(term, guests) ||
      (term.startsWith('-') && isFilterSearch(term.slice(1), guests)),
  );

function evaluateMetricCondition(guest: FilterableItem, condition: MetricCondition): boolean {
  let value: number;

  switch (condition.field) {
    case 'cpu':
      value = getWorkloadCPUPercent('cpu' in guest ? guest.cpu : undefined) ?? 0;
      break;
    case 'memory': {
      const usage = getCurrentWorkloadMemoryUsage(guest);
      if (usage === null) return false;
      value = usage;
      break;
    }
    case 'disk': {
      // Missing and retained reads are not zero (or current capacity).
      // Preserve the same provider/linked-agent freshness rule as the row.
      const usage = getCurrentWorkloadDiskUsage(guest);
      if (usage === null) return false;
      value = usage;
      break;
    }
    case 'uptime':
      // Uptime in seconds (only for running VMs/containers)
      value =
        'status' in guest && guest.status === 'running' && 'uptime' in guest
          ? guest.uptime || 0
          : 0;
      break;
    default:
      // For backup-specific numeric fields like 'size'
      if (typeof guest === 'object' && guest !== null && condition.field in guest) {
        const fieldValue = (guest as unknown as Record<string, unknown>)[condition.field];
        if (fieldValue !== undefined) {
          value = Number(fieldValue) || 0;
        } else {
          return false;
        }
      } else {
        return false;
      }
  }

  switch (condition.operator) {
    case '>':
      return value > condition.value;
    case '<':
      return value < condition.value;
    case '>=':
      return value >= condition.value;
    case '<=':
      return value <= condition.value;
    case '=':
    case '==':
      return Math.abs(value - condition.value) < 0.01;
    default:
      return false;
  }
}

function evaluateTextCondition(guest: FilterableItem, condition: TextCondition): boolean {
  const searchValue = condition.value.toLowerCase();

  switch (condition.field) {
    case 'name':
      return 'name' in guest && guest.name ? guest.name.toLowerCase().includes(searchValue) : false;
    case 'node':
      return 'node' in guest && guest.node ? guest.node.toLowerCase().includes(searchValue) : false;
    case 'vmid':
      return 'vmid' in guest && guest.vmid ? guest.vmid.toString().includes(searchValue) : false;
    case 'tags':
      // Check if guest has any tags that match the search value
      if (!('tags' in guest) || !guest.tags) return false;
      const tagsArray = Array.isArray(guest.tags)
        ? guest.tags.filter((tag): tag is string => typeof tag === 'string')
        : typeof guest.tags === 'string'
          ? guest.tags
              .split(',')
              .map((tag) => tag.trim())
              .filter((tag) => tag.length > 0)
          : [];
      if (tagsArray.length === 0) return false;
      // Support comma-separated tag searches (OR logic)
      const searchTags = searchValue
        .split(',')
        .map((t) => t.trim())
        .filter((t) => t.length > 0);
      return searchTags.some((searchTag) =>
        tagsArray.some((tag) => tag.toLowerCase().includes(searchTag.toLowerCase())),
      );
    default:
      // For backup-specific fields
      if (typeof guest === 'object' && guest !== null && condition.field in guest) {
        const fieldValue = (guest as unknown as Record<string, unknown>)[condition.field];
        if (fieldValue) {
          if (typeof fieldValue === 'string') {
            return fieldValue.toLowerCase().includes(searchValue);
          } else if (typeof fieldValue === 'number') {
            return fieldValue.toString().includes(searchValue);
          } else if (typeof fieldValue === 'boolean') {
            return fieldValue.toString() === searchValue;
          }
        }
      }
      return false;
  }
}

// Evaluate a filter stack against a guest or backup item
export function evaluateFilterStack(guest: FilterableItem, stack: FilterStack): boolean {
  if (stack.filters.length === 0) {
    return true;
  }

  const results = stack.filters.map((filter) => {
    if (filter.type === 'metric' && filter.field && filter.operator && filter.value !== undefined) {
      const condition: MetricCondition = {
        field: filter.field as MetricCondition['field'],
        operator: filter.operator,
        value: filter.value as number,
      };
      return evaluateMetricCondition(guest, condition);
    } else if (filter.type === 'text' && filter.field && filter.value) {
      // Handle tags field specifically since it might not be in the type union
      if (filter.field === 'tags') {
        const condition: TextCondition = {
          field: 'tags',
          value: filter.value as string,
        };
        return evaluateTextCondition(guest, condition);
      }
      const condition: TextCondition = {
        field: filter.field as TextCondition['field'],
        value: filter.value as string,
      };
      return evaluateTextCondition(guest, condition);
    } else if (filter.type === 'raw' && filter.rawText) {
      const term = filter.rawText.toLowerCase();
      // Check name, vmid, node, status, and tags for raw text matches
      const nameMatch =
        'name' in guest &&
        typeof guest.name === 'string' &&
        guest.name.toLowerCase().includes(term);
      const vmidMatch = 'vmid' in guest && !!guest.vmid && guest.vmid.toString().includes(term);
      const nodeMatch =
        'node' in guest &&
        typeof guest.node === 'string' &&
        guest.node.toLowerCase().includes(term);
      const statusMatch =
        'status' in guest &&
        typeof guest.status === 'string' &&
        guest.status.toLowerCase().includes(term);

      // Also check if any tags contain the search term
      const tagMatch =
        'tags' in guest && Array.isArray(guest.tags)
          ? guest.tags
              .filter((tag): tag is string => typeof tag === 'string')
              .some((tag) => tag.toLowerCase().includes(term))
          : false;

      return nameMatch || vmidMatch || nodeMatch || statusMatch || tagMatch;
    }
    return true;
  });

  // If only one filter, return its result
  if (results.length === 1) {
    return results[0];
  }

  // Apply operators between filters
  let result = results[0];
  for (let i = 0; i < stack.operators.length && i < results.length - 1; i++) {
    const operator = stack.operators[i];
    const nextResult = results[i + 1];

    if (operator === 'AND') {
      result = result && nextResult;
    } else {
      result = result || nextResult;
    }
  }

  return result;
}
