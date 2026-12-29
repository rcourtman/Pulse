import { createSignal, onCleanup } from 'solid-js';

import { AlertsAPI } from '@/api/alerts';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import type { Incident } from '@/types/api';
import {
  ALERT_RESOURCE_INCIDENT_NOTE_SAVED,
  ALERT_RESOURCE_INCIDENT_NOTE_SAVE_FAILURE,
  ALERT_RESOURCE_INCIDENT_TIMELINE_FAILURE,
} from '@/utils/alertIncidentPresentation';
import { getOrgID } from '@/utils/apiClient';
import { logger } from '@/utils/logger';

import { INCIDENT_EVENT_TYPES } from './types';

const createIncidentEventFilterSet = () => new Set<string>(INCIDENT_EVENT_TYPES);

export function useAlertIncidentTimelineState(options?: { resetOnOrgSwitch?: boolean }) {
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
  // overlapping refreshes, org switches, or a disposed view cannot overwrite newer evidence.
  const requests = new Map<string, symbol>();
  let contextVersion = 0;
  let disposed = false;

  const updateNoteSaving = (key: string, saving: boolean) => {
    setIncidentNoteSaving((prev) => {
      const next = new Set<string>(prev);
      if (saving) next.add(key);
      else next.delete(key);
      return next;
    });
  };

  const resetState = () => {
    contextVersion++;
    requests.clear();
    setIncidentTimelines({});
    setIncidentLoading({});
    setIncidentErrors({});
    setExpandedIncidents(new Set<string>());
    setIncidentNoteDrafts({});
    setIncidentNoteSaving(new Set<string>());
    setEventFilters(createIncidentEventFilterSet());
  };

  const unsubscribeOrgSwitched =
    options?.resetOnOrgSwitch === false ? undefined : eventBus.on('org_switched', resetState);
  onCleanup(() => {
    disposed = true;
    contextVersion++;
    unsubscribeOrgSwitched?.();
    requests.clear();
  });

  const loadIncidentTimeline = async (key: string, alertIdentifier: string, startedAt?: string) => {
    if (disposed) return;
    const request = Symbol(key);
    const org = getOrgID() || 'default';
    requests.set(key, request);
    const ownsRequest = () =>
      !disposed && requests.get(key) === request && (getOrgID() || 'default') === org;
    setIncidentLoading((prev) => ({ ...prev, [key]: true }));
    try {
      const timeline = await AlertsAPI.getIncidentTimeline(alertIdentifier, startedAt, {
        expectedOrgID: org,
      });
      if (!ownsRequest()) return;
      setIncidentTimelines((prev) => ({ ...prev, [key]: timeline }));
      setIncidentErrors((prev) => ({ ...prev, [key]: false }));
    } catch (error) {
      if (!ownsRequest()) return;
      logger.error(ALERT_RESOURCE_INCIDENT_TIMELINE_FAILURE, error);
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

    // Re-check when no incident has been cached yet (including a previous null
    // response before an incident record was written).
    if (!incidentTimelines()[key]) {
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

    const version = contextVersion;
    const org = getOrgID() || 'default';
    const ownsSave = () =>
      !disposed && contextVersion === version && (getOrgID() || 'default') === org;
    updateNoteSaving(key, true);

    try {
      const incidentId = incidentTimelines()[key]?.id;
      await AlertsAPI.addIncidentNote(
        { alertIdentifier, incidentId, note },
        { expectedOrgID: org },
      );
      if (!ownsSave()) return;
      // Text typed while the note was saving is a new draft; keep it.
      if ((incidentNoteDrafts()[key] || '').trim() === note) setIncidentNoteDraft(key, '');
      await loadIncidentTimeline(key, alertIdentifier, startedAt);
      if (!ownsSave()) return;
      notificationStore.success(ALERT_RESOURCE_INCIDENT_NOTE_SAVED);
    } catch (error) {
      if (!ownsSave()) return;
      logger.error(ALERT_RESOURCE_INCIDENT_NOTE_SAVE_FAILURE, error);
      notificationStore.error(ALERT_RESOURCE_INCIDENT_NOTE_SAVE_FAILURE);
    } finally {
      if (ownsSave()) updateNoteSaving(key, false);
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
