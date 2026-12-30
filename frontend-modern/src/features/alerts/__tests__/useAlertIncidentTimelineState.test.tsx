import { renderHook } from '@solidjs/testing-library';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertsAPI } from '@/api/alerts';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { setOrgID } from '@/utils/apiClient';

import { INCIDENT_EVENT_TYPES } from '../types';
import { useAlertIncidentTimelineState } from '../useAlertIncidentTimelineState';

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    addIncidentNote: vi.fn(),
    getIncidentTimeline: vi.fn(),
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    error: vi.fn(),
    success: vi.fn(),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: vi.fn(),
  },
}));

describe('useAlertIncidentTimelineState', () => {
  beforeEach(() => {
    setOrgID('default');
    vi.mocked(AlertsAPI.getIncidentTimeline).mockReset();
    vi.mocked(AlertsAPI.addIncidentNote).mockReset();
    vi.mocked(notificationStore.success).mockReset();
    vi.mocked(notificationStore.error).mockReset();
  });

  it('keeps a failed read on the affected row until retry without a second error notification', async () => {
    vi.mocked(AlertsAPI.getIncidentTimeline)
      .mockRejectedValueOnce(new Error('Timeline unavailable'))
      .mockResolvedValue(null);
    const { result } = renderHook(() => useAlertIncidentTimelineState());

    await result.toggleIncidentTimeline('first', 'alert-1');
    await result.toggleIncidentTimeline('second', 'alert-2');
    expect(result.incidentErrors()).toEqual({ first: true, second: false });
    expect(notificationStore.error).not.toHaveBeenCalled();

    await result.loadIncidentTimeline('first', 'alert-1');
    expect(result.incidentErrors().first).toBe(false);
    expect(result.incidentTimelines().first).toBeNull();
  });

  it('reports a rejected note once and keeps the draft', async () => {
    vi.mocked(AlertsAPI.addIncidentNote).mockRejectedValueOnce(new Error('Save failed'));
    const { result } = renderHook(() => useAlertIncidentTimelineState());

    result.setIncidentNoteDraft('row', 'check again');
    await result.saveIncidentNote('row', 'alert-1');
    expect(result.incidentNoteDrafts().row).toBe('check again');
    expect(notificationStore.error).toHaveBeenCalledExactlyOnceWith('Failed to save incident note');
    expect(notificationStore.success).not.toHaveBeenCalled();
  });

  it('keeps recurring alert timelines and note targets isolated when loads finish out of order', async () => {
    const oldStart = '2026-03-01T00:00:00Z';
    const newStart = '2026-03-02T00:00:00Z';
    type Timeline = Awaited<ReturnType<typeof AlertsAPI.getIncidentTimeline>>;
    const oldIncident = { id: 'incident-old', events: [] } as unknown as Timeline;
    const newIncident = { id: 'incident-new', events: [] } as unknown as Timeline;
    let finishOld!: (timeline: Timeline) => void;
    vi.mocked(AlertsAPI.getIncidentTimeline)
      .mockImplementationOnce(
        () =>
          new Promise<Timeline>((resolve) => {
            finishOld = resolve;
          }),
      )
      .mockResolvedValueOnce(newIncident)
      .mockResolvedValueOnce(oldIncident);
    vi.mocked(AlertsAPI.addIncidentNote).mockResolvedValue(undefined as any);

    const { result } = renderHook(() => useAlertIncidentTimelineState());
    const oldLoad = result.toggleIncidentTimeline('old-row', 'alert-1', oldStart);
    await result.toggleIncidentTimeline('new-row', 'alert-1', newStart);
    expect(result.incidentLoading()['old-row']).toBe(true);
    expect(result.incidentLoading()['new-row']).toBe(false);
    finishOld(oldIncident);
    await oldLoad;

    expect(AlertsAPI.getIncidentTimeline).toHaveBeenNthCalledWith(1, 'alert-1', oldStart, {
      expectedOrgID: 'default',
    });
    expect(AlertsAPI.getIncidentTimeline).toHaveBeenNthCalledWith(2, 'alert-1', newStart, {
      expectedOrgID: 'default',
    });
    expect(result.incidentTimelines()['old-row']).toEqual(oldIncident);
    expect(result.incidentTimelines()['new-row']).toEqual(newIncident);
    result.setIncidentNoteDraft('old-row', '  historical note  ');
    result.setIncidentNoteDraft('new-row', 'current draft');
    await result.saveIncidentNote('old-row', 'alert-1', oldStart);

    expect(AlertsAPI.addIncidentNote).toHaveBeenCalledExactlyOnceWith(
      {
        alertIdentifier: 'alert-1',
        incidentId: 'incident-old',
        note: 'historical note',
      },
      { expectedOrgID: 'default' },
    );
    expect(AlertsAPI.getIncidentTimeline).toHaveBeenNthCalledWith(3, 'alert-1', oldStart, {
      expectedOrgID: 'default',
    });
    expect(result.incidentNoteDrafts()['old-row']).toBe('');
    expect(result.incidentNoteDrafts()['new-row']).toBe('current draft');
    expect(result.incidentTimelines()['new-row']).toEqual(newIncident);
    expect(result.incidentNoteSaving().size).toBe(0);

    await result.toggleIncidentTimeline('old-row', 'alert-1', oldStart);
    expect(result.expandedIncidents().has('new-row')).toBe(true);
    await result.toggleIncidentTimeline('old-row', 'alert-1', oldStart);
    expect(AlertsAPI.getIncidentTimeline).toHaveBeenCalledTimes(3);
  });

  it('owns shared incident timeline load, note-save, and reset behavior for alert surfaces', async () => {
    vi.mocked(AlertsAPI.getIncidentTimeline).mockResolvedValue({
      id: 'incident-1',
      events: [],
    } as any);
    vi.mocked(AlertsAPI.addIncidentNote).mockResolvedValue(undefined as any);

    const { result } = renderHook(() => useAlertIncidentTimelineState());

    expect(Array.from(result.eventFilters())).toEqual(INCIDENT_EVENT_TYPES);

    await result.toggleIncidentTimeline('row-1', 'alert-1', '2026-03-01T00:00:00Z');

    expect(result.expandedIncidents().has('row-1')).toBe(true);
    expect(AlertsAPI.getIncidentTimeline).toHaveBeenCalledWith('alert-1', '2026-03-01T00:00:00Z', {
      expectedOrgID: 'default',
    });
    expect(result.incidentTimelines()['row-1']).toMatchObject({ id: 'incident-1' });

    result.setIncidentNoteDraft('row-1', 'operator note');
    await result.saveIncidentNote('row-1', 'alert-1', '2026-03-01T00:00:00Z');

    expect(AlertsAPI.addIncidentNote).toHaveBeenCalledWith(
      {
        alertIdentifier: 'alert-1',
        incidentId: 'incident-1',
        note: 'operator note',
      },
      { expectedOrgID: 'default' },
    );
    expect(notificationStore.success).toHaveBeenCalledWith('Incident note saved');
    expect(result.incidentNoteDrafts()['row-1']).toBe('');

    result.setEventFilters(new Set(['note']));
    result.resetState();

    expect(result.incidentTimelines()).toEqual({});
    expect(result.expandedIncidents().size).toBe(0);
    expect(Array.from(result.eventFilters())).toEqual(INCIDENT_EVENT_TYPES);
  });

  it('ignores stale overlapping refreshes for the same row and deduplicates concurrent note saves', async () => {
    type Timeline = Awaited<ReturnType<typeof AlertsAPI.getIncidentTimeline>>;
    let finishFirst!: (timeline: Timeline) => void;
    let finishSecond!: (timeline: Timeline) => void;
    vi.mocked(AlertsAPI.getIncidentTimeline)
      .mockImplementationOnce(
        () =>
          new Promise<Timeline>((resolve) => {
            finishFirst = resolve;
          }),
      )
      .mockImplementationOnce(
        () =>
          new Promise<Timeline>((resolve) => {
            finishSecond = resolve;
          }),
      )
      .mockResolvedValueOnce({ id: 'after-note', events: [] } as unknown as Timeline);

    let finishNote!: () => void;
    vi.mocked(AlertsAPI.addIncidentNote).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishNote = () => resolve({ success: true });
        }),
    );

    const { result } = renderHook(() => useAlertIncidentTimelineState());
    const firstLoad = result.loadIncidentTimeline('row-1', 'alert-1', '2026-03-01T00:00:00Z');
    const secondLoad = result.loadIncidentTimeline('row-1', 'alert-1', '2026-03-01T00:00:00Z');

    finishSecond({ id: 'newer', events: [] } as unknown as Timeline);
    await secondLoad;
    finishFirst({ id: 'stale', events: [] } as unknown as Timeline);
    await firstLoad;

    expect(result.incidentTimelines()['row-1']).toMatchObject({ id: 'newer' });
    expect(result.incidentLoading()['row-1']).toBe(false);

    result.setIncidentNoteDraft('row-1', 'once only');
    const firstSave = result.saveIncidentNote('row-1', 'alert-1', '2026-03-01T00:00:00Z');
    const secondSave = result.saveIncidentNote('row-1', 'alert-1', '2026-03-01T00:00:00Z');
    expect(AlertsAPI.addIncidentNote).toHaveBeenCalledTimes(1);
    finishNote();
    await Promise.all([firstSave, secondSave]);
    expect(result.incidentNoteSaving().size).toBe(0);
  });

  it('keeps text typed while a note is saving', async () => {
    let finishSave!: () => void;
    vi.mocked(AlertsAPI.addIncidentNote).mockImplementation(
      () =>
        new Promise((resolve) => {
          finishSave = () => resolve(undefined as any);
        }),
    );
    vi.mocked(AlertsAPI.getIncidentTimeline).mockResolvedValue(null as any);
    const { result } = renderHook(() => useAlertIncidentTimelineState());
    result.setIncidentNoteDraft('row', 'first note');
    const saving = result.saveIncidentNote('row', 'alert-1');
    result.setIncidentNoteDraft('row', 'first note, and a second');
    finishSave();
    await saving;

    expect(result.incidentNoteDrafts()['row']).toBe('first note, and a second');
  });

  it('resets cached timelines, drafts, and in-flight loads when the organization changes', async () => {
    type Timeline = Awaited<ReturnType<typeof AlertsAPI.getIncidentTimeline>>;
    let finishPending!: (timeline: Timeline) => void;
    vi.mocked(AlertsAPI.getIncidentTimeline)
      .mockResolvedValueOnce({ id: 'inc-org-a', events: [] } as unknown as Timeline)
      .mockImplementationOnce(
        () =>
          new Promise<Timeline>((resolve) => {
            finishPending = resolve;
          }),
      );

    const { result, cleanup } = renderHook(() => useAlertIncidentTimelineState());
    await result.toggleIncidentTimeline('row-a', 'node-pve1-cpu');
    result.setIncidentNoteDraft('row-a', 'org-a private draft');
    const pending = result.loadIncidentTimeline('row-b', 'node-pve2-cpu');

    expect(result.incidentTimelines()['row-a']).toMatchObject({ id: 'inc-org-a' });
    expect(result.expandedIncidents().has('row-a')).toBe(true);

    eventBus.emit('org_switched', 'org-b');

    expect(result.incidentTimelines()).toEqual({});
    expect(result.expandedIncidents().size).toBe(0);
    expect(result.incidentNoteDrafts()).toEqual({});
    expect(result.incidentLoading()).toEqual({});

    finishPending({ id: 'stale-org-a', events: [] } as unknown as Timeline);
    await pending;
    expect(result.incidentTimelines()).toEqual({});
    cleanup();
  });

  it.each([true, false])(
    'ignores an in-flight note save settling (success=%s) after resetState or org switch',
    async (succeeds) => {
      let resolveSave!: () => void;
      let rejectSave!: (error: Error) => void;
      vi.mocked(AlertsAPI.addIncidentNote).mockImplementationOnce(
        () =>
          new Promise((resolve, reject) => {
            resolveSave = () => resolve({ success: true });
            rejectSave = reject;
          }),
      );

      const { result, cleanup } = renderHook(() => useAlertIncidentTimelineState());
      result.setIncidentNoteDraft('row-1', 'org-a note');
      const pendingSave = result.saveIncidentNote('row-1', 'node-pve1-cpu');
      expect(result.incidentNoteSaving().has('row-1')).toBe(true);

      eventBus.emit('org_switched', 'org-b');
      expect(result.incidentNoteSaving().size).toBe(0);
      result.setIncidentNoteDraft('row-1', 'org-b draft');

      if (succeeds) resolveSave();
      else rejectSave(new Error('old org failed'));
      await pendingSave;

      expect(AlertsAPI.getIncidentTimeline).not.toHaveBeenCalled();
      expect(notificationStore.success).not.toHaveBeenCalled();
      expect(notificationStore.error).not.toHaveBeenCalled();
      expect(result.incidentNoteDrafts()['row-1']).toBe('org-b draft');
      expect(result.incidentNoteSaving().size).toBe(0);
      cleanup();
    },
  );

  it('re-checks the server on reopen when an earlier load returned no incident', async () => {
    type Timeline = Awaited<ReturnType<typeof AlertsAPI.getIncidentTimeline>>;
    const recorded = { id: 'inc-recorded-later', events: [] } as unknown as Timeline;
    vi.mocked(AlertsAPI.getIncidentTimeline)
      .mockResolvedValueOnce(null)
      .mockResolvedValueOnce(recorded);

    const { result, cleanup } = renderHook(() => useAlertIncidentTimelineState());
    await result.toggleIncidentTimeline('row-1', 'alert-1');
    expect(result.incidentTimelines()['row-1']).toBeNull();

    // Close and reopen: a cached null must re-query so newly written incidents appear.
    await result.toggleIncidentTimeline('row-1', 'alert-1');
    await result.toggleIncidentTimeline('row-1', 'alert-1');
    expect(AlertsAPI.getIncidentTimeline).toHaveBeenCalledTimes(2);
    expect(result.incidentTimelines()['row-1']).toEqual(recorded);
    cleanup();
  });

  it('binds requests to the originating org and drops stale completions even without resetOnOrgSwitch', async () => {
    type Timeline = Awaited<ReturnType<typeof AlertsAPI.getIncidentTimeline>>;
    let resolveLoad!: (timeline: Timeline) => void;
    vi.mocked(AlertsAPI.getIncidentTimeline).mockImplementationOnce(
      () =>
        new Promise<Timeline>((resolve) => {
          resolveLoad = resolve;
        }),
    );

    setOrgID('org-a');
    const { result, cleanup } = renderHook(() =>
      useAlertIncidentTimelineState({ resetOnOrgSwitch: false }),
    );
    const pending = result.loadIncidentTimeline('row-1', 'alert-1');
    expect(AlertsAPI.getIncidentTimeline).toHaveBeenCalledWith('alert-1', undefined, {
      expectedOrgID: 'org-a',
    });

    setOrgID('org-b');
    resolveLoad({ id: 'org-a-incident', events: [] } as unknown as Timeline);
    await pending;

    expect(result.incidentTimelines()['row-1']).toBeUndefined();
    setOrgID('default');
    cleanup();
  });
});
