// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Display maths by keyboard, in every browser: each display box, which
// scrolls sideways when the maths is wider than its column, is a group in
// the tab order, so that a keyboard reaches it, Safari's included, which
// focuses no scroll box on its own; and the arrow keys scroll it. Inline
// maths stays out of the tab order.

import type { Locator, Page } from "@playwright/test";

import { drawMaths, signedInWriter, writer } from "./blogs.ts";
import { expect, test } from "./fixtures.ts";
import { loaded, writePost } from "./posts.ts";

test.use({ users: [writer] });
// As long as the preview specs give theirs: a slow runner takes most of
// the default 30 s to sign in, turn maths on and save the post.
test.describe.configure({ timeout: 180_000 });

/** A display expression far wider than a phone, written both ways, and inline maths. */
const wide = Array.from({ length: 40 }, () => "\\rule{2em}{0.5em}").join("\\,");
const text = ["Before.", `$$${wide}$$`, "```math", wide, "```", "After $x$ here."].join("\n\n");

/**
 * Focuses box and, but in WebKit, scrolls it with the right arrow key.
 * Playwright's WebKit scrolls nothing by an arrow key it sends, not even
 * the page, so there the box is shown to take focus alone.
 */
async function scrollByKey(
  page: Page,
  box: Locator,
  name: string,
  scrolls: boolean,
): Promise<void> {
  await expect(box, name).toHaveRole("group");
  await expect(box, `${name} is in the tab order`).toHaveAttribute("tabindex", "0");
  await box.focus();
  await expect(box, `${name} has focus`).toBeFocused();
  if (!scrolls) {
    return;
  }
  await page.keyboard.press("ArrowRight");
  await expect
    .poll(() => box.evaluate((e) => e.scrollLeft), `${name} scrolls by key`)
    .toBeGreaterThan(0);
}

test("a keyboard reaches and scrolls each display maths box", async ({ page, browserName }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  const { blog } = await signedInWriter(page);
  await drawMaths(page, blog);
  const id = await writePost(page, blog, { title: "Wide", text });
  await page.goto(`/posts/${id}/preview`);
  await loaded(page);
  const boxes = page.locator(".math-box");
  await expect(boxes).toHaveCount(3);
  const scrolls = browserName !== "webkit";
  await scrollByKey(page, boxes.nth(0), "the $$ box", scrolls);
  await scrollByKey(page, boxes.nth(1), "the fenced box", scrolls);
  await expect(boxes.nth(2), "inline maths").not.toHaveAttribute("tabindex");
  await expect(boxes.nth(2), "inline maths").not.toHaveAttribute("role");
});
