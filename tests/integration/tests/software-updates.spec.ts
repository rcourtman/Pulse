import fs from "node:fs";
import { expect, test } from "@playwright/test";
import { buildShowsFeature } from "./feature-release";
import { pageEntry } from "./page-entry";
import {
  createAuthenticatedStorageState,
  waitForAuthenticatedAppShell,
} from "./helpers";

const path = "/software-updates";
const name = "Software updates";

test.use({
  storageState: async ({ browser }, use, testInfo) => {
    const storage = testInfo.outputPath("software-updates-auth.json");
    try {
      await createAuthenticatedStorageState(browser, storage);
      await use(storage);
    } finally {
      fs.rmSync(storage, { force: true });
    }
  },
});

test("non-Preview builds have no software updates entry, page or title", async ({
  page,
}) => {
  test.skip(
    await buildShowsFeature(page, "softwareUpdates"),
    "The build under test is a Preview build",
  );
  await page.goto(path);
  await expect(
    page.getByRole("heading", { name: "Page not found" }),
  ).toBeVisible();
  await expect(page.getByRole("link", { name })).toHaveCount(0);
  await expect(page.getByRole("heading", { name })).toHaveCount(0);
  await expect(page).not.toHaveTitle(/Software updates/);
  await expect(page.getByRole("button", { name: "Setup guide" })).toHaveCount(
    0,
  );
  await expect(page.getByText("How to turn checks on")).toHaveCount(
    0,
  );
  await page.goto("/");
  await expect(await pageEntry(page, "infrastructure-map")).toBeVisible();
  await expect(page.getByRole("link", { name })).toHaveCount(0);
});

test("upgrades stay quiet and explain optional checks in Infrastructure settings", async ({
  page,
}) => {
  test.skip(
    await buildShowsFeature(page, "softwareUpdates"),
    "The build under test is a Preview build",
  );
  const checkedAt = new Date().toISOString();
  const ok = { supported: true, manager: "apt", checkedAt, pendingCount: 0 };
  const machine = (
    name: string,
    aptCheckState?: string,
    packageUpdates?: unknown,
  ) => ({
    id: "agent:" + name,
    type: "agent",
    name,
    displayName: name,
    platformId: "local",
    platformType: "generic",
    sourceType: "agent",
    status: "online",
    lastSeen: Date.now(),
    agent: { agentId: name, hostname: name, aptCheckState, packageUpdates },
  });
  const upgraded = machine("mercury", "disabled-after-upgrade");
  const resources = [
    upgraded,
    { ...upgraded, id: "node:mercury", type: "node" },
    machine("saturn", "disabled"),
    machine("mars", "unsupported"),
    machine("pluto", "enabled", ok),
    machine("venus", "enabled", { ...ok, error: "check failed" }),
    machine("jupiter"),
  ];
  await page.routeWebSocket("**/ws*", (socket) =>
    socket.send(JSON.stringify({ type: "initialState", data: { resources } })),
  );
  await page.route("**/api/connections", (route) =>
    route.fulfill({
      json: {
        connections: [
          {
            id: "agent:mercury",
            name: "mercury",
            address: "mercury",
            type: "agent",
            state: "active",
            enabled: true,
            surfaces: ["host"],
            scope: { host: true },
            source: "agent",
            agentVersion: "6.11.0",
            lastSeen: checkedAt,
            agentIdentity: {
              hostname: "mercury",
              platform: "linux",
              osName: "Debian",
            },
            capabilities: {
              supportsPause: false,
              supportsScope: false,
              supportsTest: false,
            },
          },
        ],
      },
    }),
  );
  await page.goto("/infrastructure");
  // Wait for the workspace entry redirect to settle before checking that the
  // retired global banner stays absent and navigating away; an in-flight
  // replaceState from /infrastructure can race the next goto in WebKit.
  await waitForAuthenticatedAppShell(page);
  const message = page.getByText("APT checks are off on 1 upgraded agent.");
  await expect(page.getByRole("link", { name, exact: true })).toHaveCount(0);
  await expect(message).toHaveCount(0);
  await page.goto("/settings/infrastructure");
  await expect(page).toHaveURL(/\/settings\/infrastructure$/);
  const help = page.getByTestId("apt-permission");
  const summary = help.getByRole("button", { name: /Package update checks/ });
  await expect(summary).toBeVisible();
  await expect(message).toHaveCount(0);
  await expect(summary).toHaveAttribute("aria-expanded", "false");
  await summary.hover();
  await summary.focus();
  await summary.press("Enter");
  await expect(help.getByText(/Older agents checked automatically/)).toBeVisible();
  await expect(help.getByText(/PULSE_ENABLE_APT/)).toHaveCount(0);
  await help.getByRole("button", { name: "What the agent checks and shares" }).click();
  await expect(help.getByText(/names, sizes and dates of the local/)).toHaveCount(0);
  const list = help.getByRole("region", { name: "APT checks by agent" });
  await expect(list.getByText("mercury")).toHaveCount(1);
  await expect(list.getByText("No report")).toBeVisible();
  for (const status of [
    "Off after upgrade",
    "Off",
    "On",
    "Check failed",
  ]) {
    await expect(list.getByText(status, { exact: true })).toBeVisible();
  }
  await expect(list.getByText("Unsupported", { exact: true })).toHaveCount(0);
  for (const [action, value] of [["off", "false"], ["on", "true"]]) {
    const steps = help.getByRole("button", { name: "How to turn checks " + action });
    await steps.press("Enter");
    const command = help.getByText(/^mkdir -p .*systemctl restart pulse-agent\.service$/);
    await expect(command).toContainText("Environment=PULSE_ENABLE_APT_UPDATE_CHECKS=" + value);
    await expect(help.getByRole("button", { name: "Copy to clipboard" })).toBeVisible();
    await steps.press("Space");
    await expect(steps).toBeFocused();
  }
  await summary.press("Space");
  await expect(list).toBeHidden();
  await expect(summary).toBeFocused();
  await page.reload();
  await expect(list).toBeHidden();
  await expect(summary).toBeVisible();
  await expect(message).toHaveCount(0);
  await summary.click();
  await expect(list).toBeVisible();
});

test("Preview builds open software updates from Summary and on reload", async ({
  page,
}) => {
  const version = await (await page.request.get("/api/version")).json();
  await page.route("**/api/version", async (route) => {
    await route.fulfill({
      json: { ...version, featurePreview: true },
    });
  });
  const checkedAt = new Date().toISOString();
  const base = {
    platformId: "lab",
    platformType: "generic",
    sourceType: "agent",
    status: "online",
    lastSeen: Date.now(),
    type: "agent",
  };
  const metadataCases = [
    [
      "Stone",
      "lists-missing",
      "No local package lists found",
      "standard APT folder",
    ],
    [
      "Ocean",
      "refresh-unknown",
      "Package lists found, refresh time unknown",
      "no usable refresh time",
    ],
    [
      "Maple",
      "unverifiable",
      "Unable to verify package lists",
      "machine’s clock",
    ],
    ["Reed", "incomplete", "Package list check incomplete", "scan limit"],
  ];
  const data = [
    ...metadataCases.map(([name, aptMetadataIssue]) => ({
      ...base,
      id: name,
      name,
      displayName: name,
      agent: {
        aptCheckState: "enabled",
        packageUpdates: {
          supported: true,
          manager: "apt",
          pendingCount: 0,
          checkedAt,
          aptMetadataIssue,
        },
      },
    })),
    {
      ...base,
      id: "off",
      name: "Library",
      displayName: "Library",
      agent: { aptCheckState: "disabled" },
    },
    ...[101, 104].map((vmid) => ({
      ...base,
      id: "lab-guest-" + vmid,
      name: "cloudworker",
      displayName: "cloudworker",
      type: "system-container",
      platformType: "proxmox-pve",
      platformScopes: ["proxmox-pve"],
      sourceType: "proxmox",
      parentName: "Atlas",
      proxmox: { vmid },
      status: vmid === 101 ? "online" : "offline",
    })),
    { ...base, id: "quiet", name: "Quiet", displayName: "Quiet", agent: {} },
    {
      ...base,
      id: "gateway",
      name: "Gateway",
      displayName: "Gateway",
      agent: {
        packageUpdates: {
          supported: true,
          manager: "apt",
          pendingCount: 3,
          checkedAt,
          aptRefreshMarkerAt: new Date(Date.now() - 3600000).toISOString(),
          rebootRequired: true,
          packages: [
            {
              name: "openssl",
              installedVersion: "1.0",
              availableVersion: "1.1",
              security: true,
            },
          ],
        },
      },
      proxmox: {
        pendingUpdates: 3,
        pendingUpdatesStatus: "checked",
        pendingUpdatesCheckedAt: checkedAt,
      },
    },
    {
      ...base,
      id: "local-zero",
      name: "Orchard",
      displayName: "Orchard",
      agent: {
        packageUpdates: {
          supported: true,
          manager: "apt",
          pendingCount: 0,
          checkedAt,
          aptRefreshMarkerAt: new Date(Date.now() - 12 * 3600000).toISOString(),
        },
      },
    },
    {
      ...base,
      id: "old-lists",
      name: "Vault",
      displayName: "Vault",
      agent: {
        packageUpdates: {
          supported: true,
          manager: "apt",
          pendingCount: 0,
          checkedAt,
          aptRefreshMarkerAt: new Date(Date.now() - 72 * 3600000).toISOString(),
        },
      },
    },
    {
      ...base,
      id: "unknown-lists",
      name: "Mirror",
      displayName: "Mirror",
      capabilities: [{ name: "install_os_updates", type: "common" }],
      agent: {
        commandsEnabled: true,
        packageUpdates: {
          supported: true,
          manager: "apt",
          pendingCount: 2,
          checkedAt,
        },
      },
    },
    {
      ...base,
      id: "store",
      name: "Archive",
      displayName: "Archive",
      agent: {
        aptCheckState: "enabled",
        packageUpdates: {
          supported: true,
          manager: "apt",
          pendingCount: 0,
          checkedAt,
          error: "package update inspection failed",
          aptInspectionIssue: "tmp-read-only",
        },
      },
    },
    {
      ...base,
      id: "legacy",
      type: "app-container",
      name: "Old agent",
      displayName: "Old agent",
      docker: {
        image: "worker:stable",
        updateStatus: { lastChecked: checkedAt, updateAvailable: false },
      },
    },
    {
      ...base,
      id: "web",
      type: "app-container",
      name: "Web service",
      displayName: "Web service",
      docker: {
        image: "web:stable",
        updateStatus: {
          lastChecked: checkedAt,
          updateAvailable: true,
          currentDigest: "sha256:" + "a".repeat(64),
          latestDigest: "sha256:" + "b".repeat(64),
        },
      },
    },
  ];
  // Keep the fixture authoritative over the live WebSocket snapshot.
  await page.routeWebSocket("**/ws*", () => {});
  await page.route("**/api/resources**", async (route) => {
    if (new URL(route.request().url()).pathname !== "/api/resources")
      return route.continue();
    await route.fulfill({ json: { data, total: data.length } });
  });
  await page.goto("/");
  // No tab of its own: Summary leads to it, and so does a section of each page.
  await (await pageEntry(page, "summary")).click();
  const entry = page
    .getByTestId("summary-facts")
    .getByRole("link", { name: /^Updates/ });
  await expect(entry).toBeVisible();
  await entry.focus();
  await entry.press("Enter");
  await expect(page).toHaveURL(/\/software-updates$/);
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
  const preview = page.locator("[data-page-header]").getByText("Preview", { exact: true });
  await expect(preview).toBeVisible();
  await expect(page).toHaveTitle(/Software updates/);
  const setup = page.getByRole("button", { name: "Setup guide" });
  await setup.focus();
  await setup.press("Enter");
  const guide = page.getByRole("dialog", { name: "Update checks" });
  await expect(
    guide.getByRole("link", { name: "Linux agent setup" }),
  ).toHaveAttribute("href", "/settings/infrastructure?add=linux-host");
  const permission = guide.getByRole("button", {
    name: "How to turn checks on",
  });
  const grant = page.getByText("PULSE_ENABLE_APT_UPDATE_CHECKS=true", {
    exact: true,
  });
  await expect(grant).toBeHidden();
  await permission.focus();
  await permission.press("Enter");
  await expect(grant).toBeVisible();
  await expect(guide.getByText(/CHECKS=false/)).toHaveCount(0);
  await guide.getByRole("button", { name: "What the agent checks and shares" }).click();
  await expect(guide.getByText(/names, sizes and dates of the local/)).toBeVisible();
  await expect(guide.getByText(/Kernel inventory/)).toHaveCount(0);
  await expect(
    page.getByText(
      "apt-get -s -o Debug::NoLocking=1 -o Dir::Bin::ischroot=/bin/false upgrade",
      { exact: true },
    ),
  ).toBeVisible();
  await permission.press("Space");
  await expect(grant).toBeHidden();
  await expect(permission).toBeFocused();
  await guide.getByRole("button", { name: "How to turn checks off" }).click();
  await expect(guide.getByText(/^mkdir -p /)).toContainText("CHECKS=false");
  await guide.getByRole("button", { name: "Container images" }).press("Space");
  await expect(grant).toHaveCount(0);
  await expect(
    guide.getByRole("link", { name: "Docker setup" }),
  ).toHaveAttribute("href", "/settings/infrastructure?add=docker");
  await page.keyboard.press("Escape");
  await expect(setup).toBeFocused();
  const machines = page.getByRole("group", { name: "Machines" });
  const images = page.getByRole("group", { name: "Container images" });
  await expect(machines).toContainText("3 of 9");
  await expect(images).toContainText("1 of 2");
  await expect(page.getByRole("row", { name: /Old agent/ })).toContainText(
    "Installed image digest unavailable",
  );
  const changed = images.getByRole("button", { name: /Changed, 1/ });
  await changed.press("Enter");
  await expect(changed).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByText(/lists stored on each machine/)).toHaveCount(0);
  await expect(page.getByRole("row", { name: /Web service/ })).toBeVisible();
  await expect(page.getByRole("row", { name: /Gateway/ })).toHaveCount(0);
  const pending = machines.getByRole("button", { name: /With updates, 2/ });
  await pending.press("Space");
  await expect(page.getByRole("row", { name: /Web service/ })).toHaveCount(0);
  await expect(page.getByRole("row", { name: /Gateway/ })).toBeVisible();
  await pending.press("Space");
  const gateway = page.getByRole("button", { name: /Gateway/ });
  await expect(gateway.locator("xpath=ancestor::tr")).toContainText(
    "3 packages",
  );
  await expect(gateway.locator("xpath=ancestor::tr")).toContainText(
    "APT list refresh recorded 1h ago",
  );
  const orchard = page.getByRole("button", { name: /Orchard/ });
  await expect(orchard.locator("xpath=ancestor::tr")).toContainText(
    "No updates found in local lists",
  );
  await expect(orchard.locator("xpath=ancestor::tr")).toContainText(
    "APT list refresh recorded 12h ago",
  );
  await expect(
    page.getByText(/lists stored on each machine/),
  ).toBeVisible();
  await gateway.press("Enter");
  await expect(page.getByText(/APT recorded a list refresh on/)).toBeVisible();
  await expect(page.getByText(/^openssl\s*Security$/)).toBeVisible();
  await expect(
    page.getByText(/Version details unavailable for 2 packages/),
  ).toBeVisible();
  // A machine that runs Proxmox is updated there.
  await expect(page.getByText(/Update this machine in Proxmox/)).toBeVisible();
  await expect(page.getByRole("button", { name: /Install updates/ })).toHaveCount(0);
  await gateway.press("Space");
  await expect(gateway).toHaveAttribute("aria-expanded", "false");
  const security = page.getByRole("button", { name: "Security updates 1" });
  await security.press("Enter");
  await expect(gateway.locator("xpath=ancestor::tr")).toContainText("1 security");
  await expect(orchard).toHaveCount(0);
  await security.press("Enter");
  await machines.getByRole("button", { name: /Needs checking, 6/ }).click();
  const archive = page.getByRole("button", { name: /Archive/ });
  await expect(archive.locator("xpath=ancestor::tr")).toContainText(
    "APT temporary folder is read-only",
  );
  await archive.press("Enter");
  await expect(page.getByText(/PrivateTmp=true/)).toBeVisible();
  await expect(page.getByText(/0 pending packages/)).toHaveCount(0);
  await archive.press("Space");
  await expect(page.getByText(/PrivateTmp=true/)).toBeHidden();
  await expect(gateway).toHaveCount(0);
  await expect(orchard).toHaveCount(0);
  for (const [name, , label, detail] of metadataCases) {
    const row = page.getByRole("button", { name: new RegExp(name) });
    await expect(row.locator("xpath=ancestor::tr")).toContainText(label);
    await row.press("Enter");
    await expect(page.getByText(detail, { exact: false })).toBeVisible();
    await expect(
      page.getByText("The agent last reported 0 pending packages."),
    ).toBeVisible();
    await row.press("Space");
    await expect(row).toHaveAttribute("aria-expanded", "false");
  }
  const vault = page.getByRole("button", { name: /Vault/ });
  await expect(vault.locator("xpath=ancestor::tr")).toContainText(
    "APT list refresh over 2 days ago",
  );
  await vault.press("Enter");
  await expect(
    page.getByText("The agent last reported 0 pending packages."),
  ).toBeVisible();
  // Old or undated lists can't show an all-clear, but what they show is waiting.
  await pending.press("Enter");
  const mirror = page.getByRole("row", { name: /Mirror/ });
  await expect(mirror).toContainText("There may be more");
  // On phones the row is the touch target. The chevron remains keyboard accessible.
  if (test.info().project.use.hasTouch) await mirror.tap();
  else await mirror.click();
  await expect(
    mirror.getByRole("button", { name: "Mirror", expanded: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Install updates on Mirror" }),
  ).toBeVisible();
  await expect(page.getByText(/No updates found in local lists/)).toHaveCount(
    0,
  );
  await page.getByRole("searchbox", { name: /Search systems/ }).fill("openssl");
  await page.getByRole("button", { name: "Clear filters" }).click();
  const guests = page.getByRole("button", { name: /Not set up 3/ });
  await expect(guests).toHaveAttribute("aria-expanded", "false");
  await guests.press("Enter");
  const guest = page.getByRole("button", { name: /LXC 101/ });
  await expect(guest.locator("xpath=ancestor::tr")).toContainText("Atlas");
  await expect(
    page.getByRole("button", { name: /LXC 104/ }).locator("xpath=ancestor::tr"),
  ).toContainText("offline");
  await guest.press("Space");
  await expect(
    page.getByRole("link", { name: "Open cloudworker" }),
  ).toHaveAttribute("href", /lab-guest-101/);
  await expect(page.getByText(/Two ways to check this container/)).toBeVisible();
  const guestSetup = page.getByRole("button", { name: "Package setup" });
  await guestSetup.press("Enter");
  await expect(guide.getByRole("button", { name: "Machines" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await expect(grant).toHaveCount(0);
  await guide.getByRole("button", { name: "Close setup guide" }).click();
  await expect(guestSetup).toBeFocused();
  await guests.press("Space");
  await expect(guest).toHaveCount(0);
  const excluded = page.getByRole("button", { name: /Off or not set up, 4/ });
  await excluded.click();
  await expect(
    page.getByRole("button", { name: /Library/ }).locator("xpath=ancestor::tr"),
  ).toContainText("APT checks are off");
  await expect(gateway).toHaveCount(0);
  await excluded.press("Space");
  const search = page.getByRole("searchbox", { name: /Search systems/ });
  await search.fill("openssl");
  await expect(page.getByText(/^openssl\s*Security$/)).toBeVisible();
  await expect(page.locator("[data-inline-detail-row]")).toContainText(
    "Available 1.1",
  );
  await gateway.press("Enter");
  await expect(gateway).toHaveAttribute("aria-expanded", "true");
  await search.focus();
  await search.press("Escape");
  await expect(gateway).toHaveAttribute("aria-expanded", "false");
  await page.setViewportSize({ width: 390, height: 844 });
  const web = page.getByRole("row", { name: /Web service/ });
  await web.click();
  await expect(
    page.locator("[data-inline-detail-row]").getByText("web:stable"),
  ).toBeVisible();
  await expect(page.getByText(/Available digest/)).toBeVisible();
  await expect
    .poll(() =>
      page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    )
    .toBe(true);
  const results = page.locator(
    "section[aria-label='Software updates'] tbody tr:not([data-inline-detail-row]) td:nth-child(3)",
  );
  await expect(results.first()).toBeVisible();
  await expect
    .poll(() =>
      results.evaluateAll(
        (cells) =>
          cells.filter((cell) => cell.scrollWidth > cell.clientWidth + 1)
            .length,
      ),
    )
    .toBe(0);
  await page.reload();
  await expect(await pageEntry(page, "summary")).toHaveAttribute(
    "aria-current",
    "page",
  );
  await expect(preview).toBeVisible();
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
});
