// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The steps the pad, preview and blog specs share, each taken as a
// writer takes it, on the pad: a post written and saved, published or
// scheduled; a post's pad opened and changed; the texts the previews
// show; and the embed host's page, which the suite serves itself.

import type { BrowserContext, Locator, Page, Route } from "@playwright/test";

import { expect } from "./fixtures.ts";
import { clickAndLoad } from "./navigation.ts";

/** The pad's buttons, by the action each sends. */
export type Act = "save" | "preview" | "publish" | "unpublish";

/** What the writer puts in the pad: the title, the text, and the rest when given. */
export interface Draft {
  readonly title: string;
  readonly text: string;
  /** The date, as the date field takes it, with seconds or without. */
  readonly date?: string;
  readonly kind?: "post" | "page";
  /** A page's place in the menu. */
  readonly menu?: string;
  /** The post's language, as a tag. */
  readonly lang?: string;
  /** The post's direction. */
  readonly dir?: "ltr" | "rtl";
  /** The post's address, which its title gives when not given. */
  readonly slug?: string;
}

/** The pad's button that sends act. */
export function padButton(page: Page, act: Act): Locator {
  return page.locator(`form[data-pad] button[name="do"][value="${act}"]`);
}

/** The post's public ID in a pad's or preview's address. */
const postAddress = /\/posts\/([a-z2-7]+)\/(?:edit|preview)$/u;

/** The public ID of the post whose pad or preview page shows. */
export function postOf(page: Page): string {
  const id = postAddress.exec(new URL(page.url()).pathname)?.[1] ?? "";
  expect(id, page.url()).not.toBe("");
  return id;
}

/**
 * Puts draft in the pad page shows. A date with seconds is one the
 * date field's own step refuses, so the form is then sent unchecked by
 * the browser: the server reads such a date, as it reads one without.
 */
export async function fillPad(page: Page, draft: Draft): Promise<void> {
  await page.locator("#post-title").fill(draft.title);
  await page.locator("#text").fill(draft.text);
  if (draft.kind !== undefined) {
    await page.locator(`#kind-${draft.kind}`).check();
  }
  if (draft.menu !== undefined) {
    await page.locator("#menu").fill(draft.menu);
  }
  if (draft.lang !== undefined) {
    await page.locator("#lang").fill(draft.lang);
  }
  if (draft.dir !== undefined) {
    await page.locator(`#dir-${draft.dir}`).check();
  }
  if (draft.slug !== undefined) {
    await page.locator("#slug").fill(draft.slug);
  }
  if (draft.date === "") {
    // WebKit holds a date and time field filled with nothing as not valid,
    // with no message, though it sends it as empty: its form is sent
    // unchecked, as for a date with seconds.
    await page.locator("form[data-pad]").evaluate((form: HTMLFormElement) => {
      form.noValidate = true;
    });
    await page.locator("#date").fill("");
  } else if (draft.date !== undefined) {
    if (draft.date.length > "2026-12-24T18:30".length) {
      await page.locator("form[data-pad]").evaluate((form: HTMLFormElement) => {
        form.noValidate = true;
      });
    }
    await page.locator("#date").fill(draft.date);
  }
}

/**
 * Sends the pad page shows with act's button, and waits for the page it
 * answers with to load: the pad, for every act but preview, or the
 * preview. The pad's script may have moved a new post's address to its
 * pad already, so it is the new page's load that is waited for, not its
 * address, and that wait starts before the click (clickAndLoad).
 */
export async function send(page: Page, act: Act): Promise<void> {
  const target = act === "preview" ? "preview" : "edit";
  const answered = page.waitForResponse(
    (response) =>
      response.request().resourceType() === "document" &&
      response.request().method() === "GET" &&
      new URL(response.url()).pathname.endsWith(`/${target}`),
    { timeout: 15_000 },
  );
  await Promise.all([answered, clickAndLoad(page, padButton(page, act))]);
}

/**
 * Writes draft in a new post of the blog id, sends it with act, and
 * returns the post's public ID.
 */
export async function writePost(
  page: Page,
  blog: string,
  draft: Draft,
  act: Act = "save",
): Promise<string> {
  await page.goto(`/blogs/${blog}/write`);
  await fillPad(page, draft);
  await send(page, act);
  return postOf(page);
}

/** Opens the pad of the post id, puts draft in it and sends it with act. */
export async function editPost(page: Page, id: string, draft: Draft, act: Act): Promise<void> {
  await page.goto(`/posts/${id}/edit`);
  await fillPad(page, draft);
  await send(page, act);
}

/**
 * Waits until the page has loaded and its network has been idle, so that
 * no load the page started is cancelled by what comes next: Firefox
 * reports a script load a navigation cancels as one its integrity
 * refused.
 */
export async function loaded(page: Page): Promise<void> {
  await page.waitForLoadState("load");
  await page.waitForLoadState("networkidle");
}

/** The texts the previews show, by what each shows. */
export const previewTexts = {
  plain: "We walked along the river.\n\nThe water was high, and the path was wet.",
  maths: "The area of a circle is $\\pi r^2$, and\n\n$$\\int_0^1 x^2\\,dx = \\frac{1}{3}$$",
  code: '```go\nfunc main() {\n\tfmt.Println("hello")\n}\n```',
  rich: '<p style="text-align: center; font-variant: small-caps">A line set in the middle.</p>',
  embed:
    'A video:\n\n<iframe src="https://www.youtube-nocookie.com/embed/walk" title="A walk by the river" width="320" height="180"></iframe>',
} as const;

/** The embed host every preview's frame comes from, which the suite answers for. */
const embedHost = "https://www.youtube-nocookie.com/";

/**
 * Runs use while context answers every request to the embed host with a
 * page of the suite's own, so that a preview's frame shows the same on
 * every run and no test reaches the network. Playwright turns the HTTP
 * cache off while it routes requests, so every asset a page links is then
 * asked for again, and a test that went on routing could reach Pisati's
 * page limit: the route lasts only as long as use.
 */
export async function withFakeEmbeds(
  context: BrowserContext,
  use: () => Promise<void>,
): Promise<void> {
  const pattern = `${embedHost}**`;
  await context.route(pattern, async (route: Readonly<Route>) => {
    await route.fulfill({
      status: 200,
      contentType: "text/html; charset=utf-8",
      body: '<!doctype html><html lang="en"><head><title>A walk by the river</title></head><body><p>A video plays here.</p></body></html>',
    });
  });
  try {
    await use();
  } finally {
    await context.unroute(pattern);
  }
}
