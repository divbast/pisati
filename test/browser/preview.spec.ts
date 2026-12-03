// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The preview, in every browser: each kind of post in both themes, at a
// desktop's width and a phone's, with axe-core and the platform's
// baselines (looks.ts), a blog whose colours are dark as well as a reader
// who chose no theme sees it; every preview and the draft a share link
// shows loading with no content-security-policy violation (cspwatch.ts),
// each page loaded and its network idle before the next, so that no load
// a navigation cancels counts; maths drawn, and the Latin Modern font
// loaded on maths pages alone; and maths that paints nothing outside its
// box, and sits on the text's baseline.

import type { BrowserContext, Page, Request } from "@playwright/test";

import {
  drawMaths,
  expectAutoLook,
  giveRole,
  saveCSS,
  saveSettings,
  signedInWriter,
  writer,
} from "./blogs.ts";
import { violationsOf } from "./cspwatch.ts";
import { expect, test } from "./fixtures.ts";
import { expectEveryLook, startLight, type Retheme } from "./looks.ts";
import { baselineGap, paintsOutside } from "./mathbounds.ts";
import { loaded, previewTexts, withFakeEmbeds, writePost } from "./posts.ts";

startLight();
test.describe.configure({ timeout: 180_000 });

test.use({ users: [writer] });

/** A preview, reloaded for each theme, then loaded and idle again. */
const again: Retheme = { again: loaded };

/** Opens the preview of the post id on page, and waits until it is loaded and idle. */
async function openPreview(page: Page, id: string): Promise<void> {
  await page.goto(`/posts/${id}/preview`);
  await loaded(page);
  await expect(page.locator(".preview-bar")).toContainText("This is a preview.");
}

/** Writes text as a new draft of the blog id, and opens its preview. */
async function previewOf(page: Page, blog: string, title: string, text: string): Promise<string> {
  const id = await writePost(page, blog, { title, text });
  await openPreview(page, id);
  return id;
}

test("the previews of plain text, maths, code, an embed and custom CSS", async ({
  page,
  context,
}) => {
  const { blog } = await signedInWriter(page);
  await drawMaths(page, blog);
  const plain = await previewOf(page, blog, "A walk", previewTexts.plain);
  await expectEveryLook(page, "preview-plain", { retheme: again });
  await previewOf(page, blog, "Circles", previewTexts.maths);
  await expectEveryLook(page, "preview-maths", { retheme: again });
  await previewOf(page, blog, "Hello", previewTexts.code);
  await expect(page.locator("pre.chroma")).toBeVisible();
  await expectEveryLook(page, "preview-code", { retheme: again });
  await withFakeEmbeds(context, async () => {
    await previewOf(page, blog, "A video", previewTexts.embed);
    await expect(page.frameLocator("iframe").getByText("A video plays here.")).toBeVisible();
    await expectEveryLook(page, "preview-embed", { retheme: again });
  });
  const css = ".post-title { font-style: italic; }\n.blog-title { letter-spacing: 0.2em; }";
  await saveCSS(page, blog, css);
  await openPreview(page, plain);
  await expect(page.locator(".post-title")).toHaveCSS("font-style", "italic");
  await expectEveryLook(page, "preview-css", { retheme: again });
});

test("the preview of a blog whose colours are dark", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  await saveSettings(page, blog, async (form) => {
    await form.locator("#scheme-dark").check();
  });
  await previewOf(page, blog, "A walk", previewTexts.plain);
  await expectEveryLook(page, "preview-dark-blog", { retheme: again });
  await expectAutoLook(page, "preview-dark-blog");
});

test("a trusted writer's preview, with rich styles", async ({ page, pisati }) => {
  await giveRole(pisati, "trusted");
  const { blog } = await signedInWriter(page);
  await previewOf(page, blog, "Centred", previewTexts.rich);
  await expect(page.locator(".post-body p")).toHaveCSS("text-align", "center");
  await expectEveryLook(page, "preview-rich", { retheme: again });
});

/**
 * Watches every request the pages of context make for a maths asset, and
 * returns what takes them: their paths since the last take, or since the
 * watch began.
 */
function mathsRequests(context: BrowserContext): () => readonly string[] {
  let seen: string[] = [];
  context.on("request", (request: Readonly<Request>) => {
    const { pathname } = new URL(request.url());
    if (pathname.startsWith("/static/maths/")) {
      seen.push(pathname);
    }
  });
  return () => {
    const taken = seen;
    seen = [];
    return taken;
  };
}

/** The families of the fonts the page has loaded, once its fonts are ready. */
function loadedFonts(page: Page): Promise<string[]> {
  return page.evaluate(async () => {
    await document.fonts.ready;
    const families: string[] = [];
    for (const face of document.fonts) {
      if (face.status === "loaded") {
        families.push(face.family);
      }
    }
    return families;
  });
}

/**
 * Opens a preview of each of kinds, a kind and its text, in turn, and
 * fails on any violation it raised; unless maths is drawn, with the Latin
 * Modern font loaded, on the maths preview alone, which alone, take
 * says, asks for the maths assets.
 */
async function checkEach(
  page: Page,
  context: BrowserContext,
  blog: string,
  take: () => readonly string[],
  kinds: readonly (readonly [string, string])[],
): Promise<void> {
  const [first, ...rest] = kinds;
  if (first === undefined) {
    return;
  }
  const [kind, text] = first;
  take();
  const open = async (): Promise<void> => {
    await previewOf(page, blog, kind, text);
  };
  await (kind === "embed" ? withFakeEmbeds(context, open) : open());
  expect(await violationsOf(context), `violations on the ${kind} preview`).toEqual([]);
  const fonts = await loadedFonts(page);
  const seen = take();
  if (kind === "maths") {
    const box = await page.locator("math").first().boundingBox();
    expect(box?.width ?? 0, "the maths' width").toBeGreaterThan(0);
    expect(box?.height ?? 0, "the maths' height").toBeGreaterThan(0);
    expect(fonts, "the fonts the maths preview loaded").toContain("Latin Modern Math");
    expect(seen.some((path) => path.endsWith("/latinmodernmath.woff2"))).toBe(true);
  } else {
    expect(fonts, `the fonts the ${kind} preview loaded`).not.toContain("Latin Modern Math");
    expect(seen, `maths assets the ${kind} preview asked for`).toEqual([]);
  }
  await checkEach(page, context, blog, take, rest);
}

test("every preview loads with no CSP violation, and only maths pages load the maths font", async ({
  page,
  context,
  newContext,
}) => {
  const take = mathsRequests(context);
  const { blog } = await signedInWriter(page);
  await drawMaths(page, blog);
  await saveCSS(page, blog, ".post-title { font-style: italic; }");
  await checkEach(page, context, blog, take, Object.entries(previewTexts));
  const id = await writePost(page, blog, { title: "Shared", text: previewTexts.maths });
  await page.goto(`/posts/${id}/share`);
  await page.getByRole("button", { name: "Make a link" }).click();
  const link = new URL(await page.locator("#share-link").inputValue()).pathname;
  const reader = await newContext();
  const shared = await reader.newPage();
  await shared.goto(link);
  await loaded(shared);
  await expect(shared.locator("math").first()).toBeVisible();
  expect(await violationsOf(reader), "violations on the shared draft").toEqual([]);
});

/** 200 rows of a matrix, and 200 rules side by side, each far bigger than a line. */
const tallRows = Array.from({ length: 200 }, () => "1").join("\\\\");
const wideRules = Array.from({ length: 200 }, () => "\\rule{9em}{1em}").join("");

/** A text with a smashed matrix, a lapped row of rules, and inline maths. */
const boundText = [
  `Tall $\\smash{\\begin{matrix}${tallRows}\\end{matrix}}$ here.`,
  `Wide $\\mathrlap{${wideRules}}$ there.`,
  "On the line $x$ here.",
].join("\n\n");

test("maths paints nothing outside its box, and sits on the text's baseline", async ({
  page,
  browserName,
}) => {
  const { blog } = await signedInWriter(page);
  await drawMaths(page, blog);
  await previewOf(page, blog, "Bounds", boundText);
  const [tall, wide, inline] = [0, 1, 2].map((n) => page.locator(".math-box").nth(n));
  if (tall === undefined || wide === undefined || inline === undefined) {
    throw new Error("the preview has fewer than three maths boxes");
  }
  // WebKit draws a smashed matrix with no ink at all, clipped or not:
  // there its strips are checked clean, with nothing to show the maths
  // could reach them.
  const reaches = browserName !== "webkit";
  expect(
    await paintsOutside(page, tall, "above", false),
    "unclipped, maths reaches above its box",
  ).toBe(reaches);
  expect(await paintsOutside(page, tall, "above", true), "maths painted above its box").toBe(false);
  expect(
    await paintsOutside(page, tall, "below", false),
    "unclipped, maths reaches below its box",
  ).toBe(reaches);
  expect(await paintsOutside(page, tall, "below", true), "maths painted below its box").toBe(false);
  expect(
    await paintsOutside(page, wide, "right", false),
    "unclipped, maths reaches right of its box",
  ).toBe(true);
  expect(await paintsOutside(page, wide, "right", true), "maths painted right of its box").toBe(
    false,
  );
  expect(await baselineGap(inline, "0.5em"), "the gap with the maths raised").toBeGreaterThan(2);
  expect(await baselineGap(inline, ""), "the gap between the baselines").toBeLessThanOrEqual(2);
});

/** A display expression far wider than a phone: 40 rules of 2em side by side. */
const wideDisplay = [
  "Before.",
  `$$${Array.from({ length: 40 }, () => "\\rule{2em}{0.5em}").join("\\,")}$$`,
  "```math",
  Array.from({ length: 40 }, () => "\\rule{2em}{0.5em}").join("\\,"),
  "```",
  "After $x$ here.",
].join("\n\n");

test("wide display maths scrolls in its own box, and the page does not", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  const { blog } = await signedInWriter(page);
  await drawMaths(page, blog);
  await previewOf(page, blog, "Wide", wideDisplay);
  const boxes = page.locator(".math-box");
  await expect(boxes).toHaveCount(3);
  const sizes = await Promise.all(
    [0, 1].map((n) =>
      boxes.nth(n).evaluate((e) => ({
        scroll: e.scrollWidth,
        client: e.clientWidth,
        overflow: getComputedStyle(e).overflowX,
      })),
    ),
  );
  for (const [n, size] of sizes.entries()) {
    expect(size.overflow, `display box ${String(n)} scrolls`).toBe("auto");
    expect(size.scroll, `display box ${String(n)} is wider inside`).toBeGreaterThan(size.client);
  }
  const whole = await page.evaluate(() => ({
    scroll: document.documentElement.scrollWidth,
    width: document.documentElement.clientWidth,
  }));
  expect(whole.scroll, "the page scrolls sideways").toBeLessThanOrEqual(whole.width);
  expect(
    await boxes.nth(2).evaluate((e) => getComputedStyle(e).overflowX),
    "inline maths keeps its overflow",
  ).toBe("visible");
});
