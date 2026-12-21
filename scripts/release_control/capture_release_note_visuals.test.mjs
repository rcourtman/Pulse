import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { test } from "node:test";
import assert from "node:assert/strict";
import {
  computeCropClip,
  downloadPrImage,
  runVisualCaptures,
  verifyPrImage,
} from "./capture_release_note_visuals.mjs";

const image =
  "https://github.com/user-attachments/assets/f3e1870e-7f12-4ab6-8961-cab68e1f1725";
const source = {
  image_url: image,
  pull_request_url: "https://github.com/rcourtman/Pulse/pull/1194",
};
const sha = "a".repeat(40);
const response = (value) =>
  new Response(JSON.stringify(value), {
    headers: { "content-type": "application/json" },
  });

test("binds committed screenshot evidence to the PR source history", async () => {
  const rawImage = `https://raw.githubusercontent.com/rcourtman/Pulse/${sha}/frontend-modern/browser-verification/screenshots/release-highlights-desktop.png`;
  const commands = [];
  await verifyPrImage({ ...source, image_url: rawImage }, "v6.5.0", {
    fetch: async () =>
      response({
        merged: true,
        merge_commit_sha: sha,
        head: { sha },
        body: `![View](${rawImage})`,
      }),
    git: async (...args) => {
      commands.push(args);
      return args[0] === "rev-list" ? sha : "";
    },
  });
  assert.deepEqual(commands[1], ["merge-base", "--is-ancestor", sha, sha]);
  await assert.rejects(
    downloadPrImage(rawImage.replace(sha, "main")),
    /Unsupported/,
  );
});
test("copies a public image through a GitHub storage redirect without repository credentials", async () => {
  const calls = [];
  const result = await downloadPrImage(image, async (url, options) => {
    calls.push({ url, options });
    return calls.length === 1
      ? new Response(null, {
          status: 302,
          headers: {
            location:
              "https://github-production-user-asset-6210df.s3.amazonaws.com/image?signature=example",
          },
        })
      : new Response(new Uint8Array([1, 2, 3]), {
          headers: { "content-type": "image/png" },
        });
  });
  assert.deepEqual([...result.bytes], [1, 2, 3]);
  assert.equal(result.type, "image/png");
  assert.equal(calls.length, 2);
  assert.equal(calls[1].options.headers.Authorization, undefined);
});

test("rejects arbitrary image hosts, redirects to a private network, non-images and oversized images", async () => {
  await assert.rejects(
    downloadPrImage("https://example.com/image.png"),
    /Unsupported/,
  );
  await assert.rejects(
    downloadPrImage(
      image,
      async () =>
        new Response(null, {
          status: 302,
          headers: { location: "http://127.0.0.1/private" },
        }),
    ),
    /left GitHub/,
  );
  await assert.rejects(
    downloadPrImage(
      image,
      async () =>
        new Response("<svg></svg>", {
          headers: { "content-type": "image/svg+xml" },
        }),
    ),
    /PNG, JPEG or WebP/,
  );
  await assert.rejects(
    downloadPrImage(
      image,
      async () =>
        new Response("large", {
          headers: {
            "content-type": "image/png",
            "content-length": String(11 * 1024 * 1024),
          },
        }),
    ),
    /exceeds 10 MiB/,
  );
  await assert.rejects(
    downloadPrImage(
      image,
      async () =>
        new Response(new Uint8Array(10 * 1024 * 1024 + 1), {
          headers: { "content-type": "image/png" },
        }),
    ),
    /exceeds 10 MiB/,
  );
  await assert.rejects(
    downloadPrImage(
      image,
      async () =>
        new Response("", { headers: { "content-type": "image/png" } }),
    ),
    /empty/,
  );
});

test("requires an actual screenshot attachment in a merged PR within the release range", async () => {
  const commands = [];
  const dependencies = {
    fetch: async () =>
      response({
        merged: true,
        merge_commit_sha: sha,
        body: `![Now](${image})`,
      }),
    git: async (...args) => {
      commands.push(args);
      return args[0] === "rev-list" ? sha : "";
    },
  };
  await verifyPrImage(source, "v6.5.0", dependencies);
  assert.deepEqual(commands[0], ["merge-base", "--is-ancestor", sha, "HEAD"]);
  assert.deepEqual(commands[1], ["rev-list", "v6.5.0..HEAD"]);
  await assert.rejects(
    verifyPrImage(source, "v6.5.0", { ...dependencies, git: async () => "" }),
    /outside the release range/,
  );
  await assert.rejects(
    verifyPrImage(source, "v6.5.0", {
      ...dependencies,
      fetch: async () => response({ merged: false }),
    }),
    /already be merged/,
  );
  await assert.rejects(
    verifyPrImage(source, "v6.5.0", {
      ...dependencies,
      fetch: async (url) =>
        response(
          url.includes("/pulls/")
            ? { merged: true, merge_commit_sha: sha, body: "" }
            : [],
        ),
    }),
    /absent from the source PR/,
  );
});

test("finds evidence in PR discussion beyond the first page", async () => {
  const urls = [];
  await verifyPrImage(source, "v6.5.0", {
    git: async () => sha,
    fetch: async (url) => {
      urls.push(url);
      if (url.includes("/pulls/"))
        return response({ merged: true, merge_commit_sha: sha, body: "" });
      return response(
        url.endsWith("page=1")
          ? Array.from({ length: 100 }, () => ({ body: "Discussion" }))
          : [{ body: `<img src="${image}">` }],
      );
    },
  });
  assert.equal(urls.length, 3);
});

test("computeCropClip pads element bounds, clamps to viewport, and caps tall aspect ratios", () => {
  assert.deepEqual(
    computeCropClip({ x: 8, y: 100, width: 400, height: 220 }, { width: 1440, height: 900 }),
    { x: 0, y: 84, width: 424, height: 252 },
  );
  assert.deepEqual(
    computeCropClip({ x: 1200, y: 700, width: 250, height: 220 }, { width: 1440, height: 900 }),
    { x: 1184, y: 684, width: 256, height: 216 },
  );
  // Tall table crops clamp height to keep landscape legibility instead of tall strips.
  assert.deepEqual(
    computeCropClip({ x: 20, y: 20, width: 600, height: 850 }, { width: 1440, height: 900 }),
    { x: 4, y: 4, width: 632, height: 455 },
  );
  assert.equal(
    computeCropClip({ x: 10, y: 10, width: 20, height: 20 }, { width: 1440, height: 900 }),
    null,
  );
  assert.equal(computeCropClip(null, { width: 1440, height: 900 }), null);
});

test("runVisualCaptures drops a single failed capture, cleans partial files, and writes effective-visual-plan.json", async () => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), "pulse-visuals-test-"));
  try {
    const plan = {
      schema_version: 1,
      decision: "Two planned visuals.",
      captures: [
        {
          id: "ok-card",
          title: "Good visual",
          description: "Captures cleanly.",
          viewport: { width: 1440, height: 900 },
          before: null,
          after: { route: "/alerts", steps: [], ready: { kind: "text", value: "Alerts", exact: true, nth: 0 } },
        },
        {
          id: "flaky-card",
          title: "Broken visual",
          description: "Fails after before frame.",
          viewport: { width: 1440, height: 900 },
          before: { route: "/map", steps: [], ready: { kind: "text", value: "Map", exact: true, nth: 0 } },
          after: { route: "/map", steps: [], ready: { kind: "text", value: "Missing", exact: true, nth: 0 } },
        },
      ],
    };
    const { effectivePlan, dropped } = await runVisualCaptures(
      plan,
      dir,
      async (capture, _state, suffix) => {
        if (capture.id === "flaky-card" && suffix === "now") {
          throw new Error("locator timed out");
        }
        await fs.writeFile(
          path.join(dir, `release-note-${capture.id}-${suffix}.png`),
          "png",
        );
      },
    );
    assert.equal(effectivePlan.captures.length, 1);
    assert.equal(effectivePlan.captures[0].id, "ok-card");
    assert.equal(dropped.length, 1);
    assert.equal(dropped[0].id, "flaky-card");
    const written = JSON.parse(
      await fs.readFile(path.join(dir, "effective-visual-plan.json"), "utf8"),
    );
    assert.deepEqual(written.captures.map((c) => c.id), ["ok-card"]);
    await assert.rejects(
      fs.stat(path.join(dir, "release-note-flaky-card-before.png")),
    );
  } finally {
    await fs.rm(dir, { recursive: true, force: true });
  }
});
