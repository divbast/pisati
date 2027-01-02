// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The writer's blog pages, each in both themes, at a desktop's width and
// a phone's, with axe-core and the platform's baselines (looks.ts): the
// list of blogs, with one blog and at the limit; a blog's settings, with
// the hint for a writer of each trust and a CSS that can't be read; a
// blog's posts, in all four groups, one of them overdue; the pad, new, a
// draft, scheduled, published with changes and with maths that couldn't
// be drawn; the page of two versions; a post's share page, with a link
// made and with none, the draft its link shows and a link that no longer
// works; a post's history and a comparison; a post's and a blog's
// deletion, the blog named after the account refused, and a blog
// deleted. The previews have their looks in preview.spec.ts.

import type { Locator, Page } from "@playwright/test";

import {
  allowBlogs,
  deleteBlog,
  drawMaths,
  expectHeading,
  giveRole,
  makeBlog,
  overduePost,
  signedInWriter,
  typeCSS,
  writer,
  writerName,
} from "./blogs.ts";
import { expect, test, themeCookie } from "./fixtures.ts";
import { elsewhere } from "./journeys.ts";
import { expectEveryLook, reload, startLight, type LookOptions } from "./looks.ts";
import { editPost, loaded, padButton, send, writePost } from "./posts.ts";

/**
 * How a pad is looked at: reloaded for each theme, with the slug's hint,
 * which names the base URL and so the test's own port, hidden, and the
 * date field when empty, in which WebKit shows today's date, greyed.
 */
function padLook(page: Page): LookOptions {
  return {
    retheme: reload,
    masked: [page.locator("#slug-hint"), page.locator("input#date:not([value])")],
  };
}

/**
 * What a page that answers a refused form does after its reload, which
 * sends the form again: it fails unless the answer is refused again, as
 * shown says. Such a page is given each theme by a reload, not in place:
 * in Playwright's Firefox, a theme changed in place on a page with a
 * section named by its heading, as the list of blogs and a blog's
 * settings have, crashes it once axe-core and a screenshot have run.
 */
function answeredAgain(shown: Locator): (page: Page) => Promise<void> {
  return async () => {
    await expect(shown).toBeVisible();
  };
}

startLight();
test.describe.configure({ timeout: 180_000 });

test.use({ users: [writer] });

test("the list of blogs, with one blog, and at the limit", async ({ page }) => {
  await signedInWriter(page);
  await page.goto("/blogs");
  await expectHeading(page, "Your blogs");
  await expect(page.getByText("0 posts", { exact: true })).toBeVisible();
  await expectEveryLook(page, "blogs", { retheme: reload });
  await page.getByLabel("Blog name").fill("diary");
  await page.getByRole("button", { name: "Make the blog" }).click();
  const limit = page.getByText("You have 1 blog, as many as this site allows.");
  await expect(limit).toBeVisible();
  await expectEveryLook(page, "blogs-limit", { retheme: { again: answeredAgain(limit) } });
});

test("a blog's settings, with the safe hint, and a CSS that can't be read", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  await page.goto(`/blogs/${blog}/settings`);
  await expectHeading(page, `Settings for ${writerName}`);
  await expect(
    page.getByText("It styles this blog's pages only. url(), @import and @property are taken out."),
  ).toBeVisible();
  await expectEveryLook(page, "settings", { retheme: reload });
  await typeCSS(page, blog, "p {\n  font-style: italic;\n");
  const unreadable = page.locator("#css-error");
  await expect(unreadable).toHaveText("The CSS can't be read at line 3. Fix it and save again.");
  await expectEveryLook(page, "settings-css-error", {
    retheme: { again: answeredAgain(unreadable) },
  });
});

test("a trusted writer's blog settings, with the rich hint", async ({ page, pisati }) => {
  await giveRole(pisati, "trusted");
  const { blog } = await signedInWriter(page);
  await page.goto(`/blogs/${blog}/settings`);
  await expect(
    page.getByText(
      "It styles this blog's pages only. url() may load https addresses. @import and @property are taken out.",
    ),
  ).toBeVisible();
  await expectEveryLook(page, "settings-rich", { retheme: reload });
});

test("a blog's posts, in all four groups, one of them overdue", async ({ page, pisati }) => {
  const { key, blog } = await signedInWriter(page);
  await overduePost(page, pisati, key, async (date) => {
    const text = "Its time came while the account was off.";
    await writePost(page, blog, { title: "Held while away", text, date }, "publish");
  });
  await writePost(page, blog, { title: "A draft", text: "Not yet." });
  const ahead = { title: "Next year", text: "Written ahead.", date: "2030-01-01T09:00" };
  await writePost(page, blog, ahead, "publish");
  await writePost(page, blog, { title: "Out now", text: "Read this." }, "publish");
  const about = { title: "About", text: "Who writes here.", kind: "page", menu: "1" } as const;
  await writePost(page, blog, about, "publish");
  await page.goto(`/blogs/${blog}`);
  await expectHeading(page, writerName);
  const overdue = page.getByText(/^Its time, .+, passed while your account was turned off\./u);
  await expect(overdue).toBeVisible();
  await expect(page.getByText("Scheduled for 1 January 2030, 09:00 (UTC)")).toBeVisible();
  await Promise.all(
    ["Drafts", "Scheduled", "Published", "Pages"].map(async (name) => {
      await expect(page.getByRole("heading", { level: 2, name })).toBeVisible();
    }),
  );
  // The overdue time is the clock's, in the blog's zone's form, which the looks don't still.
  await expectEveryLook(page, "posts", { retheme: reload, masked: [overdue] });
});

test("the pad: new, a draft, scheduled, and published with changes", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  await page.goto(`/blogs/${blog}/write`);
  await expectHeading(page, "New post");
  await expectEveryLook(page, "pad-new", padLook(page));
  const text = "We walked along the river.\n\nThe water was high.";
  const draft = await writePost(page, blog, { title: "A walk", text });
  await expectHeading(page, "Edit A walk");
  await expect(page.getByRole("status")).toHaveText(/^Saved /u);
  await expectEveryLook(page, "pad-draft", padLook(page));
  const later = { title: "A walk", text: "We walked.", date: "2030-01-01T09:00" };
  await editPost(page, draft, later, "publish");
  await expect(padButton(page, "unpublish")).toHaveText("Cancel the schedule");
  await expectEveryLook(page, "pad-scheduled", padLook(page));
  await editPost(page, draft, { title: "A walk", text: "We walked.", date: "" }, "unpublish");
  await editPost(page, draft, { title: "A walk", text: "We walked." }, "publish");
  await editPost(page, draft, { title: "A walk", text: "We walked, and then we ran." }, "save");
  await expect(padButton(page, "publish")).toHaveText("Update");
  await expect(padButton(page, "unpublish")).toHaveText("Unpublish");
  await expectEveryLook(page, "pad-published-changes", padLook(page));
});

test("the pad of a post whose maths couldn't be drawn", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  await drawMaths(page, blog);
  await writePost(page, blog, { title: "Sums", text: "It is $\\nosuchcommand$ and $x^2$." });
  await expect(
    page.getByText("1 maths expression couldn't be drawn. They're shown as TeX."),
  ).toBeVisible();
  await expectEveryLook(page, "pad-maths-failed", padLook(page));
});

test("the page of two versions", async ({ page, context }) => {
  const { blog } = await signedInWriter(page);
  const id = await writePost(page, blog, { title: "Twice", text: "The first text." });
  const other = await context.newPage();
  await other.goto(`/posts/${id}/edit`);
  await loaded(other);
  await page.locator("#text").fill("Saved here first.");
  await send(page, "save");
  await other.locator("#text").fill("Then saved here.");
  await padButton(other, "save").click();
  await expectHeading(other, "Two versions of this post");
  await expect(other.locator("#theirs")).toHaveValue("Saved here first.");
  await expect(other.locator("#text")).toHaveValue("Then saved here.");
  await page.close();
  await expectEveryLook(other, "conflict");
});

test("a post's share page, the draft its link shows, and a dead link", async ({
  page,
  newContext,
}) => {
  const { blog } = await signedInWriter(page);
  const id = await writePost(page, blog, { title: "Not yet out", text: "A draft to show." });
  await page.goto(`/posts/${id}/share`);
  await expectHeading(page, "Share this draft");
  await expect(page.getByText("There's no link.")).toBeVisible();
  await expectEveryLook(page, "share-none", { retheme: reload });
  await page.getByRole("button", { name: "Make a link" }).click();
  const field = page.locator("#share-link");
  const link = new URL(await field.inputValue()).pathname;
  // The link is new on each run, and shown once: a reload would make another.
  await expectEveryLook(page, "share-made", { masked: [field] });
  await elsewhere(newContext, async (reader, context) => {
    await context.addCookies([
      { name: themeCookie, value: "light", url: new URL("/", page.url()).href },
    ]);
    await reader.goto(link);
    await loaded(reader);
    await expect(
      reader.getByText("This is a draft, shared with you before it's published."),
    ).toBeVisible();
    await expectEveryLook(reader, "shared", { retheme: reload });
    await page.getByRole("button", { name: "Withdraw" }).click();
    await expect(page.getByText("There's no link.")).toBeVisible();
    await reader.goto(link);
    await expectHeading(reader, "This link doesn't work");
    await expectEveryLook(reader, "share-dead", { retheme: reload });
  });
});

test("a post's history, and a version compared with now", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  const first = "We walked along the river.\n\nThe water was high.";
  const id = await writePost(page, blog, { title: "A walk", text: first });
  const second = "We walked along the river.\n\nThe water was low, and the path was dry.";
  await editPost(page, id, { title: "A walk", text: second }, "save");
  await editPost(page, id, { title: "A walk", text: second }, "publish");
  await page.goto(`/posts/${id}/history`);
  await expectHeading(page, "History of A walk");
  await expect(page.getByRole("listitem")).toHaveCount(3);
  await expectEveryLook(page, "history", { retheme: reload });
  await page.getByRole("link", { name: "Compare with now" }).last().click();
  await expectHeading(page, /^Changes since /u);
  await expect(page.locator(".comparison del")).not.toHaveCount(0);
  await expect(page.locator(".comparison ins")).not.toHaveCount(0);
  await expectEveryLook(page, "compare", { retheme: reload });
});

test("a post's deletion, the account's blog refused, and a blog deleted", async ({
  page,
  pisati,
}) => {
  await allowBlogs(pisati, 2);
  const { key, blog } = await signedInWriter(page);
  const id = await writePost(page, blog, { title: "A walk", text: "We walked." });
  await page.goto(`/posts/${id}/delete`);
  await expectHeading(page, "Delete A walk");
  await expectEveryLook(page, "post-delete", { retheme: reload });
  await page.goto(`/blogs/${blog}/delete`);
  await expectHeading(page, `Delete the blog ${writerName}`);
  // On the page as it loads, the line is no alert: only an attempt's
  // answer is.
  await expect(
    page.getByText("This blog has your username, so it goes only when your account is deleted."),
  ).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expectEveryLook(page, "blog-delete-refused", { retheme: reload });
  const diary = await makeBlog(page, "diary");
  await page.goto(`/blogs/${diary}/delete`);
  await expectHeading(page, "Delete the blog diary");
  await expectEveryLook(page, "blog-delete", { retheme: reload });
  await deleteBlog(page, "diary", key);
  await expectEveryLook(page, "blog-deleted");
});
