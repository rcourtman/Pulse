import fs from "node:fs";
import { expect, test } from "@playwright/test";
import { createAuthenticatedStorageState } from "./helpers";

const path = "/software-updates";
const name = "Software updates";

test.use({
  storageState: async ({ browser }, use, testInfo) => {
    const storage = testInfo.outputPath("software-updates-auth.json");
    try {
      await createAuthenticatedStorageState(browser, storage);
      await use(storage);
    } finally {
      fs.rmSync(storage, { force: true });
    }
  },
});

test("release builds have no software updates entry, page or title", async ({
  page,
}) => {
  await page.goto(path);
  await expect(
    page.getByRole("heading", { name: "Page not found" }),
  ).toBeVisible();
  await expect(page.getByRole("link", { name })).toHaveCount(0);
  await expect(page.getByRole("heading", { name })).toHaveCount(0);
  await expect(page).not.toHaveTitle(/Software updates/);
  await expect(page.getByText("How to allow or stop APT checks")).toHaveCount(
    0,
  );
  await page.goto("/");
  await expect(
    page.getByRole("link", { name: "Map", exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("link", { name })).toHaveCount(0);
});

test("development builds open software updates from the header and on reload", async ({
  page,
}) => {
  const version = await (await page.request.get("/api/version")).json();
  await page.route("**/api/version", async (route) => {
    await route.fulfill({
      json: { ...version, featureReleaseTestBuild: true },
    });
  });
  const checkedAt = new Date().toISOString();
  const base = {
    platformId: "lab",
    platformType: "generic",
    sourceType: "agent",
    status: "online",
    lastSeen: Date.now(),
    type: "agent",
  };
  const data = [
    { ...base, id: "quiet", name: "Quiet", displayName: "Quiet", agent: {} },
    {
      ...base,
      id: "gateway",
      name: "Gateway",
      displayName: "Gateway",
      agent: {
        packageUpdates: {
          supported: true,
          manager: "apt",
          pendingCount: 3,
          checkedAt,
          rebootRequired: true,
          packages: [
            {
              name: "openssl",
              installedVersion: "1.0",
              availableVersion: "1.1",
            },
          ],
        },
      },
      proxmox: {
        pendingUpdates: 3,
        pendingUpdatesStatus: "checked",
        pendingUpdatesCheckedAt: checkedAt,
      },
    },
    {
      ...base,
      id: "store",
      name: "Archive",
      displayName: "Archive",
      agent: {
        packageUpdates: {
          supported: true,
          pendingCount: 0,
          checkedAt,
          error: "failed",
        },
      },
    },
    {
      ...base,
      id: "web",
      type: "app-container",
      name: "Web service",
      displayName: "Web service",
      docker: {
        image: "web:stable",
        updateStatus: {
          lastChecked: checkedAt,
          updateAvailable: true,
          currentDigest: "sha256:" + "a".repeat(64),
          latestDigest: "sha256:" + "b".repeat(64),
        },
      },
    },
  ];
  // Keep the fixture authoritative over the live WebSocket snapshot.
  await page.routeWebSocket("**/ws*", () => {});
  await page.route("**/api/resources**", async (route) => {
    if (new URL(route.request().url()).pathname !== "/api/resources")
      return route.continue();
    await route.fulfill({ json: { data, total: data.length } });
  });
  await page.goto("/");
  const entry = page.getByRole("link", { name, exact: true });
  await expect(entry).toBeVisible();
  await entry.focus();
  await entry.press("Enter");
  await expect(page).toHaveURL(/\/software-updates$/);
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
  await expect(page).toHaveTitle(/Software updates/);
  const permission = page.getByText("How to allow or stop APT checks");
  const grant = page.getByText("PULSE_ENABLE_APT_UPDATE_CHECKS=true", {
    exact: true,
  });
  await expect(grant).toBeHidden();
  await permission.focus();
  await permission.press("Enter");
  await expect(grant).toBeVisible();
  await expect(
    page.getByText("PULSE_ENABLE_APT_UPDATE_CHECKS=false", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("apt-get -s -o Debug::NoLocking=1 upgrade", { exact: true }),
  ).toBeVisible();
  await permission.press("Space");
  await expect(grant).toBeHidden();
  await expect(permission).toBeFocused();
  const gateway = page.getByRole("button", { name: /Gateway/ });
  await expect(gateway).toContainText("3 packages");
  await gateway.press("Enter");
  await expect(page.getByText("openssl", { exact: true })).toBeVisible();
  await expect(
    page.getByText(/Version details unavailable for 2 packages/),
  ).toBeVisible();
  await gateway.press("Space");
  await expect(gateway).toHaveAttribute("aria-expanded", "false");
  await page.getByRole("button", { name: /Needs checking/ }).click();
  await expect(page.getByRole("button", { name: /Quiet/ })).toContainText(
    "No package report from an agent",
  );
  await expect(page.getByRole("button", { name: /Archive/ })).toContainText(
    "Package check failed",
  );
  await expect(gateway).toHaveCount(0);
  await page.getByRole("searchbox", { name: /Search systems/ }).fill("openssl");
  await page.getByRole("button", { name: "Clear filters" }).click();
  await page.getByRole("button", { name: /Web service/ }).click();
  await expect(page.getByText("web:stable")).toBeVisible();
  await expect(page.getByText(/Available digest/)).toBeVisible();
  await expect
    .poll(() =>
      page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    )
    .toBe(true);
  await page.reload();
  await expect(entry).toHaveAttribute("aria-current", "page");
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
});
