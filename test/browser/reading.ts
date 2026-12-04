// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The steps the reading specs share, each taken as a writer takes it, from
// the pages alone, but for what only the operator does, with the command
// line: a blog's settings changed; posts written, many at once for the
// pages that page; a reader who has signed in nowhere, in a browser of
// their own; and what every reading page holds, which is no script.

import { randomBytes } from "node:crypto";

import type { BrowserContext, Locator, Page } from "@playwright/test";

import { saveSettings } from "./blogs.ts";
import { expect, themeCookie } from "./fixtures.ts";
import { elsewhere } from "./journeys.ts";
import type { Pisati } from "./pisati.ts";
import { clickAndLoad } from "./navigation.ts";
import { loaded, type Draft } from "./posts.ts";

/** What a blog's settings let a reader do. */
export type Visibility = "public" | "unlisted" | "private" | "password";

/** How a blog's posts are laid out. */
export type Format = "blog" | "novel" | "notebook";

/** What a post is set on, the date and zone being the blog's. */
export interface Dated extends Draft {
  readonly date: string;
}

/** The fixed date of the n-th of the posts the specs write, a day apart from March 1, 2026. */
export function dateOf(n: number): string {
  const day = new Date(Date.UTC(2026, 2, 1 + n, 9, 0));
  return day.toISOString().slice(0, "2026-03-01T09:00".length);
}

/** Sets the blog id's visibility, with a password when it is "password". */
export async function setVisibility(
  page: Page,
  id: string,
  visibility: Visibility,
  password = "",
): Promise<void> {
  await saveSettings(page, id, async (form) => {
    await form.locator(`#visibility-${visibility}`).check();
    if (visibility === "password") {
      await form.locator("#blog-password").fill(password);
    }
  });
}

/** Sets the blog id's format. */
export async function setFormat(page: Page, id: string, format: Format): Promise<void> {
  await saveSettings(page, id, async (form) => {
    await form.locator(`#format-${format}`).check();
  });
}

/** One post as the pad's form sends it, with the draft key that makes it once. */
interface Sent {
  readonly draft: string;
  readonly kind: string;
  readonly title: string;
  readonly text: string;
  readonly date: string;
  readonly menu: string;
  readonly lang: string;
  readonly dir: string;
  readonly slug: string;
}

/** Each of drafts as the pad's form sends it, with a draft key of its own. */
function sentOf(drafts: readonly Dated[]): Sent[] {
  return drafts.map((draft) => ({
    draft: randomBytes(16).toString("hex"),
    title: draft.title,
    text: draft.text,
    date: draft.date,
    kind: draft.kind ?? "post",
    menu: draft.menu ?? "",
    lang: draft.lang ?? "en",
    dir: draft.dir ?? "auto",
    slug: draft.slug ?? "",
  }));
}

/** Resolves once delay milliseconds have passed. */
async function sleep(delay: number): Promise<void> {
  await new Promise((resolve) => {
    setTimeout(resolve, delay);
  });
}

/**
 * Posts fields to the pad's form at to, from page, and returns the
 * answer's status, and the seconds it asks to wait, if it asks.
 */
function postOnce(
  page: Page,
  to: string,
  fields: Readonly<Record<string, string>>,
): Promise<Readonly<{ status: number; retry: number }>> {
  return page.evaluate(
    async (given: Readonly<{ to: string; fields: Readonly<Record<string, string>> }>) => {
      const response = await fetch(given.to, {
        method: "POST",
        redirect: "manual",
        body: new URLSearchParams(given.fields),
      });
      return { status: response.status, retry: Number(response.headers.get("Retry-After") ?? "1") };
    },
    { to, fields: { ...fields } },
  );
}

/**
 * Posts fields as postOnce does, 150 ms after the last post: the site's
 * limit on pages is 10 a second after a burst of 40, so that pace leaves
 * the burst whole for the pages that follow, and a refusal is waited out
 * for as long as it asks.
 */
async function postWaiting(
  page: Page,
  to: string,
  fields: Readonly<Record<string, string>>,
): Promise<number> {
  await sleep(150);
  const answer = await postOnce(page, to, fields);
  if (answer.status !== 429) {
    return answer.status;
  }
  await sleep(Math.max(1, answer.retry) * 1000);
  return postWaiting(page, to, fields);
}

/** Posts each of posts to the pad's form at to, for the blog id, in turn, and returns each status. */
async function postEach(
  page: Page,
  to: string,
  id: string,
  posts: readonly Sent[],
): Promise<readonly number[]> {
  const [one, ...later] = posts;
  if (one === undefined) {
    return [];
  }
  const status = await postWaiting(page, to, {
    blog: id,
    font: "serif",
    "post-title": one.title,
    do: "publish",
    kind: one.kind,
    text: one.text,
    date: one.date,
    menu: one.menu,
    lang: one.lang,
    dir: one.dir,
    slug: one.slug,
    draft: one.draft,
  });
  return [status, ...(await postEach(page, to, id, later))];
}

/**
 * Publishes each of drafts as a post of the blog id, as the pad's form
 * sends it, from the page itself, with a draft key of its own for each:
 * as many as a page of the posts list takes are written in a moment.
 * Each draft's date is the day its post carries.
 */
export async function publishMany(
  page: Page,
  blog: string,
  drafts: readonly Dated[],
): Promise<void> {
  await page.goto(`/blogs/${blog}/write`);
  await loaded(page);
  const action = (await page.locator("form[data-pad]").getAttribute("action")) ?? "";
  expect(action).not.toBe("");
  const statuses = await postEach(page, action, blog, sentOf(drafts));
  // A redirect, as the pad's form is answered, which fetch shows as status 0.
  expect(statuses.filter((status) => status !== 0)).toEqual([]);
}

/**
 * Runs use with a page of a reader who has signed in nowhere, in a
 * browser of its own, on the light theme.
 */
export async function asReader(
  open: () => Promise<BrowserContext>,
  baseURL: string,
  use: (page: Page, context: BrowserContext) => Promise<void>,
): Promise<void> {
  await elsewhere(open, async (page, context) => {
    await context.addCookies([{ name: themeCookie, value: "light", url: baseURL }]);
    await use(page, context);
  });
}

/** The password of a blog the specs lock: longer than the fifteen characters a password has. */
export const blogPhrase = "a password for the blog";

/** The proxy in front of a Pisati whose forwarded addresses are believed: the browser's own. */
export const proxied = { PISATI_SERVER_TRUSTED_PROXIES: "127.0.0.1" } as const;

/**
 * What a page that answers a form says again after its reload, which
 * sends the form again: it fails unless shown is still on the page.
 */
export function answeredAgain(shown: Locator): (page: Page) => Promise<void> {
  return async () => {
    await expect(shown).toBeVisible();
  };
}

/** The wait at which tooManyTries stops: so long that the looks taken in it end before it. */
const longWait = 50;

/**
 * Sends the unlock form page shows a wrong password, again and again,
 * each time as from another address (the proxy in front is believed,
 * proxied), so that only the blog's own count of failures holds the tries
 * back, until the form answers that the reader must wait a long time:
 * the twenty failures that are free, then waits that double, each waited
 * out before the next try. The page is left on that answer, from the
 * last address.
 */
export async function tooManyTries(page: Page): Promise<void> {
  await tryFrom(page, 1);
}

/** Sends the n-th wrong password, from the n-th address, and goes on until the wait is long. */
async function tryFrom(page: Page, n: number): Promise<void> {
  if (n > 60) {
    throw new Error("the blog never asked for a long wait");
  }
  await page.setExtraHTTPHeaders({ "X-Forwarded-For": `198.51.100.${n}` });
  await page.getByLabel("Password").fill(`${blogPhrase}!`);
  await clickAndLoad(page, page.getByRole("button", { name: "Open the blog" }));
  const said = /Too many tries\. Try again in (\d+) seconds?\./u.exec(
    await page.locator("main").innerText(),
  );
  const seconds = Number(said?.[1] ?? "0");
  if (seconds >= longWait) {
    return;
  }
  await sleep(seconds * 1000 + 200);
  await tryFrom(page, n + 1);
}

/** Sets the site's setting name to value, with the command line, as the operator does. */
export async function setSite(pisati: Pisati, name: string, value: string): Promise<void> {
  const done = await pisati.run(["settings", "set", name, value]);
  expect(done.code, done.said).toBe(0);
}

/**
 * Runs run for each of items, one after another, as awaiting in a loop
 * would, and fails with the first that fails.
 */
export async function eachOf<T>(
  items: readonly T[],
  run: (item: T) => Promise<void>,
): Promise<void> {
  const [first, ...rest] = items;
  if (first === undefined) {
    return;
  }
  await run(first);
  await eachOf(rest, run);
}
