import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import type { Page } from "@playwright/test";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

const releases = JSON.parse(
  fs.readFileSync(
    path.resolve(
      __dirname,
      "../../../frontend-modern/src/utils/featureReleases.json",
    ),
    "utf8",
  ),
) as Record<string, { stage: string }>;

/**
 * Whether the build under test shows a feature. The test image takes its
 * version from the repository's VERSION file, so a feature in preview is there
 * while that names a beta and gone once it does not. A spec that a feature in
 * preview changes has to pass in both.
 */
export async function buildShowsFeature(page: Page, feature: string) {
  const stage = releases[feature]?.stage;
  if (stage !== "preview") return stage === "released";
  const reply = await page.request.get("/api/version");
  return ((await reply.json()) as Record<string, unknown>).featurePreview === true;
}
