import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test as base, type Page } from "@playwright/test";

import { createAuthenticatedStorageState } from "./helpers";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

// Cloud Companion is staged through frontend-modern/src/utils/featureReleases.json:
//   - the build under test, exactly as it would ship, shows Cloud Companion only
//     when the release list allows it for that build channel;
//   - a development build marks its own page via `featureReleaseTestBuild: true`
//     on `/api/version` so the Stage 3 journeys run against the production bundle.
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
const COMPANION_STAGE = featureReleases.cloudCompanion?.stage;
const TEST_BUILD_FIELD = "featureReleaseTestBuild";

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
        `cloud-companion-${workerInfo.project.name}.json`,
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

async function withRelayEntitlement(page: Page, entitled = true) {
  await page.route("**/api/license/runtime-capabilities", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      json: {
        capabilities: entitled ? ["relay"] : [],
        limits: [],
        hosted_mode: false,
        runtime: entitled
          ? { build: "pro", label: "Pulse Pro runtime" }
          : { build: "community", label: "Pulse Community runtime" },
        blocked_capabilities: [],
      },
    });
  });
}

async function withSettingsCapabilitiesOverride(
  page: Page,
  overrides: Record<string, boolean>,
) {
  await page.route("**/api/security/status", async (route) => {
    const response = await route.fetch();
    const body = (await response.json()) as Record<string, unknown>;
    const existing =
      (body.settingsCapabilities as Record<string, boolean> | undefined) ?? {};
    await route.fulfill({
      response,
      json: {
        ...body,
        settingsCapabilities: {
          ...existing,
          ...overrides,
        },
      },
    });
  });
}

async function assertNoHorizontalOverflow(page: Page) {
  const metrics = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    innerWidth: window.innerWidth,
  }));
  expect(metrics.scrollWidth).toBeLessThanOrEqual(metrics.innerWidth + 1);
}

const isPhoneProject = (name: string) => name.startsWith("mobile-");

test.describe("Hosted Cloud Companion", () => {
  test.setTimeout(120_000);

  test.afterEach(async ({ page }) => {
    await page.unrouteAll({ behavior: "ignoreErrors" });
  });

  test("the build under test shows Cloud Companion only when the release list allows it", async ({
    page,
  }) => {
    expect(["build", "preview", "released"]).toContain(COMPANION_STAGE);

    const version = (await (
      await page.request.get("/api/version")
    ).json()) as Record<string, unknown>;
    expect(version[TEST_BUILD_FIELD]).toBeUndefined();

    const shown =
      COMPANION_STAGE === "released" ||
      (COMPANION_STAGE === "preview" && version.featurePreview === true);

    if (shown) {
      await page.goto("/settings/system-cloud-companion", {
        waitUntil: "domcontentloaded",
      });
      await expect(
        page.getByRole("heading", { name: /Cloud Companion/i }).first(),
      ).toBeVisible({ timeout: 30_000 });
      const previewTag = page
        .locator("[data-settings-panel]")
        .getByText("Preview", { exact: true });
      await expect(previewTag).toHaveCount(
        COMPANION_STAGE === "preview" ? 1 : 0,
      );
      await expect(
        page.getByRole("link", { name: "How Cloud Companion works" }),
      ).toHaveAttribute("href", "/docs/CLOUD_COMPANION");
      await page.goto("/docs/CLOUD_COMPANION", {
        waitUntil: "domcontentloaded",
      });
      await expect(
        page.getByRole("heading", { level: 1, name: "Hosted Cloud Companion" }),
      ).toBeVisible({ timeout: 30_000 });
      return;
    }

    await page.goto("/settings/system-general", {
      waitUntil: "domcontentloaded",
    });
    await expect(
      page.getByRole("heading", { name: /General/i }).first(),
    ).toBeVisible({ timeout: 30_000 });
    await expect(
      page.getByRole("button", { name: "Cloud Companion" }),
    ).toHaveCount(0);

    await page.goto("/settings/system-cloud-companion", {
      waitUntil: "domcontentloaded",
    });
    await expect(page).not.toHaveURL(/\/settings\/system-cloud-companion$/, {
      timeout: 30_000,
    });
    await expect(page.getByText("Hosted Cloud Companion")).toHaveCount(0);
    await expect(page.getByText("Off-Site Dead-Man Watchdog")).toHaveCount(0);

    // Its guide is not part of what a stable build ships.
    await page.goto("/docs/CLOUD_COMPANION", {
      waitUntil: "domcontentloaded",
    });
    await expect(
      page.getByText(
        "That document is not part of this installation's shipped documentation set.",
      ),
    ).toBeVisible({ timeout: 30_000 });

    // The docs index does not point to it while held in preview.
    await page.goto("/docs/README", { waitUntil: "domcontentloaded" });
    await expect(page.locator("h2").first()).toBeVisible({ timeout: 30_000 });
    await expect(page.locator('a[href*="/docs/CLOUD_COMPANION"]')).toHaveCount(
      0,
    );
  });

  test("Community installs see a calm locked preview and working guide link without calling companion endpoints", async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    const companionRequests: string[] = [];
    page.on("pageerror", (err) => pageErrors.push(err.message));
    page.on("request", (req) => {
      if (req.url().includes("/api/settings/companion")) {
        companionRequests.push(`${req.method()} ${req.url()}`);
      }
    });

    await asDevelopmentBuild(page);
    // The shared mock estate can have relay access. Exercise Community
    // explicitly and leave companion endpoints unmocked to detect any call.
    await withRelayEntitlement(page, false);
    await page.goto("/settings/system-cloud-companion", {
      waitUntil: "domcontentloaded",
    });

    await expect(page.getByText("Hosted Cloud Companion")).toBeVisible({
      timeout: 30_000,
    });
    const guideLink = page.getByRole("link", {
      name: "How Cloud Companion works",
    });
    await expect(guideLink).toBeVisible();
    await expect(guideLink).toHaveAttribute("href", "/docs/CLOUD_COMPANION");
    await expect(page.getByRole("link", { name: "View plans" })).toBeVisible();
    await expect(page.getByText("Off-Site Dead-Man Watchdog")).toHaveCount(0);
    expect(companionRequests).toEqual([]);
    await assertNoHorizontalOverflow(page);

    await guideLink.click();
    await expect(page).toHaveURL(/\/docs\/CLOUD_COMPANION$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Hosted Cloud Companion" }),
    ).toBeVisible({ timeout: 30_000 });
    await expect(
      page.getByRole("heading", {
        level: 2,
        name: "Set up the off-site dead-man watchdog",
      }),
    ).toBeVisible();
    await assertNoHorizontalOverflow(page);
    expect(pageErrors).toEqual([]);
  });

  test("non-admin accounts without relayRead cannot reach Cloud Companion", async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    page.on("pageerror", (err) => pageErrors.push(err.message));
    await asDevelopmentBuild(page);
    await withRelayEntitlement(page);

    await withSettingsCapabilitiesOverride(page, {
      relayRead: false,
      relayWrite: false,
    });
    await page.goto("/settings/system-cloud-companion", {
      waitUntil: "domcontentloaded",
    });
    await expect(page).not.toHaveURL(/\/settings\/system-cloud-companion$/, {
      timeout: 30_000,
    });
    await expect(page.getByText("Off-Site Dead-Man Watchdog")).toHaveCount(0);

    await expect(page.locator("[data-settings-content]")).toBeVisible();
    expect(pageErrors).toEqual([]);
  });

  test("read-only accounts cannot mutate Cloud Companion", async ({ page }) => {
    const pageErrors: string[] = [];
    page.on("pageerror", (err) => pageErrors.push(err.message));
    await asDevelopmentBuild(page);
    await withRelayEntitlement(page);
    await withSettingsCapabilitiesOverride(page, {
      relayRead: true,
      relayWrite: false,
    });
    await page.route("**/api/settings/companion", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        json: {
          watchdog_enabled: true,
          grace_seconds: 300,
          webhook_configured: true,
          webhook_host: "ntfy.sh",
          webhook_format: "ntfy",
          instance_label: "Shared Cluster",
          browser_remote_enabled: true,
          browser_token_active: true,
          tunnel_enabled: true,
          tunnel_connected: true,
          instance_id: "relay_readonly01",
        },
      });
    });

    await page.goto("/settings/system-cloud-companion", {
      waitUntil: "domcontentloaded",
    });
    await expect(
      page.getByText("Cloud Companion settings are read-only for this account."),
    ).toBeVisible({ timeout: 30_000 });
    await expect(
      page.getByRole("button", { name: "Save Cloud Companion settings" }),
    ).toBeDisabled();
    await expect(
      page.getByRole("button", { name: "Send off-site test alert" }),
    ).toBeDisabled();
    await expect(
      page.getByRole("button", { name: "Generate remote access link" }),
    ).toBeDisabled();
    await expect(
      page.getByRole("button", { name: "Revoke active link" }),
    ).toBeDisabled();
    expect(pageErrors).toEqual([]);
  });

  test("entitled admins can recover from load errors, configure watchdog, send test alerts, and manage remote links across themes", async ({
    page,
  }, testInfo) => {
    const pageErrors: string[] = [];
    page.on("pageerror", (err) => pageErrors.push(err.message));

    await asDevelopmentBuild(page);
    await withRelayEntitlement(page);

    let initialLoadFailed = false;
    let companionState = {
      watchdog_enabled: false,
      grace_seconds: 300,
      webhook_configured: false,
      webhook_host: "",
      webhook_format: "generic",
      instance_label: "",
      browser_remote_enabled: false,
      browser_token_active: false,
      tunnel_enabled: false,
      tunnel_connected: false,
      instance_id: "",
      remote_base_url: "",
    };

    await page.route("**/api/settings/companion/test-alert", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        json: {
          status: "queued",
          message: "Off-site test alert dispatched.",
        },
      });
    });

    await page.route(
      "**/api/settings/companion/browser-token",
      async (route) => {
        if (route.request().method() === "POST") {
          companionState = {
            ...companionState,
            browser_token_active: true,
          };
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            json: {
              token: "e2e-stage3-token-123456",
              expires_at: 1800000000,
              remote_base_url:
                "https://relay.pulserelay.pro/remote/relay_stage3/",
              remote_url:
                "https://relay.pulserelay.pro/remote/relay_stage3/_companion/auth?token=e2e-stage3-token-123456",
            },
          });
          return;
        }
        if (route.request().method() === "DELETE") {
          companionState = {
            ...companionState,
            browser_token_active: false,
          };
          await route.fulfill({
            status: 200,
            contentType: "application/json",
            json: companionState,
          });
          return;
        }
        await route.continue();
      },
    );

    await page.route("**/api/settings/companion", async (route) => {
      if (route.request().method() === "GET") {
        if (!initialLoadFailed) {
          initialLoadFailed = true;
          await route.fulfill({
            status: 503,
            contentType: "text/plain",
            body: "companion store temporarily unavailable",
          });
          return;
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          json: companionState,
        });
        return;
      }

      if (route.request().method() === "PUT") {
        const payload = route.request().postDataJSON() as Record<
          string,
          unknown
        >;
        if (
          typeof payload.webhook_url === "string" &&
          payload.webhook_url.startsWith("http://")
        ) {
          await route.fulfill({
            status: 400,
            contentType: "text/plain",
            body: "off-site webhook URL must use https",
          });
          return;
        }
        const clearWebhook = payload.clear_webhook === true;
        const webhookUrl =
          typeof payload.webhook_url === "string"
            ? payload.webhook_url.trim()
            : "";
        const webhookConfigured = clearWebhook
          ? false
          : webhookUrl.length > 0 || companionState.webhook_configured;
        const webhookHost = clearWebhook
          ? ""
          : webhookUrl
            ? new URL(webhookUrl).host
            : companionState.webhook_host;
        const watchdogEnabled = Boolean(payload.watchdog_enabled);
        const browserRemoteEnabled = Boolean(payload.browser_remote_enabled);
        const tunnelEnabled = watchdogEnabled || browserRemoteEnabled;

        companionState = {
          ...companionState,
          watchdog_enabled: watchdogEnabled,
          grace_seconds: Number(payload.grace_seconds || 300),
          webhook_configured: webhookConfigured,
          webhook_host: webhookHost,
          webhook_format: String(payload.webhook_format || "generic"),
          instance_label: String(payload.instance_label || ""),
          browser_remote_enabled: browserRemoteEnabled,
          tunnel_enabled: tunnelEnabled,
          tunnel_connected: tunnelEnabled,
          instance_id: tunnelEnabled ? "relay_stage3" : "",
          remote_base_url: tunnelEnabled
            ? "https://relay.pulserelay.pro/remote/relay_stage3/"
            : "",
        };

        await route.fulfill({
          status: 200,
          contentType: "application/json",
          json: companionState,
        });
        return;
      }

      await route.continue();
    });

    await page.goto("/settings/system-cloud-companion", {
      waitUntil: "domcontentloaded",
    });

    // 1. Initial load failure protects against blank-form overwrites and offers Retry.
    await expect(
      page.getByText("Cloud Companion settings are currently unavailable"),
    ).toBeVisible({ timeout: 30_000 });
    await expect(
      page.getByRole("button", { name: "Save Cloud Companion settings" }),
    ).toHaveCount(0);

    await page.getByRole("button", { name: "Retry" }).click();

    // 2. Empty/first-run state loads cleanly with actions appropriately disabled.
    await expect(
      page.getByText("Cloud Companion tunnel inactive"),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Send off-site test alert" }),
    ).toBeDisabled();
    await expect(
      page.getByRole("button", { name: "Generate remote access link" }),
    ).toBeDisabled();

    // 3. Invalid non-HTTPS webhook surfaces a danger alert.
    const watchdogToggle = page.getByRole("button", {
      name: "Enable off-site outage watchdog",
    });
    await watchdogToggle.click();
    await page
      .getByLabel("Off-site HTTPS webhook URL")
      .fill("http://insecure.example.com/hook");
    await page
      .getByRole("button", { name: "Save Cloud Companion settings" })
      .click();
    await expect(page.getByRole("alert")).toContainText(
      "off-site webhook URL must use https",
    );

    // 4. Valid save activates watchdog, remote access, and tunnel status.
    await page
      .getByLabel("Offline grace window")
      .selectOption("900");
    await page
      .getByLabel("Webhook payload format")
      .selectOption("ntfy");
    await page.getByLabel("Instance label").fill("Office PVE");
    await page
      .getByLabel("Off-site HTTPS webhook URL")
      .fill("https://ntfy.sh/stage3-homelab");
    await page
      .getByRole("button", { name: "Allow authenticated browser remote access" })
      .click();
    await page
      .getByRole("button", { name: "Save Cloud Companion settings" })
      .click();

    await expect(
      page.getByText("Cloud Companion settings saved."),
    ).toBeVisible();
    await expect(
      page.getByText("Connected to Cloud Companion relay"),
    ).toBeVisible();
    await expect(page.getByText("ntfy.sh")).toBeVisible();

    // 5. Off-site test alert dispatches cleanly.
    const testAlertButton = page.getByRole("button", {
      name: "Send off-site test alert",
    });
    await expect(testAlertButton).toBeEnabled();
    await testAlertButton.click();
    await expect(
      page.getByText("Off-site test alert dispatched."),
    ).toBeVisible();

    // 6. One-time remote link generation and immediate revocation.
    await page
      .getByRole("button", { name: "Generate remote access link" })
      .click();
    await expect(
      page.getByText(
        "https://relay.pulserelay.pro/remote/relay_stage3/_companion/auth?token=e2e-stage3-token-123456",
      ),
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "Open remote dashboard" }),
    ).toHaveAttribute(
      "href",
      "https://relay.pulserelay.pro/remote/relay_stage3/_companion/auth?token=e2e-stage3-token-123456",
    );
    await page.getByRole("button", { name: "Revoke active link" }).click();
    await expect(
      page.getByText("Active browser remote access link revoked."),
    ).toBeVisible();
    await expect(
      page.getByText("One-time remote access link (shown once)"),
    ).toHaveCount(0);

    // 7. Remove saved webhook clears stored destination host.
    await page.getByRole("button", { name: "Remove saved webhook" }).click();
    await expect(
      page.getByText("Saved webhook removed and off-site watchdog paused."),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Remove saved webhook" }),
    ).toHaveCount(0);

    // 8. Keyboard interaction check on desktop: Space toggles watchdog switch cleanly.
    if (!isPhoneProject(testInfo.project.name)) {
      const beforePressed = await watchdogToggle.getAttribute("aria-pressed");
      await watchdogToggle.focus();
      await page.keyboard.press("Space");
      await expect(watchdogToggle).toHaveAttribute(
        "aria-pressed",
        beforePressed === "true" ? "false" : "true",
      );
    }

    // 9. Dark and light themes both keep layout overflow-free.
    await page.evaluate(() => {
      document.documentElement.classList.add("dark");
    });
    await assertNoHorizontalOverflow(page);
    await page.evaluate(() => {
      document.documentElement.classList.remove("dark");
    });
    await assertNoHorizontalOverflow(page);

    expect(pageErrors).toEqual([]);
  });

  test("Community admins can start a 14-day no-card trial in place while read-only accounts do not see trial signup", async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    page.on("pageerror", (err) => pageErrors.push(err.message));

    await asDevelopmentBuild(page);

    let trialActivated = false;
    await page.route("**/api/license/runtime-capabilities", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        json: {
          capabilities: trialActivated
            ? ["update_alerts", "sso", "advanced_sso", "ai_patrol", "long_term_metrics", "relay"]
            : ["update_alerts", "sso", "advanced_sso", "ai_patrol", "long_term_metrics"],
          limits: [],
          hosted_mode: false,
          runtime: { build: "community", label: "Community build" },
          blocked_capabilities: [],
        },
      });
    });

    await page.route("**/api/license/status", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        json: trialActivated
          ? {
              valid: true,
              tier: "companion",
              plan_version: "companion_trial",
              is_lifetime: false,
              days_remaining: 14,
              features: [
                "update_alerts",
                "sso",
                "advanced_sso",
                "ai_patrol",
                "long_term_metrics",
                "relay",
              ],
            }
          : {
              valid: false,
              tier: "free",
              is_lifetime: false,
              days_remaining: 0,
              features: [
                "update_alerts",
                "sso",
                "advanced_sso",
                "ai_patrol",
                "long_term_metrics",
              ],
            },
      });
    });

    await page.route("**/api/settings/companion", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        json: {
          watchdog_enabled: false,
          grace_seconds: 300,
          webhook_configured: false,
          webhook_format: "generic",
          instance_label: "Trial Lab",
          browser_remote_enabled: false,
          browser_token_active: false,
          tunnel_enabled: false,
          tunnel_connected: false,
        },
      });
    });

    await page.route("**/api/license/trials/companion/request", async (route) => {
      const body = route.request().postDataJSON() as { email?: string } | null;
      if (!body?.email) {
        await route.fulfill({
          status: 400,
          contentType: "application/json",
          json: { success: false, message: "Email address is required" },
        });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        json: {
          success: true,
          status: "code_sent",
          message: "Verification code sent.",
          expires_in_seconds: 900,
        },
      });
    });

    await page.route("**/api/license/trials/companion/confirm", async (route) => {
      const body = route.request().postDataJSON() as { code?: string } | null;
      if (body?.code !== "123456") {
        await route.fulfill({
          status: 400,
          contentType: "application/json",
          json: { success: false, message: "Invalid verification code" },
        });
        return;
      }
      trialActivated = true;
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        json: {
          success: true,
          message: "Cloud Companion 14-day trial activated",
          status: {
            valid: true,
            tier: "companion",
            plan_version: "companion_trial",
            is_lifetime: false,
            days_remaining: 14,
            features: ["relay"],
          },
        },
      });
    });

    // 1. Read-only account on a locked Community install cannot start a trial.
    await withSettingsCapabilitiesOverride(page, {
      relayRead: true,
      relayWrite: false,
    });
    await page.goto("/settings/system-cloud-companion", {
      waitUntil: "domcontentloaded",
    });
    await expect(page.getByText("Hosted Cloud Companion")).toBeVisible({
      timeout: 30_000,
    });
    await expect(
      page.getByRole("button", { name: "Start 14-day free trial" }),
    ).toHaveCount(0);

    // Leaving while the shell is still loading cancels its requests, and WebKit
    // reports each cancelled one as a page error.
    await page.waitForLoadState("networkidle");

    // 2. Admin completes the 2-step email verification trial using keyboard Enter.
    await page.unroute("**/api/security/status");
    await withSettingsCapabilitiesOverride(page, {
      relayRead: true,
      relayWrite: true,
    });
    await page.goto("/settings/system-cloud-companion", {
      waitUntil: "domcontentloaded",
    });

    await page.getByRole("button", { name: "Start 14-day free trial" }).click();
    const emailInput = page.getByLabel("Email address");
    await emailInput.fill("trial@example.com");
    await emailInput.press("Enter");

    const codeInput = page.getByLabel("Verification code");
    await expect(codeInput).toBeVisible();
    await expect(page.getByText("Verification code sent.")).toBeVisible();

    // Invalid code renders inline without logging the admin out.
    await codeInput.fill("000000");
    await codeInput.press("Enter");
    await expect(page.getByRole("alert")).toContainText("Invalid verification code");
    await expect(page).toHaveURL(/\/settings\/system-cloud-companion$/);

    // Valid code unlocks Cloud Companion in place and displays the active trial banner.
    await codeInput.fill("123456");
    await codeInput.press("Enter");
    await expect(
      page.getByText("14-day Cloud Companion trial activated."),
    ).toBeVisible({ timeout: 15_000 });
    await expect(
      page.getByText(/Cloud Companion 14-day trial active \(14 days remaining\)/i),
    ).toBeVisible();
    await expect(page.getByRole("link", { name: "View plans" })).toHaveAttribute(
      "href",
      "/settings/pulse-intelligence/billing/plan",
    );
    await expect(
      page.getByText("Cloud Companion tunnel inactive"),
    ).toBeVisible();

    // Verify overflow-free in both dark and light themes.
    await page.evaluate(() => {
      document.documentElement.classList.add("dark");
    });
    await assertNoHorizontalOverflow(page);
    await page.evaluate(() => {
      document.documentElement.classList.remove("dark");
    });
    await assertNoHorizontalOverflow(page);

    expect(pageErrors).toEqual([]);
  });
});
