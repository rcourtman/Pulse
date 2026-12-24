import { expect, type Page, test } from "@playwright/test";
import {
  type InstalledPulse,
  installPulseWithUpdate,
  runningVersion,
  setUpAndSignIn,
} from "./disposablePulse";

/**
 * Journey: a user updates Pulse from Settings. A release signed by anyone else
 * is refused and changes nothing. A genuine one replaces the installed binary,
 * Pulse comes back on it, and the user is still signed in with their settings.
 */
test.describe("Journey: update Pulse from Settings", () => {
  test.skip(
    process.env.PULSE_E2E_AGENT_JOURNEY !== "true",
    "Runs in the dedicated non-mock lane",
  );

  let pulse: InstalledPulse | undefined;

  test.afterEach(async () => {
    await pulse?.close();
    pulse = undefined;
  });

  const startUpdate = async (page: Page) => {
    await page.getByRole("button", { name: "Install Update" }).click();
    const confirm = page.getByRole("dialog", { name: "Confirm update" });
    await confirm.getByRole("checkbox").check();
    await confirm.getByRole("button", { name: "Start Update" }).click();
    return page.getByRole("dialog", { name: "Updating Pulse" });
  };

  test("refuses a release it cannot trust, then installs the genuine one", async ({
    browser,
  }) => {
    test.setTimeout(150_000);
    pulse = await installPulseWithUpdate();
    const { version, releaseVersion } = pulse;

    const context = await browser.newContext({ baseURL: pulse.url });
    try {
      const page = await context.newPage();
      await setUpAndSignIn(page);
      expect(await runningVersion(page)).toBe(version);

      pulse.signRelease("untrusted");
      await page.goto("/settings/system-updates");
      await page.getByRole("button", { name: "Check Now" }).click();
      const refused = await startUpdate(page);
      await expect(refused).toContainText("Update Failed", { timeout: 60_000 });
      await expect(refused).toContainText(/signature/i);
      expect(pulse.installedVersion()).toBe(version);
      expect(await runningVersion(page)).toBe(version);

      pulse.signRelease("trusted");
      await page.reload();
      const reloaded = page.waitForEvent("load", { timeout: 90_000 });
      await startUpdate(page);
      // Pulse restarts and the page reloads itself onto the new version.
      await reloaded;
      expect(await runningVersion(page)).toBe(releaseVersion);
      expect(pulse.installedVersion()).toBe(releaseVersion);
      await expect(page.getByText("Server version")).toBeVisible();
      await expect(page.getByRole("main")).toContainText(releaseVersion);
      await expect(page.getByRole("main")).toContainText("Up to date");
    } finally {
      await context.close();
    }
  });
});
