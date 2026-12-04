// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A blog's CSS on its reading pages, in every browser: CSS that would lay
// the blog over the whole window, above everything, covers none of
// Pisati's own parts, which sit outside the blog's frame (the site bar,
// the footer and the owner's links, each checked by what is drawn at its
// centre); and changes nothing on the reader or on the unlock form, which
// are not the blog's pages.

import type { Locator, Page } from "@playwright/test";

import { saveCSS, writer } from "./blogs.ts";
import { expect, test } from "./fixtures.ts";
import { asReader, eachOf, setSite, setVisibility, blogPhrase } from "./reading.ts";
import { smallBlog } from "./readingblogs.ts";

test.use({ users: [writer] });

/** CSS that would put the blog over the window, every part of it, above all else. */
const covering = [
  "html { position: fixed; inset: 0; z-index: 2147483647; background: white; }",
  ".blog-area * { position: fixed; inset: 0; }",
].join("\n");

/**
 * Fails unless what is drawn at the centre of part is part itself or
 * something in it.
 */
async function expectOnTop(part: Locator, name: string): Promise<void> {
  await expect(part, `the ${name}`).toBeVisible();
  const box = await part.boundingBox();
  if (box === null) {
    throw new Error(`the ${name} has no box`);
  }
  const covered = await part.evaluate(
    (element, at: Readonly<{ x: number; y: number }>) => {
      const drawn = document.elementFromPoint(at.x, at.y);
      return drawn !== null && element.contains(drawn);
    },
    { x: box.x + box.width / 2, y: box.y + box.height / 2 },
  );
  expect(covered, `what is drawn at the centre of the ${name} is in it`).toBe(true);
}

/**
 * The boxes of every element of page's body, as one string: a page the
 * blog's CSS changed nothing on has the same boxes before and after.
 */
function boxesOf(page: Page): Promise<string> {
  return page.evaluate(() => {
    const lines: string[] = [];
    for (const element of document.querySelectorAll("body *")) {
      const { x, y, width, height } = element.getBoundingClientRect();
      lines.push(`${element.tagName} ${x} ${y} ${width} ${height}`);
    }
    return lines.join("\n");
  });
}

/**
 * Fails unless the blog's CSS reached the blog's area on page, which it
 * lays over the window: the html rule reaches the area, which stands for
 * the html element inside the blog's frame, and not the page's own html
 * element, which stays where it is; and the other rule, which the
 * rewrite prefixes with the area again, reaches nothing in it.
 */
async function expectCovering(page: Page): Promise<void> {
  await expect(page.locator(".blog-area")).toHaveCSS("position", "fixed");
  await expect(page.locator(".blog-area")).toHaveCSS("z-index", "2147483647");
  // ".blog-area *" is made ".blog-area .blog-area *", which matches nothing.
  await expect(page.locator(".blog-header")).toHaveCSS("position", "static");
  await expect(page.locator("html")).toHaveCSS("position", "static");
}

/**
 * Fails unless page, a page that is not the blog's, is as it was before
 * the blog's CSS was saved: the boxes of its parts are those before, it
 * holds no blog area and no blog stylesheet, and its html element is not
 * laid over the window.
 */
async function expectUntouched(page: Page, before: string, what: string): Promise<void> {
  await expect(page.locator(".blog-area"), `the blog's area on ${what}`).toHaveCount(0);
  const sheets = await page.locator('link[rel="stylesheet"]').all();
  const hrefs = await Promise.all(sheets.map((sheet) => sheet.getAttribute("href")));
  expect(
    hrefs.filter((href) => !(href ?? "").startsWith("/static/")),
    `stylesheets of ${what} that are not Pisati's`,
  ).toEqual([]);
  await expect(page.locator("html")).toHaveCSS("position", "static");
  expect(await boxesOf(page), `the boxes of ${what}`).toBe(before);
}

test("blog CSS cannot cover the site bar, the footer or the owner's links, or change the reader or the unlock form", async ({
  page,
  pisati,
  newContext,
  baseURL,
}) => {
  await setSite(pisati, "reader", "on");
  await setSite(pisati, "chorus", "on");
  const { blog } = await smallBlog(page);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await reader.goto("/read");
    const readerBefore = await boxesOf(reader);
    await setVisibility(page, blog, "password", blogPhrase);
    await reader.goto("/uma/unlock");
    const unlockBefore = await boxesOf(reader);

    await saveCSS(page, blog, covering);
    await setVisibility(page, blog, "public");

    // The reader's page may be kept by the browser for five minutes, so it is
    // asked for again, as the reader's reload does.
    await reader.goto("/read");
    await reader.reload();
    await expectUntouched(reader, readerBefore, "the reader");
    await setVisibility(page, blog, "password", blogPhrase);
    await reader.goto("/uma/unlock");
    await reader.reload();
    await expectUntouched(reader, unlockBefore, "the unlock form");
    await setVisibility(page, blog, "public");

    // The blog's own pages, as a stranger and as the owner see them.
    await eachOf(["/uma/", "/uma/bridge", "/uma/archive"], async (address) => {
      await reader.goto(address);
      await expectCovering(reader);
      await expectOnTop(reader.locator(".site-bar"), "site bar");
      await expectOnTop(reader.locator(".site-footer"), "footer");
      await page.goto(address);
      await expectCovering(page);
      await expectOnTop(page.locator(".site-bar"), "site bar");
      await expectOnTop(page.locator(".owner-links"), "owner's links");
      await expectOnTop(page.locator(".site-footer"), "footer");
    });
  });
});
