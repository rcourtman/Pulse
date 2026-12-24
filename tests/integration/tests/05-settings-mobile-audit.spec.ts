import { auditSettingsAtBottom } from '../scripts/settings-scroll-audit.mjs';
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { test as base, expect } from "@playwright/test";
import {
  apiRequest,
  activateOfflineOrganization,
  createAuthenticatedStorageState,
  createOrg,
  deleteOrgs,
} from "./helpers";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
type WorkerFixtures = {
  authStorageStatePath: string;
};

const MULTI_TENANT_ENABLED = process.env.PULSE_MULTI_TENANT_ENABLED === "true";
const HOSTED_BILLING_ADMIN_ENABLED =
  MULTI_TENANT_ENABLED && process.env.PULSE_HOSTED_MODE === "true";

const STANDARD_SETTINGS_ROUTES = [
  "/settings/infrastructure",
  "/settings/monitoring/availability",
  "/settings/pulse-intelligence/provider",
  "/settings/pulse-intelligence/patrol",
  "/settings/pulse-intelligence/agents",
  "/settings/pulse-intelligence/billing/plan",
  "/settings/system-general",
  "/settings/system-network",
  "/settings/system-updates",
  "/settings/system-recovery",
  "/settings/system-relay",
  "/settings/support/diagnostics",
  "/settings/support/reporting",
  "/settings/support/logs",
  "/settings/security/api",
  "/settings/security-overview",
  "/settings/security-data-handling",
  "/settings/security-auth",
  "/settings/security-sso",
  "/settings/security-roles",
  "/settings/security-users",
  "/settings/security-audit",
  "/settings/security-webhooks",
] as const;

const ORGANIZATION_SETTINGS_ROUTES = [
  "/settings/organization",
  "/settings/organization/access",
  "/settings/organization/sharing",
  "/settings/organization/billing",
] as const;

const HOSTED_SETTINGS_ROUTES = [
  "/settings/organization/billing-admin",
] as const;

const SETTINGS_ROUTES = [
  ...STANDARD_SETTINGS_ROUTES,
  ...(MULTI_TENANT_ENABLED ? ORGANIZATION_SETTINGS_ROUTES : []),
  ...(HOSTED_BILLING_ADMIN_ENABLED ? HOSTED_SETTINGS_ROUTES : []),
] as const;

const SETTINGS_ROUTE_REDIRECTS = [
  {
    route: "/settings/pulse-intelligence/discovery",
    expectedPath: "/settings/pulse-intelligence/agents",
  },
  {
    route: "/settings/pulse-intelligence/billing/usage",
    expectedPath: "/settings/pulse-intelligence/billing/plan",
  },
  ...(!MULTI_TENANT_ENABLED
    ? ORGANIZATION_SETTINGS_ROUTES.map((route) => ({
        route,
        expectedPath: "/settings/infrastructure",
      }))
    : []),
  ...(!HOSTED_BILLING_ADMIN_ENABLED
    ? [
        {
          route: "/settings/organization/billing-admin",
          expectedPath: "/settings/infrastructure",
        } as const,
      ]
    : []),
] as const;

const MOBILE_VIEWPORTS = [
  { width: 320, height: 568, label: "compact phone" },
  { width: 390, height: 844, label: "modern phone" },
] as const;

const prepareOrganizationAuditFixture = async (
  page: import("@playwright/test").Page,
  route: string,
  createdOrgIDs: string[],
): Promise<void> => {
  if (!(ORGANIZATION_SETTINGS_ROUTES as readonly string[]).includes(route))
    return;

  if (process.env.PULSE_E2E_OFFLINE_ACTIVATION_KEY) {
    await activateOfflineOrganization(page);
  }

  let targetOrgID = "";

  if (route === "/settings/organization/sharing") {
    const target = await createOrg(page, "Mobile Audit Target");
    targetOrgID = target.id;
    createdOrgIDs.push(target.id);
  }

  const source = await createOrg(page, "Mobile Audit Organization");
  createdOrgIDs.push(source.id);
  // The first tenant-scoped request starts its monitor. Complete that work
  // before the switcher starts concurrent bootstrap and WebSocket requests.
  const scope = { "X-Org-ID": source.id, "X-Pulse-Org-ID": source.id };
  const ready = await apiRequest(page, `/api/orgs/${encodeURIComponent(source.id)}`, {
    headers: scope,
    timeout: 60_000,
  });
  expect(ready.ok(), `mobile audit tenant startup: ${ready.status()}`).toBeTruthy();
  expect((await ready.json()).id).toBe(source.id);

  await page.goto("/settings/infrastructure", {
    waitUntil: "domcontentloaded",
  });
  const organizationSwitcher = page.getByRole("combobox", {
    name: "Organization",
    exact: true,
  });
  await expect(organizationSwitcher).toBeVisible({ timeout: 20000 });
  await organizationSwitcher.selectOption(source.id);
  await expect(organizationSwitcher).toHaveValue(source.id, {
    timeout: 20000,
  });

  if (route === "/settings/organization/access") {
    const invitation = await apiRequest(
      page,
      `/api/orgs/${encodeURIComponent(source.id)}/members`,
      {
        method: "POST",
        data: { userId: "mobile-audit-viewer", role: "viewer" },
        headers: {
          "Content-Type": "application/json",
          ...scope,
        },
      },
    );
    expect(
      invitation.ok(),
      `mobile access fixture invitation: ${invitation.status()} ${await invitation.text()}`,
    ).toBeTruthy();
  }

  if (route === "/settings/organization/sharing") {
    const share = await apiRequest(
      page,
      `/api/orgs/${encodeURIComponent(source.id)}/shares`,
      {
        method: "POST",
        data: {
          targetOrgId: targetOrgID,
          resourceType: "view",
          resourceId: "mobile-audit-view",
          resourceName: "Mobile Audit Shared View",
          accessRole: "viewer",
        },
        headers: {
          "Content-Type": "application/json",
          ...scope,
        },
      },
    );
    expect(
      share.ok(),
      `mobile sharing fixture: ${share.status()} ${await share.text()}`,
    ).toBeTruthy();
  }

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
        `settings-mobile-audit-${workerInfo.project.name}.json`,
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

test.describe("Settings mobile optimization audit", () => {
  test.setTimeout(180_000);

  for (const route of SETTINGS_ROUTES) {
    test(`no horizontal overflow after full scroll on ${route}`, async ({
      page,
    }) => {
      const createdOrgIDs: string[] = [];
      try {
        await prepareOrganizationAuditFixture(page, route, createdOrgIDs);
        for (const viewport of MOBILE_VIEWPORTS) {
          await page.setViewportSize(viewport);
          await page.goto(route, { waitUntil: "domcontentloaded" });
          await expect(page).toHaveURL((url) => url.pathname === route, {
            timeout: 15000,
          });
          expect(
            new URL(page.url()).pathname,
            `${route} must remain the surface being audited rather than silently redirecting`,
          ).toBe(route);
          await expect(page.locator("#root")).toBeVisible();
          await page.waitForTimeout(1500);

          const loadFailure = page
            .getByRole("alert")
            .filter({ hasText: /^Unable to load .* settings\.$/ });
          await expect(
            loadFailure,
            `${route} must render its real settings state instead of an API-error shell`,
          ).toHaveCount(0);

          if (
            route === "/settings/organization/billing-admin" &&
            viewport.width === MOBILE_VIEWPORTS[0].width
          ) {
            const organizationToggle = page
              .locator("tbody button")
              .filter({ hasText: "default" });
            await expect(organizationToggle).toHaveCount(1);
            await organizationToggle.click();
            await expect(
              page.getByText("Billing state JSON", { exact: true }),
            ).toBeVisible();
          }

          await expect(page.locator("[data-settings-content]")).toBeVisible();
          if (route === "/settings/security-audit") {
            const panel = page.locator("[data-settings-panel]").filter({
              has: page.getByRole("heading", { name: "Audit Log", exact: true }),
            });
            await expect(panel).toBeVisible();
            // Root scrollWidth misses content clipped by overflow-hidden.
            // Check the actual title and every toolbar control before scroll.
            const clippedOrOverlapping = await panel.evaluate((element) => {
              const header = element.firstElementChild!;
              const bounds = header.getBoundingClientRect();
              const title = header.querySelector("h2")!;
              const titleBounds = title.getBoundingClientRect();
              return [title, ...header.querySelectorAll("button")].flatMap((item) => {
                const rect = item.getBoundingClientRect();
                const clipped = rect.width < 1 || rect.left < bounds.left - 1 ||
                  rect.right > bounds.right + 1 || rect.top < bounds.top - 1 ||
                  rect.bottom > bounds.bottom + 1;
                const overlapsTitle = item !== title && rect.left < titleBounds.right &&
                  rect.right > titleBounds.left && rect.top < titleBounds.bottom &&
                  rect.bottom > titleBounds.top;
                return clipped || overlapsTitle ? [item.textContent?.trim()] : [];
              });
            });
            expect(clippedOrOverlapping, `Audit header at ${viewport.width}px`).toEqual([]);
          }
          const audit = await auditSettingsAtBottom(page);
          const position = audit.scrollPosition!;
          const atBottom = position.scrollTop >= position.maxScrollTop - 3;
          expect(
            atBottom,
            `Expected to reach the bottom while auditing ${route} on a ${viewport.label}: ${JSON.stringify(position)}`,
          ).toBeTruthy();

          expect(
            audit.pageWidth,
            `Mobile overflow on ${route} at ${viewport.width}px (viewport=${audit.viewportWidth}, page=${audit.pageWidth}, offenders=${JSON.stringify(audit.offenders)})`,
          ).toBeLessThanOrEqual(audit.viewportWidth + 1);
          if ((ORGANIZATION_SETTINGS_ROUTES as readonly string[]).includes(route)) {
            // Retain the header as well as the bottom-of-content width proof.
            await page.locator(".app-scroll-shell").evaluate((element) => { element.scrollTop = 0; });
            await page.screenshot({ path: test.info().outputPath(`organization-${viewport.width}.png`) });
          }
        }
      } finally {
        try {
          if (createdOrgIDs.length > 0) {
            // The sharing page has a "Target Organization" list of its own.
            const organizationSwitcher = page.getByRole("combobox", {
              name: "Organization",
              exact: true,
            });
            if (await organizationSwitcher.isVisible().catch(() => false)) {
              await organizationSwitcher.selectOption("default");
              await expect(organizationSwitcher).toHaveValue("default", {
                timeout: 20000,
              });
            }
          }
        } finally {
          await deleteOrgs(page, createdOrgIDs);
        }
      }
    });
  }

  for (const { route, expectedPath } of SETTINGS_ROUTE_REDIRECTS) {
    test(`resolves unavailable or compatibility route ${route} explicitly`, async ({
      page,
    }) => {
      await page.goto(route, { waitUntil: "domcontentloaded" });
      await expect(page).toHaveURL((url) => url.pathname === expectedPath, {
        timeout: 15000,
      });
      expect(new URL(page.url()).pathname).toBe(expectedPath);
    });
  }

  test("organizations that share a long name do not widen the page", async ({
    page,
  }) => {
    test.skip(!MULTI_TENANT_ENABLED, "Only multi-tenant builds have the switcher");
    // Same-named organizations are told apart by ID, which makes the selected
    // option far wider than a phone. Only the browser's own control holds it.
    const displayName =
      "Northern Regional Operations and Field Support Workspace";
    await page.route("**/api/orgs", (route) =>
      route.fulfill({
        json: [
          { id: "default", displayName },
          { id: "northern-regional-operations", displayName },
        ],
      }),
    );
    await page.setViewportSize(MOBILE_VIEWPORTS[0]);
    await page.goto("/settings/system-general", {
      waitUntil: "domcontentloaded",
    });
    const switcher = page.getByRole("combobox", {
      name: "Organization",
      exact: true,
    });
    await expect(switcher.locator("option:checked")).toHaveText(
      `${displayName} (default)`,
      { timeout: 20_000 },
    );
    const audit = await auditSettingsAtBottom(page);
    expect(audit.pageWidth, JSON.stringify(audit)).toBeLessThanOrEqual(
      audit.viewportWidth + 1,
    );
  });

  test("mobile Settings navigation is viewport-bounded and independently scrollable", async ({
    page,
  }) => {
    await page.setViewportSize(MOBILE_VIEWPORTS[0]);
    await page.goto("/settings/system-general", {
      waitUntil: "domcontentloaded",
    });
    await expect(page).toHaveURL(
      (url) => url.pathname === "/settings/system-general",
      {
        timeout: 15000,
      },
    );

    await page
      .getByRole("main")
      .getByRole("button", { name: "Settings", exact: true })
      .click();
    const navigation = page.getByLabel("Settings navigation", { exact: true });
    await expect(navigation).toBeVisible();

    const geometry = await navigation.evaluate((element) => {
      const style = window.getComputedStyle(element);
      return {
        clientHeight: element.clientHeight,
        scrollHeight: element.scrollHeight,
        overflowY: style.overflowY,
        viewportHeight: window.innerHeight,
      };
    });

    expect(["auto", "scroll"]).toContain(geometry.overflowY);
    expect(geometry.clientHeight).toBeLessThan(geometry.viewportHeight);
    expect(geometry.scrollHeight).toBeGreaterThan(geometry.clientHeight);
  });
});
