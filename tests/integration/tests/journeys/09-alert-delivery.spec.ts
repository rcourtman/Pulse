import { expect, type Page, test } from "@playwright/test";
import { apiRequest, ensureSessionAuthenticated, getMockMode } from "../helpers";
import {
  type MailServer,
  OUTSIDE_HOST_CIDRS,
  startMailServer,
  startWebhookReceiver,
  type WebhookReceiver,
} from "./outsideWorld";

/**
 * Journey: a user sets up a webhook and email, a machine runs hot, and both
 * destinations hear about the alert and then about the recovery.
 *
 * The machine is an agent report and the destinations are local receivers.
 * Everything between them, from threshold to delivery, is the real backend.
 */
const RECIPIENT = "oncall@journey.test";

async function readJSON(page: Page, endpoint: string): Promise<any> {
  const response = await apiRequest(page, endpoint);
  expect(response.ok(), `${endpoint}: ${response.status()}`).toBe(true);
  return response.json();
}

async function send(
  page: Page,
  method: "POST" | "PUT" | "DELETE",
  endpoint: string,
  data?: unknown,
): Promise<any> {
  const response = await apiRequest(page, endpoint, { method, data });
  const body = await response.text();
  expect(response.ok(), `${method} ${endpoint}: ${response.status()} ${body}`).toBe(true);
  return body ? JSON.parse(body) : undefined;
}

test.describe("Journey: an alert reaches the user", () => {
  test.skip(
    process.env.PULSE_E2E_AGENT_JOURNEY !== "true",
    "Runs in the dedicated non-mock lane",
  );

  let webhook: WebhookReceiver;
  let mail: MailServer;
  let restore: Array<() => Promise<unknown>>;

  test.beforeEach(async ({ page }) => {
    restore = [];
    webhook = await startWebhookReceiver();
    mail = await startMailServer();
    await ensureSessionAuthenticated(page);
    expect((await getMockMode(page)).enabled).toBe(false);

    const alerts = await readJSON(page, "/api/alerts/config");
    const email = await readJSON(page, "/api/notifications/email");
    const { webhookAllowedPrivateCIDRs = "" } = await readJSON(
      page,
      "/api/system/settings",
    );
    restore.push(
      () => send(page, "PUT", "/api/alerts/config", alerts),
      () => send(page, "PUT", "/api/notifications/email", email),
      () =>
        send(page, "POST", "/api/system/settings/update", {
          webhookAllowedPrivateCIDRs,
        }),
    );

    await send(page, "POST", "/api/system/settings/update", {
      webhookAllowedPrivateCIDRs: OUTSIDE_HOST_CIDRS,
    });
    // Alert on the first hot report instead of after the default minutes.
    await send(page, "PUT", "/api/alerts/config", {
      ...alerts,
      enabled: true,
      activationState: "pending_review",
      timeThresholds: { ...alerts.timeThresholds, agent: 0 },
      metricTimeThresholds: { agent: { cpu: 0 } },
      metricEvaluationWindows: { agent: { cpu: 0 } },
      agentDefaults: { ...alerts.agentDefaults, cpu: { trigger: 80, clear: 75 } },
      schedule: {
        ...alerts.schedule,
        notifyOnResolve: true,
        grouping: { enabled: false, window: 0, byNode: false, byGuest: false },
      },
    });
  });

  test.afterEach(async ({ page }) => {
    const webhooks = await readJSON(page, "/api/notifications/webhooks");
    for (const saved of webhooks as { id: string; name: string }[]) {
      if (saved.name !== "Journey webhook") continue;
      await send(page, "DELETE", `/api/notifications/webhooks/${saved.id}`);
    }
    for (const step of restore) await step();
    await webhook.close();
    await mail.close();
  });

  test("delivers the alert and the recovery by webhook and email", async ({
    page,
  }) => {
    test.setTimeout(120_000);
    const hostname = `journey-hot-${Date.now()}`;
    const report = (cpuUsagePercent: number) =>
      send(page, "POST", "/api/agents/agent/report", {
        agent: { id: `agent-${hostname}`, version: "1.0.0-e2e", type: "unified" },
        host: {
          id: hostname,
          machineId: hostname,
          hostname,
          platform: "linux",
          cpuCount: 4,
        },
        metrics: {
          cpuUsagePercent,
          memory: { totalBytes: 8e9, usedBytes: 2e9, freeBytes: 6e9, usage: 25 },
        },
        timestamp: new Date().toISOString(),
      });

    await page.goto("/alerts/notifications");
    await page.getByRole("button", { name: "Turn on delivery" }).click();
    await expect(
      page.getByRole("heading", { name: "Notifications are paused" }),
    ).toBeHidden();

    await page.getByRole("button", { name: "+ Add Webhook" }).click();
    await page.getByLabel("Name", { exact: true }).fill("Journey webhook");
    await page.getByLabel("Webhook URL").fill(webhook.url);
    await page.getByRole("button", { name: "Add Webhook", exact: true }).click();
    const savedWebhook = page.locator("[data-webhook-id]");
    await expect(savedWebhook).toHaveCount(1);
    await expect(
      savedWebhook.getByRole("button", { name: /Journey webhook$/, pressed: true }),
    ).toBeVisible();

    await page.getByRole("button", { name: /^Email notifications/ }).click();
    await page.getByLabel("SMTP server").fill(mail.host);
    await page.getByLabel("SMTP port").fill(String(mail.port));
    await page.getByLabel("From address").fill("pulse@journey.test");
    await page.getByLabel(/^Recipients/).fill(RECIPIENT);
    await page.getByRole("button", { name: "Show advanced options" }).click();
    await page.getByLabel("Security").selectOption({ label: "None" });
    await page.getByRole("button", { name: "Save Changes" }).click();
    await expect
      .poll(async () => (await readJSON(page, "/api/notifications/email")).server)
      .toBe(mail.host);
    expect(webhook.deliveries).toEqual([]);
    expect(mail.messages).toEqual([]);

    const { agentId } = await report(96);
    restore.unshift(() => send(page, "DELETE", `/api/agents/agent/${agentId}`));

    await page.goto("/alerts/overview");
    await expect(page.getByText(hostname).first()).toBeVisible({ timeout: 30_000 });

    const alertId = `agent:${hostname}::metric-threshold:cpu`;
    // The default webhook body names its event: "alert", then "resolved".
    const heard = () =>
      webhook.deliveries.map(({ body }) => [
        body.event,
        ...body.alerts.map((alert: { id: string }) => alert.id),
      ]);
    await expect.poll(heard, { timeout: 30_000 }).toEqual([["alert", alertId]]);
    expect(webhook.deliveries[0].body.alerts[0]).toMatchObject({
      type: "cpu",
      resourceName: hostname,
      value: 96,
      threshold: 80,
    });
    const subjects = () => mail.messages.map(({ subject }) => subject);
    await expect.poll(subjects, { timeout: 30_000 }).toEqual([
      expect.stringContaining(hostname),
    ]);
    expect(mail.messages[0]).toMatchObject({
      from: "pulse@journey.test",
      to: [RECIPIENT],
    });

    await report(12);
    await expect.poll(heard, { timeout: 30_000 }).toEqual([
      ["alert", alertId],
      ["resolved", alertId],
    ]);
    await expect.poll(subjects, { timeout: 30_000 }).toEqual([
      expect.stringContaining(hostname),
      expect.stringMatching(new RegExp(`Resolved.*${hostname}`, "i")),
    ]);
    // The overview is still open and drops the alert by itself.
    await expect(page.getByText("No active alerts").first()).toBeVisible();
  });
});
