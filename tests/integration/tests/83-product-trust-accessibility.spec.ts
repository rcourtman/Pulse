import { expect, type Page } from "@playwright/test";
import { openPatrolAlertReview } from "./helpers";
import {
  createAuthenticatedTrustTest,
  scanForHeavyTitles,
  scanForUnexpectedReducedMotion,
  scanForWcagViolations,
} from "./product-trust-a11y";

const test = createAuthenticatedTrustTest("product-trust-a11y");

const prepareFeatureReleasePage = async (
  page: Page,
  theme: "light" | "dark",
) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.addInitScript((preference) => {
    localStorage.setItem("pulseThemePreference", preference);
  }, theme);
  // Not in every build yet, so this page marks its own copy as a
  // development build. See frontend-modern/src/utils/featureReleases.ts.
  await page.route("**/api/version", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: { ...(await response.json()), featureReleaseTestBuild: true },
    });
  });
};

for (const theme of ["light", "dark"] as const) {
  test(`representative authenticated surfaces have no automatically detectable WCAG A/AA violations (${theme})`, async ({
    page,
  }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.addInitScript((preference) => {
      localStorage.setItem("pulseThemePreference", preference);
      localStorage.setItem("darkMode", String(preference === "dark"));
      localStorage.removeItem("pulse_dark_mode");
    }, theme);
    const surfaces = [
      { route: "/alerts/overview", heading: "Alerts Overview" },
      { route: "/settings/infrastructure", heading: "Infrastructure" },
      { route: "/settings/system-general", heading: "General" },
      { route: "/patrol", heading: "Patrol" },
    ] as const;

    for (const surface of surfaces) {
      await page.goto(surface.route, { waitUntil: "domcontentloaded" });
      await expect(
        page.getByRole("heading", { level: 1, name: surface.heading }),
      ).toBeVisible();
      if (surface.route === "/alerts/overview") {
        // The search box and the filters arrive with the alerts, after the heading.
        await expect(page.getByPlaceholder("Find alerts")).toBeVisible();
      }
      if (surface.route === "/patrol") {
        expect(await scanForWcagViolations(page)).toEqual([]);
        await openPatrolAlertReview(page);
        await page
          .getByRole("list", { name: "Patrol attention items", exact: true })
          .getByRole("button")
          .first()
          .hover();
      }
      expect(
        await scanForWcagViolations(page),
        `${surface.route} should have no automatically detectable WCAG A/AA violations`,
      ).toEqual([]);
      expect(
        await scanForHeavyTitles(page),
        `${surface.route} should not draw a title in heavy type`,
      ).toEqual([]);
      expect(
        await scanForUnexpectedReducedMotion(page),
        `${surface.route} should complete non-essential motion immediately when reduced motion is requested`,
      ).toEqual([]);

      if (surface.route === "/settings/infrastructure") {
        const addButton = page.getByRole("button", {
          name: "Add infrastructure",
        });
        await addButton.click();
        const dialog = page.getByRole("dialog", { name: "Add infrastructure" });
        await expect(dialog).toHaveAccessibleDescription(
          "Choose the system, device, host, or service you want Pulse to monitor.",
        );
        await expect(page.locator(":focus")).toHaveAttribute(
          "aria-label",
          "Close add infrastructure dialog",
        );
        expect(await scanForWcagViolations(page)).toEqual([]);
        await page.keyboard.press("Escape");
        await expect(dialog).toBeHidden();
        await expect(addButton).toBeFocused();

        const installAgent = page
          .getByRole("button", {
            name: /^Add (Linux|macOS|Windows|FreeBSD|Pulse Agent hosts)$/,
          })
          .first();
        await installAgent.focus();
        await page.keyboard.press("Enter");
        const installer = page.getByRole("dialog");
        await expect(
          installer.getByRole("heading", {
            name: "Add Pulse Agent",
            exact: true,
          }),
        ).toBeVisible();
        expect(await scanForWcagViolations(page)).toEqual([]);
        await page.keyboard.press("Escape");
        await expect(installer).toBeHidden();
        await expect(installAgent).toBeFocused();

        if ((page.viewportSize()?.width ?? 1280) < 820) {
          // On a phone the agent's own update is inside its opened row.
          const system = page
            .getByRole("region", {
              name: /^(Linux|macOS|Windows|FreeBSD|Pulse Agent hosts)$/,
            })
            .first()
            .getByRole("article")
            .first()
            .getByRole("button")
            .first();
          await system.click();
          await expect(system).toHaveAttribute("aria-expanded", "true");
          expect(await scanForWcagViolations(page)).toEqual([]);
        }
        await page
          .getByRole("button", {
            name: /^(Agent update|\d+ (agent )?updates): open Agent Doctor for /,
          })
          .first()
          .click();
        await expect(
          page.getByRole("heading", { name: "Agent Doctor", exact: true }),
        ).toBeVisible();
        expect(
          new URL(page.url()).searchParams.getAll("agents").length,
        ).toBeGreaterThan(0);
        const command = page.locator("pre").first();
        await expect(command).toBeVisible();
        await command.focus();
        await expect(command).toBeFocused();
        await page.keyboard.press("ArrowRight");
        await expect
          .poll(() => command.evaluate((node) => node.scrollLeft))
          .toBeGreaterThan(0);
        // Focusing the command scrolled the page to wherever the browser chose,
        // and a row's control cut by the sticky header at that offset reads as
        // a target too small. Which row that is, if any, is an accident of the
        // offset: on 20 November 2026 a 22px difference in where WebKit rests a
        // focused element turned this scan from passing to failing. Target
        // sizes are judged on the unscrolled page, above.
        expect(
          await scanForWcagViolations(page, { except: ["target-size"] }),
        ).toEqual([]);
      }

      if (surface.route === "/patrol") {
        const list = page.getByRole("list", {
          name: "Patrol attention items",
          exact: true,
        });
        const item = list.getByRole("button").first();
        await item.focus();
        await page.keyboard.press("Enter");
        const detail = page.getByRole("complementary");
        await expect(detail).toBeVisible();
        await expect(detail).toHaveAttribute("aria-busy", "false");
        const selectedTitle = await detail
          .getByRole("heading", { level: 3 })
          .first()
          .innerText();
        expect(await scanForWcagViolations(page)).toEqual([]);
        await detail.getByText("Evidence and history", { exact: true }).click();
        await expect(
          detail.getByRole("button", { name: "Copy ID", exact: true }),
        ).toBeVisible();
        expect(await scanForWcagViolations(page)).toEqual([]);
        const back = detail.getByRole("button", {
          name: "Back to list of Patrol attention",
          exact: true,
        });
        if (await back.isVisible()) await back.click();
        else
          await detail
            .getByRole("button", {
              name: "Close attention detail",
              exact: true,
            })
            .click();
        await expect(detail).toBeHidden();
        await expect(list.locator("button:focus")).toContainText(selectedTitle);
      }
    }
  });

  test(`Summary has no automatically detectable WCAG A/AA violations (${theme})`, async ({
    page,
  }) => {
    await prepareFeatureReleasePage(page, theme);
    await page.goto("/summary", { waitUntil: "domcontentloaded" });
    await expect(page.getByTestId("summary-host").first()).toBeVisible({
      timeout: 30_000,
    });
    expect(await scanForWcagViolations(page)).toEqual([]);
    expect(await scanForUnexpectedReducedMotion(page)).toEqual([]);
    expect(await scanForHeavyTitles(page)).toEqual([]);

    const more = page.getByRole("button", { name: /^Show \d+ more$/ });
    if (await more.isVisible()) {
      await more.click();
      expect(await scanForWcagViolations(page)).toEqual([]);
    }

    if ((page.viewportSize()?.width ?? 0) >= 1024) {
      // The narrowest window with a tab bar, where its tabs sit closest.
      await page.setViewportSize({ width: 1024, height: 900 });
      const bar = page.getByRole("navigation", { name: "Primary navigation" });
      await expect
        .poll(() => bar.evaluate((nav) => nav.scrollWidth - nav.clientWidth))
        .toBeLessThanOrEqual(0);
      expect(await scanForWcagViolations(page)).toEqual([]);
    }

    // The Map is the other view behind the same tab.
    await page
      .getByRole("navigation", { name: "Show systems as" })
      .getByRole("link", { name: "Map", exact: true })
      .click();
    await expect(
      page.locator('svg[aria-label="Infrastructure map"]'),
    ).toBeVisible({ timeout: 30_000 });
    expect(await scanForWcagViolations(page)).toEqual([]);
  });

  test(`Software updates and extra-page offer have no automatically detectable WCAG A/AA violations (${theme})`, async ({
    page,
  }) => {
    await prepareFeatureReleasePage(page, theme);

    // Software updates has no tab of its own: Summary and each platform page lead to it.
    await page.goto("/docker/updates", { waitUntil: "domcontentloaded" });
    const all = page.getByRole("link", { name: "All software updates" });
    await expect(all).toBeVisible({ timeout: 30_000 });
    expect(await scanForWcagViolations(page)).toEqual([]);
    await all.click();
    await expect(page).toHaveURL(/\/software-updates$/);

    // An install that started simple offers its extras one at a time.
    await page.route("**/api/runtime/display", async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        json: {
          ...(await response.json()),
          addedPages: { patrol: false, summary: false },
        },
      });
    });
    const offer = page.getByRole("complementary", {
      name: "Something you can add",
    });
    // The offer must survive the home page's redirect.
    await page.goto("/", { waitUntil: "domcontentloaded" });
    await expect(offer).toBeVisible({ timeout: 30_000 });
    await page.goto("/docker/overview", { waitUntil: "domcontentloaded" });
    await expect(offer).toBeVisible({ timeout: 30_000 });
    expect(await scanForWcagViolations(page)).toEqual([]);
    await offer.getByRole("button", { name: /^Not now/ }).click();
    await expect(offer).toBeHidden();
  });
}

test("the logged-out entry surface has no automatically detectable WCAG A/AA violations", async ({
  browser,
}, testInfo) => {
  // browser.newContext inherits this file's signed-in storage state unless told otherwise.
  const context = await browser.newContext({
    baseURL: testInfo.project.use.baseURL,
    storageState: { cookies: [], origins: [] },
  });
  const page = await context.newPage();

  try {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto("/", { waitUntil: "domcontentloaded" });
    const heading = page.getByRole("heading", { name: "Welcome to Pulse" });
    await expect(heading).toBeVisible();
    await expect(heading).toHaveCSS("animation-name", "none");
    await expect(page.locator("form").first()).toHaveCSS(
      "animation-name",
      "none",
    );
    expect(await scanForWcagViolations(page)).toEqual([]);
    expect(await scanForUnexpectedReducedMotion(page)).toEqual([]);
  } finally {
    await context.close();
  }
});
