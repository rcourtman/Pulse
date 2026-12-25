import { expect, test } from "@playwright/test";
import { apiRequest, ensureSessionAuthenticated, getMockMode } from "../helpers";
import { type ProxmoxHost, startProxmoxHost } from "./outsideWorld";

/**
 * Journey: a user adds a Proxmox host in Settings and sees it on the Proxmox
 * page with live readings, then removes it.
 *
 * Only the Proxmox API is a stand-in. Its certificate is self-signed, as on a
 * fresh Proxmox install, so the user has to pin the fingerprint first.
 */
// Pulse polls every 10 seconds and the page shows a reading a cycle later, so
// 20 seconds is normal. The rest is room for a busy runner.
const POLL_TIMEOUT = 60_000;

test.describe("Journey: add a Proxmox host", () => {
  test.skip(
    process.env.PULSE_E2E_AGENT_JOURNEY !== "true",
    "Runs in the dedicated non-mock lane",
  );

  let proxmox: ProxmoxHost;
  // Unique, so a retry cannot meet what an interrupted attempt left behind.
  let name: string;

  test.beforeEach(async ({ page }) => {
    const attempt = Date.now().toString(36);
    name = `Journey Proxmox ${attempt}`;
    proxmox = await startProxmoxHost(`journey-pve-${attempt}`);
    await ensureSessionAuthenticated(page);
    expect((await getMockMode(page)).enabled).toBe(false);
  });

  test.afterEach(async ({ page }) => {
    // The journey removes its own host. This covers a run that failed earlier.
    const response = await apiRequest(page, "/api/config/nodes");
    for (const node of (await response.json()) as { id: string; host: string }[]) {
      if (node.host !== proxmox.url) continue;
      await apiRequest(page, `/api/config/nodes/${node.id}`, { method: "DELETE" });
    }
    await proxmox.close();
  });

  test("adds the host, shows its guests and live load, and removes it", async ({
    page,
  }) => {
    test.setTimeout(180_000);

    await page.goto("/settings/infrastructure");
    await page.getByRole("button", { name: "Add infrastructure" }).first().click();
    await page
      .getByRole("dialog", { name: "Add infrastructure" })
      .getByRole("button", { name: /Proxmox VE/ })
      .click();

    const form = page.getByRole("dialog", { name: "Add Proxmox VE" });
    await form.getByLabel(/^Endpoint URL/).fill(proxmox.url);
    await form.getByLabel(/^Node Name/).fill(name);
    await form.getByRole("button", { name: "Manual Token Setup" }).click();
    await form.getByLabel(/^Token ID/).fill(proxmox.tokenId);
    await form.getByLabel(/^Token Value/).fill(proxmox.tokenSecret);

    const testConnection = form.getByRole("button", { name: "Test connection" });
    const testResult = form.getByRole("status", {
      name: "Connection test result",
    });
    await testConnection.click();
    await expect(testResult).toContainText("Pulse does not trust this server's certificate");
    await form.getByLabel(/^SSL Fingerprint/).fill(proxmox.fingerprint);
    await testConnection.click();
    await expect(testResult).toContainText("Nodes reported: 1");
    await form.getByRole("button", { name: "Add node" }).click();
    await expect(form).toBeHidden();

    const connection = page.getByRole("row").filter({ hasText: name });
    await expect(connection).toBeVisible();

    await page.goto("/proxmox");
    const node = page.getByRole("row").filter({
      has: page.getByRole("button", { name: `Show guests on ${name}` }),
    });
    await expect(node).toContainText("21%", { timeout: POLL_TIMEOUT });
    await expect(page.getByText(proxmox.vm.name).first()).toBeVisible();
    await expect(page.getByText(proxmox.container.name).first()).toBeVisible();

    // The open page follows the host without a reload.
    proxmox.report.nodeCpu = 0.63;
    await expect(node).toContainText("63%", { timeout: POLL_TIMEOUT });
    expect(proxmox.refused).toEqual([]);

    await page.goto("/settings/infrastructure");
    await connection.getByRole("button", { name: "Manage" }).click();
    const manage = page.getByRole("dialog", { name: `Manage ${name}` });
    await manage.getByRole("button", { name: "Delete connection" }).click();
    await manage.getByRole("button", { name: "Click again to confirm" }).click();
    await expect(connection).toHaveCount(0);

    await page.goto("/proxmox");
    await expect(page.getByRole("main")).toBeVisible();
    await expect(page.getByText(proxmox.vm.name)).toHaveCount(0);
    const state = await (await apiRequest(page, "/api/state")).json();
    expect(JSON.stringify(state)).not.toContain(proxmox.vm.name);
  });
});
