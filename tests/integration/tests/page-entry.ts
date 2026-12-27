import { type Locator, type Page, expect } from "@playwright/test";

const DESKTOP_NAV_BREAKPOINT = 1024;

/**
 * The way into Summary, or the map in a build without it: a tab on desktop, and
 * the first entry of the page switcher on a phone, which this opens.
 */
export async function pageEntry(
  page: Page,
  id: "summary" | "infrastructure-map",
): Promise<Locator> {
  if ((page.viewportSize()?.width ?? Infinity) >= DESKTOP_NAV_BREAKPOINT)
    return page.getByTestId(`${id}-nav-tab`);
  const nav = page.getByRole("navigation", { name: "Mobile navigation" });
  const switcher = nav.locator('[data-tab-id="platform-switcher"]');
  await expect(switcher).toBeVisible({ timeout: 60_000 });
  // With no other page to switch to, it is a plain link to this one.
  if ((await switcher.getAttribute("aria-haspopup")) !== "menu")
    return switcher;
  if ((await switcher.getAttribute("aria-expanded")) !== "true")
    await switcher.click();
  return nav.getByRole("menuitem").and(nav.locator(`[data-tab-id="${id}"]`));
}
