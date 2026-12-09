// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The keyboard alone on the followers page: the order focus moves in, the
// header and its Sign out button first, the newest follower first, then the links to the blog's posts and settings, each
// follower's Remove and Block buttons, the link to the next page, and the
// Unblock button of each block, each item showing its focus (focus.ts).

import { signedInWriter, writer } from "./blogs.ts";
import { addBlocks, addFollowers } from "./fedseed.ts";
import { origin } from "./fediverse.ts";
import { test } from "./fixtures.ts";
import { expectFocusOrder, header, nextKey } from "./focus.ts";
import { setSite, setVisibility } from "./reading.ts";

test.use({ users: [writer], origin });

test("the followers page: the header, the links, each follower's buttons and the blocks", async ({
  page,
  pisati,
  browserName,
}) => {
  await setSite(pisati, "federation", "on");
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  addFollowers(pisati, blog, 2);
  addBlocks(pisati, blog, 2);
  await page.goto(`/blogs/${blog}/followers`);
  await expectFocusOrder(page, nextKey(browserName), [
    ...header(page),
    page.getByRole("banner").getByRole("button", { name: "Sign out", exact: true }),
    page.getByRole("main").getByRole("link", { name: "Posts" }),
    page.getByRole("main").getByRole("link", { name: "Settings" }),
    page.getByRole("button", { name: "Remove @follower1@pixel.example from followers" }),
    page.getByRole("button", { name: "Block @follower1@pixel.example" }),
    page.getByRole("button", { name: "Remove @follower0@mastodon.example from followers" }),
    page.getByRole("button", { name: "Block @follower0@mastodon.example" }),
    page.getByRole("button", { name: "Unblock @blocked0@mastodon.example" }),
    page.getByRole("button", { name: "Unblock @blocked1@pixel.example" }),
  ]);
});

test("the followers page's link to the older page comes after the last follower's buttons", async ({
  page,
  pisati,
  browserName,
}) => {
  await setSite(pisati, "federation", "on");
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  addFollowers(pisati, blog, 101);
  addBlocks(pisati, blog, 1);
  await page.goto(`/blogs/${blog}/followers`);
  // A hundred followers have as many buttons: the order is walked from the last of them.
  await page.getByRole("button", { name: /^Block @follower1@/u }).focus();
  await expectFocusOrder(page, nextKey(browserName), [
    page.getByRole("link", { name: "Older" }),
    page.getByRole("button", { name: "Unblock @blocked0@mastodon.example" }),
  ]);
});
