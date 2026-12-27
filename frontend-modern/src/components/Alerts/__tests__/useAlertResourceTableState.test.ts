import { createRoot, createSignal } from 'solid-js';
import { describe, expect, it } from 'vitest';

import { useAlertResourceTableState } from '../useAlertResourceTableState';

describe('useAlertResourceTableState', () => {
  it('counts only the rows in the list as selected while a search hides others', () => {
    createRoot((dispose) => {
      const rows = ['a', 'b', 'c'].map((id) => ({ id, name: id }));
      const [resources, setResources] = createSignal(rows);
      const state = useAlertResourceTableState({
        get resources() {
          return resources();
        },
      });
      ['a', 'b'].forEach((id) => state.toggleSelection(id, true));

      setResources([rows[1]]);
      expect([...state.selectedIds()]).toEqual(['b']);
      expect(state.allSelected()).toBe(true);

      setResources(rows);
      expect([...state.selectedIds()]).toEqual(['a', 'b']);
      expect(state.someSelected()).toBe(true);
      dispose();
    });
  });
});
