import fs from "node:fs";
import { expect, test } from "@playwright/test";
import { buildShowsFeature } from "./feature-release";
import { createAuthenticatedStorageState } from "./helpers";

const path = "/alerts/thresholds";
const label = "Package updates per machine";

test.use({
  storageState: async ({ browser }, use, testInfo) => {
    const storage = testInfo.outputPath("package-alert-auth.json");
    try {
      await createAuthenticatedStorageState(browser, storage);
      await use(storage);
    } finally {
      fs.rmSync(storage, { force: true });
    }
  },
});

// The shell keeps polling the routes the last test answers. A request still in
// a handler when that test ends would otherwise fail a test that has passed.
test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: "ignoreErrors" });
});

test("only Preview builds offer the package rule in alert settings", async ({
  page,
}) => {
  await page.goto(path);
  await expect(
    page.getByRole("button", { name: "Configure policies" }),
  ).toBeVisible();
  const count = (await buildShowsFeature(page, "softwareUpdates")) ? 1 : 0;
  await expect(page.getByRole("combobox", { name: label })).toHaveCount(count);
  await expect(page.locator("#package-updates")).toHaveCount(count);
});

test("a policy editor can save, reload and disable package alerts without installing an agent", async ({
  page,
}) => {
  await page.route("**/api/version", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: { ...(await response.json()), featureReleaseTestBuild: true },
    });
  });
  await page.route("**/api/security/status*", async (route) => {
    const response = await route.fetch();
    const status = await response.json();
    await route.fulfill({
      response,
      json: {
        ...status,
        settingsCapabilities: {
          ...status.settingsCapabilities,
          infrastructureRead: false,
          alertPolicyWrite: true,
        },
      },
    });
  });
  let minimum = 0;
  let security = false;
  const saved: number[] = [];
  await page.route("**/api/alerts/config*", async (route) => {
    const req = route.request();
    if (req.method() === "PUT") {
      const update = req.postDataJSON();
      minimum = update.packageUpdateMinimum;
      security = update.securityUpdateAlerts;
      saved.push(minimum);
      await route.fulfill({ json: { success: true } });
      return;
    }
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: { ...(await response.json()), packageUpdateMinimum: minimum, securityUpdateAlerts: security },
    });
  });
  await page.goto("/software-updates");
  await page.getByRole("button", { name: "Setup guide" }).click();
  const guide = page.getByRole("dialog", { name: "Update checks" });
  await guide.getByRole("button", { name: "Machines", exact: true }).click();
  await expect(
    guide.getByRole("link", { name: "Linux agent setup" }),
  ).toHaveCount(0);
  await guide.getByRole("link", { name: "Configure package alerts" }).click();
  const rule = page.getByRole("combobox", { name: label });
  await expect(rule).toHaveValue("0");
  await expect(rule).toBeEnabled();
  await expect(rule).toBeInViewport();
  const save = page.getByRole("button", { name: "Save Changes", exact: true });
  await rule.selectOption("1");
  await page.getByRole("button", { name: "Discard", exact: true }).click();
  await expect(rule).toHaveValue("0");
  await expect(
    page.getByText("Changes discarded", { exact: true }),
  ).toBeVisible();
  // The confirmation must leave Save reachable even while the pointer
  // remains over the previous location of the Discard button.
  for (const value of ["5", "0"]) {
    await rule.selectOption(value);
    await save.click();
    await expect.poll(() => minimum).toBe(Number(value));
    await expect(save).toBeHidden();
    await page.reload();
    await expect(rule).toHaveValue(value);
  }
  expect(saved).toEqual([5, 0]);
  const urgent = page.getByRole("checkbox", { name: "Any security update" });
  await expect(urgent).not.toBeChecked();
  await urgent.check();
  await save.click();
  await expect.poll(() => security).toBe(true);
  await expect(save).toBeHidden();
  await page.reload();
  await expect(urgent).toBeChecked();
});
