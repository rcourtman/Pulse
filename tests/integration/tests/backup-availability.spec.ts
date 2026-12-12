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
const longAddress = "primary-resolver.internal.services.example.test";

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
  const resources = [
    "during",
    "after",
    "carried",
    "priorFailure",
    "sampled",
    "gap",
    "revised",
    "error",
    "slow",
  ].map((targetId) => ({
    id: "availability:" + targetId,
    type: "network-endpoint",
    name:
      targetId === "during"
        ? "Local resolver"
        : ["slow", "error"].includes(targetId)
          ? "Secondary"
          : "DNS " + targetId,
    status: "online",
    platformType: "availability",
    sources: ["availability"],
    lastSeen: at(600),
    availability: {
      targetId,
      protocol: "dns",
      address:
        targetId === "during"
          ? longAddress
          : targetId === "slow"
            ? "slow.local"
            : "resolver.local",
      port: 53,
      enabled: true,
      available: true,
    },
  }));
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
      windowReadings = a < 600 && b > 0 ? 1 : 0,
    ) => ({ start: at(a), end: at(b), outcome, revision, windowReadings });
    const offset = targetId === "after" ? 600 : 150;
    const intervals =
      targetId === "carried" ||
      targetId === "priorFailure" ||
      targetId === "sampled"
        ? [
            span(
              -300,
              900,
              targetId === "priorFailure" ? "unreachable" : "reachable",
              2,
              targetId === "sampled" ? 3 : 0,
            ),
          ]
        : targetId === "gap"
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
        for (const host of ["slow.local", "resolver.local"]) {
          await expect(
            picker.getByRole("option", {
              name: "Secondary · DNS · " + host + ":53",
              exact: true,
            }),
          ).toHaveCount(1);
        }
        await picker.focus();
        await choose("during");
        await expect(picker).toHaveAccessibleDescription(longAddress + ":53");
        const endpoint = page.getByText(longAddress + ":53", { exact: true });
        await expect(endpoint).toBeVisible();
        expect(
          await endpoint.evaluate(
            (el) =>
              el.scrollWidth <= el.clientWidth + 1 &&
              el.getBoundingClientRect().right <= innerWidth,
          ),
        ).toBe(true);
        const result = page.getByTestId("backup-availability-result");
        await expect(result).toContainText("failed during");
        await expect(result.getByText(/Timing alone/)).not.toBeVisible();
        await expect(picker).toBeFocused();
        await expect(result).toBeInViewport({ ratio: 1 });
        await expect
          .poll(() =>
            result.evaluate((el) => {
              const box = el.getBoundingClientRect();
              return el.contains(
                document.elementFromPoint(box.left + 4, box.bottom - 4),
              );
            }),
          )
          .toBe(true);
        await page.screenshot({
          path: info.outputPath("scan-" + width + ".png"),
        });
        await result.locator("summary").click();
        await expect(result.getByText(/Timing alone/)).toBeVisible();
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
        await expect(picker).toHaveAccessibleDescription("resolver.local:53");
        await expect(endpoint).toHaveCount(0);
        await expect(result).toContainText("failed after backup only");
        await page.screenshot({
          path: info.outputPath("after-" + width + ".png"),
        });
        for (const id of ["carried", "priorFailure"]) {
          await choose(id);
          await expect(result.getByRole("status")).toHaveText(
            "No reading during backup",
          );
          await expect(
            result.getByText("No reading", { exact: true }),
          ).toBeVisible();
          await expect(
            result.getByText(/Earlier readings do not/),
          ).not.toBeVisible();
          await page.screenshot({
            path: info.outputPath(id + "-" + width + ".png"),
          });
          await result.locator("summary").click();
          await expect(result.getByRole("listitem")).toHaveCount(3);
          await expect(result.getByRole("listitem").nth(1)).toContainText(
            "No reading",
          );
          await expect(
            result.getByText(/Earlier readings do not/),
          ).toBeVisible();
          await result.locator("summary").click();
        }
        await choose("sampled");
        await expect(result.getByRole("status")).toContainText("3 readings");
        await choose("gap");
        await expect(result).toContainText("Incomplete readings");
        await page.screenshot({
          path: info.outputPath("gap-" + width + ".png"),
        });
        await choose("revised");
        await expect(
          result.getByText("Previous settings", { exact: true }),
        ).toBeVisible();
        await result.locator("summary").press("Enter");
        await expect(result.getByText(/configuration changed/)).toBeVisible();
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
        await expect(picker).toHaveAccessibleDescription("");
        await choose("after");
        const link = page.getByRole("link", {
          name: "resolver.local:53",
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
          await expect(
            page.getByText(
              "A newer backup exists. Check task history in Proxmox.",
              { exact: true },
            ),
          ).toBeVisible();
          await expect(picker).toHaveCount(0);
          expect(fixture.reads()).toBe(previousReads);
        }
      },
    );
  }
});
