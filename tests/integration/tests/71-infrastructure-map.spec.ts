import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test as base, type Page } from "@playwright/test";

import { pageEntry } from "./page-entry";
import { buildShowsFeature } from "./feature-release";
import { createAuthenticatedStorageState } from "./helpers";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

// The map is a feature that is not in every build. Which builds show it is
// one line in the frontend's feature release list, and this spec reads that
// line, so it holds at every stage:
//
//   - the build under test, exactly as it would ship, shows the map only if
//     the list says the map is released;
//   - a development build shows it at any stage, and there the map's own
//     journeys run.
//
// The suite drives a production bundle, where a feature that is not released
// does not exist. The journeys below mark their own page as a development
// build by adding one field to that page's `/api/version` reply. No Pulse
// server sends that field, so no server can show a held feature, and every
// other spec still sees what ships.
const featureReleases = JSON.parse(
  fs.readFileSync(
    path.resolve(
      __dirname,
      "..",
      "..",
      "..",
      "frontend-modern",
      "src",
      "utils",
      "featureReleases.json",
    ),
    "utf8",
  ),
) as Record<string, { stage: string; guides: string[] }>;
const MAP_STAGE = featureReleases.infrastructureMap?.stage;

const MAP = 'svg[aria-label="Infrastructure map"]';
const TILE = `${MAP} [data-map-hit]`;
// Which resource a tile is. Its label also carries live readings, a latency
// or a state, which a refresh changes while the tile stays the same tile.
const TILE_ID = "data-map-tile";
const FOCUS_RING = "rgb(59, 130, 246)";

const insideSummary = async (page: Page) =>
  MAP_STAGE !== "released" || (await buildShowsFeature(page, "summary"));

// Where the build shows Summary, the map has no entry of its own: it is the
// other view behind Summary's.
const mapEntryForViewport = async (page: Page) => {
  const behindSummary = await insideSummary(page);
  return {
    behindSummary,
    visibleEntry: await pageEntry(
      page,
      behindSummary ? "summary" : "infrastructure-map",
    ),
  };
};

// Opens the map the way a user does, and returns where Back from it leads.
async function openMapFromNavigation(page: Page, press: "click" | "tap") {
  const { behindSummary, visibleEntry } = await mapEntryForViewport(page);
  await expect(visibleEntry).toBeVisible({ timeout: 60_000 });
  let previous = pathOf(page);
  await visibleEntry[press]();
  if (behindSummary) {
    await expect(page).toHaveURL(/\/summary$/);
    previous = pathOf(page);
    await page
      .getByRole("navigation", { name: "Show systems as" })
      .getByRole("link", { name: "Map", exact: true })
      [press]();
  }
  await expect(page).toHaveURL(/\/map$/);
  // Summary loads the map after the URL changes. Wait for the drawing before
  // checking whether a control is on the toolbar or inside Options.
  await expect(page.locator(TILE).first()).toBeVisible({ timeout: 60_000 });
  return previous;
}

type WorkerFixtures = {
  authStorageStatePath: string;
};

const test = base.extend<{}, WorkerFixtures>({
  storageState: async ({ authStorageStatePath }, use) => {
    await use(authStorageStatePath);
  },
  authStorageStatePath: [
    async ({ browser }, use, workerInfo) => {
      const storageStatePath = path.resolve(
        __dirname,
        "..",
        "..",
        "tmp",
        "playwright-auth",
        `infrastructure-map-${workerInfo.project.name}.json`,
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

// Must match FEATURE_RELEASE_TEST_BUILD_FIELD in the frontend's
// utils/featureReleases.ts.
const TEST_BUILD_FIELD = "featureReleaseTestBuild";

// Once the map is released, the build under test already shows it. Its journeys
// then run on what ships, without the features only a development build has.
async function asDevelopmentBuild(page: Page) {
  if (MAP_STAGE === "released") return;
  await page.route("**/api/version", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    await route.fulfill({
      response,
      json: { ...body, [TEST_BUILD_FIELD]: true },
    });
  });
}

// One tile, by its name, so a redraw of the live estate cannot hand a later
// step a different one.
async function pinGuest(page: Page) {
  const any = page
    .locator(`${MAP} a[data-map-hit][aria-label*=", LXC · "]`)
    .first();
  await expect(any).toBeVisible();
  const name = ((await any.getAttribute("aria-label")) ?? "").split(",")[0];
  const tile = page.locator(
    `${MAP} a[data-map-hit][aria-label^=${JSON.stringify(`${name},`)}]`,
  );
  const href = (await tile.first().getAttribute("href")) ?? "";
  expect(href).toMatch(/^\/proxmox\/overview\?resource=.+/);
  return { name, tile: tile.first(), href };
}

// The controls in Options depend on the available width and the page header.
const optionsMenu = (page: Page) => page.getByRole("menu", { name: "Options" });

/** A control of the map by its words or its test id, with the menu open if it is in there. */
async function mapControl(page: Page, name: string) {
  const control = name.startsWith("infrastructure-map-")
    ? page.getByTestId(name)
    : page
        .getByTestId("infrastructure-map")
        .locator("button", { hasText: name });
  if (
    (await page.getByTestId("infrastructure-map-options").isVisible()) &&
    !(await control.isVisible()) &&
    !(await optionsMenu(page).isVisible())
  ) {
    await page.getByTestId("infrastructure-map-options").click();
    await expect(optionsMenu(page)).toBeVisible();
  }
  return control;
}

async function closeMapOptions(page: Page) {
  if (await optionsMenu(page).isVisible()) await page.keyboard.press("Escape");
  await expect(optionsMenu(page)).toBeHidden();
}

async function setMapControl(
  page: Page,
  name: string,
  on: boolean,
  { already = false } = {},
) {
  const control = await mapControl(page, name);
  const state =
    (await control.getAttribute("aria-checked")) === null
      ? "aria-pressed"
      : "aria-checked";
  if (!already && (await control.getAttribute(state)) !== String(on)) {
    await control.click();
  }
  await expect(control).toHaveAttribute(state, String(on));
  await closeMapOptions(page);
}

const pathOf = (page: Page) => {
  const url = new URL(page.url());
  return `${url.pathname}${url.search}`;
};

async function openMap(page: Page) {
  await page.goto("/map", { waitUntil: "domcontentloaded" });
  await expect(page.locator(TILE).first()).toBeVisible({ timeout: 60_000 });
}

const isPhoneProject = (name: string) => name.startsWith("mobile-");

test.describe("Infrastructure map", () => {
  test.setTimeout(120_000);
  // A press here waits for the page's thread, not for the map. On the
  // suite's estate of about a thousand resources one refresh holds that
  // thread for 1.2 to 1.6s, and for 4.5s once under a loaded machine, on
  // every page, so the suite's ten seconds ran out on a press whose own
  // handler takes a millisecond. Go back to the suite's limit once a refresh
  // no longer holds the thread that long.
  test.use({ actionTimeout: 30_000 });

  // The page asks for `/api/version` again whenever it likes. A request still
  // being answered by `asDevelopmentBuild` when a journey ends found its page
  // closed, and failed a test whose every step had passed.
  test.afterEach(async ({ page }) => {
    await page.unrouteAll({ behavior: "ignoreErrors" });
  });

  test("the build under test shows the map exactly when the release list says a build of its kind does", async ({
    page,
  }) => {
    expect(["build", "preview", "released"]).toContain(MAP_STAGE);

    // What this build says it is. The test image takes its version from the
    // repository's VERSION file, so it is a Preview build while that names a
    // pre-release and a stable build once it does not. Nothing else a server
    // says about itself shows a held feature, and no server sends the mark.
    const version = (await (
      await page.request.get("/api/version")
    ).json()) as Record<string, unknown>;
    expect(version[TEST_BUILD_FIELD]).toBeUndefined();
    const shown =
      MAP_STAGE === "released" ||
      (MAP_STAGE === "preview" && version.featurePreview === true);

    if (shown) {
      await openMap(page);
      const heading = page.getByRole("heading", { level: 1, name: "Map" });
      await expect(heading).toBeVisible();
      const { visibleEntry } = await mapEntryForViewport(page);
      await expect(visibleEntry).toBeVisible();
      // A feature in preview says so beside its title.
      const tag = page
        .locator('[data-testid="infrastructure-map"] [data-page-header]')
        .getByText("Preview", { exact: true });
      await expect(tag).toHaveCount(MAP_STAGE === "preview" ? 1 : 0);

      // Once released, the shipped docs index links to the map guide and the
      // guide opens without requiring a preview or development build.
      if (MAP_STAGE === "released") {
        await page.goto("/docs/README", { waitUntil: "domcontentloaded" });
        const mapDocLink = page.locator('a[href*="/docs/MAP"]').first();
        await expect(mapDocLink).toBeVisible({ timeout: 30_000 });
        await mapDocLink.click();
        await expect(
          page.getByRole("heading", { level: 1, name: "See everything on one map" }),
        ).toBeVisible({ timeout: 30_000 });
      }
      return;
    }

    // Held back: the address answers like any unknown one. That answer is
    // drawn only once the build has said what it is, so the checks after it
    // read a settled page.
    await page.goto("/map", { waitUntil: "domcontentloaded" });
    await expect(
      page.getByRole("heading", { level: 1, name: "Page Not Found" }),
    ).toBeVisible({ timeout: 60_000 });
    await expect(page.locator(MAP)).toHaveCount(0);
    await expect(page).not.toHaveTitle(/^Map\b/);
    await expect(page.locator('[data-testid="infrastructure-map-nav-tab"], [data-tab-id="infrastructure-map"]')).toHaveCount(0);
    await expect(page.locator('a[href="/map"]')).toHaveCount(0);

    // Its guide is not part of what this build ships.
    await page.goto("/docs/MAP", { waitUntil: "domcontentloaded" });
    await expect(
      page.getByText(
        "That document is not part of this installation's shipped documentation set.",
      ),
    ).toBeVisible({ timeout: 30_000 });

    // The docs index does not point to it.
    await page.goto("/docs/README", { waitUntil: "domcontentloaded" });
    await expect(page.locator("h2").first()).toBeVisible({ timeout: 30_000 });
    await expect(page.locator('a[href*="/docs/MAP"]')).toHaveCount(0);
  });

  test("a development build reaches the map from the navigation and draws the estate", async ({
    page,
  }, testInfo) => {
    await asDevelopmentBuild(page);
    await page.goto("/proxmox/overview", { waitUntil: "domcontentloaded" });

    await openMapFromNavigation(page, "click");
    await expect(
      page.getByRole("heading", { level: 1, name: "Map" }),
    ).toBeVisible();
    await expect(page).toHaveTitle(/^Map\b/);

    // The mock estate is far more than a handful of tiles, and every one
    // says what it is.
    const tiles = page.locator(TILE);
    expect(await tiles.count()).toBeGreaterThan(20);
    const unlabelled = await tiles.evaluateAll(
      (elements) =>
        elements.filter(
          (element) => !(element.getAttribute("aria-label") ?? "").trim(),
        ).length,
    );
    expect(unlabelled).toBe(0);

    // The legend is on screen, clear of the navigation bar a window that is
    // not wide keeps at its foot.
    const legend = page.getByRole("list", { name: "Legend" });
    await expect(legend).toBeVisible();
    const clear = await page.evaluate(() => {
      const legendBox = document
        .querySelector('ul[aria-label="Legend"]')!
        .getBoundingClientRect();
      const nav = document.querySelector("nav.fixed.bottom-0");
      const navBox = nav?.getBoundingClientRect();
      const floor =
        navBox && navBox.height > 0 ? navBox.top : window.innerHeight;
      return { bottom: legendBox.bottom, floor };
    });
    if (!isPhoneProject(testInfo.project.name)) {
      expect(clear.bottom).toBeLessThanOrEqual(clear.floor);
    }

    await expect(
      page.getByRole("link", { name: "How the map works" }),
    ).toHaveAttribute("href", "/docs/MAP");
  });

  test("keeps the legend above the navigation bar between a tablet and a desktop", async ({
    page,
  }, testInfo) => {
    test.skip(
      isPhoneProject(testInfo.project.name),
      "A phone project cannot be resized to a 900px window",
    );
    // The navigation bar is at the foot of a window narrower than 1024px.
    await page.setViewportSize({ width: 900, height: 768 });
    await asDevelopmentBuild(page);
    await openMap(page);

    const nav = page.locator("nav.fixed.bottom-0");
    await expect(nav).toBeVisible();
    // Where one screen would draw the map too small to read, the page
    // scrolls. The legend, and with it what a pointed-at tile is, stays above
    // the bar wherever the page is scrolled to: at the top, and at the foot.
    for (const scrolledTo of ["top", "foot"] as const) {
      await expect
        .poll(
          async () =>
            page.evaluate((to) => {
              const shell = document.querySelector(".app-scroll-shell");
              if (shell) shell.scrollTop = to === "foot" ? shell.scrollHeight : 0;
              const legend = document
                .querySelector('ul[aria-label="Legend"]')
                ?.getBoundingClientRect();
              const bar = document
                .querySelector("nav.fixed.bottom-0")
                ?.getBoundingClientRect();
              return legend && bar ? Math.round(bar.top - legend.bottom) : -1;
            }, scrolledTo),
          {
            message: `with the page at its ${scrolledTo}, the legend should end above the navigation bar`,
            timeout: 15_000,
          },
        )
        .toBeGreaterThanOrEqual(0);
    }
  });

  test("keeps the last Map option above phone navigation when the toolbar moves", async ({
    page,
  }, testInfo) => {
    test.skip(isPhoneProject(testInfo.project.name), "Uses a 320px viewport");
    await page.setViewportSize({ width: 320, height: 700 });
    await asDevelopmentBuild(page);
    await openMap(page);
    await setMapControl(page, "Hide names", true);
    const names = await mapControl(page, "Hide names");
    await names.click();
    await expect(names).toHaveAttribute("aria-checked", "false");

    // Scroll only the menu. A page scroll can mask an action hidden by
    // the fixed navigation bar when restoring the list of issues.
    const menu = optionsMenu(page);
    const save = menu.getByRole("menuitem", { name: "Save image" });
    await expect
      .poll(async () => {
        await menu.evaluate((el) => (el.scrollTop = el.scrollHeight));
        return save.evaluate((el) => {
          const box = el.getBoundingClientRect();
          const target = document.elementFromPoint(box.x + box.width / 2, box.bottom - 1);
          return el.contains(target);
        });
      })
      .toBe(true);
    await closeMapOptions(page);
    await expect(page.getByTestId("infrastructure-map-options")).toBeFocused();
  });

  test("names can be hidden, and a tile says what it is and opens its own page", async ({
    page,
  }, testInfo) => {
    test.skip(
      isPhoneProject(testInfo.project.name),
      "Hover and a one-click open are pointer journeys. The phone journey is below",
    );
    await asDevelopmentBuild(page);
    await openMap(page);

    // Names on, so there is something to hide.
    await setMapControl(page, "Detailed", true);
    const addresses = () =>
      page
        .locator(`${MAP} text`)
        .evaluateAll((texts) =>
          texts
            .map((text) => text.textContent ?? "")
            .filter((text) => /\b\d{1,3}(?:\.\d{1,3}){3}\b/.test(text)),
        );
    await expect.poll(addresses).not.toHaveLength(0);

    await setMapControl(page, "Hide names", true);
    await expect.poll(addresses).toHaveLength(0);
    await expect(page.locator(`${MAP} a[href]`)).toHaveCount(0);
    const nonObfuscatedTiles = await page
      .locator(`${MAP} [data-map-tile]`)
      .evaluateAll((els) =>
        els
          .map((el) => el.getAttribute("data-map-tile") ?? "")
          .filter((token) => !token.startsWith("tile-")),
      );
    expect(nonObfuscatedTiles).toEqual([]);
    const labelled = await page
      .locator(TILE)
      .evaluateAll((tiles) =>
        tiles
          .map((tile) => tile.getAttribute("aria-label") ?? "")
          .filter((label) => /\b\d{1,3}(?:\.\d{1,3}){3}\b/.test(label)),
      );
    expect(labelled).toEqual([]);
    await setMapControl(page, "Hide names", false);

    // Pointing at a tile says what it is in the dedicated bottom inspector bar
    // without moving the map or resizing the footer.
    const { name, tile: guest, href } = await pinGuest(page);
    const mapLocator = page.locator(MAP);
    const footerLocator = page.locator('[data-testid="infrastructure-map-footer"]');
    const beforeMapBox = await mapLocator.boundingBox();
    const beforeFooterBox = await footerLocator.boundingBox();
    await guest.hover();
    const inspector = page.locator('[data-testid="infrastructure-map-inspector"]');
    await expect(inspector).toBeVisible();
    await expect(inspector).toContainText(name);
    // One hover can dim thousands of marks. Check the computed duration
    // because a short fade may finish before the test can observe it running.
    const dimmed = mapLocator
      .locator("[data-map-tile]:not(.pulse-map-spotlight-lit)")
      .first();
    await expect(guest).toHaveCSS("opacity", "1");
    await expect(dimmed).toHaveCSS("opacity", "0.28");
    await expect(dimmed).toHaveCSS("transition-duration", "0s");
    const hoverMapBox = await mapLocator.boundingBox();
    const hoverFooterBox = await footerLocator.boundingBox();
    expect(hoverMapBox).toEqual(beforeMapBox);
    expect(hoverFooterBox).toEqual(beforeFooterBox);

    // Hold the trace across pointer movement, then resume normal navigation.
    await guest.focus();
    await page.keyboard.press("Space");
    const close = inspector.getByRole("button", { name: "Close pinned details" });
    await expect(close).toBeVisible();
    await page.mouse.move(1, 1);
    await expect(inspector).toContainText(name);
    const open = inspector.getByRole("link", { name: "Open", exact: true });
    await expect(open).toHaveAttribute("href", href);
    await page.keyboard.press("Escape");
    await expect(inspector).toBeHidden();

    // Searching fits the guest at readable size even on a large estate.
    // Its pin must be reachable above the sticky footer and leave the
    // tile's centre free for normal navigation.
    await page.getByTestId("infrastructure-map-search").fill(name);
    await guest.hover();
    const pin = page.getByRole("button", { name: "Pin details", exact: true });
    await expect(pin).toBeVisible();
    await pin.click();
    await expect(open).toHaveAttribute("href", href);
    await expect(close).toBeFocused();
    await close.click();
    await expect(guest).toBeFocused();

    // The guest link keeps its original destination.
    await guest.click();
    await expect.poll(() => pathOf(page), { timeout: 30_000 }).toBe(href);
  });

  test("the unmonitored gateway leads to the check form and back to the map", async ({
    page,
  }, testInfo) => {
    test.skip(
      isPhoneProject(testInfo.project.name),
      "Covered once, with a pointer",
    );
    await asDevelopmentBuild(page);
    await openMap(page);

    const gateway = page
      .locator(`${MAP} a[data-map-hit][aria-label$="add a check"]`)
      .first();
    await expect(gateway).toBeVisible();
    const address = ((await gateway.getAttribute("aria-label")) ?? "").split(
      ",",
    )[0];
    expect(address).toMatch(/^\d{1,3}(\.\d{1,3}){3}$/);

    await gateway.click();
    await expect(page).toHaveURL(/add=target/, { timeout: 30_000 });
    expect(new URL(page.url()).searchParams.get("from")).toBe("map");
    expect(new URL(page.url()).searchParams.get("address")).toBe(address);
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible({ timeout: 30_000 });
    await expect(dialog).toContainText("Add router check");

    await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
    await expect(page).toHaveURL(/\/map$/, { timeout: 30_000 });
    await expect(page.locator(TILE).first()).toBeVisible({ timeout: 60_000 });
  });

  test("a keyboard reaches a tile, sees where it is, and opens it", async ({
    page,
  }, testInfo) => {
    test.skip(
      isPhoneProject(testInfo.project.name),
      "A phone project has no keyboard",
    );
    await asDevelopmentBuild(page);
    await openMap(page);

    // The last control before the drawing.
    const options = page.getByTestId("infrastructure-map-options");
    await ((await options.isVisible())
      ? options
      : page.getByRole("button", { name: "Save image" })
    ).focus();
    await page.keyboard.press("Tab");

    const focused = page.locator(`${MAP} :focus`);
    await expect(focused).toHaveAttribute("aria-label", /.+/);
    // The ring is on the rect inside the link. Read once the colour has settled.
    await expect
      .poll(async () =>
        focused.evaluate((element) => {
          const rect =
            element.tagName.toLowerCase() === "a"
              ? element.querySelector("rect")
              : element;
          return rect ? getComputedStyle(rect).stroke : "";
        }),
      )
      .toBe(FOCUS_RING);
    const inspector = page.locator('[data-testid="infrastructure-map-inspector"]');
    await expect(inspector).toBeVisible();
    // Tab no longer walks the tiles, so the inspector says what does.
    await expect(inspector).toContainText("Arrow keys move between tiles");

    // The map is one stop: the next Tab lands on the legend documentation link,
    // and Shift+Tab comes straight back to the same tile.
    const first = await focused.getAttribute(TILE_ID);
    expect(first).toBeTruthy();
    const docsLink = page.getByRole("link", { name: "How the map works" });
    await page.keyboard.press("Tab");
    await expect(focused).toHaveCount(0);
    await expect(docsLink).toBeFocused();
    await page.keyboard.press("Shift+Tab");
    await expect(focused).toHaveAttribute(TILE_ID, first ?? "");

    // An arrow moves to another tile, whose details it then shows, and the map
    // stops saying so once that has been done.
    await page.keyboard.press("ArrowRight");
    await expect(focused).not.toHaveAttribute(TILE_ID, first ?? "");
    await expect(inspector).toBeVisible();
    await expect(inspector).not.toContainText("Arrow keys move between tiles");
    // Escape dismisses the inspector bar while keeping focus on the same tile.
    const afterArrow = await focused.getAttribute(TILE_ID);
    await page.keyboard.press("Escape");
    await expect(inspector).toHaveCount(0);
    await expect(focused).toHaveAttribute(TILE_ID, afterArrow ?? "");
    await page.keyboard.press("End");
    await expect(focused).not.toHaveAttribute(TILE_ID, afterArrow ?? "");
    const last = await focused.getAttribute(TILE_ID);
    expect(last).not.toBe(first);
    await page.keyboard.press("Home");
    await expect(focused).toHaveAttribute(TILE_ID, first ?? "");
    await page.keyboard.press("Tab");
    await expect(focused).toHaveCount(0);
    await page.keyboard.press("Shift+Tab");
    await expect(focused).toHaveAttribute(TILE_ID, first ?? "");

    // Walk on to a tile that is a link, and open it: Enter goes where that
    // tile points.
    for (let step = 0; step < 6; step += 1) {
      if ((await focused.getAttribute("href")) !== null) break;
      await page.keyboard.press("ArrowRight");
    }
    const target = (await focused.getAttribute("href")) ?? "";
    expect(target).toMatch(/^\//);
    await page.keyboard.press("Enter");
    await expect
      .poll(() => pathOf(page).startsWith(target.split("?")[0]), {
        timeout: 30_000,
      })
      .toBe(true);
  });

  test("saves the map as an image file", async ({ page }, testInfo) => {
    test.skip(
      isPhoneProject(testInfo.project.name),
      "The file is the same on a phone",
    );
    await asDevelopmentBuild(page);
    await openMap(page);

    const save = await mapControl(page, "Save image");
    const [download] = await Promise.all([
      page.waitForEvent("download", { timeout: 60_000 }),
      save.click(),
    ]);
    expect(download.suggestedFilename()).toMatch(
      /^pulse-map-\d{4}-\d{2}-\d{2}\.(png|svg)$/,
    );
    const saved = fs.readFileSync(await download.path());
    expect(saved.length).toBeGreaterThan(10_000);
    if (download.suggestedFilename().endsWith(".png")) {
      // A real PNG, not a page of text with an image's name.
      expect(saved.subarray(0, 8).toString("hex")).toBe("89504e470d0a1a0a");
    } else {
      expect(saved.subarray(0, 200).toString("utf8")).toContain("<svg");
    }
  });

  test("on a phone the first tap reads a tile and the second opens it", async ({
    page,
  }, testInfo) => {
    test.skip(
      !isPhoneProject(testInfo.project.name),
      "A touch journey. Pointer journeys are above",
    );
    await asDevelopmentBuild(page);
    await openMap(page);

    // A phone gets the map at full size in one column, not shrunk to one
    // screen: icons alone to begin with, every tile big enough to tap, and
    // nothing wider than the window.
    await setMapControl(page, "Compact", true, { already: true });
    const drawn = await page.evaluate((selector) => {
      const svg = document.querySelector(selector)!;
      const box = svg.getBoundingClientRect();
      const tiles = [...svg.querySelectorAll("a[data-map-hit] rect")].map(
        (rect) => rect.getBoundingClientRect().width,
      );
      return {
        smallestTile: Math.min(...tiles),
        width: box.width,
        height: box.height,
        window: { width: window.innerWidth, height: window.innerHeight },
        sideways:
          document.documentElement.scrollWidth > window.innerWidth,
        windowScroll:
          document.documentElement.scrollHeight -
          document.documentElement.clientHeight,
        outside: [
          ...svg.querySelectorAll("rect, text, circle, path, line, image"),
        ]
          .map((node) => node.getBoundingClientRect())
          .filter(
            (at) =>
              (at.width > 0 || at.height > 0) &&
              (at.left < box.left - 1 || at.right > box.right + 1),
          )
          .map((at) => `${Math.round(at.left)}..${Math.round(at.right)}`),
      };
    }, MAP);
    expect(drawn.smallestTile).toBeGreaterThanOrEqual(36);
    expect(drawn.width).toBeLessThanOrEqual(drawn.window.width);
    expect(drawn.height).toBeGreaterThan(drawn.window.height);
    expect(drawn.sideways).toBe(false);
    // The page scrolls inside the app, and the window itself has nothing to
    // scroll: a key the map leaves to the browser must not find a blank
    // screen below the page.
    expect(drawn.windowScroll).toBeLessThanOrEqual(1);
    // Nothing is drawn past either side of the drawing, where it would be
    // cut off, and the page's last line ends above the navigation bar.
    expect(drawn.outside).toEqual([]);
    const foot = await page.evaluate(() => {
      // The app scrolls inside its shell, not the window.
      for (const scroller of [
        document.querySelector(".app-scroll-shell"),
        document.scrollingElement,
      ]) {
        if (scroller) scroller.scrollTop = scroller.scrollHeight;
      }
      const legend = document
        .querySelector('[aria-label="Legend"]')!
        .getBoundingClientRect();
      const bar = Number.parseFloat(
        getComputedStyle(document.documentElement).getPropertyValue(
          "--pulse-mobile-nav-height",
        ),
      );
      return {
        legendBottom: legend.bottom,
        barTop: window.innerHeight - (Number.isFinite(bar) ? bar : 0),
      };
    });
    expect(foot.legendBottom).toBeLessThanOrEqual(foot.barTop);

    const { name, tile: guest, href } = await pinGuest(page);
    // A tap scrolls the tile into view itself, and finds it again if the
    // live estate redraws the map in between. Scrolling first held on to
    // the node it found, and failed when a redraw replaced it.
    await guest.tap();
    await expect(page.getByText("Tap again to open")).toBeVisible();
    await expect(page.getByText(name).first()).toBeVisible();
    const card = page
      .locator('[data-tooltip="true"]')
      .filter({ hasText: "Tap again to open" });
    await expect(card).toBeVisible();
    expect(
      await card.evaluate((el) => el.scrollWidth - el.clientWidth),
    ).toBeLessThanOrEqual(1);
    await expect(page).toHaveURL(/\/map$/);

    const shell = page.locator(".app-scroll-shell");
    const offset = await shell.evaluate((element) => element.scrollTop);
    expect(offset).toBeGreaterThan(0);
    await guest.tap();
    await expect.poll(() => pathOf(page), { timeout: 30_000 }).toBe(href);
    await page.goBack();
    // WebKit can report an intersection ratio of zero for a visible SVG
    // anchor. Check what a tap at the centre of the tile would actually hit.
    await expect
      .poll(() =>
        guest.evaluate((anchor) => {
          const box = anchor.getBoundingClientRect();
          const hit = document.elementFromPoint(
            box.left + box.width / 2,
            box.top + box.height / 2,
          );
          return hit !== null && anchor.contains(hit);
        }),
      )
      .toBe(true);
    await expect
      .poll(async () => Math.abs((await shell.evaluate((el) => el.scrollTop)) - offset))
      .toBeLessThanOrEqual(2);

    const search = page.getByTestId("infrastructure-map-search");
    await search.fill(name);
    await guest.tap();
    await expect(page.getByText("Tap again to open")).toBeVisible();
    await guest.tap();
    await expect.poll(() => pathOf(page)).toBe(href);
    await page.goBack();
    await expect(search).toHaveValue(name);
    await expect(page).toHaveURL(/\/map$/);
    expect(await page.evaluate(() => JSON.stringify(history.state))).not.toContain(name);

    await page.goForward();
    await expect.poll(() => pathOf(page)).toBe(href);
    await openMapFromNavigation(page, "tap");
    await expect(search).toHaveValue("");
  });

  test("Back retraces phone inspectors and an explicit close leaves no extra step", async ({
    page,
  }, testInfo) => {
    test.skip(!isPhoneProject(testInfo.project.name), "Requires the narrow overlay");
    await asDevelopmentBuild(page);
    await page.goto("/proxmox/overview", { waitUntil: "domcontentloaded" });
    const previous = await openMapFromNavigation(page, "tap");
    await (await mapControl(page, "infrastructure-map-networks-summary")).tap();
    const drawer = page.getByTestId("infrastructure-map-drawer");
    const list = page.getByTestId("infrastructure-map-network-list");
    const detail = list.getByRole("button").first();
    const drawerSearch = page.getByTestId("infrastructure-map-drawer-search");
    const query = (await detail.innerText()).trim().split(/\s+/)[0];
    await drawerSearch.fill(query);
    await detail.tap();
    await expect(drawerSearch).toHaveValue("");
    await expect(list).toBeHidden();
    await expect(drawer).toBeVisible();
    await page.goBack();
    await expect(list).toBeVisible();
    await expect(drawerSearch).toHaveValue(query);
    await page.goBack();
    await expect(drawer).toBeHidden();
    await expect(
      page.getByTestId(
        (await insideSummary(page))
          ? "infrastructure-map-options"
          : "infrastructure-map-networks-summary",
      ),
    ).toBeFocused();
    await page.goForward();
    await expect(list).toBeVisible();
    await detail.tap();
    await drawer.getByRole("button", { name: "Filter map", exact: true }).tap();
    await expect(drawer).toBeHidden();
    await expect(page.getByTestId("infrastructure-map-filter-bar")).toBeVisible();
    await page.goBack();
    await expect.poll(() => pathOf(page)).toBe(previous);
  });

  test("search, attention filter, group drawer, and zoom controls work together", async ({
    page,
  }, testInfo) => {
    test.skip(
      isPhoneProject(testInfo.project.name),
      "Covered once, with a pointer",
    );
    await asDevelopmentBuild(page);
    await openMap(page);

    // Search filters across all resources and surfaces the count bar.
    const { name } = await pinGuest(page);
    const search = page.getByTestId("infrastructure-map-search");
    await search.fill(name);
    await expect(
      page.getByTestId("infrastructure-map-filter-bar"),
    ).toBeVisible();
    await expect(
      page
        .locator(`${MAP} [data-map-hit][aria-label^=${JSON.stringify(`${name},`)}]`)
        .first(),
    ).toBeVisible();
    await page.getByRole("button", { name: "Clear filters" }).click();
    await expect(
      page.getByTestId("infrastructure-map-filter-bar"),
    ).toBeHidden();

    // If the estate has items needing attention, the map can show only those.
    const only = "infrastructure-map-attention-filter";
    const needAttention = await page.getByTestId(only).count();
    if (needAttention > 0) {
      await expect(page.getByTestId(only)).toBeVisible();
      await setMapControl(page, only, true);
      await expect(
        page.getByTestId("infrastructure-map-filter-bar"),
      ).toContainText("Critical & Warning");
      await setMapControl(page, only, false);
    }

    // Opening a +N overflow tile (or group header) opens the searchable drawer
    // and Escape closes it cleanly.
    const overflowTile = page
      .locator(`${MAP} [data-map-hit][aria-label^="+"]`)
      .first();
    if ((await overflowTile.count()) > 0) {
      await overflowTile.click();
    } else {
      await page.locator(`${MAP} [data-map-inspect]`).first().click();
    }
    const drawer = page.getByTestId("infrastructure-map-drawer");
    await expect(drawer).toBeVisible();
    await expect(
      page.getByTestId("infrastructure-map-drawer-search"),
    ).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();

    // If the estate reports active live traffic, "What is busiest" opens the
    // Live traffic drawer, Filter map filters to active traffic, and Clear
    // filters returns to the full estate.
    const trafficSummary = await mapControl(page, "infrastructure-map-traffic-summary");
    if (await trafficSummary.isVisible()) {
      await trafficSummary.click();
      const trafficDrawer = page.getByTestId("infrastructure-map-drawer");
      await expect(trafficDrawer).toBeVisible();
      await expect(
        trafficDrawer.getByRole("heading", { name: "Live traffic" }),
      ).toBeVisible();
      const filterMapButton = trafficDrawer.getByRole("button", {
        name: "Filter map",
      });
      if (await filterMapButton.isVisible()) {
        await filterMapButton.click();
        await expect(trafficDrawer).toBeHidden();
        await expect(
          page.getByTestId("infrastructure-map-filter-bar"),
        ).toContainText("Active traffic");
        await page.getByRole("button", { name: "Clear filters" }).click();
        await expect(
          page.getByTestId("infrastructure-map-filter-bar"),
        ).toBeHidden();
      } else {
        await page.keyboard.press("Escape");
        await expect(trafficDrawer).toBeHidden();
      }
    }

    // Live traffic starts active, toggles cleanly off and back on.
    await setMapControl(page, "infrastructure-map-live-traffic", true, {
      already: true,
    });
    await expect(
      page.getByTestId("infrastructure-map-legend-traffic"),
    ).toBeVisible();
    await setMapControl(page, "infrastructure-map-live-traffic", false);
    await expect(
      page.getByTestId("infrastructure-map-legend-traffic"),
    ).toBeHidden();
    await setMapControl(page, "infrastructure-map-live-traffic", true);
    await expect(
      page.getByTestId("infrastructure-map-legend-traffic"),
    ).toBeVisible();

    // Layout switcher toggles cleanly between By host and By role.
    const layoutToggle = page.getByTestId("infrastructure-map-layout");
    await expect(layoutToggle).toBeVisible();
    await layoutToggle.getByRole("button", { name: "By role" }).click();
    await expect(page.locator(MAP)).toBeVisible();
    await layoutToggle.getByRole("button", { name: "By host" }).click();
    await expect(page.locator(MAP)).toBeVisible();

    // If anything is published, its list opens the searchable drawer.
    const exposedPill = await mapControl(page, "infrastructure-map-exposed-summary");
    if (await exposedPill.isVisible()) {
      await exposedPill.click();
      const exposedDrawer = page.getByTestId("infrastructure-map-drawer");
      await expect(exposedDrawer).toBeVisible();
      await expect(
        exposedDrawer.getByRole("heading", { name: "Published & routed" }),
      ).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(exposedDrawer).toBeHidden();
    }
    await closeMapOptions(page);

    // Zoom controls step cleanly and Fit resets to 100%.
    const zoomReset = page.getByTestId("infrastructure-map-zoom-reset");
    await expect(zoomReset).toHaveAttribute(
      "aria-description",
      "Current zoom 100%",
    );
    const zoomIn = page.getByRole("button", { name: "Zoom in" });
    const beforeZoom = await zoomIn.boundingBox();
    await zoomIn.click();
    await expect(zoomReset).toHaveText("Fit 125%");
    expect(await zoomIn.boundingBox()).toEqual(beforeZoom);
    await page.getByRole("button", { name: "Fit", exact: true }).click();
    await expect(zoomReset).toHaveAttribute(
      "aria-description",
      "Current zoom 100%",
    );
  });

  test("switches between By host and By role, inspects the networks drawer, and handles keyboard shortcuts", async ({
    page,
  }, testInfo) => {
    test.skip(
      isPhoneProject(testInfo.project.name),
      "Covered once, with a pointer",
    );
    await asDevelopmentBuild(page);
    await openMap(page);

    // By host is the default layout, and switching to By role persists across reload.
    const layoutGroup = page.getByTestId("infrastructure-map-layout");
    const byHost = layoutGroup.getByRole("button", { name: "By host" });
    const byRole = layoutGroup.getByRole("button", { name: "By role" });
    await expect(byHost).toHaveAttribute("aria-pressed", "true");
    await byRole.click();
    await expect(byRole).toHaveAttribute("aria-pressed", "true");

    await page.reload({ waitUntil: "domcontentloaded" });
    await expect(page.locator(TILE).first()).toBeVisible({ timeout: 60_000 });
    await expect(
      page
        .getByTestId("infrastructure-map-layout")
        .getByRole("button", { name: "By role" }),
    ).toHaveAttribute("aria-pressed", "true");

    await page
      .getByTestId("infrastructure-map-layout")
      .getByRole("button", { name: "By host" })
      .click();
    await expect(
      page
        .getByTestId("infrastructure-map-layout")
        .getByRole("button", { name: "By host" }),
    ).toHaveAttribute("aria-pressed", "true");

    // Networks opens the list of every network, and Filter narrows the map to
    // one of them. The demo estate always has several networks.
    const networksSummary = await mapControl(
      page,
      "infrastructure-map-networks-summary",
    );
    await expect(networksSummary).toBeVisible();
    await networksSummary.click();
    const drawer = page.getByTestId("infrastructure-map-drawer");
    await expect(
      drawer.getByRole("heading", { name: "Networks", exact: true }),
    ).toBeVisible();
    const list = drawer.getByTestId("infrastructure-map-network-list");
    await list.getByRole("button").first().click();
    const back = drawer.getByRole("button", { name: "All networks" });
    await expect(back).toBeVisible();
    // A long list must scroll to the final member without having to move
    // the surrounding page to reveal the bottom of the docked drawer.
    await expect
      .poll(() =>
        drawer.evaluate((el) => el.getBoundingClientRect().bottom - innerHeight),
      )
      .toBeLessThanOrEqual(1);
    await back.click();
    await list.getByRole("button", { name: /^Filter map by / }).first().click();
    await expect(drawer).toBeHidden();
    const filterBar = page.getByTestId("infrastructure-map-filter-bar");
    await expect(filterBar).toBeVisible();
    await page.getByRole("button", { name: "Clear filters" }).click();
    await expect(filterBar).toBeHidden();

    // / focuses search, Escape clears it, and + and 0 zoom.
    const search = page.getByTestId("infrastructure-map-search");
    await page.keyboard.press("/");
    await expect(search).toBeFocused();
    await page.keyboard.type("zz");
    await expect(search).toHaveValue("zz");
    await page.keyboard.press("Escape");
    await expect(search).toHaveValue("");

    // Zoom keys belong to the map, so leave the search box first.
    await search.blur();
    await expect(search).not.toBeFocused();
    const zoomReset = page.getByTestId("infrastructure-map-zoom-reset");
    await expect(zoomReset).toHaveAttribute(
      "aria-description",
      "Current zoom 100%",
    );
    await page.keyboard.press("+");
    await expect(zoomReset).toHaveText("Fit 125%");
    await page.keyboard.press("0");
    await expect(zoomReset).toHaveAttribute(
      "aria-description",
      "Current zoom 100%",
    );
  });

  test("offers to add a check for an unmonitored gateway only where availability settings are granted", async ({
    page,
  }, testInfo) => {
    test.skip(
      isPhoneProject(testInfo.project.name),
      "Covered once, with a pointer",
    );
    await asDevelopmentBuild(page);
    await openMap(page);

    // Granted, so there is a link to withhold below.
    const offer = page.locator(
      `${MAP} a[data-map-hit][aria-label$="add a check"]`,
    );
    await expect(offer.first()).toBeVisible();
    const gateway = ((await offer.first().getAttribute("aria-label")) ?? "")
      .replace(/, add a check$/, "");

    await page.route("**/api/security/status", async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({
        response,
        json: {
          ...body,
          settingsCapabilities: {
            ...body.settingsCapabilities,
            availabilityRead: false,
          },
        },
      });
    });
    await openMap(page);

    // The same gateway is still drawn. It is just not a way to Settings.
    await expect(
      page.locator(`${MAP} [data-map-hit][aria-label=${JSON.stringify(gateway)}]`),
    ).toBeVisible();
    await expect(offer).toHaveCount(0);
  });

  test("the guide opens from the map in a development build", async ({
    page,
  }, testInfo) => {
    test.skip(
      isPhoneProject(testInfo.project.name),
      "Covered once, with a pointer",
    );
    await asDevelopmentBuild(page);
    await openMap(page);

    await page.getByRole("link", { name: "How the map works" }).click();
    await expect(page).toHaveURL(/\/docs\/MAP$/);
    await expect(
      page.getByRole("heading", {
        level: 1,
        name: "See everything on one map",
      }),
    ).toBeVisible({ timeout: 30_000 });
  });
});
