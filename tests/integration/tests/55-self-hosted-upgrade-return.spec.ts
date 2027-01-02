import {
  test,
  expect,
  type BrowserContext,
  type Page,
  type Route,
} from "@playwright/test";
import { preferredPlaywrightRouteBaseURL } from "./runtime-defaults";
import { ensureSessionAuthenticated } from "./helpers";

const DEV_SERVER_URL = preferredPlaywrightRouteBaseURL();
const PURCHASE_START_PATH = "/auth/license-purchase-start";
const PURCHASE_START_URL = `${DEV_SERVER_URL}${PURCHASE_START_PATH}`;
const PULSE_ACCOUNT_PORTAL_URL = "https://license.pulserelay.pro/buy";
const PURCHASE_RETURN_URL = `${DEV_SERVER_URL}/auth/license-purchase-activate`;
const PORTAL_HANDOFF_ID = "cph_checkout_return";
const ACTIVATED_BILLING_URL = `${DEV_SERVER_URL}/settings/pulse-intelligence/billing/plan?intent=self_hosted_plan&purchase=activated`;
const CANCELLED_BILLING_URL = `${DEV_SERVER_URL}/settings/pulse-intelligence/billing/plan?intent=self_hosted_plan&purchase=cancelled`;
const EXPIRED_BILLING_URL = `${DEV_SERVER_URL}/settings/pulse-intelligence/billing/plan?intent=self_hosted_plan&purchase=expired`;
const FAILED_BILLING_URL = `${DEV_SERVER_URL}/settings/pulse-intelligence/billing/plan?intent=self_hosted_plan&purchase=failed`;
const UNAVAILABLE_BILLING_URL = `${DEV_SERVER_URL}/settings/pulse-intelligence/billing/plan?intent=self_hosted_plan&purchase=unavailable`;
const FINAL_BILLING_URL = `${DEV_SERVER_URL}/settings/pulse-intelligence/billing/plan`;
const FINAL_RESTARTABLE_BILLING_URL = `${DEV_SERVER_URL}/settings/pulse-intelligence/billing/plan?intent=self_hosted_plan`;
const USAGE_BILLING_URL = `${DEV_SERVER_URL}/settings/pulse-intelligence/billing/usage`;
const RECOVERY_BILLING_HREF =
  "/settings/pulse-intelligence/billing/plan?intent=self_hosted_plan&details=recovery";
const RECOVERY_BILLING_URL = `${DEV_SERVER_URL}${RECOVERY_BILLING_HREF}`;
const PURCHASE_RETURN_TOKEN = "prt_signed_checkout_return";
const CHECKOUT_SESSION_ID = "cs_upgrade_return";
const MONITORED_SYSTEM_FEATURE = "self_hosted_plan";

const PRO_RUNTIME_IDENTITY = {
  build: "pro",
  label: "Pulse Pro runtime",
  download_url: "https://pulserelay.pro/download.html",
};

const MONITORED_SYSTEM_ENTITLEMENTS = {
  capabilities: [],
  limits: [],
  subscription_state: "expired",
  upgrade_reasons: [],
  tier: "free",
  trial_eligible: false,
  hosted_mode: false,
  legacy_connections: {
    proxmox_nodes: 0,
    docker_hosts: 0,
    kubernetes_clusters: 0,
  },
  has_migration_gap: false,
};

const MONITORED_SYSTEM_RUNTIME_CAPABILITIES = {
  capabilities: [],
  limits: [],
  hosted_mode: false,
};

const MONITORED_SYSTEM_COMMERCIAL_POSTURE = {
  subscription_state: "expired",
  upgrade_reasons: [],
  tier: "free",
  trial_eligible: false,
  legacy_connections: {
    proxmox_nodes: 0,
    docker_hosts: 0,
    kubernetes_clusters: 0,
  },
  has_migration_gap: false,
};

const ACTIVATED_PLAN_ENTITLEMENTS = {
  capabilities: [
    "relay",
    "mobile_app",
    "push_notifications",
    "ai_patrol",
    "ai_autofix",
    "ai_alerts",
    "kubernetes_ai",
    "rbac",
    "audit_logging",
  ],
  limits: [],
  subscription_state: "active",
  upgrade_reasons: [],
  tier: "pro",
  plan_version: "pro_monthly",
  licensed_email: "owner@example.com",
  trial_eligible: false,
  hosted_mode: false,
  valid: true,
  is_lifetime: false,
  days_remaining: 30,
  runtime: PRO_RUNTIME_IDENTITY,
};

const ACTIVATED_PLAN_RUNTIME_CAPABILITIES = {
  capabilities: ACTIVATED_PLAN_ENTITLEMENTS.capabilities,
  limits: ACTIVATED_PLAN_ENTITLEMENTS.limits,
  hosted_mode: false,
  runtime: PRO_RUNTIME_IDENTITY,
};

const ACTIVATED_PLAN_COMMERCIAL_POSTURE = {
  subscription_state: "active",
  upgrade_reasons: [],
  tier: "pro",
  trial_eligible: false,
  has_migration_gap: false,
};

const MONITORED_SYSTEM_LEDGER = {
  systems: [
    {
      name: "edge-cluster",
      type: "cluster",
      status: "warning",
      status_explanation: {
        summary:
          "At least one included source has a warning state, so Pulse keeps this monitored system under review.",
        reasons: [],
      },
      latest_included_signal: {
        name: "edge-cluster",
        type: "cluster",
        source: "kubernetes",
        at: "2026-04-07T09:00:00Z",
      },
      source: "kubernetes",
      explanation: {
        summary:
          "Counts as one monitored system because Pulse merged multiple top-level views into one canonical cluster.",
        reasons: [],
        surfaces: [
          { name: "edge-cluster", type: "cluster", source: "kubernetes" },
        ],
      },
    },
  ],
  total: 16,
  limit: 0,
};

type BillingFixtureRequests = {
  inactive: {
    runtimeCapabilities: number;
    commercialPosture: number;
    entitlements: number;
  };
  activated: {
    runtimeCapabilities: number;
    commercialPosture: number;
    entitlements: number;
  };
};

function fulfillJSON(route: Route, payload: unknown, status = 200) {
  return route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(payload),
  });
}

function escapeAttribute(value: string): string {
  return value
    .replaceAll("&", "&amp;")
    .replaceAll('"', "&quot;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;");
}

function buildPortalHandoffUrl(portalHandoffID = PORTAL_HANDOFF_ID): string {
  return `${PULSE_ACCOUNT_PORTAL_URL}?portal_handoff_id=${portalHandoffID}`;
}

function buildPurchaseReturnUrl(options: {
  sessionID?: string;
  portalHandoffID?: string;
  feature?: string;
  purchaseReturnToken?: string;
} = {}): string {
  const {
    sessionID = CHECKOUT_SESSION_ID,
    portalHandoffID = PORTAL_HANDOFF_ID,
    feature = MONITORED_SYSTEM_FEATURE,
    purchaseReturnToken = PURCHASE_RETURN_TOKEN,
  } = options;
  const url = new URL(PURCHASE_RETURN_URL);
  url.searchParams.set("session_id", sessionID);
  url.searchParams.set("portal_handoff_id", portalHandoffID);
  url.searchParams.set("feature", feature);
  url.searchParams.set("purchase_return_token", purchaseReturnToken);
  return url.toString();
}

function renderTimedRedirectPage(title: string, body: string, redirectUrl: string): string {
  return (
    "<!doctype html><html><body>" +
    `<h1>${title}</h1>` +
    `<p>${body}</p>` +
    `<script>setTimeout(function(){window.location.replace(${JSON.stringify(redirectUrl)});},150);</script>` +
    "</body></html>"
  );
}

function renderActivationBridgePage(options: {
  sessionID?: string;
  portalHandoffID?: string;
  feature?: string;
  purchaseReturnToken?: string;
  title?: string;
} = {}): string {
  const {
    sessionID = CHECKOUT_SESSION_ID,
    portalHandoffID = PORTAL_HANDOFF_ID,
    feature = MONITORED_SYSTEM_FEATURE,
    purchaseReturnToken = PURCHASE_RETURN_TOKEN,
    title = "Finalizing plan upgrade",
  } = options;
  return (
    "<!doctype html><html><body>" +
    `<h1>${title}</h1>` +
    `<form id="purchase-activation-continue-form" method="POST" action="${escapeAttribute(PURCHASE_RETURN_URL)}">` +
    `<input type="hidden" name="session_id" value="${escapeAttribute(sessionID)}">` +
    `<input type="hidden" name="portal_handoff_id" value="${escapeAttribute(portalHandoffID)}">` +
    `<input type="hidden" name="feature" value="${escapeAttribute(feature)}">` +
    `<input type="hidden" name="purchase_return_token" value="${escapeAttribute(purchaseReturnToken)}">` +
    "</form>" +
    '<script>setTimeout(function(){document.getElementById("purchase-activation-continue-form")?.submit();},50);</script>' +
    "</body></html>"
  );
}

function renderActivationCompletionPage(title: string, redirectUrl: string): string {
  return (
    "<!doctype html><html><body>" +
    `<h1>${title}</h1>` +
    `<script>(function(){var redirectPath=${JSON.stringify(redirectUrl)};if(window.opener&&!window.opener.closed){window.opener.location.assign(redirectPath);window.close();return;}window.location.replace(redirectPath);}());</script>` +
    "</body></html>"
  );
}

function renderPurchaseStartFailurePage(message: string, redirectUrl: string): string {
  return (
    "<!doctype html><html><body>" +
    "<h1>Pulse Account unavailable</h1>" +
    `<p id="purchase-start-status">${message}</p>` +
    `<script>(function(){var redirectPath=${JSON.stringify(redirectUrl)};var statusEl=document.getElementById('purchase-start-status');var redirectedOriginalTab=false;try{if(window.opener&&!window.opener.closed){redirectedOriginalTab=true;window.opener.location.assign(redirectPath);}}catch(_){redirectedOriginalTab=false;}if(redirectedOriginalTab){setTimeout(function(){try{window.close();}catch(_){ }if(statusEl){statusEl.textContent='The Plans page has been reopened in the original tab. You can close this window if it stays open.';}},75);return;}if(statusEl){statusEl.textContent='Returning to Plans.';}setTimeout(function(){window.location.replace(redirectPath);},150);}());</script>` +
    "</body></html>"
  );
}

async function configurePurchaseStartRoute(
  context: BrowserContext,
  onRequest?: (requestUrl: URL) => void,
) {
  await context.route(`${PURCHASE_START_URL}**`, async (route) => {
    const requestUrl = new URL(route.request().url());
    onRequest?.(requestUrl);
    expect(requestUrl.searchParams.get("feature")).toBe(MONITORED_SYSTEM_FEATURE);
    await route.fulfill({
      status: 303,
      headers: {
        location: buildPortalHandoffUrl(),
      },
      body: "",
    });
  });
}

async function configurePortalRedirectRoute(
  context: BrowserContext,
  options: {
    title?: string;
    body: string;
    redirectUrl: string;
  },
) {
  await context.route(`${PULSE_ACCOUNT_PORTAL_URL}**`, async (route) => {
    const requestUrl = new URL(route.request().url());
    expect(requestUrl.searchParams.get("service")).toBeNull();
    expect(requestUrl.searchParams.get("feature")).toBeNull();
    expect(requestUrl.searchParams.get("return_url")).toBeNull();
    expect(requestUrl.searchParams.get("purchase_handoff_url")).toBeNull();
    expect(requestUrl.searchParams.get("portal_handoff_id")).toBe(PORTAL_HANDOFF_ID);
    expect(requestUrl.searchParams.get("checkout_intent_id")).toBeNull();

    await route.fulfill({
      status: 200,
      contentType: "text/html",
      body: renderTimedRedirectPage(
        options.title ?? "Pulse Account",
        options.body,
        options.redirectUrl,
      ),
    });
  });
}

async function configurePurchaseReturnRoute(
  context: BrowserContext,
  options: {
    sessionID?: string;
    portalHandoffID?: string;
    feature?: string;
    purchaseReturnToken?: string;
    bridgeTitle?: string;
    completionTitle: string;
    finalRedirectUrl: string;
    onComplete?: () => void;
  },
) {
  const {
    sessionID = CHECKOUT_SESSION_ID,
    portalHandoffID = PORTAL_HANDOFF_ID,
    feature = MONITORED_SYSTEM_FEATURE,
    purchaseReturnToken = PURCHASE_RETURN_TOKEN,
    bridgeTitle,
    completionTitle,
    finalRedirectUrl,
    onComplete,
  } = options;

  await context.route(`${PURCHASE_RETURN_URL}**`, async (route) => {
    const request = route.request();
    if (request.method() === "GET") {
      const requestUrl = new URL(request.url());
      expect(requestUrl.searchParams.get("session_id")).toBe(sessionID);
      expect(requestUrl.searchParams.get("portal_handoff_id")).toBe(portalHandoffID);
      expect(requestUrl.searchParams.get("feature")).toBe(feature);
      expect(requestUrl.searchParams.get("purchase_return_token")).toBe(
        purchaseReturnToken,
      );
      await route.fulfill({
        status: 200,
        contentType: "text/html",
        body: renderActivationBridgePage({
          sessionID,
          portalHandoffID,
          feature,
          purchaseReturnToken,
          title: bridgeTitle,
        }),
      });
      return;
    }

    expect(request.method()).toBe("POST");
    const formData = new URLSearchParams(request.postData() || "");
    expect(formData.get("session_id")).toBe(sessionID);
    expect(formData.get("portal_handoff_id")).toBe(portalHandoffID);
    expect(formData.get("feature")).toBe(feature);
    expect(formData.get("purchase_return_token")).toBe(purchaseReturnToken);
    onComplete?.();
    await route.fulfill({
      status: 200,
      contentType: "text/html",
      body: renderActivationCompletionPage(completionTitle, finalRedirectUrl),
    });
  });
}

async function configureBillingFixtures(
  context: BrowserContext,
  page: Page,
  options: {
    activationState?: { current: boolean };
  } = {},
) {
  // A checkout popup opened with noopener cannot inherit tab-local token auth.
  await ensureSessionAuthenticated(page);
  const activationState = options.activationState ?? { current: false };
  const requestCounts: BillingFixtureRequests = {
    inactive: {
      runtimeCapabilities: 0,
      commercialPosture: 0,
      entitlements: 0,
    },
    activated: {
      runtimeCapabilities: 0,
      commercialPosture: 0,
      entitlements: 0,
    },
  };

  await context.route("**/api/security/status", async (route) => {
    await fulfillJSON(route, {
      hasAuthentication: true,
      hideLocalLogin: false,
      ssoProviders: [],
      sessionCapabilities: {},
      // The server sends this for every instance administrator.
      settingsCapabilities: { systemSettingsRead: true },
    });
  });

  await context.route("**/api/state", async (route) => {
    await fulfillJSON(route, { ok: true });
  });

  await context.route("**/api/system/settings", async (route) => {
    await fulfillJSON(route, {
      theme: "system",
      fullWidthMode: false,
    });
  });

  await context.route("**/api/license/runtime-capabilities", async (route) => {
    const stateKey = activationState.current ? "activated" : "inactive";
    requestCounts[stateKey].runtimeCapabilities += 1;
    await fulfillJSON(
      route,
      activationState.current
        ? ACTIVATED_PLAN_RUNTIME_CAPABILITIES
        : MONITORED_SYSTEM_RUNTIME_CAPABILITIES,
    );
  });

  await context.route("**/api/license/commercial-posture", async (route) => {
    const stateKey = activationState.current ? "activated" : "inactive";
    requestCounts[stateKey].commercialPosture += 1;
    await fulfillJSON(
      route,
      activationState.current
        ? ACTIVATED_PLAN_COMMERCIAL_POSTURE
        : MONITORED_SYSTEM_COMMERCIAL_POSTURE,
    );
  });

  await context.route("**/api/license/entitlements", async (route) => {
    const stateKey = activationState.current ? "activated" : "inactive";
    requestCounts[stateKey].entitlements += 1;
    await fulfillJSON(
      route,
      activationState.current ? ACTIVATED_PLAN_ENTITLEMENTS : MONITORED_SYSTEM_ENTITLEMENTS,
    );
  });

  await context.route(
    "**/api/license/monitored-system-ledger**",
    async (route) => {
      const payload = route.request().url().endsWith("/explain")
        ? { ledger: MONITORED_SYSTEM_LEDGER, preview: null }
        : MONITORED_SYSTEM_LEDGER;
      await fulfillJSON(route, payload);
    },
  );

  return requestCounts;
}

async function openMonitoredSystemUpgradeArrival(page: Page) {
  await page.goto(FINAL_RESTARTABLE_BILLING_URL, { waitUntil: "domcontentloaded" });
  await expect(page).toHaveURL(FINAL_RESTARTABLE_BILLING_URL);
  await expect(page.getByRole("heading", { level: 3, name: "Current plan", exact: true })).toBeVisible();
  await expect(page.getByText("Select a plan", { exact: true })).toBeVisible();
  await expect(page.getByText("Current plan: Community")).toBeVisible();
  await expect(page.getByRole("button", { name: "Hide counting rules" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "View counting rules" })).toHaveCount(0);
  await expect(page.getByText("Monitoring capacity")).toHaveCount(0);
}

test.describe("Self-hosted upgrade return flow", () => {
  test("returns from Pulse Account checkout into the owned billing plan route", async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith("mobile-"),
      "Desktop-only billing continuity",
    );

    const context = page.context();
    const activationState = { current: false };
    await configureBillingFixtures(context, page, { activationState });
    let purchaseStartURL = "";

    await configurePurchaseStartRoute(context, (requestUrl) => {
      purchaseStartURL = requestUrl.toString();
    });
    await configurePortalRedirectRoute(context, {
      body: "Checkout complete. Returning to Plans.",
      redirectUrl: buildPurchaseReturnUrl(),
    });
    await configurePurchaseReturnRoute(context, {
      completionTitle: "Plan activated",
      finalRedirectUrl: ACTIVATED_BILLING_URL,
      onComplete: () => {
        activationState.current = true;
      },
    });

    await openMonitoredSystemUpgradeArrival(page);

    const comparePlansLink = page.getByRole("link", { name: "View plans" }).first();
    await expect(comparePlansLink).toHaveAttribute(
      "href",
      `${PURCHASE_START_PATH}?feature=self_hosted_plan`,
    );

    await expect(comparePlansLink).toHaveAttribute("target", "_blank");
    await comparePlansLink.click();
    await expect
      .poll(() => purchaseStartURL)
      .toBe(`${PURCHASE_START_URL}?feature=self_hosted_plan`);

    await page.goto(buildPortalHandoffUrl(), { waitUntil: "domcontentloaded" });
    await expect(
      page.getByRole("heading", { name: "Pulse Account" }),
    ).toBeVisible();
    await expect(
      page.getByText("Checkout complete. Returning to Plans."),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Continue to Plans" }),
    ).toHaveCount(0);
    await expect(page).toHaveURL(FINAL_BILLING_URL);
    const activationSummary = page
      .getByRole("status")
      .filter({ has: page.getByText("Pulse Pro is now active", { exact: true }) })
      .first();

    await expect(
      activationSummary.getByText("Pulse Pro is now active", { exact: true }),
    ).toBeVisible();
    await expect(
      activationSummary.getByText(
        "Checkout completed and Pulse Pro is active. Choose Patrol mode.",
      ),
    ).toBeVisible();
    await expect(activationSummary.getByText("Available now on this instance")).toBeVisible();
    await expect(activationSummary.getByText("Patrol Applies Safe Fixes and Verifies the Result")).toBeVisible();
    await expect(page.getByRole("link", { name: "Review usage" })).toHaveCount(0);
    await expect(page.getByRole("link", { name: "Review plan" })).toHaveCount(0);
  });

  test("keeps checkout return as UX-only until server entitlements refresh paid state", async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith("mobile-"),
      "Desktop-only billing continuity",
    );

    const context = page.context();
    const activationState = { current: false };
    const requestCounts = await configureBillingFixtures(context, page, { activationState });

    await configurePurchaseStartRoute(context);
    await configurePortalRedirectRoute(context, {
      body: "Checkout complete. Returning to Plans.",
      redirectUrl: buildPurchaseReturnUrl(),
    });
    await configurePurchaseReturnRoute(context, {
      completionTitle: "Plan activated",
      finalRedirectUrl: ACTIVATED_BILLING_URL,
    });

    await openMonitoredSystemUpgradeArrival(page);
    await page.getByRole("link", { name: "View plans" }).first().click();
    await page.goto(buildPortalHandoffUrl(), { waitUntil: "domcontentloaded" });

    await expect(page).toHaveURL(FINAL_BILLING_URL);
    await expect(page.getByText("Pulse Pro is now active", { exact: true })).toHaveCount(0);
    await expect(
      page.getByText("Checkout completed and this instance is now running Pulse Pro."),
    ).toHaveCount(0);
    await expect(page.getByText("Current plan: Community")).toBeVisible();
    await expect(page.getByText("Patrol Applies Safe Fixes and Verifies the Result")).toHaveCount(0);
    await expect.poll(() => requestCounts.inactive.entitlements).toBeGreaterThan(0);
    expect(requestCounts.activated.entitlements).toBe(0);
  });

  test("returns cancelled checkout directly to the owned billing plan route", async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith("mobile-"),
      "Desktop-only billing continuity",
    );

    const context = page.context();
    const activationState = { current: false };
    await configureBillingFixtures(context, page, { activationState });

    await configurePurchaseStartRoute(context);
    await configurePortalRedirectRoute(context, {
      body: "Checkout cancelled. Returning to Plans.",
      redirectUrl: CANCELLED_BILLING_URL,
    });

    await openMonitoredSystemUpgradeArrival(page);

    const comparePlansLink = page.getByRole("link", { name: "View plans" }).first();
    await comparePlansLink.click();

    await page.goto(buildPortalHandoffUrl(), { waitUntil: "domcontentloaded" });

    await expect(page).toHaveURL(FINAL_RESTARTABLE_BILLING_URL);
    await expect(page.getByText("Checkout cancelled", { exact: true })).toBeVisible();
    await expect(page.getByRole("link", { name: "View plans" }).first()).toHaveAttribute(
      "href",
      `${PURCHASE_START_PATH}?feature=self_hosted_plan`,
    );
  });

  test("returns an already-consumed checkout back to the activated billing state", async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith("mobile-"),
      "Desktop-only billing continuity",
    );

    const context = page.context();
    const activationState = { current: false };
    await configureBillingFixtures(context, page, { activationState });

    await configurePurchaseStartRoute(context);
    await configurePortalRedirectRoute(context, {
      body: "Checkout complete. Returning to Plans.",
      redirectUrl: buildPurchaseReturnUrl(),
    });
    await configurePurchaseReturnRoute(context, {
      bridgeTitle: "Confirming plan activation state",
      completionTitle: "Purchase activation already completed",
      finalRedirectUrl: ACTIVATED_BILLING_URL,
      onComplete: () => {
        activationState.current = true;
      },
    });

    await openMonitoredSystemUpgradeArrival(page);
    await page.getByRole("link", { name: "View plans" }).first().click();
    await page.goto(buildPortalHandoffUrl(), { waitUntil: "domcontentloaded" });

    await expect(page).toHaveURL(FINAL_BILLING_URL);
    const activationSummary = page
      .getByRole("status")
      .filter({ has: page.getByText("Pulse Pro is now active", { exact: true }) })
      .first();

    await expect(
      activationSummary.getByText("Pulse Pro is now active", { exact: true }),
    ).toBeVisible();
    await expect(
      activationSummary.getByText(
        "Checkout completed and Pulse Pro is active. Choose Patrol mode.",
      ),
    ).toBeVisible();
    await expect(activationSummary.getByText("Available now on this instance")).toBeVisible();
    await expect(activationSummary.getByText("Patrol Applies Safe Fixes and Verifies the Result")).toBeVisible();
    await expect(page.getByRole("link", { name: "Review plan" })).toHaveCount(0);
    await expect(page.getByRole("link", { name: "Review usage" })).toHaveCount(0);
  });

  test("offers existing key entry after an expired checkout return without asking for payment again", async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith("mobile-"),
      "Desktop-only billing continuity",
    );

    const context = page.context();
    await configureBillingFixtures(context, page);

    await configurePurchaseStartRoute(context);
    await configurePortalRedirectRoute(context, {
      body: "Secure upgrade state expired. Returning to Plans.",
      redirectUrl: buildPurchaseReturnUrl(),
    });
    await configurePurchaseReturnRoute(context, {
      bridgeTitle: "Verifying plan checkout return",
      completionTitle: "Upgrade return expired",
      finalRedirectUrl: EXPIRED_BILLING_URL,
    });

    await openMonitoredSystemUpgradeArrival(page);
    await page.getByRole("link", { name: "View plans" }).first().click();
    await page.goto(buildPortalHandoffUrl(), { waitUntil: "domcontentloaded" });

    // A reload before touching the notice must not restore a purchase link.
    await expect(page).toHaveURL(RECOVERY_BILLING_URL);
    const notice = page.getByText("Upgrade return expired", { exact: true });
    await expect(notice).toBeInViewport();
    await page.reload();
    await expect(page.getByRole("textbox", { name: /license key/i })).toBeFocused();
    await expect(page.locator('a[href*="license-purchase-start"]')).toHaveCount(0);

    await page.goto(EXPIRED_BILLING_URL);
    await expect(notice).toBeInViewport();
    const enterKey = page.getByRole("link", { name: "Enter a license key" });
    await expect(enterKey).toHaveAttribute("href", RECOVERY_BILLING_HREF);
    await expect(page.locator('a[href*="license-purchase-start"]')).toHaveCount(0);
    await enterKey.click();
    await expect(page).toHaveURL(RECOVERY_BILLING_URL);
    await expect(page.getByRole("textbox", { name: /license key/i })).toBeFocused();
    await page.reload();
    await expect(page.getByRole("textbox", { name: /license key/i })).toBeVisible();
    await expect(page.locator('a[href*="license-purchase-start"]')).toHaveCount(0);
  });

  test("returns local activation failures to the billing recovery entry point", async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith("mobile-"),
      "Desktop-only billing continuity",
    );

    const context = page.context();
    await configureBillingFixtures(context, page);

    await configurePurchaseStartRoute(context);
    await configurePortalRedirectRoute(context, {
      body: "Checkout complete, but local plan activation needs attention.",
      redirectUrl: buildPurchaseReturnUrl(),
    });
    await configurePurchaseReturnRoute(context, {
      bridgeTitle: "Finishing local plan activation",
      completionTitle: "Activation needs attention",
      finalRedirectUrl: FAILED_BILLING_URL,
    });

    await openMonitoredSystemUpgradeArrival(page);
    await page.getByRole("link", { name: "View plans" }).first().click();
    await page.goto(buildPortalHandoffUrl(), { waitUntil: "domcontentloaded" });

    // A failed local activation normalizes straight onto the recovery
    // deep-link with the failure notice and the recovery disclosure open.
    await expect(page).toHaveURL(RECOVERY_BILLING_URL);
    await expect(
      page.getByText("Plan needs attention", { exact: true }),
    ).toBeVisible();
    const recoveryLink = page.getByRole("link", { name: "Enter a license key" });
    await expect(recoveryLink).toHaveAttribute("href", RECOVERY_BILLING_HREF);
    await expect(
      page.getByText("Paste or clear a license key", { exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("textbox", { name: /license key/i }),
    ).toBeVisible();
  });

  test("reopens owned billing when Pulse Account handoff is unavailable", async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith("mobile-"),
      "Desktop-only billing continuity",
    );

    const context = page.context();
    await configureBillingFixtures(context, page);

    await context.route(`${PURCHASE_START_URL}**`, async (route) => {
      const requestUrl = new URL(route.request().url());
      expect(requestUrl.searchParams.get("feature")).toBe(MONITORED_SYSTEM_FEATURE);
      await route.fulfill({
        status: 503,
        contentType: "text/html",
        body: renderPurchaseStartFailurePage(
          "Pulse could not open the Pulse Account upgrade flow right now.",
          UNAVAILABLE_BILLING_URL,
        ),
      });
    });

    await openMonitoredSystemUpgradeArrival(page);

    const popupPromise = page.waitForEvent("popup");
    await page.getByRole("link", { name: "View plans" }).first().click();
    const popup = await popupPromise;

    // The plans link opens with rel=noopener, so the failure page cannot
    // reach the original tab; the popup replaces itself with the owned
    // billing route and becomes the surface carrying the notice.
    const billingSurface = popup;
    await billingSurface.waitForURL(/\/settings\/pulse-intelligence\/billing\/plan/, {
      timeout: 15_000,
    });
    await expect(
      billingSurface.getByText("Pulse Account unavailable", { exact: true }),
    ).toBeVisible({ timeout: 15_000 });

    await expect(billingSurface).toHaveURL(FINAL_RESTARTABLE_BILLING_URL);
    await expect(
      billingSurface.getByText("Pulse Account unavailable", { exact: true }),
    ).toBeVisible();
    await expect(billingSurface.getByRole("link", { name: "Try again" })).toHaveAttribute(
      "href",
      `${PURCHASE_START_PATH}?feature=self_hosted_plan`,
    );
  });
});
