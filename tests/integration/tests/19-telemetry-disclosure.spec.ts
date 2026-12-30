import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  test as base,
  expect,
  type Locator,
  type Page,
} from "@playwright/test";
import { createAuthenticatedStorageState } from "./helpers";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const EXPECTED_TELEMETRY_SCHEMA_VERSION = 28;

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
        `telemetry-disclosure-${workerInfo.project.name}.json`,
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

async function expectPopupDoc(
  page: Page,
  link: Locator,
  pathname: string,
  expectedText: string,
) {
  const [popup] = await Promise.all([page.waitForEvent("popup"), link.click()]);

  // A new tab can report its empty first page as loaded before it navigates.
  await popup.waitForURL((url) => url.pathname === pathname, {
    waitUntil: "domcontentloaded",
  });
  await expect(popup.locator("body")).toContainText(expectedText);
  await expect(popup.locator("body")).toContainText("successful_history_reads_over_7d_30d");
  await expect(popup.locator("body")).toContainText("Selecting a long range alone does not count");
  await expect(popup.locator("body")).toContainText("reporting_repeat_backup_health_periods_30d");
  await expect(popup.locator("body")).toContainText("Independent investigation measurements (schema v23)");
  await expect(popup.locator("body")).toContainText("pulse_intelligence_patrol_investigation_handoff_missing_evidence_30d");
  await expect(popup.locator("body")).toContainText("Schema v24 adds three infrastructure map counts");
  await expect(popup.locator("body")).toContainText("Schema v26 adds an availability flag and four bounded distinct-day counts");
  await expect(popup.locator("body")).toContainText("Schema v27 adds one count in the same way as the map's");
  await expect(popup.locator("body")).toContainText("Schema v28 adds one content-free count");
  await popup.getByText("Schema v23 starts", { exact: false }).scrollIntoViewIfNeeded();
  await popup.screenshot({ path: test.info().outputPath("privacy-history-counter.png") });
  await popup.setViewportSize({ width: 390, height: 844 });
  await expect(popup.locator("body")).toContainText("Schema v23 starts");
  expect(await popup.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
  await popup.screenshot({ path: test.info().outputPath("privacy-investigation-counter-narrow.png") });
  await popup.close();
}

async function readTelemetryPreview(page: Page) {
  const preview = page.locator('pre[aria-label="Telemetry payload preview"]');
  await expect(preview).toBeVisible();
  return JSON.parse((await preview.textContent()) ?? "{}") as {
    install_id: string;
    event: string;
    schema_version: number;
    active_alerts_warning: number;
    alerts_resolution_under_15m_30d: number;
    alert_active_state_persistence_degraded_tenants: number;
    update_channel: string;
    update_check_outcome: string;
    update_available: boolean;
    successful_history_reads_over_7d_30d: number;
    reporting_generated_backup_health_30d: number;
    reporting_telemetry_available: boolean;
    reporting_observation_days: number;
    pulse_intelligence_patrol_investigation_telemetry_available: boolean;
    pulse_intelligence_patrol_investigation_observation_days: number;
    pulse_intelligence_patrol_investigation_runs_30d: number;
    infrastructure_map_topology_telemetry_available: boolean;
    infrastructure_map_topology_read_days_30d: number;
    infrastructure_map_topology_cli_days_30d: number;
    infrastructure_map_topology_mcp_days_30d: number;
    infrastructure_map_topology_anonymized_days_30d: number;
  };
}

async function showInvestigationRunCount(page: Page) {
  await page.locator('pre[aria-label="Telemetry payload preview"]').evaluate((pre) => {
    const node = pre.firstChild!;
    const offset = (node.textContent ?? "").indexOf("pulse_intelligence_patrol_investigation_runs_30d");
    const range = document.createRange();
    range.setStart(node, offset);
    range.setEnd(node, offset + "pulse_intelligence_patrol_investigation_runs_30d".length);
    for (let parent = pre.parentElement; parent; parent = parent.parentElement) {
      if (parent.scrollHeight > parent.clientHeight && /auto|scroll/.test(getComputedStyle(parent).overflowY)) {
        parent.scrollTop += range.getBoundingClientRect().top - parent.getBoundingClientRect().top - parent.clientHeight / 2;
      }
    }
    const rect = range.getBoundingClientRect();
    if (rect.top < 60 || rect.bottom > window.innerHeight - 60) {
      throw new Error("Reporting count must be in the visible preview before capture");
    }
  });
}

test.describe("Telemetry disclosure", () => {
  test.setTimeout(180_000);

  test("general settings opens the shipped privacy document", async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith("mobile-"),
      "Desktop-only telemetry disclosure coverage",
    );

    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/settings/system-general", {
      waitUntil: "domcontentloaded",
    });
    await page.waitForURL(/\/settings/, { timeout: 15_000 });

    // What is sent, for how long it is kept and how to turn it off stay on the
    // page. Only the full field list is behind the question mark.
    const visibleLine = page.getByText(/Pulse sends a usage summary/);
    await expect(visibleLine).toBeVisible();
    await expect(visibleLine).toContainText(
      "a rotating install ID, version, platform, counts and feature use, kept for up to 90 days",
    );
    await expect(visibleLine).toContainText("Turn it off with this switch.");
    await expect(
      page.getByRole("button", { name: "Outbound usage telemetry", exact: true }),
    ).toBeVisible();

    const helpButton = visibleLine.getByRole("button");
    await helpButton.click();

    const telemetrySummary = page.getByText(
      /rotating pseudonymous install ID, normalized release identity, runtime platform/i,
    );
    await expect(telemetrySummary).toBeVisible();
    await expect(telemetrySummary).toContainText(
      "Telemetry rows are retained for up to 90 days",
    );
    await expect(telemetrySummary).toContainText(
      "are not stored in telemetry rows",
    );

    await page.keyboard.press("Escape");
    await expect(telemetrySummary).toBeHidden();

    const disclosureLink = page
      .getByRole("link", { name: "Full details" })
      .first();
    await expect(disclosureLink).toHaveAttribute("href", "/docs/PRIVACY");
    await expectPopupDoc(
      page,
      disclosureLink,
      "/docs/PRIVACY",
      "Pulse has one outbound usage-data scope",
    );
  });

  test("reporting telemetry preserves the saved opt-out", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/settings/system-general", { waitUntil: "domcontentloaded" });
    const toggle = page.getByRole("button", { name: "Outbound usage telemetry", exact: true });
    await expect(toggle).toBeVisible();
    // Environment overrides intentionally lock the existing control. The
    // task-specific browser server also exercises the unlocked saved preference.
    if (await toggle.isDisabled()) {
      await expect(toggle).toBeDisabled();
      return;
    }
    const original = await toggle.getAttribute("aria-pressed");
    for (const state of ["true", "false"]) {
      if ((await toggle.getAttribute("aria-pressed")) !== state) {
        await toggle.focus();
        await toggle.press("Enter");
      }
      await expect(toggle).toHaveAttribute("aria-pressed", state);
      await expect(toggle).toBeEnabled();
      await page.reload({ waitUntil: "domcontentloaded" });
      await expect(toggle).toHaveAttribute("aria-pressed", state);
    }
    await page.screenshot({ path: test.info().outputPath("reporting-telemetry-opted-out.png") });
    if (original === "true") {
      await toggle.click();
      await expect(toggle).toHaveAttribute("aria-pressed", "true");
      await expect(toggle).toBeEnabled();
    }
  });

  test("general settings lets operators preview and rotate the telemetry payload", async ({
    page,
  }, testInfo) => {
    test.skip(
      testInfo.project.name.startsWith("mobile-"),
      "Desktop-only telemetry disclosure coverage",
    );

    await page.goto("/settings/system-general", {
      waitUntil: "domcontentloaded",
    });
    await page.waitForURL(/\/settings/, { timeout: 15_000 });

    await page.setViewportSize({ width: 1280, height: 800 });
    await page.getByRole("button", { name: "Preview payload" }).focus();
    await page.getByRole("button", { name: "Preview payload" }).press("Enter");

    const initialPreview = await readTelemetryPreview(page);
    expect(initialPreview.event).toBe("heartbeat");
    expect(typeof initialPreview.pulse_intelligence_patrol_investigation_telemetry_available).toBe("boolean");
    expect(initialPreview.pulse_intelligence_patrol_investigation_observation_days).toBeGreaterThanOrEqual(0);
    expect(initialPreview.pulse_intelligence_patrol_investigation_runs_30d).toBeGreaterThanOrEqual(0);
    if (!initialPreview.pulse_intelligence_patrol_investigation_telemetry_available) {
      expect(initialPreview.pulse_intelligence_patrol_investigation_runs_30d).toBe(0);
    }
    expect(initialPreview.install_id).toBeTruthy();
    expect(initialPreview.schema_version).toBe(
      EXPECTED_TELEMETRY_SCHEMA_VERSION,
    );
    expect(initialPreview.active_alerts_warning).toBeGreaterThanOrEqual(0);
    expect(
      initialPreview.alerts_resolution_under_15m_30d,
    ).toBeGreaterThanOrEqual(0);
    expect(
      initialPreview.alert_active_state_persistence_degraded_tenants,
    ).toBeGreaterThanOrEqual(0);
    // Schema v18 update discovery is always present and closed (#2285).
    expect(["stable", "rc", "unknown"]).toContain(
      initialPreview.update_channel,
    );
    expect([
      "not_checked",
      "up_to_date",
      "available",
      "no_release",
      "rate_limited",
      "network_error",
      "metadata_error",
      "skipped",
      "error",
    ]).toContain(initialPreview.update_check_outcome);
    expect(typeof initialPreview.update_available).toBe("boolean");
    expect(initialPreview.successful_history_reads_over_7d_30d).toBe(0);
    expect(initialPreview.reporting_generated_backup_health_30d).toBe(0);
    // Read-only Settings preview never creates reporting_activity.json on a
    // fresh install, so reporting telemetry is unavailable (0 observation days)
    // until real reporting activity or a periodic heartbeat initializes it.
    expect(typeof initialPreview.reporting_telemetry_available).toBe("boolean");
    if (initialPreview.reporting_telemetry_available) {
      expect(initialPreview.reporting_observation_days).toBeGreaterThanOrEqual(1);
    } else {
      expect(initialPreview.reporting_observation_days).toBe(0);
    }
    expect(typeof initialPreview.infrastructure_map_topology_telemetry_available).toBe("boolean");
    for (const val of [
      initialPreview.infrastructure_map_topology_read_days_30d,
      initialPreview.infrastructure_map_topology_cli_days_30d,
      initialPreview.infrastructure_map_topology_mcp_days_30d,
      initialPreview.infrastructure_map_topology_anonymized_days_30d,
    ]) {
      expect(Number.isInteger(val)).toBe(true);
      expect(val).toBeGreaterThanOrEqual(0);
      expect(val).toBeLessThanOrEqual(30);
    }
    if (!initialPreview.infrastructure_map_topology_telemetry_available) {
      expect(initialPreview.infrastructure_map_topology_read_days_30d).toBe(0);
    }
    expect(initialPreview.infrastructure_map_topology_cli_days_30d).toBeLessThanOrEqual(
      initialPreview.infrastructure_map_topology_read_days_30d,
    );
    expect(initialPreview.infrastructure_map_topology_mcp_days_30d).toBeLessThanOrEqual(
      initialPreview.infrastructure_map_topology_read_days_30d,
    );
    expect(initialPreview.infrastructure_map_topology_anonymized_days_30d).toBeLessThanOrEqual(
      initialPreview.infrastructure_map_topology_read_days_30d,
    );
    await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
    await page.getByRole("button", { name: "Copy JSON" }).click();
    const copiedPayload = JSON.parse(await page.evaluate(() => navigator.clipboard.readText()));
    expect(copiedPayload.schema_version).toBe(EXPECTED_TELEMETRY_SCHEMA_VERSION);
    expect(copiedPayload.pulse_intelligence_patrol_investigation_runs_30d).toBe(initialPreview.pulse_intelligence_patrol_investigation_runs_30d);
    expect(copiedPayload.infrastructure_map_topology_telemetry_available).toBe(initialPreview.infrastructure_map_topology_telemetry_available);
    expect(copiedPayload.infrastructure_map_topology_read_days_30d).toBe(initialPreview.infrastructure_map_topology_read_days_30d);
    expect(copiedPayload.infrastructure_map_topology_cli_days_30d).toBe(initialPreview.infrastructure_map_topology_cli_days_30d);
    expect(copiedPayload.infrastructure_map_topology_mcp_days_30d).toBe(initialPreview.infrastructure_map_topology_mcp_days_30d);
    expect(copiedPayload.infrastructure_map_topology_anonymized_days_30d).toBe(initialPreview.infrastructure_map_topology_anonymized_days_30d);
    await page.getByRole("button", { name: "Refresh payload" }).click();
    expect((await readTelemetryPreview(page)).successful_history_reads_over_7d_30d).toBe(0);
    // Fixture data must not create real extended-history usage.
    await showInvestigationRunCount(page);
    await page.screenshot({ path: testInfo.outputPath("telemetry-preview-desktop.png") });

    await page.setViewportSize({ width: 390, height: 844 });
    await expect(
      page.locator('pre[aria-label="Telemetry payload preview"]'),
    ).toBeVisible();
    expect(
      await page.evaluate(
        () =>
          document.documentElement.scrollWidth <=
          document.documentElement.clientWidth,
      ),
    ).toBe(true);

    page.once("dialog", (dialog) => dialog.accept());
    await page.getByRole("button", { name: "Reset ID" }).click();

    await expect
      .poll(async () => {
        const refreshedPreview = await readTelemetryPreview(page);
        return refreshedPreview.install_id;
      })
      .not.toBe(initialPreview.install_id);
    expect((await readTelemetryPreview(page)).successful_history_reads_over_7d_30d).toBe(0);
    await showInvestigationRunCount(page);
    await page.screenshot({ path: testInfo.outputPath("telemetry-preview-narrow.png") });
    await page.setViewportSize({ width: 768, height: 1024 });
    await showInvestigationRunCount(page);
    await page.screenshot({ path: testInfo.outputPath("telemetry-preview-intermediate.png") });
  });
});
