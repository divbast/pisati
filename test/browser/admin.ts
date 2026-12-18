// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The steps the admin panel's specs share: a site with its owner, ada,
// signed in on the test's page, and a writer, uma, who has her blog and
// one published post, each set up from the pages as a person sets up an
// account, the owner's role given by the command line, as the operator
// gives it, before she first signs in.

import type { Locator, Page } from "@playwright/test";

import { expect, themeCookie } from "./fixtures.ts";
import { expectFocusShown } from "./focus.ts";
import { enrolled, phrase } from "./journeys.ts";
import type { Pisati } from "./pisati.ts";
import { signedInWriter } from "./blogs.ts";
import { writePost } from "./posts.ts";
import { user } from "./users.ts";
import type { BrowserContext } from "@playwright/test";

/** The owner of the site, who signs in as the panel's user. */
export const ownerName = "ada";

/** The accounts a panel test's Pisati starts with: the owner and the writer. */
export const panelUsers = [user(ownerName, phrase), user("uma", phrase)];

/** What the panel's tests know of the writer's blog. */
export interface Panel {
  /** The public ID of the writer's blog, whose name is uma. */
  readonly blog: string;
  /** The public ID of her one published post. */
  readonly post: string;
  /** The writer's app key. */
  readonly key: string;
  /** The writer's page, still signed in, in a browser of her own. */
  readonly uma: Page;
}

/** The title of the writer's post. */
export const postTitle = "Notes from the garden";

/**
 * Makes ada the site's owner, has uma set up her account in a browser
 * of her own, with her blog and one published post, and signs ada in
 * on page, who sets up her app from the enrolment page.
 */
export async function setUpPanel(
  page: Page,
  pisati: Pisati,
  open: () => Promise<BrowserContext>,
): Promise<Panel> {
  const made = await pisati.run(["user", "transfer-owner", ownerName]);
  expect(made.code, made.said).toBe(0);
  const second = await open();
  await light(second, pisati.url);
  const uma = await second.newPage();
  const { key, blog } = await signedInWriter(uma);
  const post = await writePost(
    uma,
    blog,
    { title: postTitle, text: "The beans came up early this year." },
    "publish",
  );
  await enrolled(page, ownerName);
  return { blog, post, key, uma };
}

/** The panel's pages, by the path each has, with the page's heading. */
export function panelPages(panel: Panel): readonly (readonly [string, string, string])[] {
  return [
    ["overview", "/admin", "Overview"],
    ["signups", "/admin/signups", "Sign-ups"],
    ["reports", "/admin/reports", "Reports"],
    ["accounts", "/admin/accounts", "Accounts"],
    ["account", "/admin/accounts/uma", "uma"],
    ["delete", "/admin/accounts/uma/delete", "Delete the account uma"],
    ["blogs", "/admin/blogs", "Blogs"],
    ["blog", "/admin/blogs/uma", "uma"],
    ["post", `/admin/blogs/uma/${panel.post}`, postTitle],
    ["invites", "/admin/invites", "Invites"],
    ["search", "/admin/search", "Search"],
    ["federation", "/admin/federation", "Federation"],
    ["settings", "/admin/settings", "Settings"],
    ["messages", "/admin/messages", "Messages"],
    ["history", "/admin/history", "History"],
    ["about", "/admin/pages/about", "About"],
    ["privacy", "/admin/pages/privacy", "Privacy"],
    ["ownership", "/admin/ownership", "Move the site's ownership"],
  ];
}

/** Gives context the light theme, as startLight does the test's own. */
export async function light(context: BrowserContext, url: string): Promise<void> {
  await context.addCookies([{ name: themeCookie, value: "light", url }]);
}

/**
 * Presses key until item has focus, at most limit times, and fails if
 * it never does: the way a keyboard user finds a link far down the page.
 */
export async function tabTo(page: Page, key: string, item: Locator, limit = 60): Promise<void> {
  if (limit === 0) {
    throw new Error("focus never reached the item");
  }
  await page.keyboard.press(key);
  if (await item.evaluate((element) => element === document.activeElement)) {
    await expectFocusShown(item);
    return;
  }
  await tabTo(page, key, item, limit - 1);
}

/** Runs each of items through step, one after the other, in order. */
export async function inOrder<T>(
  items: readonly T[],
  step: (item: T) => Promise<void>,
): Promise<void> {
  const [first, ...rest] = items;
  if (first === undefined) {
    return;
  }
  await step(first);
  await inOrder(rest, step);
}

/**
 * Has the admin on page give the blog uma the standing button names,
 * with reason typed first when it is not "", and waits for the line that
 * says the change was made.
 */
export async function setStanding(page: Page, button: string, reason = ""): Promise<void> {
  await page.goto("/admin/blogs/uma");
  if (reason !== "") {
    await page.getByLabel("Reason for the writer (optional)").fill(reason);
  }
  await page.getByRole("button", { name: button }).click();
  await expect(page.getByRole("status")).toHaveText("The blog's standing was changed.");
}
