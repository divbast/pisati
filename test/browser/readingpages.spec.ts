// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The reading pages, each in both themes, at a desktop's width and a
// phone's, with axe-core and the platform's baselines (looks.ts), seen as
// a reader who has signed in nowhere sees them: a blog's home in each
// format, a post of each kind, a page, a tag, the archive and page 2, a
// novel's post with its neighbours, the blog's search, the unlock form
// plain, with a wrong password and with too many tries, the landing page,
// the reader with entries, with none, with a tag and in Chorus, its
// search, the 404 page, and single mode's home and post; and, as the
// writer sees them, the writer's search, the posts list with pages and a
// blog's settings with the feed choice. The pages are script-free, so
// each is given its theme by its theme cookie and a reload, as the
// reader's next visit gets it. The busy page, which a render that takes
// over five seconds draws, cannot be reached from the pages, and is
// checked in Go.

import type { Page } from "@playwright/test";

import { giveRole, saveSettings, signedInWriter, writer } from "./blogs.ts";
import { expect, test } from "./fixtures.ts";
import { expectEveryLook, startLight, type Retheme } from "./looks.ts";
import { loaded, withFakeEmbeds } from "./posts.ts";
import {
  asReader,
  dateOf,
  proxied,
  publishMany,
  setFormat,
  setSite,
  setVisibility,
  tooManyTries,
  blogPhrase,
} from "./reading.ts";
import { filler, fullBlog, posts, small, smallBlog } from "./readingblogs.ts";

startLight();
test.describe.configure({ timeout: 300_000 });

test.use({ users: [writer] });

/** A reading page, reloaded for each theme, then loaded and idle again. */
const again: Retheme = { again: loaded };

/** Opens address on page, waits until it is loaded and idle, and checks its heading. */
async function open(page: Page, address: string, heading: string | RegExp): Promise<void> {
  await page.goto(address);
  await loaded(page);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(heading);
}

test("a blog's home, each kind of post, a page, a tag, the archive and page 2", async ({
  page,
  pisati,
  newContext,
  baseURL,
}) => {
  await fullBlog(page, pisati);
  await asReader(newContext, baseURL ?? "", async (reader, context) => {
    await withFakeEmbeds(context, async () => {
      await open(reader, "/uma/", "uma");
      await expect(reader.locator(".post-list > li")).toHaveCount(10);
      await expect(reader.frameLocator("iframe").getByText("A video plays here.")).toBeVisible();
      await expectEveryLook(reader, "reading-home", { retheme: again });
      await open(reader, "/uma/page/2", "uma");
      await expect(reader.locator(".post-list > li")).toHaveCount(2);
      await expectEveryLook(reader, "reading-page-2", { retheme: again });
      await open(reader, `/uma/${posts.embed.slug}`, posts.embed.title);
      await expect(reader.frameLocator("iframe").getByText("A video plays here.")).toBeVisible();
      await expectEveryLook(reader, "reading-post-embed", { retheme: again });
    });
    await open(reader, `/uma/${posts.walk.slug}`, posts.walk.title);
    await expectEveryLook(reader, "reading-post-plain", { retheme: again });
    await open(reader, `/uma/${posts.maths.slug}`, posts.maths.title);
    await expect(reader.locator("math").first()).toBeVisible();
    await expectEveryLook(reader, "reading-post-maths", { retheme: again });
    await open(reader, `/uma/${posts.code.slug}`, posts.code.title);
    await expect(reader.locator("pre.chroma")).toBeVisible();
    await expectEveryLook(reader, "reading-post-code", { retheme: again });
    await open(reader, `/uma/${posts.rich.slug}`, posts.rich.title);
    await expect(reader.locator(".post-body p")).toHaveCSS("text-align", "center");
    await expectEveryLook(reader, "reading-post-rich", { retheme: again });
    await open(reader, `/uma/${posts.rtl.slug}`, posts.rtl.title);
    await expect(reader.locator("article.post")).toHaveAttribute("dir", "rtl");
    await expectEveryLook(reader, "reading-post-rtl", { retheme: again });
    await open(reader, `/uma/${posts.about.slug}`, posts.about.title);
    await expectEveryLook(reader, "reading-page", { retheme: again });
    await open(reader, "/uma/tag/walking", "Posts tagged #walking");
    await expect(reader.locator(".post-list > li")).toHaveCount(1);
    await expectEveryLook(reader, "reading-tag", { retheme: again });
    await open(reader, "/uma/archive", "Archive");
    await expect(reader.locator(".archive-list > li")).toHaveCount(filler.length + 6);
    await expectEveryLook(reader, "reading-archive", { retheme: again });
    await open(reader, "/uma/nothing-here", "Page not found");
    await expectEveryLook(reader, "reading-404", { retheme: again });
  });
});

test("a blog's search, with results, with none, and the prompt", async ({
  page,
  newContext,
  baseURL,
}) => {
  await smallBlog(page);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await open(reader, "/uma/search", "Search uma");
    await expect(
      reader.getByText('Type one or more words. Put a phrase in "double quotes".'),
    ).toBeVisible();
    await expectEveryLook(reader, "reading-search-prompt", { retheme: again });
    await open(reader, "/uma/search?q=river", "Search uma");
    await expect(reader.locator("ol.search-results > li.search-result")).toHaveCount(1);
    await expect(reader.locator("p.search-snippet mark").first()).toHaveText(/^river$/iu);
    await expectEveryLook(reader, "reading-search-results", { retheme: again });
    await open(reader, "/uma/search?q=zebra", "Search uma");
    await expect(reader.getByText("Nothing matches “zebra”.")).toBeVisible();
    await expectEveryLook(reader, "reading-search-none", { retheme: again });
  });
});

test("a novel's home and post with neighbours, and a notebook's home", async ({
  page,
  newContext,
  baseURL,
}) => {
  const { blog } = await smallBlog(page);
  await setFormat(page, blog, "novel");
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await open(reader, "/uma/", "uma");
    await expectEveryLook(reader, "reading-novel-home", { retheme: again });
    await open(reader, "/uma/bridge", "The old bridge");
    await expect(reader.getByRole("navigation", { name: "Previous and next" })).toBeVisible();
    await expectEveryLook(reader, "reading-novel-post", { retheme: again });
  });
  await setFormat(page, blog, "notebook");
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await open(reader, "/uma/", "uma");
    await expectEveryLook(reader, "reading-notebook-home", { retheme: again });
  });
});

test.describe("behind a proxy that forwards each address", () => {
  test.use({ environment: proxied });

  test("the unlock form: plain, with a wrong password, and with too many tries", async ({
    page,
    newContext,
    baseURL,
  }) => {
    const { blog } = await smallBlog(page);
    await setVisibility(page, blog, "password", blogPhrase);
    await asReader(newContext, baseURL ?? "", async (reader) => {
      await reader.goto("/uma/");
      await expect(reader).toHaveURL(/\/uma\/unlock\?next=%2Fuma%2F$/u);
      await expect(reader.getByRole("heading", { level: 1 })).toHaveText("uma is protected");
      await expectEveryLook(reader, "reading-unlock", { retheme: again });
      await reader.getByLabel("Password").fill(`${blogPhrase}!`);
      await reader.getByRole("button", { name: "Open the blog" }).click();
      const wrong = reader.getByText("That password is not right.");
      await expect(wrong).toBeVisible();
      // These answers depend on the form's own tries and on the clock, so no look sends the form again.
      await expectEveryLook(reader, "reading-unlock-wrong", { retheme: "attributes" });
      await tooManyTries(reader);
      const wait = reader.getByText(/^Too many tries\. Try again in \d+ seconds?\.$/u);
      await expect(wait).toBeVisible();
      await expectEveryLook(reader, "reading-unlock-wait", { retheme: "attributes" });
    });
  });
});

test("the landing page, and the reader with none, with entries, a tag and in Chorus", async ({
  page,
  pisati,
  newContext,
  baseURL,
}) => {
  await setSite(pisati, "reader", "on");
  const { blog } = await signedInWriter(page);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await open(reader, "/", "Pisati");
    await expectEveryLook(reader, "reading-landing", { retheme: again });
    await open(reader, "/read", "Reader");
    await expect(reader.getByText("No one has published anything yet.")).toBeVisible();
    await expectEveryLook(reader, "reading-reader-empty", { retheme: again });
    await setVisibility(page, blog, "public");
    await publishMany(page, blog, small);
    await reader.reload();
    await expect(reader.locator('main a[href^="/uma/"]').first()).toBeVisible();
    await expectEveryLook(reader, "reading-reader", { retheme: again });
    await open(reader, "/read/tag/walking", "Posts tagged #walking");
    await expectEveryLook(reader, "reading-reader-tag", { retheme: again });
    await open(reader, "/read/search?q=bridge", "Search Pisati");
    await expectEveryLook(reader, "reading-reader-search", { retheme: again });
    await setSite(pisati, "chorus", "on");
    await setSite(pisati, "site-name", "The Fold");
    // The reader was served to this browser a few moments ago, to be kept for five minutes.
    await open(reader, "/read", "Reader");
    await reader.reload();
    await expect(reader.getByRole("navigation", { name: "Site" })).toBeVisible();
    await expectEveryLook(reader, "reading-reader-chorus", { retheme: again });
  });
});

test("the writer's search, the posts list with pages, and a blog's settings with the feed choice", async ({
  page,
}) => {
  const { blog } = await signedInWriter(page);
  await publishMany(
    page,
    blog,
    Array.from({ length: 55 }, (_, i) => ({
      title: `Note ${String(i).padStart(2, "0")}`,
      text: `The ${i}th thing that happened by the river.`,
      date: dateOf(i),
    })),
  );
  await page.goto("/blogs/search");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Search your posts");
  await expectEveryLook(page, "writer-search-prompt", { retheme: { again: loaded } });
  // The writer's documents are written by jobs after each save, so the
  // results grow as they run: ask again until the newest post is listed
  // and a full page of 20 shows.
  const results = page.locator("ol.search-results > li.search-result");
  await expect(async () => {
    await page.goto("/blogs/search?q=river");
    await expect(results).toHaveCount(20, { timeout: 1000 });
    await expect(results.getByRole("link", { name: "Note 54", exact: true })).toBeVisible({
      timeout: 1000,
    });
  }).toPass();
  await expectEveryLook(page, "writer-search", { retheme: { again: loaded } });
  await page.goto(`/blogs/${blog}`);
  await expect(page.getByRole("link", { name: "Older" })).toBeVisible();
  await expectEveryLook(page, "posts-paged", { retheme: { again: loaded } });
  await page.goto(`/blogs/${blog}?published=2`);
  await expect(page.getByRole("link", { name: "Newer" })).toBeVisible();
  await expectEveryLook(page, "posts-paged-2", { retheme: { again: loaded } });
  await saveSettings(page, blog, async (form) => {
    await form.locator("#feed-excerpt").check();
  });
  await expect(page.locator("#feed-excerpt")).toBeChecked();
  await expectEveryLook(page, "settings-feed", { retheme: { again: loaded } });
});

test.describe("in single mode", () => {
  test.use({ environment: { PISATI_SITE_MODE: "single" } });

  test("the blog's home and a post, at the site's own address", async ({
    page,
    pisati,
    newContext,
    baseURL,
  }) => {
    await giveRole(pisati, "owner");
    await smallBlog(page);
    await asReader(newContext, baseURL ?? "", async (reader) => {
      await open(reader, "/", "uma");
      await expectEveryLook(reader, "reading-single-home", { retheme: again });
      await open(reader, "/river", "River walk");
      await expectEveryLook(reader, "reading-single-post", { retheme: again });
    });
  });
});
