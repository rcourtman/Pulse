import { expect, type Page, test } from "@playwright/test";
import { type DisposablePulse, setUpAndSignIn, startPulse, TEST_HOST } from "./disposablePulse";
import { OUTSIDE_HOST_CIDRS, type ProxmoxHost, startProxmoxHost } from "./outsideWorld";

/**
 * Journeys: what a user set up and recorded outlives a restart, and a backup
 * file made in Settings brings a new server back to monitoring.
 *
 * Both run on servers of their own. The Proxmox API is the only stand-in.
 */
async function send(page: Page, endpoint: string, data: unknown, method = "POST") {
  const cookies = await page.context().cookies();
  const csrf = cookies.find(({ name }) => name === "pulse_csrf")?.value ?? "";
  const response = await page.request.fetch(endpoint, {
    method,
    data,
    headers: { "X-CSRF-Token": csrf },
  });
  const body = await response.text();
  expect(response.ok(), `${endpoint}: ${response.status()} ${body}`).toBe(true);
  return body ? JSON.parse(body) : undefined;
}

async function read(page: Page, endpoint: string): Promise<any> {
  const response = await page.request.get(endpoint);
  expect(response.ok(), `${endpoint}: ${response.status()}`).toBe(true);
  return response.json();
}

async function addProxmoxAndWebhook(page: Page, proxmox: ProxmoxHost, webhookURL: string) {
  await send(page, "/api/config/nodes", {
    type: "pve",
    name: "Journey Proxmox",
    host: proxmox.url,
    tokenName: proxmox.tokenId,
    tokenValue: proxmox.tokenSecret,
    fingerprint: proxmox.fingerprint,
    verifySSL: true,
  });
  await send(page, "/api/system/settings/update", {
    webhookAllowedPrivateCIDRs: OUTSIDE_HOST_CIDRS,
  });
  await send(page, "/api/notifications/webhooks", {
    name: "Journey webhook",
    url: webhookURL,
    method: "POST",
    service: "generic",
    enabled: true,
  });
}

/** The page shows a reading Proxmox gives only now, not a stored one. */
async function expectMonitored(page: Page, proxmox: ProxmoxHost, cpu: number) {
  proxmox.report.nodeCpu = cpu / 100;
  await page.goto("/proxmox");
  const node = page.getByRole("row").filter({
    has: page.getByRole("button", { name: "Show guests on Journey Proxmox" }),
  });
  await expect(node).toContainText(`${cpu}%`, { timeout: 60_000 });
  await expect(page.getByText(proxmox.vm.name).first()).toBeVisible();
}

async function expectWebhookListed(page: Page) {
  await page.goto("/alerts/notifications");
  await expect(page.getByText("Journey webhook").first()).toBeVisible();
}

test.describe("Journey: Pulse keeps what it was given", () => {
  test.skip(
    process.env.PULSE_E2E_AGENT_JOURNEY !== "true",
    "Runs in the dedicated non-mock lane",
  );

  let servers: DisposablePulse[];
  let proxmox: ProxmoxHost;
  let webhookURL: string;

  test.beforeEach(async () => {
    servers = [];
    proxmox = await startProxmoxHost("journey-pve", TEST_HOST);
    // Nothing is sent to it here. It only has to be an acceptable address.
    webhookURL = `http://${TEST_HOST}:9/journey`;
  });

  test.afterEach(async () => {
    for (const server of servers) server.close();
    await proxmox.close();
  });

  const start = async () => {
    const server = await startPulse();
    servers.push(server);
    return server;
  };

  test("a restart keeps the session, connections, destinations and history", async ({
    browser,
  }) => {
    test.setTimeout(240_000);
    const pulse = await start();
    const context = await browser.newContext({ baseURL: pulse.url });
    try {
      const page = await context.newPage();
      await setUpAndSignIn(page);
      await addProxmoxAndWebhook(page, proxmox, webhookURL);

      const alerts = await read(page, "/api/alerts/config");
      await send(
        page,
        "/api/alerts/config",
        {
          ...alerts,
          enabled: true,
          timeThresholds: { ...alerts.timeThresholds, agent: 0 },
          metricTimeThresholds: { agent: { cpu: 0 } },
          metricEvaluationWindows: { agent: { cpu: 0 } },
          agentDefaults: { ...alerts.agentDefaults, cpu: { trigger: 80, clear: 75 } },
        },
        "PUT",
      );
      const hostname = "journey-history";
      const report = (cpuUsagePercent: number) =>
        send(page, "/api/agents/agent/report", {
          agent: { id: `agent-${hostname}`, version: "1.0.0-e2e", type: "unified" },
          host: { id: hostname, machineId: hostname, hostname, platform: "linux", cpuCount: 4 },
          metrics: {
            cpuUsagePercent,
            memory: { totalBytes: 8e9, usedBytes: 2e9, freeBytes: 6e9, usage: 25 },
          },
          timestamp: new Date().toISOString(),
        });
      const activeAlerts = async () =>
        (await read(page, "/api/alerts/active")).filter(
          (alert: { type: string }) => alert.type === "cpu",
        ).length;
      const { agentId } = await report(96);
      await expect.poll(activeAlerts, { timeout: 30_000 }).toBe(1);
      await report(12);
      await expect.poll(activeAlerts, { timeout: 30_000 }).toBe(0);
      await expectMonitored(page, proxmox, 21);

      const recordedPoints = async (): Promise<{ timestamp: number }[]> =>
        (
          await read(
            page,
            `/api/metrics-store/history?resourceType=agent&resourceId=${agentId}&metric=cpu&range=1h`,
          )
        ).points;
      await expect
        .poll(async () => (await recordedPoints()).length, { timeout: 30_000 })
        .toBeGreaterThan(0);
      const restartedAt = Date.now();
      pulse.restart();
      await expect
        .poll(
          () => page.request.get("/api/health").then((r) => r.ok(), () => false),
          { timeout: 30_000 },
        )
        .toBe(true);

      // No second sign-in: the browser still holds its session.
      await expectMonitored(page, proxmox, 63);
      await expectWebhookListed(page);
      await page.goto("/alerts/history");
      await expect(page.getByRole("row").filter({ hasText: hostname }).first()).toBeVisible();
      // The machine has not reported since, so these are the stored readings.
      expect(
        (await recordedPoints()).filter(({ timestamp }) => timestamp < restartedAt),
      ).not.toEqual([]);
    } finally {
      await context.close();
    }
  });

  test("a backup restores monitoring on a new server", async ({ browser }) => {
    test.setTimeout(240_000);
    const passphrase = "journey backup passphrase";
    const original = await start();
    const first = await browser.newContext({ baseURL: original.url });
    const contexts = [first];
    try {
      const page = await first.newPage();
      await setUpAndSignIn(page);
      await addProxmoxAndWebhook(page, proxmox, webhookURL);

      await page.goto("/settings/system-recovery");
      await page.getByRole("button", { name: "Create Backup" }).click();
      const exporting = page.getByRole("dialog", { name: "Export configuration" });
      await exporting.locator("#backup-export-passphrase").fill(passphrase);
      await exporting.locator("#backup-export-passphrase-confirmation").fill(passphrase);
      const downloading = page.waitForEvent("download");
      await exporting.getByRole("button", { name: "Export", exact: true }).click();
      const backup = await (await downloading).path();
      original.close();
      servers = [];

      const replacement = await start();
      const second = await browser.newContext({ baseURL: replacement.url });
      contexts.push(second);
      const restored = await second.newPage();
      await setUpAndSignIn(restored);
      expect(await read(restored, "/api/config/nodes")).toEqual([]);

      await restored.goto("/settings/system-recovery");
      await restored.getByRole("button", { name: "Restore Backup" }).click();
      const importing = restored.getByRole("dialog", { name: "Import configuration" });
      await importing.locator("#backup-import-file").setInputFiles(backup);
      const secret = importing.locator("#backup-import-passphrase");
      const submit = importing.getByRole("button", { name: "Import", exact: true });
      await secret.fill("not the passphrase");
      await submit.click();
      await expect(importing).toContainText("Failed to import configuration");
      expect(await read(restored, "/api/config/nodes")).toEqual([]);

      await secret.fill(passphrase);
      const reloaded = restored.waitForEvent("load");
      await submit.click();
      await reloaded;
      await expectMonitored(restored, proxmox, 47);
      await expectWebhookListed(restored);
    } finally {
      for (const context of contexts) await context.close();
    }
  });
});
