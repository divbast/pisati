// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A blog's CSS on its preview, in every browser: CSS that would lay the
// blog over the whole window, above everything, covers none of Pisati's
// preview bar; and a reader's chosen theme beats the blog's own scheme.

import type { Page } from "@playwright/test";

import { saveCSS, saveSettings, signedInWriter, writer } from "./blogs.ts";
import { expect, test, themeCookie } from "./fixtures.ts";
import { loaded, previewTexts, writePost } from "./posts.ts";

test.use({ users: [writer] });

/** CSS that would put the blog's area over the whole window, on top of all else. */
const covering = [
  "html { position: fixed; inset: 0; z-index: 2147483647; background: white; }",
  ".blog-area * { position: fixed; inset: 0; }",
  "body { display: contents; }",
].join("\n");

/**
 * The same area laid over the window alone: in covering, body's
 * display: contents, which reaches the same area, leaves it no box to
 * paint, so a bar with nothing to keep it clear would still show.
 */
const laidOver = "html { position: fixed; inset: 0; z-index: 2147483647; background: white; }";

/**
 * Fails unless the preview bar on page is what is drawn at its own
 * centre, and the blog's CSS reached its area, laying it over the window.
 */
async function expectBarOnTop(page: Page): Promise<void> {
  await expect(page.locator(".blog-area")).toHaveCSS("position", "fixed");
  await expect(page.locator(".blog-area")).toHaveCSS("z-index", "2147483647");
  const box = await page.locator(".preview-bar").boundingBox();
  if (box === null) {
    throw new Error("the preview bar has no box");
  }
  const atCentre = await page.evaluate(
    ({ x, y }: Readonly<{ x: number; y: number }>) =>
      Boolean(document.elementFromPoint(x, y)?.closest(".preview-bar")),
    { x: box.x + box.width / 2, y: box.y + box.height / 2 },
  );
  expect(atCentre, "the preview bar is what is at its own centre").toBe(true);
}

for (const [name, css] of [
  ["blog CSS cannot cover the preview bar", covering],
  ["blog CSS that lays its area over the window cannot cover the preview bar", laidOver],
] as const) {
  test(name, async ({ page }) => {
    const { blog } = await signedInWriter(page);
    await saveCSS(page, blog, css);
    const id = await writePost(page, blog, { title: "A walk", text: previewTexts.plain });
    await page.goto(`/posts/${id}/preview`);
    await loaded(page);
    await expectBarOnTop(page);
  });
}

test("the reader's theme beats the blog's own scheme", async ({ page, context }) => {
  await page.emulateMedia({ colorScheme: "light" });
  const { blog } = await signedInWriter(page);
  await saveSettings(page, blog, async (form) => {
    await form.locator("#scheme-dark").check();
  });
  const id = await writePost(page, blog, { title: "A walk", text: previewTexts.plain });
  await context.clearCookies({ name: themeCookie });
  await page.goto(`/posts/${id}/preview`);
  await loaded(page);
  const area = page.locator(".blog-area");
  await expect(area, "with no theme chosen").toHaveAttribute("data-scheme", "dark");
  await expect(area).toHaveCSS("color-scheme", "dark");
  await context.addCookies([
    { name: themeCookie, value: "light", url: new URL("/", page.url()).href },
  ]);
  await page.reload();
  await loaded(page);
  await expect(area, "with the light theme chosen").not.toHaveAttribute("data-scheme");
  await expect(area).toHaveCSS("color-scheme", "light");
});
