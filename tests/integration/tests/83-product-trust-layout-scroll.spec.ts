import { expect, type Page } from "@playwright/test";
import {
  createAuthenticatedTrustTest,
  scanForWcagViolations,
} from "./product-trust-a11y";

const test = createAuthenticatedTrustTest("product-trust-layout");

// The banner for a new version is the commonest thing above the content
// area, and it arrives when the update check answers, after the shell. A
// test of how the app fits the window has to see the page with it showing.
// Where the build under test offers no update there is no banner to wait for.
const waitForBannerIfAny = async (page: Page): Promise<void> => {
  // The app's own question, asked again: the answer may already be in.
  const offered = await page.request
    .get("/api/updates/check")
    .then(async (response) => {
      if (!response.ok()) return false;
      const body = (await response.json().catch(() => null)) as {
        available?: boolean;
      } | null;
      return body?.available === true;
    })
    .catch(() => false);
  if (!offered) return;
  await expect(page.locator(".update-banner").first()).toBeVisible({
    timeout: 20_000,
  });
};

test("Actions remains named, directly reachable, keyboard accessible, and free of horizontal overflow at phone width", async ({
  page,
}, testInfo) => {
  test.skip(
    !testInfo.project.name.startsWith("mobile-"),
    "Phone-width coverage runs on mobile-chrome (Chromium) and mobile-safari (WebKit)",
  );
  await page.setViewportSize({ width: 390, height: 844 });
  // Scan the settled surface: the update banner slides in over 300ms and
  // axe would otherwise sample its controls mid-fade and report blended
  // colours as contrast failures.
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.route("**/api/actions?*", (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ view: "pending", actions: [], count: 0 }),
    }),
  );
  await page.goto("/actions", { waitUntil: "domcontentloaded" });
  await expect(
    page.getByRole("heading", { name: "Actions", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("tablist", { name: "Action views" }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Refresh actions" }),
  ).toBeVisible();
  // Actions is a section of Alerts, so Alerts is the selected destination.
  await expect(page.locator('[data-tab-id="alerts"]')).toHaveAttribute(
    "aria-current",
    "page",
  );
  await expect(
    page
      .getByRole("navigation", { name: "Alerts navigation" })
      .getByRole("button", { name: /^Actions/ }),
  ).toHaveAttribute("aria-current", "page");
  await expect(page.locator('[data-tab-id="ai"]')).not.toHaveAttribute(
    "aria-current",
    "page",
  );
  expect(await scanForWcagViolations(page)).toEqual([]);
  const overflow = await page.evaluate(
    () =>
      document.documentElement.scrollWidth >
      document.documentElement.clientWidth,
  );
  expect(overflow).toBeFalsy();

  const skipLink = page.getByRole("link", { name: "Skip to main content" });
  await page.evaluate(() => {
    document.body.tabIndex = -1;
    document.body.focus();
    document.body.removeAttribute("tabindex");
  });
  await page.keyboard.press("Tab");
  await expect(skipLink).toBeFocused();
  await expect(skipLink).toBeVisible();
  await page.keyboard.press("Enter");
  await expect(page.locator("#main")).toBeFocused();

  await testInfo.attach("actions-phone-width", {
    body: await page.screenshot(),
    contentType: "image/png",
  });
});

test("populated platform tables expose one named disclosure control per resource", async ({
  page,
}, testInfo) => {
  await page.emulateMedia({ reducedMotion: "reduce" });

  // mobile-safari is the only WebKit project in playwright.config.ts, so keep
  // both desktop (1280x800) and phone (390x844) widths on WebKit. On Chromium,
  // run desktop width on chromium and phone width on mobile-chrome instead of
  // repeating both widths across both Chromium projects.
  const viewports =
    testInfo.project.name === "mobile-safari"
      ? [
          { width: 1280, height: 800 },
          { width: 390, height: 844 },
        ]
      : testInfo.project.name === "mobile-chrome"
        ? [{ width: 390, height: 844 }]
        : [{ width: 1280, height: 800 }];

  for (const viewport of viewports) {
    await page.setViewportSize(viewport);
    await page.goto("/truenas/overview", { waitUntil: "domcontentloaded" });

    const row = page.locator("[data-truenas-system-row]").first();
    await expect(row).toBeVisible({ timeout: 30_000 });
    await expect(row).not.toHaveAttribute("tabindex");
    await expect(row).not.toHaveAttribute("aria-expanded");
    await expect(row).not.toHaveAttribute("aria-controls");

    await expect(
      row.getByRole("button", { name: /Expand details for/ }),
    ).toBeAttached();
    const disclosure = row.locator('button[data-row-action="true"]').first();
    const detailRowId = await disclosure.getAttribute("aria-controls");
    expect(detailRowId).toBeTruthy();

    await disclosure.focus();
    await page.keyboard.press("Enter");
    await expect(disclosure).toHaveAttribute("aria-expanded", "true");
    await expect(page.locator(`#${detailRowId}`)).toBeVisible();

    await page.keyboard.press("Space");
    await expect(disclosure).toHaveAttribute("aria-expanded", "false");

    const rowBox = await row.boundingBox();
    expect(rowBox).not.toBeNull();
    await row.click({
      position: {
        x: Math.min(30, rowBox!.width / 2),
        y: rowBox!.height / 2,
      },
    });
    await expect(disclosure).toHaveAttribute("aria-expanded", "true");
    expect(await scanForWcagViolations(page)).toEqual([]);
  }
});

test("a control that takes focus comes to rest above the bottom navigation bar", async ({
  page,
}, testInfo) => {
  test.skip(
    !testInfo.project.name.startsWith("mobile-"),
    "Phone-width focus-obscured coverage runs on mobile-chrome (Chromium) and mobile-safari (WebKit)",
  );
  // WCAG 2.2, 2.4.11 Focus Not Obscured: what has the focus is not hidden by
  // something the page itself put on top of it.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/proxmox/overview", { waitUntil: "domcontentloaded" });
  await expect(page.locator("#root")).toBeVisible();
  await expect(
    page.getByRole("navigation", { name: "Mobile navigation" }),
  ).toBeVisible();
  // A banner above the content, such as the one for a new version, is part
  // of the app's one window of height. It used to push the app past the
  // foot of the window, and the window then scrolled as well as the page.
  // Give it time to arrive, so that this reads the page with it showing
  // where the build under test has one.
  await waitForBannerIfAny(page);
  const fit = await page.evaluate(() => ({
    windowScroll:
      document.documentElement.scrollHeight -
      document.documentElement.clientHeight,
    shellBelowWindow:
      document.querySelector(".app-scroll-shell")!.getBoundingClientRect()
        .bottom - window.innerHeight,
  }));
  expect(
    fit.windowScroll,
    "The app should be exactly a window tall, banners included",
  ).toBeLessThanOrEqual(1);
  expect(fit.shellBelowWindow).toBeLessThanOrEqual(1);
  // The page has to be long enough to scroll before this means anything.
  await expect
    .poll(
      () =>
        page.evaluate(() => {
          const shell = document.querySelector(".app-scroll-shell");
          return shell ? shell.scrollHeight - shell.clientHeight : 0;
        }),
      { timeout: 30_000 },
    )
    .toBeGreaterThan(200);

  // With reduced motion a size change must count at once. As a transition,
  // however short, it waits for the next frame, and the space above a long
  // list then arrives after the rows it makes room for and moves them.
  const spacerHeights = await page.evaluate(() => {
    const spacer = document.createElement("div");
    spacer.style.height = "10px";
    document.querySelector(".app-scroll-shell")!.append(spacer);
    const before = spacer.getBoundingClientRect().height;
    spacer.style.height = "50px";
    const after = spacer.getBoundingClientRect().height;
    spacer.remove();
    return { before, after };
  });
  expect(spacerHeights).toEqual({ before: 10, after: 50 });

  // The page scrolls inside the app, and the bar is fixed over the foot of
  // that scroll area. Give focus to controls down the page, as Tab would,
  // and see where the browser brings each to rest.
  const result = await page.evaluate(async () => {
    const shell = document.querySelector(".app-scroll-shell")!;
    const bar = document
      .querySelector('nav[aria-label="Mobile navigation"]')!
      .getBoundingClientRect();
    const controls = Array.from(
      shell.querySelectorAll<HTMLElement>(
        'a[href], button:not([disabled]), [tabindex="0"]',
      ),
    ).filter((control) => {
      // The bar's own buttons are in the bar.
      if (control.closest('nav[aria-label="Mobile navigation"]')) return false;
      const box = control.getBoundingClientRect();
      return box.width > 0 && box.height > 0 && box.height < 120;
    });
    const step = Math.max(1, Math.floor(controls.length / 30));
    const under: string[] = [];
    const unrevealed: string[] = [];
    let checked = 0;
    let scrolled = 0;
    for (let index = 0; index < controls.length; index += step) {
      const control = controls[index];
      const before = shell.scrollTop;
      const start = control.getBoundingClientRect();
      control.focus();
      if (document.activeElement !== control) continue;
      await new Promise((resolve) => setTimeout(resolve, 120));
      checked += 1;
      if (shell.scrollTop !== before) scrolled += 1;
      const box = control.getBoundingClientRect();
      // Many controls hold only an icon, so name them by their label.
      const label =
        control.getAttribute("aria-label") ||
        control.title ||
        (control.textContent ?? "").trim();
      const name = `${control.tagName.toLowerCase()} "${label.slice(0, 40)}"`;
      // A control the browser did not bring into the window at all is not
      // this rule's. WebKit stops short on the odd long jump made from
      // script, so one or two are allowed and no more.
      if (box.top >= window.innerHeight) {
        unrevealed.push(name);
      } else if (box.bottom > bar.top + 1) {
        const scrollTop = shell.scrollTop;
        await new Promise((resolve) => setTimeout(resolve, 1_000));
        const later = control.getBoundingClientRect();
        under.push(
          `${name} ${Math.round(box.bottom - bar.top)}px under` +
            ` (control ${index} of ${controls.length},` +
            ` ${Math.round(start.bottom - bar.top)}px before focus,` +
            ` ${Math.round(later.bottom - bar.top)}px a second later,` +
            ` ${Math.round(box.height)}px tall,` +
            ` page ${Math.round(before)} to ${Math.round(scrollTop)}` +
            ` to ${Math.round(shell.scrollTop)},` +
            ` in the page: ${control.isConnected})`,
        );
      }
    }
    return { checked, scrolled, under, unrevealed };
  });

  expect(result.checked).toBeGreaterThan(10);
  expect(
    result.scrolled,
    "Giving focus down the page should have scrolled it",
  ).toBeGreaterThan(2);
  expect(result.under).toEqual([]);
  expect(
    result.unrevealed.length,
    result.unrevealed.join(", "),
  ).toBeLessThanOrEqual(2);
});

test("the window itself has nothing to scroll, whatever the page holds", async ({
  page,
}, testInfo) => {
  // The page scrolls inside the app. A banner above the content, or a
  // label for screen readers far down a page and placed against the window
  // instead of the page, used to give the window its own distance to
  // scroll, where a key the page did not take found a blank screen.
  //
  // mobile-safari is the only WebKit project in playwright.config.ts, and
  // commit f47bf7e920 reproduced the window-scroll fault in both Chromium and
  // WebKit (including 1024px wide on Backups). Keep both 390x844 and 1024x700
  // on mobile-safari; on Chromium run 1024x700 on chromium and 390x844 on
  // mobile-chrome instead of repeating both widths across both Chromium
  // projects.
  const viewports =
    testInfo.project.name === "mobile-safari"
      ? [
          { width: 390, height: 844 },
          { width: 1024, height: 700 },
        ]
      : testInfo.project.name === "mobile-chrome"
        ? [{ width: 390, height: 844 }]
        : [{ width: 1024, height: 700 }];

  for (const viewport of viewports) {
    await page.setViewportSize(viewport);
    for (const route of [
      "/proxmox/overview",
      "/proxmox/backups",
      "/vmware/overview",
    ]) {
      // WebKit now and then refuses a navigation made while the page before
      // it is still loading ("WebKit encountered an internal error").
      await page
        .goto(route, { waitUntil: "domcontentloaded" })
        .catch(() => page.goto(route, { waitUntil: "domcontentloaded" }));
      await expect(page.locator(".app-scroll-shell")).toBeVisible();
      await waitForBannerIfAny(page);
      // Rows arrive after the shell does, and the labels that used to
      // escape the page come with them.
      await page
        .waitForFunction(
          () =>
            document.querySelectorAll(".app-scroll-shell table tbody tr")
              .length > 0,
          undefined,
          { timeout: 20_000 },
        )
        .catch(() => undefined);
      await page.waitForTimeout(500);
      const windowScroll = await page.evaluate(
        () =>
          document.documentElement.scrollHeight -
          document.documentElement.clientHeight,
      );
      expect(
        windowScroll,
        `${route} at ${viewport.width}px wide`,
      ).toBeLessThanOrEqual(1);
    }
  }
});

test("another section opens at its top, and Back returns to where you were", async ({
  page,
}) => {
  await page.goto("/proxmox/overview", { waitUntil: "domcontentloaded" });
  const shell = page.locator(".app-scroll-shell");
  const room = () =>
    shell.evaluate((el) => el.scrollHeight - el.clientHeight);
  await expect.poll(room, { timeout: 60_000 }).toBeGreaterThan(600);
  await shell.evaluate((el) => {
    el.scrollTop = 500;
  });
  const scrollTop = () => shell.evaluate((el) => Math.round(el.scrollTop));
  await expect.poll(scrollTop).toBe(500);

  // The app's own link, clicked where it is: a phone has it in the bottom bar.
  await page
    .locator('a[href="/alerts"], [data-tab-id="alerts"]')
    .filter({ visible: true })
    .first()
    .dispatchEvent("click");
  await expect(page).toHaveURL(/\/alerts/, { timeout: 30_000 });
  await expect(
    page.getByRole("heading", { level: 1, name: "Alerts" }),
  ).toBeAttached({ timeout: 30_000 });
  expect(await scrollTop()).toBe(0);

  await page.goBack();
  await expect(page).toHaveURL(/\/proxmox\/overview/);
  await expect
    .poll(async () => Math.abs((await scrollTop()) - 500), { timeout: 10_000 })
    .toBeLessThanOrEqual(2);
});
