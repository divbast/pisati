// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A blog's search, in every browser: a word, a phrase, a character of
// Japanese and a part of a word each find their post; the words that
// matched are mark elements; and a script typed in is shown as text.

import type { Page } from "@playwright/test";

import { writer } from "./blogs.ts";
import { expect, test } from "./fixtures.ts";
import { asReader } from "./reading.ts";
import { smallBlog } from "./readingblogs.ts";

test.use({ users: [writer] });

/**
 * Searches the blog for query as a reader does, from the search form
 * on its home, and fails unless the one result is the post at address,
 * with at least one word marked.
 */
async function expectFinds(page: Page, query: string, address: string): Promise<void> {
  await page.goto("/uma/");
  await page.getByRole("searchbox", { name: "Search" }).fill(query);
  await page.getByRole("button", { name: "Search" }).click();
  await expect(page).toHaveURL(/\/uma\/search\?q=/u);
  const results = page.locator("ol.search-results > li.search-result");
  await expect(results, `results for ${query}`).toHaveCount(1);
  await expect(results.locator("a").first()).toHaveAttribute("href", address);
  const marked = results.locator("p.search-snippet mark");
  expect(await marked.count(), `marked words for ${query}`).toBeGreaterThan(0);
}

test("a word, a phrase, a character of Japanese and part of a word each find their post", async ({
  page,
  newContext,
  baseURL,
}) => {
  await smallBlog(page);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await expectFinds(reader, "quiet", "/uma/river");
    await expect(reader.locator("p.search-snippet mark")).toHaveText(["quiet"]);
    await expectFinds(reader, '"old stone bridge"', "/uma/bridge");
    await expect(reader.locator("p.search-snippet mark")).toHaveText(["old stone bridge"]);
    await expectFinds(reader, "本", "/uma/book");
    await expect(reader.locator("p.search-snippet mark").first()).toHaveText("本");
    await expectFinds(reader, "troll", "/uma/evening");
    await expect(reader.locator("p.search-snippet mark").first()).toHaveText(/troll/iu);
  });
});

test("a script typed into the search is shown as text, and runs nowhere", async ({
  page,
  newContext,
  baseURL,
}) => {
  await smallBlog(page);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    const typed = "<script>alert(1)</script>";
    await reader.goto(`/uma/search?q=${encodeURIComponent(typed)}`);
    await expect(reader.locator("bdi").first()).toHaveText(typed);
    await expect(reader.getByText(`Nothing matches “${typed}”.`)).toBeVisible();
    await expect(reader.getByRole("searchbox", { name: "Search" })).toHaveValue(typed);
    expect(await reader.locator("script").count()).toBe(0);
    expect(await reader.locator("ol.search-results > li").count()).toBe(0);
  });
});
