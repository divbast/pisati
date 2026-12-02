// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad when a save goes wrong, in every browser: a save the site never
// answers ends after the pad's 15 s, and autosave and Save go on; a copy
// sent after another tab changed only the title shows both titles; and a
// new post this browser kept is offered back to its account alone, to use
// or to discard.

import type { Locator, Page, Route } from "@playwright/test";

import { signedInWriter, writer } from "./blogs.ts";
import { expect, test } from "./fixtures.ts";
import {
  copyOf,
  keptOffline,
  padOfNewPost,
  sameWriterElsewhere,
  savedLine,
  status,
} from "./padkit.ts";
import { loaded, send } from "./posts.ts";

test.use({ users: [writer] });

test("a save the server never answers ends, and autosave and Save go on", async ({
  page,
  context,
}) => {
  // Two saves wait out the pad's 15 s each.
  test.setTimeout(90_000);
  const id = await padOfNewPost(page);
  let stalled = true;
  // A stalled save is a request the page never answers.
  await page.route("**/autosave", async (route: Readonly<Route>) => {
    if (!stalled) {
      await route.continue();
    }
  });
  await page.locator("#text").fill("Written while the site stalls.");
  await expect(status(page)).toHaveText(keptOffline, { timeout: 25_000 });
  expect(await copyOf(page, id)).toContain("while the site stalls");
  // Autosave recovers: the copy goes again, here when the browser is
  // online again, and is saved.
  stalled = false;
  await context.setOffline(true);
  await context.setOffline(false);
  await expect(status(page)).toHaveText(savedLine);
  await expect.poll(() => copyOf(page, id)).toBeNull();
  // Save still works once a stalled save has ended.
  stalled = true;
  await page.locator("#text").fill("Saved by hand.");
  await expect(status(page)).toHaveText(keptOffline, { timeout: 25_000 });
  await send(page, "save");
  await expect(page.locator("#text")).toHaveValue("Saved by hand.");
  await page.unrouteAll({ behavior: "ignoreErrors" });
});

test("a copy sent after another tab changed only the title shows both titles", async ({
  page,
  context,
  newContext,
}) => {
  const id = await padOfNewPost(page);
  const device = await sameWriterElsewhere(context, newContext);
  await device.goto(`/posts/${id}/edit`);
  await loaded(device);
  await context.setOffline(true);
  await page.locator("#text").fill("We walked far.");
  await expect(status(page)).toHaveText(keptOffline);
  const answered = device.waitForResponse(
    (response) =>
      new URL(response.url()).pathname.endsWith("/autosave") && response.status() === 200,
  );
  await device.locator("#post-title").fill("A long walk");
  await answered;
  await context.setOffline(false);
  const panel = page.locator("[data-pad-conflict]");
  await expect(panel.getByRole("heading", { level: 2 })).toHaveText("Two versions of this post");
  await expect(page.locator("#pad-theirs-settings")).toContainText("A long walk");
  await expect(page.locator("#pad-mine-settings")).toContainText("A walk");
  await expect(page.locator("#pad-mine-settings")).not.toContainText("A long walk");
  await expect(page.locator("#pad-theirs")).toHaveAccessibleDescription(/A long walk/u);
});

/**
 * Leaves, in page's browser, the text of a new post of the writer's blog
 * that no save confirmed, as a tab closed while its saves failed does,
 * and returns the blog and the key of the copy.
 */
async function newPostKept(page: Page): Promise<{ blog: string; key: string }> {
  const { blog } = await signedInWriter(page);
  await page.route("**/autosave", async (route: Readonly<Route>) => {
    await route.abort();
  });
  await page.goto(`/blogs/${blog}/write`);
  await loaded(page);
  const account = await page.locator("form[data-pad]").getAttribute("data-account");
  expect(account).toMatch(/^[a-z2-7]{26}$/u);
  await page.locator("#post-title").fill("Kept");
  await page.locator("#text").fill("Written, never saved.");
  await expect(status(page)).toHaveText(keptOffline);
  await page.unrouteAll({ behavior: "ignoreErrors" });
  return { blog, key: `pisati-pad:new:${account ?? ""}` };
}

/** The notice of a new post this browser kept. */
function keptNotice(page: Page): Locator {
  return page.locator("[data-pad-kept]");
}

test("a new post this browser kept is offered back, and Use it restores it", async ({ page }) => {
  const { blog, key } = await newPostKept(page);
  await page.goto(`/blogs/${blog}/write`);
  await loaded(page);
  await expect(keptNotice(page)).toContainText("This browser kept a new post you hadn't saved.");
  await expect(page.locator("#text")).toHaveValue("");
  await keptNotice(page).getByRole("button", { name: "Use it" }).click();
  await expect(keptNotice(page)).toBeHidden();
  await expect(page.locator("#post-title")).toHaveValue("Kept");
  await expect(page.locator("#text")).toHaveValue("Written, never saved.");
  await expect(status(page)).toHaveText(savedLine);
  await expect(page).toHaveURL(/\/posts\/[a-z2-7]+\/edit$/u);
  await expect.poll(() => page.evaluate((k) => localStorage.getItem(k), key)).toBeNull();
});

test("Discard it deletes a new post this browser kept", async ({ page }) => {
  const { blog, key } = await newPostKept(page);
  await page.goto(`/blogs/${blog}/write`);
  await loaded(page);
  await keptNotice(page).getByRole("button", { name: "Discard it" }).click();
  await expect(keptNotice(page)).toBeHidden();
  await expect(page.locator("#text")).toHaveValue("");
  expect(await page.evaluate((k) => localStorage.getItem(k), key)).toBeNull();
  await page.reload();
  await loaded(page);
  await expect(keptNotice(page)).toBeHidden();
});

test("another account's kept new post is never offered", async ({ page }) => {
  const { blog, key } = await newPostKept(page);
  // The copy moved to another account's key, as one left by another
  // account signed in on this browser.
  await page.evaluate((k) => {
    const raw = localStorage.getItem(k);
    localStorage.removeItem(k);
    localStorage.setItem("pisati-pad:new:aaaaaaaaaaaaaaaaaaaaaaaaaa", raw ?? "");
  }, key);
  await page.goto(`/blogs/${blog}/write`);
  await loaded(page);
  await expect(keptNotice(page)).toBeHidden();
  await expect(page.locator("#text")).toHaveValue("");
});

test("a new post's first save never takes another tab's kept new post", async ({
  page,
  context,
}) => {
  const { blog } = await signedInWriter(page);
  await page.goto(`/blogs/${blog}/write`);
  await loaded(page);
  const account = await page.locator("form[data-pad]").getAttribute("data-account");
  const key = `pisati-pad:new:${account ?? ""}`;
  // Two new-post pads of one account, both open before either keeps a copy.
  const other = await context.newPage();
  await other.goto(`/blogs/${blog}/write`);
  await loaded(other);
  // The other tab's saves fail, so it keeps its new post in the browser.
  await other.route("**/autosave", async (route: Readonly<Route>) => {
    await route.abort();
  });
  await other.locator("#post-title").fill("Kept elsewhere");
  await other.locator("#text").fill("The other tab's text.");
  await expect(status(other)).toHaveText(keptOffline);
  await expect
    .poll(() => page.evaluate((k) => localStorage.getItem(k), key))
    .toContain("The other tab's text.");
  // This tab's first save goes through, and names its post.
  await page.locator("#post-title").fill("Mine");
  await page.locator("#text").fill("This tab's own text.");
  await expect(status(page)).toHaveText(savedLine);
  await expect(page).toHaveURL(/\/posts\/[a-z2-7]+\/edit$/u);
  const id = /\/posts\/([a-z2-7]+)\/edit$/u.exec(page.url())?.[1] ?? "";
  expect(await copyOf(page, id), "this post's copy").toBeNull();
  // This post's pad shows its own text, never the other tab's.
  await page.reload();
  await loaded(page);
  await expect(page.locator("#post-title")).toHaveValue("Mine");
  await expect(page.locator("#text")).toHaveValue("This tab's own text.");
  // The other tab's copy is still offered on a new-post pad.
  await page.goto(`/blogs/${blog}/write`);
  await loaded(page);
  await keptNotice(page).getByRole("button", { name: "Use it" }).click();
  await expect(page.locator("#post-title")).toHaveValue("Kept elsewhere");
  await expect(page.locator("#text")).toHaveValue("The other tab's text.");
  await other.unrouteAll({ behavior: "ignoreErrors" });
});
