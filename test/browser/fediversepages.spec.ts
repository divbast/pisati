// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The fediverse pages, each in both themes, at a desktop's width and a
// phone's, with axe-core and the platform's baselines (looks.ts), on a
// site that federates (front.ts): as a reader sees them, a blog's home
// with its handle and the Follow form, the form with each answer that
// brings it back, a post with many likes and boosts, with one of each and
// with none; and as the writer sees them, the followers page empty, with
// one follower, with the accounts the blog blocks, with a full page and
// the page after it, and with each notice, the list of blogs and a blog's
// settings with each line about the fediverse. No server of the fediverse
// runs in the browser suite, and Pisati reaches no other, so the form's
// answers that send a reader to their own server, or ask them to wait for
// their server's limit, which need a lookup to be made, are checked in Go.

import type { Page } from "@playwright/test";

import { saveSettings, signedInWriter, writer } from "./blogs.ts";
import { addBlocks, addFollowers, addReactions } from "./fedseed.ts";
import { counted, origin, reactions } from "./fediverse.ts";
import { expect, test } from "./fixtures.ts";
import { expectEveryLook, phone, reload, startLight, type Retheme } from "./looks.ts";
import { loaded } from "./posts.ts";
import { asReader, dateOf, publishMany, setSite, setVisibility } from "./reading.ts";

startLight();
test.describe.configure({ timeout: 300_000 });
test.use({ users: [writer], origin });

/** A page reached by its address, reloaded for each theme, then loaded and idle again. */
const again: Retheme = { again: loaded };

/** Opens address on page, waits until it is loaded and idle, and checks its heading. */
async function open(page: Page, address: string, heading: string | RegExp): Promise<void> {
  await page.goto(address);
  await loaded(page);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(heading);
}

/** Sends the Follow form of the page, which holds address in its field. */
async function follow(page: Page, address: string): Promise<void> {
  await page.getByLabel("Your fediverse address").fill(address);
  await Promise.all([
    page.waitForEvent("load"),
    page.getByRole("button", { name: "Follow" }).click(),
  ]);
  await loaded(page);
}

/**
 * Fails unless the Follow form's problem on page is drawn in the plain text
 * colour, as every field's problem on the site is, and not in its hint's
 * muted colour.
 */
async function expectProblemColour(page: Page): Promise<void> {
  const colours = await page.locator(".follow-form").evaluate((form) => {
    const probe = document.createElement("span");
    probe.style.color = "var(--color-text)";
    form.append(probe);
    const text = getComputedStyle(probe).color;
    probe.remove();
    const problem = form.querySelector('[role="alert"]');
    const hint = form.querySelector("#follow-hint");
    return {
      problem: problem === null ? "" : getComputedStyle(problem).color,
      hint: hint === null ? "" : getComputedStyle(hint).color,
      text,
    };
  });
  expect(colours.problem, "the problem's colour").toBe(colours.text);
  expect(colours.problem, "the problem's colour").not.toBe(colours.hint);
}

/** The writer's blog on a site that federates, public, with its three posts; the blog's ID. */
async function federatingBlog(page: Page, pisati: Parameters<typeof setSite>[0]): Promise<string> {
  await setSite(pisati, "federation", "on");
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  await publishMany(
    page,
    blog,
    Object.values(counted).map((post, i) => ({
      title: post.title,
      slug: post.slug,
      text: post.text,
      date: dateOf(i),
    })),
  );
  return blog;
}

/** Looks at the three posts: with many likes and boosts, with one of each, and with none. */
async function lookAtPosts(reader: Page): Promise<void> {
  // The posts, with many, one of each, and no reactions.
  await open(reader, `/uma/${counted.many.slug}`, counted.many.title);
  await expect(reader.locator(".reactions-likes")).toHaveText("12 likes");
  await expect(reader.locator(".reactions-boosts")).toHaveText("3 boosts");
  await expect(
    reader.locator('head link[rel="alternate"][type="application/activity+json"]'),
  ).toHaveAttribute("href", new RegExp(`^${origin}/users/[a-z2-7]+/posts/[a-z2-7]+/1$`, "u"));
  await expectEveryLook(reader, "fediverse-post-many", { retheme: again });
  await open(reader, `/uma/${counted.one.slug}`, counted.one.title);
  await expect(reader.locator(".reactions-likes")).toHaveText("1 like");
  await expect(reader.locator(".reactions-boosts")).toHaveText("1 boost");
  await expectEveryLook(reader, "fediverse-post-one", { retheme: again });
  await open(reader, `/uma/${counted.none.slug}`, counted.none.title);
  await expect(reader.locator(".reactions")).toHaveCount(0);
  await expectEveryLook(reader, "fediverse-post-none", { retheme: again });
}

test("a blog's home with its handle and the form, the form with each answer, and the posts with their counts", async ({
  page,
  pisati,
  newContext,
  baseURL,
}) => {
  const blog = await federatingBlog(page, pisati);
  addReactions(pisati, blog, reactions);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await open(reader, "/uma/", "uma");
    await expect(reader.getByText("On the fediverse: @uma@pisati.test")).toBeVisible();
    await expect(
      reader.locator('head link[rel="alternate"][type="application/activity+json"]'),
    ).toHaveAttribute("href", new RegExp(`^${origin}/users/[a-z2-7]+$`, "u"));
    await expectEveryLook(reader, "fediverse-home", { retheme: again });

    // Text that is no address.
    await follow(reader, "not an address");
    await expect(reader.getByRole("alert")).toHaveText(
      "Type your address as @name@server, such as @you@your.server.",
    );
    await expect(reader.getByLabel("Your fediverse address")).toHaveAttribute(
      "aria-invalid",
      "true",
    );
    await expectProblemColour(reader);
    await expectEveryLook(reader, "fediverse-follow-invalid", { retheme: "attributes" });

    // A server the site's block list refuses, which no lookup is made of.
    const blocked = await pisati.run(["federation", "block", "refused.example"]);
    expect(blocked.code, blocked.said).toBe(0);
    await follow(reader, "@you@refused.example");
    await expect(reader.getByRole("alert")).toHaveText(
      "Your server could not be found, or did not answer. Check the address and try again.",
    );
    await expectEveryLook(reader, "fediverse-follow-not-found", { retheme: "attributes" });

    await lookAtPosts(reader);
  });
});

test("the followers page: empty, with one follower, with blocks, a full page and the page after it", async ({
  page,
  pisati,
}) => {
  const blog = await federatingBlog(page, pisati);
  const address = `/blogs/${blog}/followers`;
  await open(page, address, "Followers of uma");
  await expect(page.getByText("No one follows this blog yet.")).toBeVisible();
  await expect(page.getByText("This blog blocks no one.")).toBeVisible();
  await expectEveryLook(page, "fediverse-followers-empty", { retheme: reload });
  addFollowers(pisati, blog, 1);
  await open(page, address, "Followers of uma");
  await expect(page.getByText("1 follower on the fediverse")).toBeVisible();
  await expectEveryLook(page, "fediverse-followers-one", { retheme: reload });
  addBlocks(pisati, blog, 3);
  addFollowers(pisati, blog, 5);
  await open(page, address, "Followers of uma");
  await expect(page.locator("tbody tr")).toHaveCount(5);
  await expect(page.locator("section li")).toHaveCount(3);
  await expectEveryLook(page, "fediverse-followers-blocked", { retheme: reload });
  // At a phone's width a long handle breaks: nothing scrolls sideways.
  const size = page.viewportSize();
  await page.setViewportSize(phone);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
    phone.width,
  );
  if (size !== null) {
    await page.setViewportSize(size);
  }
  addFollowers(pisati, blog, 105);
  await open(page, address, "Followers of uma");
  await expect(page.getByText("105 followers on the fediverse")).toBeVisible();
  await expect(page.locator("tbody tr")).toHaveCount(100);
  await expect(page.getByRole("link", { name: "Older" })).toBeVisible();
  await expectEveryLook(page, "fediverse-followers-full", { retheme: reload });
  await open(page, `${address}?page=2`, "Followers of uma");
  await expect(page.locator("tbody tr")).toHaveCount(5);
  await expect(page.getByRole("link", { name: "Newer" })).toBeVisible();
  await expectEveryLook(page, "fediverse-followers-page-2", { retheme: reload });
});

test("the followers page's notices: removed, blocked, unblocked, and a full block list", async ({
  page,
  pisati,
}) => {
  const blog = await federatingBlog(page, pisati);
  const address = `/blogs/${blog}/followers`;
  addFollowers(pisati, blog, 4);
  await open(page, address, "Followers of uma");
  const status = page.getByRole("status");
  // The page that answers a form is never reloaded: the reload would send no form, and lose the notice.
  await page
    .getByRole("button", { name: "Remove @follower0@mastodon.example from followers" })
    .click();
  await expect(status).toHaveText(
    "@follower0@mastodon.example no longer follows this blog. They can follow it again.",
  );
  await expect(page.locator("tbody tr")).toHaveCount(3);
  await expectEveryLook(page, "fediverse-notice-removed", { retheme: "attributes" });
  await page.getByRole("button", { name: "Block @follower1@pixel.example" }).click();
  await expect(status).toHaveText(
    "@follower1@pixel.example is blocked. They can't follow this blog, and their likes and boosts are gone.",
  );
  await expectEveryLook(page, "fediverse-notice-blocked", { retheme: "attributes" });
  await page.getByRole("button", { name: "Unblock @follower1@pixel.example" }).click();
  await expect(status).toHaveText("@follower1@pixel.example is no longer blocked.");
  await expect(page.getByText("This blog blocks no one.")).toBeVisible();
  await expectEveryLook(page, "fediverse-notice-unblocked", { retheme: "attributes" });
  // A blog that blocks as many accounts as it may refuses one more. Its page is a thousand
  // blocks long, which no baseline holds: it is checked as it stands, in the one theme.
  addBlocks(pisati, blog, 1000);
  await page.getByRole("button", { name: "Block @follower3@fedi.example" }).click();
  await expect(status).toHaveText("This blog already blocks 1,000 accounts. Unblock one first.");
  await expect(page.locator("tbody tr")).toHaveCount(2);
});

test("the last follower of the last page removed lands on the page before", async ({
  page,
  pisati,
}) => {
  const blog = await federatingBlog(page, pisati);
  addFollowers(pisati, blog, 101);
  await open(page, `/blogs/${blog}/followers?page=2`, "Followers of uma");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.getByRole("button", { name: /^Remove @follower0@/u }).click();
  await expect(page).toHaveURL(`/blogs/${blog}/followers`);
  await expect(page.getByRole("status")).toContainText("no longer follows this blog");
  await expect(page.locator("tbody tr")).toHaveCount(100);
});

test("the list of blogs and a blog's settings, with each line about the fediverse", async ({
  page,
  pisati,
}) => {
  const { blog } = await signedInWriter(page);
  const settings = `/blogs/${blog}/settings`;
  // The site does not federate yet.
  await open(page, settings, "Settings for uma");
  await expect(
    page.getByText("This blog is not on the fediverse: federation is off on this site."),
  ).toBeVisible();
  await expectEveryLook(page, "fediverse-settings-off-site", { retheme: reload });
  await setSite(pisati, "federation", "on");
  await setVisibility(page, blog, "public");
  await open(page, settings, "Settings for uma");
  await expect(page.getByText("This blog's fediverse address is @uma@pisati.test.")).toBeVisible();
  await expect(page.getByRole("link", { name: "Followers (0)" })).toBeVisible();
  await expectEveryLook(page, "fediverse-settings-on", { retheme: reload });
  addFollowers(pisati, blog, 2);
  await open(page, settings, "Settings for uma");
  await expect(page.getByRole("link", { name: "Followers (2)" })).toBeVisible();
  await expectEveryLook(page, "fediverse-settings-followers", { retheme: reload });
  await open(page, "/blogs", "Your blogs");
  await expect(page.getByRole("link", { name: "Followers (2)" })).toBeVisible();
  await expectEveryLook(page, "fediverse-blogs", { retheme: reload });
  await setVisibility(page, blog, "private");
  await open(page, settings, "Settings for uma");
  await expect(
    page.getByText("This blog is not on the fediverse: only public blogs are."),
  ).toBeVisible();
  await expect(page.getByText("It keeps its followers.")).toBeVisible();
  await expectEveryLook(page, "fediverse-settings-off-visibility", { retheme: reload });
  await setVisibility(page, blog, "public");
  await setSite(pisati, "federation", "off");
  await open(page, settings, "Settings for uma");
  await expect(
    page.getByText("This blog is not on the fediverse: federation is off on this site."),
  ).toBeVisible();
  await expect(page.getByText("It keeps its followers.")).toBeVisible();
  await expectEveryLook(page, "fediverse-settings-off-site-followers", { retheme: reload });
  await saveSettings(page, blog, async () => {});
});
