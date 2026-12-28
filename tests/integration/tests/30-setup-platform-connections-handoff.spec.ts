import { test, expect } from "@playwright/test";
import { ensureAuthenticated } from "./helpers";

test.describe("Setup completion Add infrastructure handoff", () => {
  test("preview exposes Add infrastructure as the canonical first source choice", async ({
    page,
  }) => {
    await ensureAuthenticated(page);
    await page.goto("/preview/setup-complete", {
      waitUntil: "domcontentloaded",
    });

    // Alpha and beta builds ask what to monitor on a page of its own.
    const chooseWhatToMonitor = page.getByRole("button", {
      name: "Choose what to monitor",
      exact: true,
    });
    await expect(
      chooseWhatToMonitor.or(page.getByText("Connect your first system")),
    ).toBeVisible();

    if (await chooseWhatToMonitor.isVisible()) {
      await expect(
        page.getByRole("heading", { name: "Your account is ready" }),
      ).toBeVisible();
      await chooseWhatToMonitor.click();
      const question = page.getByRole("heading", {
        name: "What should Pulse look after first?",
      });
      // Pulse skips the question when it already has systems, as with demo data.
      const alerts = page
        .getByRole("link", { name: /^Alerts/ })
        .or(page.getByRole("button", { name: /^Alerts/ }))
        .first();
      await expect(question.or(alerts)).toBeVisible();
      if (await question.isVisible()) {
        await page.getByRole("link", { name: /^Something else/ }).click();
      } else {
        await page.goto("/settings/infrastructure?add=pick");
      }
    } else {
      await expect(
        page.getByText("Connect your first system"),
      ).toBeVisible();
      await expect(
        page.getByRole("button", { name: "Add infrastructure", exact: true }),
      ).toBeVisible();
      await expect(
        page.getByRole("button", { name: "Install Pulse Agent" }),
      ).toBeVisible();
      await expect(
        page.getByText(
          "Connect Proxmox, TrueNAS, or VMware through their API, or run the Pulse Agent installer on a standalone host. On Proxmox nodes, the agent can add host-local temperatures and SMART data when available.",
        ),
      ).toBeVisible();

      await page
        .getByRole("button", { name: "Add infrastructure", exact: true })
        .click();
    }
    await page.waitForURL(/\/settings\/infrastructure\?add=pick$/, {
      timeout: 15_000,
    });
    const addDialog = page.getByRole("dialog", { name: "Add infrastructure" });
    await expect(addDialog).toBeVisible();
    await expect(
      addDialog.getByText("Choose how Pulse should connect"),
    ).toBeVisible();
    await expect(
      addDialog.getByRole("button", { name: /Detect API platform/i }),
    ).toBeVisible();
    await expect(
      addDialog.getByRole("button", { name: /Install Pulse Agent/i }),
    ).toBeVisible();
  });

  test("preview exposes the VMware-connected continuation scenario through Infrastructure", async ({
    page,
  }) => {
    await ensureAuthenticated(page);
    await page.goto("/preview/setup-complete?scenario=vmware-api-backed", {
      waitUntil: "domcontentloaded",
    });

    await expect(
      page.getByRole("heading", {
        name: "First monitored system connected",
        exact: true,
      }),
    ).toBeVisible();
    await expect(page.getByText("VMware vSphere")).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Open Infrastructure" }),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Add infrastructure", exact: true }),
    ).toBeVisible();

    await page.getByRole("button", { name: "Open Infrastructure" }).click();
    await page.waitForURL(/\/settings\/infrastructure$/, { timeout: 15_000 });
    await expect(
      page.getByText("Connected systems", { exact: true }),
    ).toBeVisible();
  });
});
