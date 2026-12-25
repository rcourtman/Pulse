import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test as base, type Page } from "@playwright/test";

import { createAuthenticatedStorageState } from "./helpers";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

// Summary is a feature that is not in every build. As in the map's spec, the
// build under test shows it only when the release list says so, and the
// journeys mark their own page as a development build.
const SUMMARY_STAGE = (
  JSON.parse(
    fs.readFileSync(
      path.resolve(
        __dirname,
        "../../../frontend-modern/src/utils/featureReleases.json",
      ),
      "utf8",
    ),
  ) as Record<string, { stage: string }>
).summary?.stage;

// Must match FEATURE_RELEASE_TEST_BUILD_FIELD in the frontend's
// utils/featureReleases.ts.
const TEST_BUILD_FIELD = "featureReleaseTestBuild";
const NAV_TAB = "summary-nav-tab";
const HEADER_BUTTON = "summary-header-button";
const DESKTOP_NAV_BREAKPOINT = 1024;

type WorkerFixtures = { authStorageStatePath: string };

const test = base.extend<{}, WorkerFixtures>({
  storageState: async ({ authStorageStatePath }, use) => {
    await use(authStorageStatePath);
  },
  authStorageStatePath: [
    async ({ browser }, use, workerInfo) => {
      const storageStatePath = path.resolve(
        __dirname,
        "../../tmp/playwright-auth",
        `summary-${workerInfo.project.name}.json`,
      );
      fs.mkdirSync(path.dirname(storageStatePath), { recursive: true });
      await createAuthenticatedStorageState(browser, storageStatePath);
      try {
        await use(storageStatePath);
      } finally {
        fs.rmSync(storageStatePath, { force: true });
      }
    },
    { scope: "worker" },
  ],
});

async function asDevelopmentBuild(page: Page) {
  await page.route("**/api/version", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    await route.fulfill({
      response,
      json: { ...body, [TEST_BUILD_FIELD]: true },
    });
  });
}

const entry = (page: Page) =>
  page.getByTestId(
    (page.viewportSize()?.width ?? DESKTOP_NAV_BREAKPOINT) >=
      DESKTOP_NAV_BREAKPOINT
      ? NAV_TAB
      : HEADER_BUTTON,
  );

async function openSummary(page: Page) {
  await page.goto("/summary", { waitUntil: "domcontentloaded" });
  await expect(page.getByTestId("summary-host").first()).toBeVisible({
    timeout: 60_000,
  });
}

test.describe("Summary", () => {
  test.setTimeout(120_000);
  // One refresh of the suite's large estate can hold the page's thread for
  // seconds. See the map's spec.
  test.use({ actionTimeout: 30_000 });

  test.afterEach(async ({ page }) => {
    await page.unrouteAll({ behavior: "ignoreErrors" });
  });

  test("the build under test shows Summary only when the release list says so", async ({
    page,
  }) => {
    expect(["build", "preview", "released"]).toContain(SUMMARY_STAGE);
    const version = (await (
      await page.request.get("/api/version")
    ).json()) as Record<string, unknown>;
    expect(version[TEST_BUILD_FIELD]).toBeUndefined();

    if (
      SUMMARY_STAGE === "released" ||
      (SUMMARY_STAGE === "preview" && version.featurePreview === true)
    ) {
      await openSummary(page);
      await expect(entry(page)).toBeVisible();
      return;
    }

    await page.goto("/summary", { waitUntil: "domcontentloaded" });
    await expect(
      page.getByRole("heading", { level: 1, name: "Page Not Found" }),
    ).toBeVisible({ timeout: 60_000 });
    await expect(page).not.toHaveTitle(/^Summary\b/);
    await expect(page.locator('a[href="/summary"]')).toHaveCount(0);

    // A choice left over from another build does not open a page this one
    // does not have.
    await page.evaluate(() =>
      localStorage.setItem("pulse-start-page", "summary"),
    );
    await page.goto("/", { waitUntil: "domcontentloaded" });
    await expect
      .poll(() => new URL(page.url()).pathname, { timeout: 60_000 })
      .not.toBe("/");
    expect(new URL(page.url()).pathname).not.toBe("/summary");
  });

  test("is reached from the navigation, and says what needs you above every host", async ({
    page,
  }) => {
    await asDevelopmentBuild(page);
    await page.goto("/proxmox/overview", { waitUntil: "domcontentloaded" });
    await expect(entry(page)).toBeVisible({ timeout: 60_000 });
    await entry(page).click();
    await expect(page).toHaveURL(/\/summary$/);
    await expect(page).toHaveTitle(/^Summary\b/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Summary" }),
    ).toBeVisible();

    const needs = page.getByTestId("summary-needs");
    await expect(
      page.getByRole("heading", { name: /\d+ things? needs? you/ }),
    ).toBeVisible({ timeout: 60_000 });
    const upkeep = needs.getByTestId("summary-upkeep");
    const urgent =
      (await needs.getByRole("listitem").count()) -
      (await upkeep.getByRole("listitem").count());
    expect(urgent).toBeLessThanOrEqual(8);
    expect(await page.getByTestId("summary-host").count()).toBeGreaterThan(3);

    // Nothing is cut off at the side, at any width the suite uses.
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });

  test("lists upkeep once, below what is broken, and Patrol keeps no second list", async ({
    page,
  }) => {
    await asDevelopmentBuild(page);
    // Two of the suite's own guests, so that the links lead somewhere real.
    const listed = await page.request.get("/api/resources?type=vm&limit=2");
    const guests = ((await listed.json()) as {
      data: { id: string; name: string }[];
    }).data;
    expect(guests).toHaveLength(2);
    await page.route("**/api/ai/patrol/rounds*", (route) =>
      route.fulfill({
        json: {
          enabled: true,
          completed_at: new Date().toISOString(),
          interval_seconds: 300,
          total: 40,
          attention: 2,
          checks: [
            { id: "os_support", ok: 38, notes: 0, attention: 2, unknown: 0 },
          ],
          resources: guests.map((guest) => ({
            resource_id: guest.id,
            name: guest.name,
            type: "vm",
            state: "attention",
            issues: [
              {
                id: "os_support",
                state: "attention",
                summary: "Debian 10 no longer gets free security fixes.",
              },
            ],
          })),
        },
      }),
    );
    await openSummary(page);

    const upkeep = page.getByTestId("summary-upkeep");
    await expect(
      upkeep.getByRole("heading", { name: "When you have time" }),
    ).toBeVisible({ timeout: 60_000 });
    // The suite's own estate can have other jobs, such as a container left off.
    const job = upkeep
      .locator("details")
      .filter({ hasText: "2 systems no longer get free security fixes" });
    await expect(job).toBeVisible();
    await expect(job.getByRole("link")).toHaveCount(0);
    await job.locator("summary").click();
    await expect(job.getByRole("link")).toHaveCount(2);

    // Back returns to the line as it was left, not to a folded page.
    await job.getByRole("link").first().click();
    await expect(page).toHaveURL(/resource=/, { timeout: 30_000 });
    await page.goBack();
    await expect(page).toHaveURL(/\/summary$/);
    await expect(job.getByRole("link")).toHaveCount(2, { timeout: 60_000 });
    await expect(job.getByRole("link").first()).toBeInViewport();

    await page
      .getByRole("link", { name: /^Patrol\s+Checked 40 things/ })
      .click({ timeout: 60_000 });
    await expect(page).toHaveURL(/\/patrol$/, { timeout: 30_000 });
    await expect(page.getByTestId("patrol-status")).toContainText(
      "What needs you is on Summary.",
      { timeout: 60_000 },
    );
    await expect(page.getByRole("heading", { name: "Needs you" })).toHaveCount(
      0,
    );
  });

  test("draws the systems as cards or as the map, and opens the one last chosen", async ({
    page,
  }) => {
    await asDevelopmentBuild(page);
    await openSummary(page);
    await expect(page.getByTestId("infrastructure-map-nav-tab")).toHaveCount(0);
    await expect(
      page.getByTestId("infrastructure-map-header-button"),
    ).toHaveCount(0);

    const views = page.getByRole("navigation", { name: "Show systems as" });
    const answer = await page.locator("#summary-needs").boundingBox();
    await views.getByRole("link", { name: "Map", exact: true }).click();
    await expect(page).toHaveURL(/\/map$/);
    await expect(page.locator('svg[aria-label="Infrastructure map"]')).toBeVisible(
      { timeout: 60_000 },
    );
    await expect(entry(page)).toHaveAttribute("aria-current", "page");
    // Only what is below the answer changes.
    expect(await page.locator("#summary-needs").boundingBox()).toEqual(answer);
    await expect(
      views.getByRole("link", { name: "Map", exact: true }),
    ).toHaveAttribute("aria-current", "page");

    await page.goto("/alerts");
    await entry(page).click();
    await expect(page).toHaveURL(/\/map$/);
    await views.getByRole("link", { name: "Cards", exact: true }).click();
    await expect(page).toHaveURL(/\/summary$/);
    await expect(page.getByTestId("summary-host").first()).toBeVisible({
      timeout: 60_000,
    });
    await expect(entry(page)).toHaveAttribute("href", "/summary");
  });

  test("a phone's header stays on one line with everything a beta adds to it", async ({
    page,
  }) => {
    await page.route("**/api/version", async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        json: {
          ...(await response.json()),
          channel: "rc",
          featurePreview: true,
          [TEST_BUILD_FIELD]: true,
        },
      });
    });
    for (const width of [360, 385, 430]) {
      await page.setViewportSize({ width, height: 760 });
      await openSummary(page);
      await expect(page.getByTestId(HEADER_BUTTON)).toBeVisible();
      await expect(
        page.getByRole("link", { name: "Software updates", exact: true }),
      ).toBeVisible();
      const header = page.locator(".header-controls").locator("..");
      await expect
        .poll(async () => (await header.boundingBox())?.height ?? Infinity)
        .toBeLessThan(60);
    }
  });

  test("its tab leaves every other tab on screen at common window widths", async ({
    page,
  }) => {
    test.skip(
      (page.viewportSize()?.width ?? 0) < DESKTOP_NAV_BREAKPOINT,
      "A phone has no tab bar at the top.",
    );
    await asDevelopmentBuild(page);
    await openSummary(page);
    const bar = page.getByRole("navigation", { name: "Primary navigation" });
    for (const width of [1024, 1280, 1366, 1440, 1536, 1920]) {
      await page.setViewportSize({ width, height: 900 });
      await expect
        .poll(
          () => bar.evaluate((nav) => nav.scrollWidth - nav.clientWidth),
          { message: `tabs beyond the edge at ${width} pixels` },
        )
        .toBeLessThanOrEqual(0);
      await expect(bar.getByRole("link", { name: /^Settings/ })).toBeInViewport(
        { ratio: 1 },
      );
    }
  });

  test("tells its own server it was opened, once per session, and nothing else", async ({
    page,
  }) => {
    await asDevelopmentBuild(page);
    const sent: (string | null)[] = [];
    page.on("request", (request) => {
      if (new URL(request.url()).pathname === "/api/usage/summary")
        sent.push(request.postData());
    });
    await openSummary(page);
    await openSummary(page);
    expect(sent).toEqual(['{"activity":"open"}']);
  });

  test("a row opens the page that already exists for the thing, and Back returns", async ({
    page,
  }) => {
    await asDevelopmentBuild(page);
    await openSummary(page);
    const host = page.getByTestId("summary-host").getByRole("link").first();
    const href = await host.getAttribute("href");
    expect(href).toBeTruthy();
    await host.click();
    await expect(page).not.toHaveURL(/\/summary$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Page Not Found" }),
    ).toHaveCount(0);
    await page.goBack();
    await expect(page).toHaveURL(/\/summary$/);
    await expect(page.getByTestId("summary-host").first()).toBeVisible({
      timeout: 60_000,
    });
  });

  test("what runs on a host opens underneath it, without leaving the page", async ({
    page,
  }) => {
    await asDevelopmentBuild(page);
    await openSummary(page);
    // Alerts can arrive after the hosts, and a host with one then takes a place
    // in the short list. List every host so none leaves, and stay with the one
    // chosen here rather than whichever is first by the next line.
    await page.getByRole("button", { name: /^Show \d+ more hosts?$/ }).click();
    const listId = await page
      .getByTestId("summary-host")
      .locator("button[aria-expanded]")
      .first()
      .getAttribute("aria-controls");
    expect(listId).toBeTruthy();
    const host = page
      .getByTestId("summary-host")
      .filter({ has: page.locator(`[id="${listId}"]`) });
    const contents = host.locator("button[aria-expanded]");
    if ((await contents.getAttribute("aria-expanded")) === "true")
      await contents.click();
    await expect(host.getByRole("link")).toHaveCount(1);
    await contents.click();
    await expect(contents).toHaveAttribute("aria-expanded", "true");
    expect(await host.getByRole("link").count()).toBeGreaterThan(1);
    await expect(page).toHaveURL(/\/summary$/);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });

  test("opens first only for someone who chose it, and stops when they ask", async ({
    page,
  }) => {
    await asDevelopmentBuild(page);
    const start = async () => {
      await page.goto("/", { waitUntil: "domcontentloaded" });
      await expect
        .poll(() => new URL(page.url()).pathname, { timeout: 60_000 })
        .not.toBe("/");
      return new URL(page.url()).pathname;
    };

    const usual = await start();
    expect(usual).not.toBe("/summary");

    await openSummary(page);
    await page.getByRole("button", { name: "Make this my start page" }).click();
    expect(await start()).toBe("/summary");

    await page.getByRole("button", { name: "Stop starting here" }).click();
    expect(await start()).toBe(usual);
  });
});
