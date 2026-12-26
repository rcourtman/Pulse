import { cleanup, renderHook, waitFor } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { apiFetchJSON } from '@/utils/apiClient';
import { useHistoryChartState } from '../useHistoryChartState';

// Keep ChartsAPI's numeric history parser in the path.
vi.mock('@/utils/apiClient', () => ({ apiFetchJSON: vi.fn(), getOrgID: () => null }));

const start = Date.UTC(2025, 0, 1);
const minute = 60_000;
const selection = { resourceType: 'agent', resourceId: 'a', metric: 'cpu', range: '1h' } as const;
const left = { timestamp: start + minute, value: 25, min: 15, max: 35 };
const right = { timestamp: start + 30 * minute, value: 75, min: 65, max: 85 };
const first = { timestamp: start, value: 20, min: 20, max: 20 };
const last = { timestamp: start + 31 * minute, value: 80, min: 80, max: 80 };
const middle = (left.timestamp + right.timestamp) / 2;

async function mount(points: unknown[]) {
  vi.mocked(apiFetchJSON).mockResolvedValueOnce({
    ...selection,
    start,
    end: start + 60 * minute,
    source: 'store',
    points,
  });
  const canvas = document.createElement('canvas');
  vi.spyOn(canvas, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 300, 200));
  type Path = [string, number, number][];
  let path: Path = [];
  let line: Path = [];
  let band: Path = [];
  const ctx = {
    setTransform: vi.fn(),
    clearRect() {
      line = [];
      band = [];
    },
    beginPath() {
      path = [];
    },
    moveTo: (x: number, y: number) => path.push(['M', x, y]),
    lineTo: (x: number, y: number) => path.push(['L', x, y]),
    closePath: vi.fn(),
    stroke() {
      line = path;
    },
    fill() {
      band = path;
    },
    arc: vi.fn(),
    save: vi.fn(),
    restore: vi.fn(),
    setLineDash: vi.fn(),
    fillText: vi.fn(),
    measureText: () => ({ width: 20 }),
  };
  vi.spyOn(canvas, 'getContext').mockReturnValue(ctx as unknown as CanvasRenderingContext2D);
  const { result } = renderHook(() =>
    useHistoryChartState(
      { ...selection, unit: '%' },
      { getCanvas: () => canvas, getContainer: () => undefined },
    ),
  );
  await waitFor(() => expect(result.loading()).toBe(false));
  const hover = (clientX: number) => {
    result.handleMouseMove(new MouseEvent('mousemove', { clientX }));
    return result.hoveredPoint();
  };
  return { result, hover, line, band };
}

describe('Numeric history with irregular timestamps', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it('uses elapsed time for the line and both extrema and inspects only returned readings', async () => {
    // No cadence or coverage is declared. Unequal spacing alone cannot identify an outage.
    const points = [first, left, right, last];
    const { result, line, band, hover } = await mount(points);
    expect(result.data()).toEqual(points);
    // The 300px canvas with 20px labels leaves x=40..288, or 8px per minute.
    // The 0..100% plot runs from y=180 to y=20.
    expect(line).toEqual([
      ['M', 40, 148],
      ['L', 48, 140],
      ['L', 280, 60],
      ['L', 288, 52],
    ]);
    expect(band).toEqual([
      ['M', 40, 148],
      ['L', 48, 124],
      ['L', 280, 44],
      ['L', 288, 52],
      ['L', 288, 52],
      ['L', 280, 76],
      ['L', 48, 156],
      ['L', 40, 148],
    ]);
    expect(hover(164)).toMatchObject({ timestamp: left.timestamp, value: left.value, x: 48 });
    expect(hover(165)).toMatchObject({ timestamp: right.timestamp, value: right.value, x: 280 });
    expect(hover(289)).toBeNull();
  });

  it('plots and inspects an explicit zero at the same midpoint', async () => {
    const zero = { timestamp: middle, value: 0, min: 0, max: 0 };
    const { line, band, hover } = await mount([first, left, zero, right, last]);
    expect(line[2]).toEqual(['L', 164, 180]);
    expect(band[2]).toEqual(['L', 164, 180]);
    expect(band[7]).toEqual(['L', 164, 180]);
    expect(hover(164)).toMatchObject({ timestamp: middle, value: 0, x: 164 });
  });

  it('accepts an empty series without a band or inspectable reading', async () => {
    const { result, band, hover } = await mount([]);
    expect(result.error()).toBeNull();
    expect(result.source()).toBe('store');
    expect(result.data()).toEqual([]);
    expect(band).toEqual([]);
    expect(hover(164)).toBeNull();
  });

  it('rejects a null value instead of treating it as zero or a gap marker', async () => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => {});
    const { result, hover } = await mount([
      left,
      { timestamp: middle, value: null, min: 0, max: 0 },
      right,
    ]);
    expect(log).toHaveBeenCalledWith(
      expect.any(String),
      new Error('Invalid metrics history response.'),
    );
    expect(result.error()).toBe('Failed to load history data');
    expect(result.data()).toEqual([]);
    expect(hover(164)).toBeNull();
  });
});
