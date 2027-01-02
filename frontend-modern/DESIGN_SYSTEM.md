# Pulse Modern Design System 🎨

This document outlines the standard UI primitives, tokens, and components that conform to Pulse's single-source-of-truth semantic design spec.

**Goal:** All new pages, panels, toggles, buttons, and text should map exactly to these shared specifications instead of relying on manually typing raw Tailwind color configs (like `bg-gray-800` or `#1a1c23`).

## Core Principles
1. **Never hardcode hex values** or use static `gray` / `white` / `slate` labels for structural layout colors. 
2. Use the **Semantic Tokens**. They are declared as Tailwind CSS v4 `@theme inline` color tokens (`surface`, `surface-hover`, `surface-alt`, `border`, `border-subtle`, `base-content`, `muted`) plus the `@utility bg-page` backdrop utility in `index.css`, resolving through CSS variables to support light/dark transitions without DaisyUI or literal `dark:` prefixes on structural layout classes.

## Enforcement
- `npm run lint` is a hard gate for design-system, contrast, and UI-safety regressions across `src/components`, `src/pages`, `src/features`, and `src/utils`.
- `npm run lint:theme` is a hard gate for theme governance across the whole frontend (`src/**` + `index.html`).
- `npm run lint:headers` audits header composition and page-level header usage policy.
- Routed surfaces must use shared header primitives (`PageHeader`, `SectionHeader`, `SettingsPanel`, `OperationsPanel`) instead of raw `<h1>` markup.
- Visible form labels must either use `for` with a matching control ID or wrap a native labelable control; use a heading, paragraph, or span for non-control captions.
- Shared form controls must keep a stable accessible name as their value changes; a placeholder is input guidance, not a label.
- Compact pointer targets must remain at least 24 by 24 CSS pixels, including icon and copy actions, per [WCAG 2.2 Target Size (Minimum)](https://www.w3.org/TR/WCAG22/#target-size-minimum).
- Product motion must honor the operating-system `prefers-reduced-motion` setting. The global stylesheet completes animations and transitions immediately under that preference; do not override that safeguard or make motion the only indication of state.
- Keyboard focus must survive the action it starts. When a pressed control disappears or is disabled, return focus with `src/utils/focusIfLost.ts`, or `rescueFocus` in `src/utils/focusRescue.ts` for a region that live data changes.
- Dim stale or offline rows with `.last-known-reading`, never with opacity on text. Scripted scrolling uses `preferredScrollBehavior()` from `src/utils/scrollBehavior.ts`.
- Only explicit non-visual route wrappers are exempt from header primitive requirements.
- Theme ownership policy:
  - Only `src/utils/theme.ts` and `index.html` may read/write theme keys (`pulseThemePreference`, `darkMode`, `pulse_dark_mode`) or toggle the root `dark` class.
  - Full-screen shells (`min-h-screen`) must use semantic backgrounds (`bg-page`, `bg-surface`, `bg-surface-alt`) instead of hardcoded palettes or removed `bg-base`.
- CI must fail on:
  - orphaned utility prefixes (for example `dark:hover:` or `group-hover:` with no class after them)
  - `dark:bg-white` / `dark:hover:bg-white`
  - low-contrast class combinations like `bg-page` + `text-white`, removed `bg-base` usage, or undefined DaisyUI classes (Pulse does not install DaisyUI, so Tailwind v4 emits zero CSS for them)
  - theme owner violations or non-semantic full-screen backgrounds reported by `lint:theme`
- If a UI requires exceptional styling, prefer adding a semantic token or shared component rather than bypassing the rule.

---

## 🏗 Tokens

Use `bg-page` (declared via `@utility bg-page`) for the page backdrop, and standard Tailwind prefixes with these `@theme inline` keys:

| Token | Utility Example | Represents | When to Use |
|:---|:---|:---|:---|
| `bg-page` (`@utility`) | `bg-page` | Page backdrop (`--color-bg-base`) | Full-page backgrounds and recessed wells inside cards (code blocks, previews, segmented-control tracks). Do not use removed `bg-base`, which emits no CSS in Tailwind v4. |
| `surface` | `bg-surface` | Elevated structural elements | Cards, panels, dialog boxes, standard button backgrounds, table headers. |
| `surface-hover` | `hover:bg-surface-hover` | Interactive state | When a table row, button, or list item is hovered or active. |
| `surface-alt` | `bg-surface-alt` | Slightly elevated surface | Selected states, inline badges, secondary panels, form group backgrounds. |
| `border-subtle` | `border-border-subtle` | Faint divider | Very subtle dividers that don't need sharp contrast. |
| `border` | `border-border` | Standard structure borders | Outline for panels, buttons, dialog boxes, and inputs. |
| `base-content` | `text-base-content` | Primary readable text | The main text color instead of absolute black/white. |
| `muted` | `text-muted` | De-emphasized text | Secondary tags, descriptions, disabled labels, or table column headers. |

**Example of what NOT to do:**
```tsx
// ❌ BAD
<div class="bg-white dark:bg-[#1a1c23] border-gray-200 dark:border-gray-800 text-gray-900 border" />
```

**Example of the spec:**
```tsx
// ✅ GOOD
<div class="bg-surface border-border text-base-content border" />
```

---

## 🧩 CSS Component Classes

Reusable component classes defined in `index.css` inside `@layer utilities` (preserving Tailwind v3 cascade priority over generated utilities). Use these instead of repeating the same token combinations:

| Class | What it provides | Use for |
|:---|:---|:---|
| `.card` | `bg-surface border border-border shadow-xs rounded-md` | Content panels, dialog boxes |
| `.form-input` | Full input styling (border, bg, text, focus ring, disabled state) | Text inputs, textareas |
| `.form-select` | Same as `.form-input` plus `pr-8 appearance-none` (pair with `@utility form-select-arrow`, or use `FormSelect` / `formSelect` from `Form.ts`) | Select dropdowns |
| `.table-row` | `border-b border-border hover:bg-surface-hover` | Table body rows |

```tsx
// ❌ BAD: repeating tokens manually
<input class="w-full rounded-md border border-border bg-surface px-3 py-2 text-sm text-base-content focus:outline-hidden focus:border-blue-500 focus:ring-2 focus:ring-blue-500" />

// ✅ GOOD: use the component class
<input class="form-input" />
```

---

## 🧩 Standard Components
Before building a native toggle or stylized button from scratch, heavily favor the standardized layout elements contained in `/src/components/shared/`.

### 1. `Card` (`/src/components/shared/Card.tsx`)
The absolute core container for content across Pulse. Automatically maps to `bg-surface` and standard borders/shadows/padding.
```tsx
import { Card } from '@/components/shared/Card';

<Card hoverable border padding="md">
  Main metric panel content!
</Card>
```

### 2. `Button` (`/src/components/shared/Button.tsx`)
A unified standard button built on semantic tokens instead of inline styling.
**Variants (`buttonModel.ts`):** `primary` | `primaryFlat` | `secondary` (default) | `danger` | `dangerOutline` | `dangerGhost` | `warning` | `warningSolid` | `info` | `success` | `successOutline` | `successGhost` | `ghost` | `outline`
```tsx
import { Button } from '@/components/shared/Button';

<Button variant="primary" size="md"> Save Settings </Button>
<Button variant="secondary" isLoading> Saving... </Button>
```

### 3. `Toggle` (`/src/components/shared/Toggle.tsx`)
Dynamic switch with a `bg-border` unchecked track, `bg-blue-500` checked track, and a `bg-surface` knob with `border-border-subtle`. When off, the track and knob are outlined in `slate-500` (`slate-400` in dark mode) so the switch shows against a card. Disabled switches preserve their on/off track colour at `opacity-50` rather than using removed `bg-base`.
```tsx
import { Toggle } from '@/components/shared/Toggle';

<Toggle checked={true} label="Enable Discovery" description="Scans network elements"/>
```

### 4. `FilterButtonGroup` (`/src/components/shared/FilterButtonGroup.tsx`)
Segmented radio-style navigation controls. Uses `muted` for inactive buttons, and maps the active card to a highlighted `surface`.
```tsx
import { FilterButtonGroup } from '@/components/shared/FilterButtonGroup';

<FilterButtonGroup 
  value={currentView()} 
  onChange={setView} 
  options={[
    { value: 'pve', label: 'Virtual Environment' },
    { value: 'pbs', label: 'Backup Server' }
  ]} 
/>
```

### 5. `Table` primitives (`/src/components/shared/Table.tsx`)
Wraps the raw HTML table structure with strict structural tags dynamically handling their hover states, borders, font weights, and tracking properties.
```tsx
import { Table, TableHeader, TableBody, TableRow, TableHead, TableCell } from '@/components/shared/Table';

<Table>
  <TableHeader>
    <TableRow>
      <TableHead>Status</TableHead>
    </TableRow>
  </TableHeader>
  <TableBody>
    <TableRow>
      <TableCell>Online</TableCell>
    </TableRow>
  </TableBody>
</Table>
```

### 6. Form utilities (`/src/components/shared/Form.ts`)
Pre-composed class strings for form elements. Import individual exports instead of composing tokens manually.
```tsx
import { formControl, formSelect, formLabel, formField, formCheckbox } from '@/components/shared/Form';

<div class={formField}>
  <label class={formLabel}>API Key</label>
  <input class={formControl} type="text" />
</div>
```
