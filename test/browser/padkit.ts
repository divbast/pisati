// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The steps and readings the pad's specs share.

import type { BrowserContext, Locator, Page } from "@playwright/test";

import { signedInWriter } from "./blogs.ts";
import { expect } from "./fixtures.ts";
import { loaded, writePost } from "./posts.ts";

/** The pad's line that says what it did last. */
export function status(page: Page): Locator {
  return page.locator("[data-pad-status]");
}

export const savedLine = /^Saved /u;
export const keptOffline =
  "You're offline. Your text is kept in this browser until you sign out, and is sent when you're back online.";

/** The copy the pad keeps in page's browser for the post id, or null for none. */
export function copyOf(page: Page, id: string): Promise<string | null> {
  return page.evaluate((key) => localStorage.getItem(key), `pisati-pad:${id}`);
}

/**
 * Types text into the pad page shows, and waits until its script has
 * saved it on its own: the answer to the autosave, 200. The status line
 * alone can't say so, as a post's pad already says when it was saved.
 */
export async function typeAndAutosave(page: Page, text: string): Promise<void> {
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

/**
 * Waits for the answer, 200, to a form sent to a path ending in path,
 * /autosave unless given, whose text holds part. Start it before the
 * change and await it after: the status line still says "Saved" from an
 * earlier autosave, so it can't say this one is stored.
 */
export async function autosaved(page: Page, part: string, path = "/autosave"): Promise<void> {
  await page.waitForResponse((response) => {
    const request = response.request();
    const text = new URLSearchParams(request.postData() ?? "").get("text") ?? "";
    return (
      request.method() === "POST" &&
      new URL(response.url()).pathname.endsWith(path) &&
      response.status() === 200 &&
      text.includes(part)
    );
  });
}

/** Writes a post of the writer's blog, and leaves page on its pad, loaded. */
export async function padOfNewPost(page: Page): Promise<string> {
  const { blog } = await signedInWriter(page);
  const id = await writePost(page, blog, { title: "A walk", text: "We walked." });
  await loaded(page);
  return id;
}

/** A second device, signed in as page's: a context holding the same cookies. */
export async function sameWriterElsewhere(
  context: BrowserContext,
  open: () => Promise<BrowserContext>,
): Promise<Page> {
  const other = await open();
  await other.addCookies(await context.cookies());
  return other.newPage();
}
