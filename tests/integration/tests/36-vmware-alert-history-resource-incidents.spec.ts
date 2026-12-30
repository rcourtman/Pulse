import { expect } from "@playwright/test";
import { test } from "./native-visibility";
import { ensureAuthenticated } from "./helpers";

test.describe("VMware alert history resource incidents", () => {
  test.setTimeout(180_000);

  test("opens VMware resource incidents through the shared alert history surface", async ({
    page,
    isMobile,
    context,
    browserName,
  }, testInfo) => {
    // Recent timestamps keep the fixture inside the history view's default
    // period window; fixed dates silently age out of it.
    const INCIDENT_START = new Date(Date.now() - 30 * 60 * 1000).toISOString();
    const INCIDENT_LAST_SEEN = new Date(
      Date.now() - 28 * 60 * 1000,
    ).toISOString();
    await page.route("**/api/alerts/config", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          enabled: true,
          activationState: "active",
        }),
      });
    });

    await page.route("**/api/alerts/active", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify([]),
      });
    });

    await page.route("**/api/alerts/history**", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify([
          {
            id: "unified-incident-vm-app-01-vmware-alarm-21-vmware-alarm-state",
            type: "resource-incident",
            level: "critical",
            resourceId: "vm:app-01",
            resourceName: "app-01",
            node: "esxi-01.lab.local",
            nodeDisplayName: "ESXi 01",
            instance: "VMware",
            message: "VM vm-201 has VMware alarm VM replication fault (red)",
            value: 0,
            threshold: 0,
            startTime: INCIDENT_START,
            lastSeen: INCIDENT_LAST_SEEN,
            acknowledged: false,
            metadata: {
              incidentCategory: "health",
              incidentLabel: "VM Health Issue",
              vmwareConnectionId: "vc-1",
            },
          },
        ]),
      });
    });

    let incidentReads = 0;
    let refreshed = false;
    await page.route("**/api/alerts/incidents**", async (route) => {
      const requestUrl = new URL(route.request().url());
      if (requestUrl.searchParams.get("resource_id") !== "vm:app-01") {
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify([]),
        });
        return;
      }

      incidentReads++;
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify([
          {
            id: "incident-1",
            alertIdentifier:
              "unified-incident-vm-app-01-vmware-alarm-21-vmware-alarm-state",
            alertType: "Resource Health",
            level: "critical",
            resourceId: "vm:app-01",
            resourceName: "app-01",
            resourceType: "vm",
            node: "esxi-01.lab.local",
            instance: "VMware",
            message: refreshed ? "Replication incident updated after return" : "VM vm-201 has VMware alarm VM replication fault (red)",
            status: "open",
            openedAt: INCIDENT_START,
            acknowledged: false,
            events: [
              {
                id: "event-1",
                type: "alert_fired",
                timestamp: INCIDENT_START,
                summary: "Alert fired",
                details: {
                  vmwareConnectionId: "vc-1",
                },
              },
            ],
          },
        ]),
      });
    });

    await page.route("**/api/resources**", async (route) => {
      const requestUrl = new URL(route.request().url());
      if (requestUrl.pathname !== "/api/resources") {
        await route.continue();
        return;
      }

      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          data: [
            {
              id: "vm:app-01",
              type: "vm",
              name: "app-01",
              displayName: "app-01",
              platformId: "vm:app-01",
              platformType: "vmware-vsphere",
              sourceType: "api",
              sources: ["vmware"],
              status: "warning",
              lastSeen: INCIDENT_LAST_SEEN,
              vmware: {
                connectionId: "vc-1",
                connectionName: "Lab VC",
                vcenterHost: "vc.lab.local",
                managedObjectId: "vm-201",
                entityType: "vm",
                overallStatus: "red",
                activeAlarmCount: 1,
                activeAlarmSummary: "VM replication fault (red)",
                recentTaskCount: 1,
                recentTaskSummary: "Create snapshot (success)",
                snapshotCount: 2,
              },
              incidents: [
                {
                  provider: "vmware",
                  nativeId: "alarm-21",
                  code: "vmware_alarm_state",
                  severity: "critical",
                  source: "vmware",
                  summary:
                    "VM vm-201 has VMware alarm VM replication fault (red)",
                  startedAt: INCIDENT_START,
                },
              ],
            },
          ],
          meta: {
            page: 1,
            limit: 200,
            total: 1,
            totalPages: 1,
          },
        }),
      });
    });

    await ensureAuthenticated(page);

    // Alert history also incorporates the live active-alert snapshot. Keep
    // this fixture authoritative after authentication instead of letting the
    // mock estate's websocket frame replace the routed history.
    await page.routeWebSocket("**/ws*", () => {});

    await page.goto("/alerts/history", {
      waitUntil: "domcontentloaded",
    });

    const letsGoButton = page.getByRole("button", { name: "Let's go" });
    if (
      await letsGoButton
        .waitFor({ state: "visible", timeout: 3000 })
        .then(() => true)
        .catch(() => false)
    ) {
      await letsGoButton.click();
    }

    await expect(
      page.getByRole("heading", { name: "Alert History" }),
    ).toBeVisible();
    const historyItem = (
      isMobile
        ? page.getByTestId("alert-history-mobile-list").locator("article")
        : page.locator("tr")
    )
      .filter({ hasText: "app-01" })
      .first();
    await expect(historyItem).toContainText(
      "VM vm-201 has VMware alarm VM replication fault (red)",
    );
    // A phone row keeps its actions inside until it is opened.
    if (isMobile) await historyItem.locator("summary").click();
    await historyItem.getByRole("button", { name: /^Resource incidents for / }).click();

    const incidentsHeading = page.getByRole("heading", {
      name: "Resource incidents",
    });
    const incidentsPanel = incidentsHeading.locator("xpath=../../..");
    await expect(
      incidentsPanel.getByText(
        "VM vm-201 has VMware alarm VM replication fault (red)",
      ),
    ).toBeVisible();
    await expect(incidentsHeading).toBeVisible();
    // "Resource Health" renders as both the incident label and a type badge
    // inside the drawer.
    await expect(
      incidentsPanel.getByText("Resource Health").first(),
    ).toBeVisible();

    // Application route and real history-row control; incident HTTP is routed
    // above and WebSocket is suppressed. This is not installed acceptance.
    if (browserName === "chromium" && !isMobile && process.env.PULSE_E2E_INCIDENT_FOREGROUND === "1") {
      const refresh = incidentsPanel.getByRole("button", { name: "Refresh", exact: true });
      await expect(refresh).toBeEnabled();
      expect(incidentReads).toBe(1);
      console.log(JSON.stringify({ stage: "application-incident-initial-read-settled", incidentReads,
        tokenAuthenticationPresent: await page.evaluate(() => Boolean(sessionStorage.getItem("pulse_auth"))),
        liveWebSocket: false, incidentHTTP: "mocked" }));
      const other = await context.newPage();
      try {
        await other.goto("about:blank");
        await other.bringToFront();
        await expect.poll(() => page.evaluate(() => document.visibilityState), {
          message: "Native background preflight must pass; forced visibility is not foreground evidence",
        }).toBe("hidden");
        refreshed = true;
        await page.bringToFront();
        await expect.poll(() => page.evaluate(() => document.visibilityState)).toBe("visible");
        await expect(refresh).toBeEnabled();
        expect(incidentReads).toBe(1);
        await refresh.click();
        await expect(incidentsPanel.getByText("Replication incident updated after return", { exact: true })).toBeVisible();
        await expect(refresh).toBeEnabled();
        expect(incidentReads).toBe(2);
        console.log(JSON.stringify({ scenario: "application-history-foreground-refresh", incidentReads,
          authentication: "ensureAuthenticated helper", incidentHTTP: "mocked", liveWebSocket: false,
          visibility: "native hidden then visible", freeze: false }));
      } finally {
        await other.close();
      }
    }
    await page.screenshot({
      path: testInfo.outputPath("vmware-alert-history-resource-incidents.png"),
      fullPage: true,
    });
  });
});
