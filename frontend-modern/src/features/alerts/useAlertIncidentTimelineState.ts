import { createSignal, onCleanup } from 'solid-js';

import { AlertsAPI } from '@/api/alerts';
import { notificationStore } from '@/stores/notifications';
import type { Incident } from '@/types/api';
import {
  getAlertResourceIncidentNoteSaveFailure,
  getAlertResourceIncidentNoteSavedLabel,
  getAlertResourceIncidentTimelineFailure,
} from '@/utils/alertIncidentPresentation';
import { logger } from '@/utils/logger';

import { INCIDENT_EVENT_TYPES } from './types';

const createIncidentEventFilterSet = () => new Set<string>(INCIDENT_EVENT_TYPES);

export function useAlertIncidentTimelineState() {
  const [incidentTimelines, setIncidentTimelines] = createSignal<Record<string, Incident | null>>(
    {},
  );
  const [incidentLoading, setIncidentLoading] = createSignal<Record<string, boolean>>({});
  const [incidentErrors, setIncidentErrors] = createSignal<Record<string, boolean>>({});
  const [expandedIncidents, setExpandedIncidents] = createSignal<Set<string>>(new Set());
  const [incidentNoteDrafts, setIncidentNoteDrafts] = createSignal<Record<string, string>>({});
  const [incidentNoteSaving, setIncidentNoteSaving] = createSignal<Set<string>>(new Set());
  const [eventFilters, setEventFilters] = createSignal<Set<string>>(createIncidentEventFilterSet());

  // Only the latest request for each timeline row owns completion writes so
  // overlapping refreshes or a disposed view cannot overwrite newer evidence.
  const requests = new Map<string, symbol>();
  let disposed = false;
  onCleanup(() => {
    disposed = true;
    requests.clear();
  });

  const resetState = () => {
    requests.clear();
    setIncidentTimelines({});
    setIncidentLoading({});
    setIncidentErrors({});
    setExpandedIncidents(new Set<string>());
    setIncidentNoteDrafts({});
    setIncidentNoteSaving(new Set<string>());
    setEventFilters(createIncidentEventFilterSet());
  };

  const loadIncidentTimeline = async (key: string, alertIdentifier: string, startedAt?: string) => {
    if (disposed) return;
    const request = Symbol(key);
    requests.set(key, request);
    const ownsRequest = () => !disposed && requests.get(key) === request;
    setIncidentLoading((prev) => ({ ...prev, [key]: true }));
    try {
      const timeline = await AlertsAPI.getIncidentTimeline(alertIdentifier, startedAt);
      if (!ownsRequest()) return;
      setIncidentTimelines((prev) => ({ ...prev, [key]: timeline }));
      setIncidentErrors((prev) => ({ ...prev, [key]: false }));
    } catch (error) {
      if (!ownsRequest()) return;
      logger.error(getAlertResourceIncidentTimelineFailure(), error);
      // The panel announces the failure beside Retry. A separate toast
      // would survive a successful retry or follow the user to another row.
      setIncidentErrors((prev) => ({ ...prev, [key]: true }));
    } finally {
      if (ownsRequest()) {
        requests.delete(key);
        setIncidentLoading((prev) => ({ ...prev, [key]: false }));
      }
    }
  };

  const toggleIncidentTimeline = async (
    key: string,
    alertIdentifier: string,
    startedAt?: string,
  ) => {
    const next = new Set(expandedIncidents());
    if (next.has(key)) {
      next.delete(key);
      setExpandedIncidents(next);
      return;
    }

    next.add(key);
    setExpandedIncidents(next);

    if (!(key in incidentTimelines())) {
      await loadIncidentTimeline(key, alertIdentifier, startedAt);
    }
  };

  const setIncidentNoteDraft = (key: string, value: string) => {
    setIncidentNoteDrafts((prev) => ({ ...prev, [key]: value }));
  };

  const saveIncidentNote = async (key: string, alertIdentifier: string, startedAt?: string) => {
    const note = (incidentNoteDrafts()[key] || '').trim();
    if (!note || disposed || incidentNoteSaving().has(key)) {
      return;
    }

    setIncidentNoteSaving((prev) => {
      const next = new Set<string>(prev);
      next.add(key);
      return next;
    });

    try {
      const incidentId = incidentTimelines()[key]?.id;
      await AlertsAPI.addIncidentNote({ alertIdentifier, incidentId, note });
      if (disposed) return;
      // Text typed while the note was saving is a new draft; keep it.
      if ((incidentNoteDrafts()[key] || '').trim() === note) setIncidentNoteDraft(key, '');
      await loadIncidentTimeline(key, alertIdentifier, startedAt);
      if (disposed) return;
      notificationStore.success(getAlertResourceIncidentNoteSavedLabel());
    } catch (error) {
      if (disposed) return;
      logger.error(getAlertResourceIncidentNoteSaveFailure(), error);
      notificationStore.error(getAlertResourceIncidentNoteSaveFailure());
    } finally {
      if (!disposed) {
        setIncidentNoteSaving((prev) => {
          const next = new Set<string>(prev);
          next.delete(key);
          return next;
        });
      }
    }
  };

  return {
    incidentTimelines,
    incidentLoading,
    incidentErrors,
    expandedIncidents,
    incidentNoteDrafts,
    incidentNoteSaving,
    eventFilters,
    setEventFilters,
    resetState,
    loadIncidentTimeline,
    toggleIncidentTimeline,
    setIncidentNoteDraft,
    saveIncidentNote,
  };
}

export type AlertIncidentTimelineState = ReturnType<typeof useAlertIncidentTimelineState>;
