import fs from "node:fs";
import { expect, test, type Page } from "@playwright/test";
import { ensureAuthenticated } from "./helpers";

const releases = JSON.parse(
  fs.readFileSync(
    new URL(
      "../../../frontend-modern/src/utils/featureReleases.json",
      import.meta.url,
    ),
    "utf8",
  ),
);
const path = "/proxmox/backups/coverage";
const button = "Compare availability";

async function setup(page: Page, development: boolean) {
  await ensureAuthenticated(page);
  const start = Math.floor(Date.now() / 60000) * 60000 - 3600000;
  const at = (seconds: number) =>
    new Date(start + seconds * 1000).toISOString();
  if (development) {
    await page.route("**/api/version", async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        json: { ...(await response.json()), featureReleaseTestBuild: true },
      });
    });
  }
  const guest = {
    id: "lab-node-a-104",
    type: "vm",
    name: "resolver",
    status: "online",
    lastSeen: at(600),
    vmid: 104,
    node: "node-a",
    instance: "lab",
    platformType: "proxmox-pve",
    sources: ["proxmox"],
    proxmox: {
      runtimeStatus: "running",
      nodeName: "node-a",
      instance: "lab",
      vmid: 104,
      cpus: 2,
      uptime: 3600,
    },
  };
  let newer = false;
  let recorded = true;
  let checks = true;
  const resources = ["during", "after", "gap", "revised", "error", "slow"].map(
    (targetId) => ({
      id: "availability:" + targetId,
      type: "network-endpoint",
      name: targetId === "during" ? "Local resolver" : "DNS " + targetId,
      status: "online",
      platformType: "availability",
      sources: ["availability"],
      lastSeen: at(600),
      availability: {
        targetId,
        protocol: "dns",
        address: "resolver.local",
        port: 53,
        enabled: true,
        available: true,
      },
    }),
  );
  await page.routeWebSocket("**/ws*", () => {});
  await page.route("**/api/resources**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname !== "/api/resources") return route.continue();
    const data = [guest, ...(checks ? resources : [])].filter((item) => {
      const types = url.searchParams.get("type")?.split(",");
      return !types || types.includes(item.type);
    });
    await route.fulfill({
      json: {
        data,
        meta: {
          page: 1,
          limit: 100,
          total: data.length,
          totalPages: data.length ? 1 : 0,
        },
        links: { next: null },
      },
    });
  });
  await page.route("**/api/backups/pve", (route) =>
    route.fulfill({
      json: {
        data: {
          storageBackups: [
            {
              id: "disk-104",
              node: guest.node,
              instance: guest.instance,
              vmid: 104,
              type: "vm",
              time: at(newer ? 900 : 600),
              storage: "local",
              format: "zst",
              size: 1048576,
              protected: false,
            },
          ],
          guestSnapshots: [],
          backupTasks: [
            {
              id: "backup-104",
              node: guest.node,
              instance: guest.instance,
              type: "vzdump",
              vmid: 104,
              status: "OK",
              startTime: at(0),
              endTime: at(600),
              guestTimingRecorded: recorded,
            },
          ],
        },
      },
    }),
  );
  await page.route("**/api/backups/pbs", (route) =>
    route.fulfill({ json: { data: { backups: [] } } }),
  );
  await page.route("**/api/recovery/postures?**", (route) =>
    route.fulfill({
      json: {
        data: [
          {
            subjectResourceId: guest.id,
            state: "unknown",
            freshness: "current",
            verification: "unknown",
            coverage: "partial",
            providerStates: [],
            repositoryResourceIds: [],
            evidenceIds: [],
            explanation:
              "A backup is listed, but its verification status is unknown.",
            evaluatedAt: at(600),
          },
        ],
        policy: {
          freshnessWindowSeconds: 604800,
          verificationWindowSeconds: 604800,
          requireVerification: true,
        },
      },
    }),
  );
  let fail = true;
  let reads = 0;
  let release!: () => void;
  const delayed = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/api/availability-history", async (route) => {
    const body = route.request().postDataJSON();
    if (!body.window) return route.continue();
    expect(body.window).toEqual({ start: at(0), end: at(600) });
    expect(body.targetIds).toHaveLength(1);
    reads++;
    const targetId = body.targetIds[0];
    if (targetId === "slow") await delayed;
    if (targetId === "error" && fail) {
      fail = false;
      return route.fulfill({ status: 400, json: { error: "unavailable" } });
    }
    const span = (
      a: number,
      b: number,
      outcome = "reachable",
      revision = 2,
    ) => ({ start: at(a), end: at(b), outcome, revision });
    const offset = targetId === "after" ? 600 : 150;
    const intervals =
      targetId === "gap"
        ? []
        : targetId === "revised"
          ? [span(-300, 900, "unreachable", 1)]
          : [
              span(-300, offset),
              span(offset, offset + 75, "unreachable"),
              span(offset + 75, 900),
            ];
    await route.fulfill({
      json: {
        start: at(-300),
        end: at(900),
        targets: [{ targetId, currentRevision: 2, intervals }],
      },
    });
  });
  const open = async () => {
    await page.goto(path, { waitUntil: "domcontentloaded" });
    const toggle = page.getByRole("button", {
      name: /Expand details for .*resolver/i,
    });
    await toggle.focus();
    await toggle.press("Enter");
    await expect(page.getByTestId("proxmox-coverage-detail")).toBeVisible();
  };
  await open();
  return {
    open,
    release,
    reads: () => reads,
    clear: () => {
      checks = false;
    },
    newerBackup: () => {
      newer = true;
      recorded = true;
    },
    estimate: () => {
      recorded = false;
    },
  };
}

test.describe("Guest backup availability", () => {
  test.setTimeout(150000);
  test("the shipped build observes the release switch", async ({ page }) => {
    const fixture = await setup(page, false);
    await expect(page.getByRole("button", { name: button })).toHaveCount(
      releases.backupAvailability.stage === "released" ? 1 : 0,
    );
    expect(fixture.reads()).toBe(0);
  });
  for (const width of [1440, 820, 390]) {
    test(
      "compares one selected check at " + width + "px",
      async ({ page }, info) => {
        await page.setViewportSize({ width, height: 900 });
        const fixture = await setup(page, true);
        const toggle = page.getByRole("button", { name: button });
        const qualifier = page
          .getByText("Listed only", { exact: true })
          .first();
        await expect(qualifier).toBeVisible();
        expect(
          await qualifier.evaluate((label) => {
            const cell = label.closest("td")!.getBoundingClientRect();
            const text = label.getBoundingClientRect();
            return text.left >= cell.left - 1 && text.right <= cell.right + 1;
          }),
        ).toBe(true);
        await toggle.hover();
        await toggle.focus();
        await toggle.press("Enter");
        const picker = page.getByRole("combobox", {
          name: "Availability check",
        });
        await expect(picker).toHaveValue("");
        expect(fixture.reads()).toBe(0);
        const choose = (id: string) =>
          picker.selectOption("availability:" + id);
        await choose("during");
        const result = page.getByTestId("backup-availability-result");
        await expect(result).toContainText("failed during");
        await result.locator("summary").click();
        await expect(result.getByRole("listitem")).toHaveCount(3);
        await result.scrollIntoViewIfNeeded();
        await page.screenshot({
          path: info.outputPath("during-" + width + ".png"),
        });
        expect(
          await result.evaluate(
            (el) =>
              el.scrollWidth <= el.clientWidth + 1 &&
              el.getBoundingClientRect().right <= innerWidth,
          ),
        ).toBe(true);
        await result.locator("summary").click();
        await choose("slow");
        await expect(page.getByText("Loading readings…")).toBeVisible();
        await choose("after");
        fixture.release();
        await expect(result).toContainText("failed afterwards");
        await page.screenshot({
          path: info.outputPath("after-" + width + ".png"),
        });
        await choose("gap");
        await expect(result).toContainText("not enough evidence");
        await page.screenshot({
          path: info.outputPath("gap-" + width + ".png"),
        });
        await choose("revised");
        await expect(result).toContainText("configuration changed");
        await page.screenshot({
          path: info.outputPath("revised-" + width + ".png"),
        });
        await choose("error");
        await expect(
          page.getByText("Could not load check history."),
        ).toBeVisible();
        await page.getByRole("button", { name: "Retry", exact: true }).click();
        await expect(result).toContainText("failed during");
        await picker.focus();
        await picker.press("Escape");
        await expect(toggle).toBeFocused();
        await toggle.click();
        await expect(picker).toHaveValue("");
        await choose("after");
        const link = page.getByRole("link", {
          name: "Inspect check in Availability",
        });
        await expect(link).toHaveAttribute(
          "href",
          "/availability?view=table&check=availability%3Aafter",
        );
        await link.click();
        await expect(page).toHaveURL(
          /availability\?view=table&check=availability%3Aafter/,
        );
        await expect(
          page.getByRole("button", {
            name: /Collapse details for .*DNS after/i,
          }),
        ).toBeVisible();
        if (width === 1440) {
          fixture.clear();
          await fixture.open();
          await toggle.click();
          await expect(
            page.getByText("No availability checks to compare."),
          ).toBeVisible();
          fixture.estimate();
          await fixture.open();
          await toggle.click();
          await expect(
            page.getByText(/recorded start and finish/),
          ).toBeVisible();
          await expect(picker).toHaveCount(0);
          const previousReads = fixture.reads();
          fixture.newerBackup();
          await fixture.open();
          await toggle.click();
          await expect(page.getByText(/lists a newer backup/)).toBeVisible();
          await expect(picker).toHaveCount(0);
          expect(fixture.reads()).toBe(previousReads);
        }
      },
    );
  }
});
