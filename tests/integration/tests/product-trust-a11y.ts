import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import AxeBuilder from "@axe-core/playwright";
import { test as base, type Page } from "@playwright/test";
import { createAuthenticatedStorageState } from "./helpers";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

export const WCAG_TAGS = [
  "wcag2a",
  "wcag2aa",
  "wcag21a",
  "wcag21aa",
  "wcag22aa",
] as const;

export const scanForWcagViolations = async (
  page: Page,
  options: { except?: string[] } = {},
) => {
  const results = await new AxeBuilder({ page })
    .withTags([...WCAG_TAGS])
    .disableRules(options.except ?? [])
    .analyze();

  return results.violations.map((violation) => ({
    id: violation.id,
    impact: violation.impact,
    help: violation.help,
    targets: violation.nodes.map((node) => node.target.join(" ")),
  }));
};

export const scanForUnexpectedReducedMotion = async (page: Page) =>
  page.evaluate(() => {
    const parseTimeList = (value: string) =>
      value.split(",").map((entry) => {
        const time = entry.trim();
        if (time.endsWith("ms")) return Number.parseFloat(time) / 1000;
        if (time.endsWith("s")) return Number.parseFloat(time);
        return 0;
      });
    const describe = (element: Element) => {
      const id = element.id ? `#${element.id}` : "";
      const classes = Array.from(element.classList)
        .slice(0, 3)
        .map((name) => `.${name}`)
        .join("");
      return `${element.tagName.toLowerCase()}${id}${classes}`;
    };

    return Array.from(document.querySelectorAll("*")).flatMap((element) => {
      const style = getComputedStyle(element);
      const animationSeconds = parseTimeList(style.animationDuration);
      const transitionSeconds = parseTimeList(style.transitionDuration);
      const hasRepeatedAnimation = style.animationIterationCount
        .split(",")
        .some(
          (count) =>
            count.trim() === "infinite" || Number.parseFloat(count) > 1,
        );
      const hasVisibleMotion =
        animationSeconds.some((seconds) => seconds > 0.001) ||
        transitionSeconds.some((seconds) => seconds > 0.001) ||
        hasRepeatedAnimation ||
        style.scrollBehavior === "smooth";

      return hasVisibleMotion
        ? [
            {
              target: describe(element),
              animationDuration: style.animationDuration,
              animationIterationCount: style.animationIterationCount,
              transitionDuration: style.transitionDuration,
              scrollBehavior: style.scrollBehavior,
            },
          ]
        : [];
    });
  });

type WorkerFixtures = { authStorageStatePath: string };

export const createAuthenticatedTrustTest = (storageStatePrefix: string) =>
  base.extend<{}, WorkerFixtures>({
    storageState: async ({ authStorageStatePath }, use) =>
      use(authStorageStatePath),
    authStorageStatePath: [
      async ({ browser }, use, workerInfo) => {
        const storageStatePath = path.resolve(
          __dirname,
          "..",
          "..",
          "tmp",
          "playwright-auth",
          `${storageStatePrefix}-${workerInfo.project.name}-w${workerInfo.parallelIndex}.json`,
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

/** Titles that still draw bold in the page's darkest (or, in dark mode, lightest) text colour. */
export async function scanForHeavyTitles(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const strongest = getComputedStyle(document.body).color;
    return [...document.querySelectorAll<HTMLElement>("h1, h2, h3, h4")]
      .filter((title) => title.offsetParent !== null)
      .filter((title) => {
        const style = getComputedStyle(title);
        return Number(style.fontWeight) >= 600 && style.color === strongest;
      })
      .map((title) => title.textContent?.trim().slice(0, 60) ?? "");
  });
}
