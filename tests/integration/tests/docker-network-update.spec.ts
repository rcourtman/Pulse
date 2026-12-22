import { expect, test, type Page } from "@playwright/test";
import { ensureAuthenticated } from "./helpers";

const digest = (character: string) => "sha256:" + character.repeat(64);
const members = ["gluetun", "app", "idle"].map((name, index) => ({
  id: String(index + 1).repeat(64),
  name,
  image: index ? "busybox:latest" : "qmcgaw/gluetun:latest",
  imageId: digest(String(index + 1)),
  target: index === 2 ? "" : digest(index ? "e" : "d"),
  running: index !== 2,
}));
const group = { revision: digest("a"), members };

// Exercise the shipped Docker route and its shared review components. Only
// the inventory and the action responses are fixtures. Never run a live action.
async function openDocker(
  page: Page,
  development: boolean,
  refusal?: string,
  demo = false,
) {
  await ensureAuthenticated(page);
  if (demo) {
    await page.route("**/api/security/status*", async (route) => {
      const response = await route.fetch();
      const status = await response.json();
      await route.fulfill({
        response,
        json: {
          ...status,
          presentationPolicy: {
            ...status.presentationPolicy,
            demoMode: true,
            readOnly: true,
          },
        },
      });
    });
  }
  if (development) {
    const version = await (await page.request.get("/api/version")).json();
    await page.route("**/api/version", (route) =>
      route.fulfill({ json: { ...version, featureReleaseTestBuild: true } }),
    );
  }
  const resources = members.map((m, i) => ({
    id: "app-container:" + m.name,
    name: m.name,
    displayName: m.name,
    platformId: "docker-lab",
    platformType: "docker",
    sourceType: "docker",
    sources: ["docker"],
    type: "app-container",
    lastSeen: Date.now(),
    status: m.running ? "running" : "stopped",
    capabilities: [{ name: i === 2 ? "start" : "update" }],
    actionReadiness:
      i === 0 && refusal
        ? [{ name: "update", available: false, reason: refusal }]
        : undefined,
    docker: {
      agentId: "agent-lab",
      hostSourceId: "lab",
      hostname: "lab",
      containerId: m.id,
      containerState: m.running ? "running" : "exited",
      runtime: "docker",
      image: m.image,
      updateStatus: {
        updateAvailable: !!m.target,
        currentDigest: m.imageId,
        latestDigest: m.target,
        lastChecked: new Date().toISOString(),
      },
      networkUpdate: i === 0 && !refusal ? group : undefined,
      networkUpdateBlock:
        i === 0 && refusal && demo ? "ca-selected" : undefined,
      vpnStart: i === 2 ? "ready" : undefined,
    },
  }));
  await page.routeWebSocket("**/ws*", (ws) =>
    ws.send(
      JSON.stringify({
        type: "initialState",
        data: {
          resources: resources.map(
            ({ actionReadiness, capabilities, ...resource }) => ({
              ...resource,
              capabilitiesRef: capabilities[0].name,
              actionReadinessRef: actionReadiness ? "blocked" : undefined,
            }),
          ),
          capabilityCatalog: Object.fromEntries(
            resources.map(({ capabilities }) => [
              capabilities[0].name,
              capabilities,
            ]),
          ),
          actionReadinessCatalog: { blocked: resources[0].actionReadiness },
        },
      }),
    ),
  );
  await page.route(/\/api\/resources(?:\?.*)?$/, (route) =>
    route.fulfill({ json: { data: resources } }),
  );
  await page.goto("/docker/overview");
  const row = page
    .locator("[data-docker-container-row]")
    .filter({ hasText: "gluetun" })
    .first();
  await expect(row).toBeVisible();
  return row;
}

for (const blocked of [false, true]) {
  test(`development demo is read-only with ${blocked ? "CA ownership" : "a group"}`, async ({
    page,
  }) => {
    const posts: string[] = [];
    await page.route("**/api/actions/**", (route) => {
      if (route.request().method() === "POST")
        posts.push(route.request().url());
      return route.fulfill({ json: { allowed: false } });
    });
    const row = await openDocker(
      page,
      true,
      blocked ? "CA Auto Update manages this group" : undefined,
      true,
    );
    const button = row.getByRole("button", {
      name: blocked ? "Why blocked?" : "Try review",
    });
    await button.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", {
      name: blocked ? "Update blocked" : "Update together",
    });
    await expect(dialog).toBeVisible();
    await expect(row.locator('[aria-expanded="true"]')).toHaveCount(0);
    await expect(
      dialog.getByRole("button", { name: "Review update" }),
    ).toHaveCount(0);
    if (blocked) {
      await expect(dialog).toContainText("CA Auto Update");
    } else {
      await expect(dialog).toContainText("Demo only");
      await expect(dialog).toContainText("idle (stopped)");
      const choice = dialog.getByRole("checkbox", { name: "Update app image" });
      await choice.check();
      await dialog.locator("summary").nth(1).click();
      await expect(
        dialog.getByText(digest("e"), { exact: false }).first(),
      ).toBeVisible();
      await choice.uncheck();
    }
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(button).toBeFocused();
    await button.click();
    await dialog.getByRole("button", { name: "Close" }).click();
    await expect(dialog).toBeHidden();
    await expect(row.locator('[aria-expanded="true"]')).toHaveCount(0);
    expect(posts).toEqual([]);
  });
}

test("the production Docker overview has no group action during Build", async ({
  page,
}) => {
  const row = await openDocker(page, false);
  await expect(page.getByText("VPN ready", { exact: true })).toHaveCount(0);
  await expect(page.getByText("Retry start", { exact: true })).toHaveCount(0);
  await expect(row).toHaveAccessibleName(
    /This update is unavailable in this build/,
  );
  await expect(
    row.getByRole("button", { name: /Update together/ }),
  ).toHaveCount(0);
});

test("CA Auto Update ownership blocks both group and individual replacement", async ({
  page,
}) => {
  const row = await openDocker(
    page,
    true,
    "CA Auto Update manages part of this VPN group. To update with Pulse, exclude Gluetun and all its clients in CA Auto Update, then refresh.",
  );
  await expect(row).toHaveAccessibleName(/CA Auto Update manages/);
  await expect(row.getByRole("button", { name: /Update/i })).toHaveCount(0);
});

test("a recovered client needs an explicit, single-container start review", async ({
  page,
}) => {
  await openDocker(page, true);
  const client = page
    .locator("[data-docker-container-row]")
    .filter({ hasText: "idle" })
    .first();
  await expect(client.getByText("VPN ready", { exact: true })).toBeVisible();
  const requests: unknown[] = [];
  await page.route("**/api/actions/**", (route) => {
    requests.push(route.request().postDataJSON());
    return route.fulfill({
      json: { allowed: false, message: "The VPN changed. Refresh inventory." },
    });
  });
  const menu = client.getByRole("button", {
    name: "Container actions for idle",
  });
  if (await menu.isVisible()) await menu.click();
  else if (
    !(await client
      .getByRole("button", { name: /Retry start for idle/ })
      .isVisible())
  )
    await client.getByText("idle", { exact: true }).first().click();
  expect(requests).toHaveLength(0);
  await page
    .getByRole("button", { name: /Retry start for idle/ })
    .or(page.getByRole("menuitem", { name: /Retry start for idle/ }))
    .click();
  await expect.poll(() => requests.length).toBe(1);
  expect(requests[0]).toMatchObject({
    resourceId: "app-container:idle",
    capabilityName: "start",
    params: {},
  });
});

test("the development Docker review binds every affected client and separates approval from execution", async ({
  page,
}) => {
  const row = await openDocker(page, true);
  let request: Record<string, unknown> | undefined;
  const writes: string[] = [];
  const actionId = "review-vpn";
  const scope = {
    orgId: "default",
    resourceId: "app-container:gluetun",
    capabilityName: "update",
  };
  const approvalRequirement = {
    version: 1,
    floor: "admin",
    quorum: 1,
    disallowRequester: false,
  };
  const planHash = digest("b");
  await page.route("**/api/actions/**", async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (req.method() === "POST") {
      writes.push(path);
      if (path === "/api/actions/plan") {
        request = req.postDataJSON();
        return route.fulfill({ json: { actionId, allowed: true } });
      }
      if (path === "/api/actions/" + actionId + "/decision") {
        expect(req.postDataJSON()).toMatchObject({
          outcome: "approved",
          planHash,
        });
        return route.fulfill({ json: {} });
      }
      if (path === "/api/actions/" + actionId + "/execute") {
        expect(req.postDataJSON()).toMatchObject({ planHash });
        return route.fulfill({ json: {} });
      }
      return route.abort();
    }
    if (path !== "/api/actions/" + actionId) return route.continue();
    const state =
      writes.length < 2
        ? "pending_approval"
        : writes.length === 2
          ? "approved"
          : "completed";
    return route.fulfill({
      json: {
        readiness: { ready: true, code: "ready" },
        events: [],
        audit: {
          id: actionId,
          createdAt: new Date().toISOString(),
          state,
          request,
          resource: {
            id: scope.resourceId,
            name: "gluetun",
            type: "app-container",
          },
          decisionRevision: 1,
          capabilityAutoAuthorization: "never",
          approvals: [],
          events: [],
          plan: {
            actionId,
            planHash,
            allowed: true,
            requiresApproval: true,
            approvalPolicy: "admin",
            predictedBlastRadius: [],
            approvalRequirement,
            expiresAt: new Date(Date.now() + 600000).toISOString(),
            policyDecision: {
              status: "resolved",
              version: 1,
              scope,
              actionId,
              decisionId: "review",
              approvalRequirement,
              planningAllowed: true,
              requiresApproval: true,
              authorities: [],
            },
          },
        },
      },
    });
  });
  await row
    .getByRole("button", { name: /Update together/ })
    .first()
    .click();
  const dialog = page.getByRole("dialog", { name: "Update together" });
  await expect(dialog.getByText(/idle \(stopped\)/)).toBeVisible();
  const choice = dialog.getByRole("checkbox", { name: /Update app image/ });
  await expect(choice).not.toBeChecked();
  await choice.check();
  await dialog.getByRole("button", { name: "Review update" }).click();
  const packet = page.getByTestId("action-decision-packet");
  await expect(packet.getByText("Update together")).toBeVisible();
  expect(request).toMatchObject({
    params: {
      networkRevision: group.revision,
      upgradeClients: "app",
      networkMembers: members.map(
        ({ name, running, image, imageId, target }) => ({
          name,
          running,
          image,
          imageId,
          target,
        }),
      ),
    },
  });
  expect(writes).toEqual(["/api/actions/plan"]);
  await page.getByRole("button", { name: "Approve", exact: true }).click();
  const run = page.getByRole("button", { name: "Run action", exact: true });
  await expect(run).toBeVisible();
  expect(writes).toEqual([
    "/api/actions/plan",
    "/api/actions/review-vpn/decision",
  ]);
  await run.click();
  await expect
    .poll(() => writes.slice())
    .toEqual([
      "/api/actions/plan",
      "/api/actions/review-vpn/decision",
      "/api/actions/review-vpn/execute",
    ]);
});
