// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// What the fediverse specs share. A federating site is at an https name
// (front.ts), with a blog on it, as a writer makes one, with its posts
// (fedseed.ts writes what other servers add to them).

import type { Page, Request } from "@playwright/test";

import type { Counts } from "./fedseed.ts";
import { expect } from "./fixtures.ts";
import { loaded } from "./posts.ts";

/** The https address every federating test's site is at. */
export const origin = "https://pisati.test";

/** The posts of the fediverse specs' blog, and the counts each is given. */
export const counted = {
  many: { title: "Many reactions", slug: "many", text: "A post that many liked and boosted." },
  one: { title: "One of each", slug: "one", text: "A post with one like and one boost." },
  none: { title: "No reactions", slug: "none", text: "A post that no one reacted to." },
} as const;

/** The counts each of counted's posts is given. */
export const reactions: Readonly<Record<string, Counts>> = {
  [counted.many.title]: { likes: 12, boosts: 3 },
  [counted.one.title]: { likes: 1, boosts: 1 },
};

/**
 * Fails unless the page at address, which page loads, holds no script: its
 * policy's script-src is 'none', its document has no script element, and
 * none of its requests was for a script. The page is the answer to a GET.
 */
export async function expectNoScript(page: Page, address: string): Promise<void> {
  const requested: string[] = [];
  const watch = (request: Readonly<Request>): void => {
    if (request.resourceType() === "script") {
      requested.push(request.url());
    }
  };
  page.on("request", watch);
  const answer = await page.goto(address);
  await loaded(page);
  page.off("request", watch);
  expect(answer?.status(), `the status of ${address}`).toBe(200);
  expect(answer?.headers()["content-security-policy"], `the policy of ${address}`).toContain(
    "script-src 'none'",
  );
  expect(await page.locator("script").count(), `script elements of ${address}`).toBe(0);
  expect(requested, `scripts ${address} asked for`).toEqual([]);
}
