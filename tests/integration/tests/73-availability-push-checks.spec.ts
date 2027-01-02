import { expect, test, type Page } from "@playwright/test";

import { buildShowsFeature } from "./feature-release";
import { ensureAuthenticated, finishLoadingBeforeLeaving } from "./helpers";

const FEATURE = "availabilityPushChecks";

async function openAddCheck(page: Page) {
  await page.goto("/availability", { waitUntil: "domcontentloaded" });
  await page
    .locator(
      '[data-testid="availability-posture-add-button"], [data-testid="availability-add-check-button"]',
    )
    .first()
    .click({ timeout: 60_000 });
  const dialog = page.getByRole("dialog").first();
  await expect(dialog.getByLabel("Preset")).toBeVisible();
  return dialog;
}

test.describe("Availability push checks", () => {
  test.beforeEach(async ({ page }) => {
    await ensureAuthenticated(page);
  });

  test("offers push checks and their guide only in a build that shows them", async ({
    page,
  }) => {
    const count = (await buildShowsFeature(page, FEATURE)) ? 1 : 0;

    const dialog = await openAddCheck(page);
    await expect(dialog.locator('option[value="push-job"]')).toHaveCount(count);
    await expect(dialog.locator('option[value="push"]')).toHaveCount(count);

    await finishLoadingBeforeLeaving(page);
    await page.goto("/docs/PUSH_CHECKS", { waitUntil: "domcontentloaded" });
    await expect(
      count
        ? page.getByRole("heading", { name: "Push checks", exact: true })
        : page.getByText(
            "That document is not part of this installation's shipped documentation set.",
          ),
    ).toBeVisible({ timeout: 30_000 });
  });

  test("shows a new check's Ping URL and replaces it after confirmation", async ({
    page,
  }) => {
    // Mark the page as a development build, and answer the two writes here: a
    // server that holds push checks back refuses to create one.
    await page.route("**/api/version", async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        json: { ...(await response.json()), featureReleaseTestBuild: true },
      });
    });
    let target: Record<string, unknown> = {};
    const withToken = (token: string) => ({
      ...target,
      push: { ...(target.push as object), token },
    });
    await page.route("**/api/availability-targets", async (route) => {
      if (route.request().method() !== "POST") return route.continue();
      target = {
        ...route.request().postDataJSON(),
        id: "e2e-push",
        enabled: true,
      };
      await route.fulfill({ status: 201, json: withToken("e2eFirstToken") });
    });
    await page.route(
      "**/api/availability-targets/e2e-push/rotate-push-token",
      (route) => route.fulfill({ json: withToken("e2eSecondToken") }),
    );

    const dialog = await openAddCheck(page);
    await dialog.getByLabel("Preset").selectOption("push-job");
    await dialog.getByLabel("Name").fill("Nightly backup");
    const push = dialog.getByTestId("availability-push-config");
    await push.getByLabel("Schedule type").selectOption("cron");
    await push.getByLabel(/Cron expression/).fill("0 3 * * *");
    await dialog
      .getByRole("button", { name: "Add service/device check" })
      .click();

    const pingUrl = push.getByLabel("Ping URL");
    await expect(pingUrl).toHaveValue(/\/api\/push\/e2eFirstToken$/);
    expect(target).toMatchObject({
      protocol: "push",
      failureThreshold: 1,
      push: { scheduleType: "cron", cronExpression: "0 3 * * *" },
    });

    await push.getByRole("button", { name: "Rotate URL" }).click();
    await expect(push.getByText(/will receive 404/)).toBeVisible();
    await expect(pingUrl).toHaveValue(/e2eFirstToken$/);
    await push.getByRole("button", { name: "Confirm rotate URL" }).click();
    await expect(pingUrl).toHaveValue(/\/api\/push\/e2eSecondToken$/);

    const overflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(2);
  });
});
