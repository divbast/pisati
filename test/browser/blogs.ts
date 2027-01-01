// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The steps the blog specs share, each taken as a writer takes it, from
// the pages alone, but for what only the operator does, with the command
// line: a writer set up and signed in, with the blog its enrolment made;
// a blog's settings and custom CSS saved; another blog made; a post left
// overdue; a blog deleted, through the step-up; and a page as a reader
// who chose no theme sees it, on a light system.

import type { Page } from "@playwright/test";

import { giveCode, signIn } from "./enrolment.ts";
import {
  expect,
  expectNoAxeViolations,
  expectScreenshot,
  settle,
  themeCookie,
} from "./fixtures.ts";
import { enrolled, phrase } from "./journeys.ts";
import { phone } from "./looks.ts";
import { clickAndLoad } from "./navigation.ts";
import type { Pisati } from "./pisati.ts";
import { totpCode } from "./totp.ts";
import { user, type User } from "./users.ts";

/** The writer every blog spec signs in as, and the blog's name. */
export const writerName = "uma";

/** The writer, who signs in with phrase, as the specs' test.use names her. */
export const writer: User = user(writerName, phrase);

/** A signed-in writer: the app's key, and the public ID of her own blog. */
export interface Writer {
  readonly key: string;
  readonly blog: string;
}

/** The public ID in a blog's address, path. */
const blogPath = /^\/blogs\/([a-z2-7]+)$/u;

/**
 * Sets up the writer's app on page, from the enrolment page, which makes
 * her first blog, the one named after her, and returns the app's key and
 * that blog's public ID, read from the address of the link to its posts,
 * which it leaves page on. The link is followed by its address, not
 * clicked, so that no page starts with the pointer over it: Firefox keeps
 * a link hovered across a navigation to a page that has it in the same
 * place.
 */
export async function signedInWriter(page: Page): Promise<Writer> {
  const { key } = await enrolled(page, writerName);
  await page.goto("/blogs");
  const posts =
    (await page.getByRole("link", { name: "Posts" }).first().getAttribute("href")) ?? "";
  await page.goto(posts);
  const blog = blogPath.exec(new URL(page.url()).pathname)?.[1] ?? "";
  expect(blog, page.url()).not.toBe("");
  return { key, blog };
}

/**
 * Gives the writer role with the command line, as the operator does,
 * before she first signs in. The role owner is not given with pisati user
 * role: the site's ownership moves to her, from no one, with
 * transfer-owner.
 */
export async function giveRole(pisati: Pisati, role: "trusted" | "admin" | "owner"): Promise<void> {
  const changed = await pisati.run(
    role === "owner" ? ["user", "transfer-owner", writerName] : ["user", "role", writerName, role],
  );
  expect(changed.code, changed.said).toBe(0);
}

/** Lets each account have n blogs, with the command line. */
export async function allowBlogs(pisati: Pisati, n: number): Promise<void> {
  const set = await pisati.run(["settings", "set", "blogs-per-account", String(n)]);
  expect(set.code, set.said).toBe(0);
}

/**
 * Opens the settings of the blog id on page, has change fill its form,
 * and saves it, which answers that the settings are saved.
 */
export async function saveSettings(
  page: Page,
  id: string,
  change: (page: Page) => Promise<void>,
): Promise<void> {
  await page.goto(`/blogs/${id}/settings`);
  await change(page);
  await page.getByRole("button", { name: "Save settings" }).click();
  await expect(page.getByRole("status")).toHaveText("Saved.");
}

/** Turns the drawing of maths on for the blog id. */
export async function drawMaths(page: Page, id: string): Promise<void> {
  await saveSettings(page, id, async (form) => {
    await form.locator("#maths").check();
  });
}

/**
 * Types css into the custom CSS of the blog id, on its settings page,
 * and saves it, leaving page on the answer.
 */
export async function typeCSS(page: Page, id: string, css: string): Promise<void> {
  await page.goto(`/blogs/${id}/settings`);
  await page.locator("#css").fill(css);
  await clickAndLoad(page, page.getByRole("button", { name: "Save CSS" }));
}

/** Saves css as the custom CSS of the blog id, which answers that it is saved. */
export async function saveCSS(page: Page, id: string, css: string): Promise<void> {
  await typeCSS(page, id, css);
  await expect(page.getByRole("status")).toHaveText("Saved.");
}

/**
 * Makes the blog name from the list of blogs, which answers with its
 * settings, and returns its public ID.
 */
export async function makeBlog(page: Page, name: string): Promise<string> {
  await page.goto("/blogs");
  await page.getByLabel("Blog name").fill(name);
  await page.getByRole("button", { name: "Make the blog" }).click();
  await expect(page).toHaveURL(/\/blogs\/[a-z2-7]+\/settings$/u);
  return /\/blogs\/([a-z2-7]+)\/settings$/u.exec(page.url())?.[1] ?? "";
}

/**
 * Signs the writer in again on page, with phrase and the app's code for
 * key, as after the operator turned her account off and on.
 */
export async function signInAgain(page: Page, key: string): Promise<void> {
  await signIn(page, writerName, phrase);
  await giveCode(page, key);
  await expect(page).toHaveURL("/account");
}

/** Fails unless page's heading, its h1, reads heading. */
export async function expectHeading(page: Page, heading: string | RegExp): Promise<void> {
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(heading);
}

/** The date and time seconds from now, in UTC, as the date field takes it, with seconds. */
function secondsFromNow(seconds: number): string {
  return new Date(Date.now() + seconds * 1000).toISOString().slice(0, "2026-12-24T18:30:05".length);
}

/** What Pisati logs when a post's time comes while its writer is turned off. */
const held = "a scheduled post was held";

/**
 * Schedules a post of the blog id a few seconds ahead, writing it with
 * write, then turns the writer off, with the command line, until its
 * publish job has held it, and on again, and signs her in again with the
 * app's key: the post is then overdue.
 */
export async function overduePost(
  page: Page,
  pisati: Pisati,
  key: string,
  write: (date: string) => Promise<void>,
): Promise<void> {
  // Far enough ahead that the account is surely disabled before the post
  // is due, on a loaded machine.
  await write(secondsFromNow(30));
  const off = await pisati.run(["user", "disable", writerName]);
  expect(off.code, off.said).toBe(0);
  await expect
    .poll(pisati.logged, { timeout: 60_000, message: "the publish job never held the post" })
    .toContain(held);
  const on = await pisati.run(["user", "enable", writerName]);
  expect(on.code, on.said).toBe(0);
  await signInAgain(page, key);
}

/**
 * Sends the delete form of the blog name, page on its delete page, with
 * the name typed: the first time, as from a session not freshly
 * confirmed, it goes through the step-up, with phrase and the app's code
 * for key, which comes back to the delete page, where it is sent again.
 * It leaves page on the page that says the blog is deleted.
 */
export async function deleteBlog(page: Page, name: string, key: string): Promise<void> {
  const send = async (): Promise<void> => {
    await page.getByLabel("Type the blog's name to confirm").fill(name);
    await clickAndLoad(page, page.getByRole("button", { name: "Delete this blog" }));
  };
  await send();
  if (new URL(page.url()).pathname === "/account/confirm") {
    await page.locator("#confirm-password").fill(phrase);
    await page.locator("#confirm-code").fill(totpCode(key, Date.now()));
    await page.getByRole("button", { name: "Confirm" }).click();
    await expect(page).toHaveURL(/\/blogs\/[a-z2-7]+\/delete$/u);
    await send();
  }
  await expectHeading(page, `The blog ${name} is deleted`);
}

/**
 * Fails unless page, at size, with the pointer in its corner, as looks.ts
 * puts it, has no axe-core violation and looks as image shows it.
 */
async function autoLook(
  page: Page,
  image: string,
  size: Readonly<{ width: number; height: number }>,
): Promise<void> {
  await page.setViewportSize(size);
  await page.mouse.move(0, 0);
  await settle(page);
  await expectNoAxeViolations(page);
  await expectScreenshot(page, image, { fullPage: true });
}

/**
 * Fails unless page, reached by its address, has no axe-core violation
 * and looks as name's baselines show it, at a desktop's width and a
 * phone's, for a reader who has never chosen a theme, with no theme
 * cookie, on a system that is light: name-auto.png and
 * name-auto-phone.png. Only such a reader is shown a blog's own scheme. It leaves
 * page in the light theme, at a desktop's width.
 */
export async function expectAutoLook(page: Page, name: string): Promise<void> {
  const desktop = page.viewportSize();
  if (desktop === null) {
    throw new Error("the page has no viewport");
  }
  await page.context().clearCookies({ name: themeCookie });
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "auto");
  await autoLook(page, `${name}-auto.png`, desktop);
  await autoLook(page, `${name}-auto-phone.png`, phone);
  await page.setViewportSize(desktop);
  await page
    .context()
    .addCookies([{ name: themeCookie, value: "light", url: new URL("/", page.url()).href }]);
  await page.reload();
}
