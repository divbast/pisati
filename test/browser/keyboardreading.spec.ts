// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The keyboard alone on the reading pages: the order focus moves in on a
// blog's home, the reader and the unlock form, the skip link first, each
// item showing its focus (focus.ts).

import type { Locator, Page } from "@playwright/test";

import { writer } from "./blogs.ts";
import { test } from "./fixtures.ts";
import { expectFocusOrder, nextKey } from "./focus.ts";
import { asReader, setSite, setVisibility, blogPhrase } from "./reading.ts";
import { smallBlog } from "./readingblogs.ts";

test.use({ users: [writer] });

/** What a reading page's header holds, in order: the skip link and the theme form. */
function header(page: Page): Locator[] {
  return [
    page.getByRole("link", { name: "Skip to content" }),
    page.getByRole("button", { name: "Light" }),
    page.getByRole("button", { name: "Dark" }),
    page.getByRole("button", { name: "Auto" }),
  ];
}

/** The footer's link home. */
function footer(page: Page): Locator {
  return page.getByRole("link", { name: "Published on Pisati" });
}

test("a blog's home: the skip link first, then the blog, its posts and the footer", async ({
  page,
  newContext,
  baseURL,
  browserName,
}) => {
  await smallBlog(page);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await reader.goto("/uma/");
    await expectFocusOrder(reader, nextKey(browserName), [
      ...header(reader),
      reader.getByRole("link", { name: "uma", exact: true }),
      reader.getByRole("link", { name: "Archive", exact: true }),
      reader.getByRole("searchbox", { name: "Search" }),
      reader.getByRole("button", { name: "Search" }),
      reader.getByRole("link", { name: "Evening", exact: true }),
      reader.getByRole("link", { name: "日本語の本", exact: true }),
      reader.getByRole("link", { name: "The old bridge", exact: true }),
      reader.getByRole("link", { name: "River walk", exact: true }),
      reader.getByRole("link", { name: "#walking" }).first(),
      reader.getByRole("link", { name: "Read more of “River walk”" }),
      reader.getByRole("link", { name: "#walking" }).last(),
      footer(reader),
    ]);
  });
});

test("the reader: the skip link first, then the search and each entry", async ({
  page,
  pisati,
  newContext,
  baseURL,
  browserName,
}) => {
  await setSite(pisati, "reader", "on");
  await smallBlog(page);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await reader.goto("/read");
    await expectFocusOrder(reader, nextKey(browserName), [
      ...header(reader),
      reader.getByRole("searchbox", { name: "Search" }),
      reader.getByRole("button", { name: "Search" }),
      reader.getByRole("link", { name: "Evening", exact: true }),
      reader.getByRole("link", { name: "in uma" }).nth(0),
      reader.getByRole("link", { name: "日本語の本", exact: true }),
      reader.getByRole("link", { name: "in uma" }).nth(1),
      reader.getByRole("link", { name: "The old bridge", exact: true }),
      reader.getByRole("link", { name: "in uma" }).nth(2),
      reader.getByRole("link", { name: "River walk", exact: true }),
      reader.getByRole("link", { name: "in uma" }).nth(3),
      footer(reader),
    ]);
  });
});

test("the unlock form: the skip link first, then the password, the button and the footer", async ({
  page,
  newContext,
  baseURL,
  browserName,
}) => {
  const { blog } = await smallBlog(page);
  await setVisibility(page, blog, "password", blogPhrase);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await reader.goto("/uma/unlock");
    await expectFocusOrder(reader, nextKey(browserName), [
      ...header(reader),
      reader.getByLabel("Password"),
      reader.getByRole("button", { name: "Open the blog" }),
      footer(reader),
    ]);
  });
});
