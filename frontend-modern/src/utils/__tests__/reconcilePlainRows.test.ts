import { createEffect, createRoot } from 'solid-js';
import { createStore, reconcile, unwrap } from 'solid-js/store';
import { describe, expect, it } from 'vitest';
import { reconcilePlain, reconcilePlainRows } from '@/utils/reconcilePlainRows';

type Row = { id: string; status: string; tags?: string[]; metrics?: { cpu: { used: number } } };

const row = (id: string, status = 'online', used = 1): Row => ({
  id,
  status,
  tags: ['a', 'b'],
  metrics: { cpu: { used } },
});

describe('reconcilePlainRows', () => {
  const load = (initial: Row[]) => {
    const [rows, setRows] = createStore<Row[]>(initial);
    return { rows, apply: (next: Row[]) => setRows(reconcilePlainRows(rows, next)) };
  };

  it('fills an empty store', () => {
    const { rows, apply } = load([]);
    apply([row('a'), row('b')]);
    expect(unwrap(rows)).toEqual([row('a'), row('b')]);
  });

  it('adds, removes and reorders rows and keeps each row that stays', () => {
    const { rows, apply } = load([row('a'), row('b'), row('c')]);
    const [a, , c] = rows;
    apply([row('c'), row('d'), row('a', 'offline')]);
    expect(unwrap(rows)).toEqual([row('c'), row('d'), row('a', 'offline')]);
    expect(rows[0]).toBe(c);
    expect(rows[2]).toBe(a);
    apply([]);
    expect(rows).toHaveLength(0);
  });

  it('drops a field the new row no longer has', () => {
    const { rows, apply } = load([row('a')]);
    apply([{ id: 'a', status: 'online' }]);
    expect(rows[0].tags).toBeUndefined();
    expect(rows[0].metrics).toBeUndefined();
  });

  it('notifies only the readers of a changed value', async () => {
    const { rows, apply } = load([row('a'), row('b')]);
    let cpu = 0;
    let status = 0;
    const dispose = createRoot((stop) => {
      createEffect(() => {
        void rows[0].metrics?.cpu.used;
        cpu += 1;
      });
      createEffect(() => {
        void rows[0].status;
        status += 1;
      });
      return stop;
    });
    await Promise.resolve();
    expect([cpu, status]).toEqual([1, 1]);
    apply([row('a', 'online', 2), row('b')]);
    expect([cpu, status]).toEqual([2, 1]);
    dispose();
  });

  it('does not walk the fields of rows it already holds', () => {
    let walks = 0;
    const counted = <T extends object>(value: T): T =>
      new Proxy(value, {
        ownKeys: (target) => {
          walks += 1;
          return Reflect.ownKeys(target);
        },
      });
    const held = { ...row('a'), metrics: counted({ cpu: { used: 1 } }) };
    const [rows, setRows] = createStore<Row[]>([held]);

    walks = 0;
    setRows(reconcile([held], { key: 'id' }));
    expect(walks).toBeGreaterThan(0);

    walks = 0;
    setRows(reconcilePlainRows(rows, [held]));
    expect(walks).toBe(0);
  });
});

describe('reconcilePlain', () => {
  it('leaves a row as reconcile does, without walking what the row still holds', () => {
    let walks = 0;
    const kept = new Proxy(
      { cpu: { used: 1 } },
      {
        ownKeys: (target) => {
          walks += 1;
          return Reflect.ownKeys(target);
        },
      },
    );
    const start = (): Row[] => [{ ...row('a'), metrics: kept }, row('b')];
    const [plain, setPlain] = createStore<Row[]>(start());
    const [solid, setSolid] = createStore<Row[]>(start());
    const next: Row = { id: 'a', status: 'offline', metrics: kept };

    setSolid(0, reconcile({ ...next }, { key: 'id' }));
    const [first] = plain;
    walks = 0;
    setPlain(0, reconcilePlain({ ...next }));
    expect(walks).toBe(0);
    expect(plain[0]).toBe(first);
    expect(unwrap(plain)).toEqual(unwrap(solid));
    expect(plain[0].tags).toBeUndefined();
  });

  it('writes one field, and one the row did not have yet', () => {
    const [rows, setRows] = createStore<Row[]>([{ id: 'a', status: 'online' }]);
    setRows(0, 'metrics', reconcilePlain<Row['metrics']>({ cpu: { used: 3 } }));
    expect(rows[0].metrics?.cpu.used).toBe(3);
    const { metrics } = rows[0];
    setRows(0, 'metrics', reconcilePlain<Row['metrics']>({ cpu: { used: 4 } }));
    expect(rows[0].metrics).toBe(metrics);
    expect(rows[0].metrics?.cpu.used).toBe(4);
  });
});
