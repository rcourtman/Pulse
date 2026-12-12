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
const toggle = (page: Page) =>
  page.getByRole("button", { name: "Simulate host offline" });
const host = (page: Page, name: string) =>
  page.locator(`svg [data-map-hit][aria-label^="${name},"]`);
const drawer = (page: Page) => page.getByTestId("infrastructure-map-drawer");

test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: "wait" });
});

async function setup(page: Page, development: boolean) {
  await ensureAuthenticated(page);
  if (development)
    await page.route("**/api/version", async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        json: { ...(await response.json()), featureReleaseTestBuild: true },
      });
    });
  const guest = (name: string, vmid: number, parentId: string) => ({
    id: name,
    name,
    type: "vm",
    parentId,
    proxmox: { vmid, instance: "lab", runtimeStatus: "running" },
  });
  const data = [
    {
      id: "a",
      name: "Alder",
      type: "agent",
      proxmox: { instance: "lab", nodeName: "Alder" },
    },
    {
      id: "b",
      name: "Birch",
      type: "agent",
      proxmox: { instance: "lab", nodeName: "Birch" },
    },
    guest("Photos", 101, "b"),
    guest("Archive", 200, "b"),
    guest("Spare", 201, "a"),
    { id: "backup", name: "Vault", type: "pbs", sources: ["pbs"] },
    {
      id: "pool",
      type: "storage",
      name: "Daily",
      parentId: "backup",
      sources: ["pbs"],
      storage: {
        platform: "pbs",
        type: "pbs-datastore",
        topology: "datastore",
        content: "backup",
        topConsumers: [
          { resourceId: "Photos", resourceType: "vm", name: "Photos" },
        ],
      },
    },
  ];
  await page.routeWebSocket("**/ws*", () => {});
  await page.route("**/api/resources**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname !== "/api/resources") return route.continue();
    const rows = data
      .filter(
        (r) =>
          !url.searchParams.has("type") ||
          url.searchParams.get("type")!.split(",").includes(r.type),
      )
      .map((r) => ({
        status: "online",
        lastSeen: new Date().toISOString(),
        sources: ["proxmox"],
        ...r,
      }));
    await route.fulfill({
      json: {
        data: rows,
        meta: { page: 1, limit: 100, total: rows.length, totalPages: 1 },
        links: { next: null },
      },
    });
  });
  await page.goto("/map", { waitUntil: "domcontentloaded" });
  await host(page, "Birch").click();
  await expect(drawer(page)).toBeVisible();
}

test("shipped map respects the host loss release stage", async ({ page }) => {
  await setup(page, false);
  const version = await (await page.request.get("/api/version")).json();
  expect(version.featureReleaseTestBuild).toBeUndefined();
  const stage = releases.mapHostLoss?.stage;
  const available =
    !stage ||
    stage === "released" ||
    (stage === "preview" && version.channel === "rc");
  await expect(toggle(page)).toHaveCount(available ? 1 : 0);
  if (!available)
    await expect(drawer(page)).not.toContainText("What survives?");
});

test("host loss separates attributed backups from assumed server placement", async ({
  page,
}) => {
  await setup(page, true);
  await toggle(page).focus();
  await page.keyboard.press("Enter");
  const panel = page.getByTestId("map-host-loss");
  await expect(panel).toContainText("Server location unknown");
  const location = panel.getByLabel("Assume this server runs in");
  await location.selectOption("Archive");
  await expect(panel).toContainText("Guest and backup access at risk");
  await panel.getByText("How do we know?").click();
  await expect(panel).toContainText("Daily");
  await expect(panel.getByText(/placement is assumed/)).toBeVisible();
  await location.selectOption("Spare");
  await expect(panel).toContainText("Server on another host");
  const move = panel.getByLabel("Simulate moving a guest here");
  await move.selectOption("Spare");
  await expect(panel).toContainText("Guest and backup access at risk");
  await move.selectOption("");
  await expect(panel).toContainText("Server on another host");
  await toggle(page).click();
  await expect(panel).toHaveCount(0);
  await toggle(page).click();
  await expect(location).toHaveValue("");
  await page.keyboard.press("Escape");
  await expect(drawer(page)).toBeHidden();
});
