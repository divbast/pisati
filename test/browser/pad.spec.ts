// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad as a writer types, in every browser: it saves on its own
// within 3 s; offline, it keeps the text in the browser and sends it once
// back online; a second tab of a post is warned, and told when the first
// saves; an offline copy sent after another device saved shows both texts,
// and keeps the writer's on Keep mine; the words are counted; a sign-out
// leaves no copy behind. Without JavaScript, Save, Publish and the page of
// two versions work as plain forms.

import type { BrowserContext, Locator, Page, Route } from "@playwright/test";

import { signedInWriter, writer } from "./blogs.ts";
import { expect, test } from "./fixtures.ts";
import { signOut } from "./journeys.ts";
import { loaded, padButton, send, writePost } from "./posts.ts";

test.use({ users: [writer] });

/** The pad's line that says what it did last. */
function status(page: Page): Locator {
  return page.locator("[data-pad-status]");
}

const savedLine = /^Saved /u;
const keptOffline =
  "You're offline. Your text is kept in this browser, and is sent when you're back online.";

/** The copy the pad keeps in page's browser for the post id, or null for none. */
function copyOf(page: Page, id: string): Promise<string | null> {
  return page.evaluate((key) => localStorage.getItem(key), `pisati-pad:${id}`);
}

/**
 * Types text into the pad page shows, and waits until its script has
 * saved it on its own: the answer to the autosave, 200. The status line
 * alone can't say so, as a post's pad already says when it was saved.
 */
async function typeAndAutosave(page: Page, text: string): Promise<void> {
  const answered = page.waitForResponse(
    (response) =>
      response.request().method() === "POST" &&
      new URL(response.url()).pathname.endsWith("/autosave") &&
      response.status() === 200,
  );
  await page.locator("#text").fill(text);
  await answered;
  await expect(status(page)).toHaveText(savedLine);
}

/** Writes a post of the writer's blog, and leaves page on its pad, loaded. */
async function padOfNewPost(page: Page): Promise<string> {
  const { blog } = await signedInWriter(page);
  const id = await writePost(page, blog, { title: "A walk", text: "We walked." });
  await loaded(page);
  return id;
}

test("typing saves on its own within 3 s", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  await page.goto(`/blogs/${blog}/write`);
  await loaded(page);
  await expect(status(page)).toHaveText("");
  await page.locator("#text").fill("We walked along the river.");
  await expect(status(page)).toHaveText(savedLine, { timeout: 3000 });
  await expect(page).toHaveURL(/\/posts\/[a-z2-7]+\/edit$/u);
});

test("offline, the text is kept, and sent once back online", async ({ page, context }) => {
  const id = await padOfNewPost(page);
  await context.setOffline(true);
  await page.locator("#text").fill("Written offline.");
  await expect(status(page)).toHaveText(keptOffline);
  expect(await copyOf(page, id)).toContain("Written offline.");
  await context.setOffline(false);
  await expect(status(page)).toHaveText(savedLine);
  await expect.poll(() => copyOf(page, id)).toBeNull();
  await page.reload();
  await expect(page.locator("#text")).toHaveValue("Written offline.");
});

test("a second tab is warned, and told when the first saves", async ({ page, context }) => {
  const id = await padOfNewPost(page);
  const second = await context.newPage();
  await second.goto(`/posts/${id}/edit`);
  await loaded(second);
  const note = second.locator("[data-pad-note]");
  await expect(note).toHaveText(
    "This post is open in another tab too. Saving in both can lead to two versions.",
  );
  await typeAndAutosave(page, "Saved in the first tab.");
  await expect(note).toContainText(
    "A newer version was saved in another tab or on another device.",
  );
});

/** A second device, signed in as page's: a context holding the same cookies. */
async function sameWriterElsewhere(
  context: BrowserContext,
  open: () => Promise<BrowserContext>,
): Promise<Page> {
  const other = await open();
  await other.addCookies(await context.cookies());
  return other.newPage();
}

test("an offline copy sent after another tab saved asks which to keep", async ({
  page,
  context,
  newContext,
}) => {
  const id = await padOfNewPost(page);
  const device = await sameWriterElsewhere(context, newContext);
  await device.goto(`/posts/${id}/edit`);
  await loaded(device);
  await context.setOffline(true);
  await page.locator("#text").fill("Mine, written offline.");
  await expect(status(page)).toHaveText(keptOffline);
  await typeAndAutosave(device, "Theirs, saved online.");
  await context.setOffline(false);
  const panel = page.locator("[data-pad-conflict]");
  await expect(panel.getByRole("heading", { level: 2 })).toHaveText("Two versions of this post");
  await expect(page.locator("#pad-theirs")).toHaveValue("Theirs, saved online.");
  await expect(page.locator("#pad-mine")).toHaveValue("Mine, written offline.");
  expect(await copyOf(page, id), "the copy kept while the writer chooses").toContain("Mine");
  await panel.getByRole("button", { name: "Keep mine" }).click();
  await expect(status(page)).toHaveText(savedLine);
  await expect(panel).toBeHidden();
  await expect.poll(() => copyOf(page, id)).toBeNull();
  await device.reload();
  await expect(device.locator("#text")).toHaveValue("Mine, written offline.");
});

test("the word count follows the text", async ({ page }) => {
  await padOfNewPost(page);
  const count = page.locator("[data-word-count]");
  await expect(count).toHaveText("2 words");
  await page.locator("#text").fill("one two three");
  await expect(count).toHaveText("3 words");
  await page.locator("#text").fill("one");
  await expect(count).toHaveText("1 word");
});

test("a sign-out leaves no copy of a post in the browser", async ({ page, browserName }) => {
  test.skip(
    browserName === "webkit",
    "Playwright's WebKit does not apply Clear-Site-Data, as flows.spec.ts says",
  );
  const id = await padOfNewPost(page);
  // The pad's saves fail, so it keeps the text in the browser.
  await page.route("**/autosave", async (route: Readonly<Route>) => {
    await route.abort();
  });
  await page.locator("#text").fill("Not saved yet.");
  await expect(status(page)).toHaveText(keptOffline);
  expect(await copyOf(page, id)).toContain("Not saved yet.");
  await signOut(page);
  await expect(page).toHaveURL("/");
  const kept = await page.evaluate(() =>
    Object.keys(localStorage).filter((key) => key.startsWith("pisati-pad:")),
  );
  expect(kept).toEqual([]);
});

test.describe("without JavaScript", () => {
  test.use({ javaScriptEnabled: false });

  test("Save, Publish and the page of two versions work", async ({ page, context }) => {
    const { blog } = await signedInWriter(page);
    const id = await writePost(page, blog, { title: "A walk", text: "We walked." });
    await expect(status(page)).toHaveText(savedLine);
    await send(page, "publish");
    await expect(padButton(page, "unpublish")).toHaveText("Unpublish");
    const other = await context.newPage();
    await other.goto(`/posts/${id}/edit`);
    await page.locator("#text").fill("Saved here first.");
    await send(page, "save");
    await other.locator("#text").fill("Then saved here.");
    await padButton(other, "save").click();
    await expect(other.getByRole("heading", { level: 1 })).toHaveText("Two versions of this post");
    await expect(other.locator("#theirs")).toHaveValue("Saved here first.");
    await other.getByRole("button", { name: "Keep mine" }).click();
    await expect(other).toHaveURL(`/posts/${id}/edit`);
    await expect(other.locator("#text")).toHaveValue("Then saved here.");
  });
});
