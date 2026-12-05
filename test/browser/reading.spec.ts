// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// What every reading page holds, in every browser: no script, which is no
// script element, no request for one, and a policy whose script-src is
// 'none'; no content-security-policy violation (the suite's watcher, on
// every context here); the theme form, which switches the theme with
// JavaScript off; a feed link in the head, which answers XML; and paging,
// "Read more" and tag links, which work by keyboard. The writer's own
// pages are not reading pages: they load Pisati's scripts, and are left
// out.

import type { Page, Request } from "@playwright/test";

import { giveRole, writer } from "./blogs.ts";
import { expect, test, themeCookie } from "./fixtures.ts";
import { loaded } from "./posts.ts";
import { asReader, eachOf, setFormat, setSite, setVisibility, blogPhrase } from "./reading.ts";
import { pagedBlog, smallBlog } from "./readingblogs.ts";

test.describe.configure({ timeout: 180_000 });
test.use({ users: [writer] });

/** A feed a page links to: its media type, and its address. */
interface Feed {
  readonly type: string;
  readonly href: string;
}

/** Every kind of reading page of a blog named uma and a site with its reader on, as a visitor reaches it. */
const addresses = [
  "/",
  "/read",
  "/read/tag/walking",
  "/read/search?q=river",
  "/uma/",
  "/uma/page/2",
  "/uma/river",
  "/uma/tag/walking",
  "/uma/archive",
  "/uma/search",
  "/uma/search?q=river",
  "/uma/missing",
  "/uma/unlock",
] as const;

/** The addresses above, and the one below, that no page has: they answer the 404 page. */
const missingAddresses: ReadonlySet<string> = new Set(["/uma/missing", "/nothing/at/all/here"]);

/**
 * Fails unless the page at address, which page loads, answers 200, or 404
 * for an address no page has, and holds no script: its policy's
 * script-src is 'none', its document has no script element, and none of
 * its requests was for a script.
 */
async function expectNoScript(page: Page, address: string): Promise<void> {
  const requested: string[] = [];
  const watch = (request: Readonly<Request>): void => {
    if (request.resourceType() === "script") {
      requested.push(request.url());
    }
  };
  page.on("request", watch);
  const response = await page.goto(address);
  await loaded(page);
  page.off("request", watch);
  expect(response?.status(), `the status of ${address}`).toBe(
    missingAddresses.has(address) ? 404 : 200,
  );
  const policy = response?.headers()["content-security-policy"] ?? "";
  expect(policy, `the policy of ${address}`).toContain("script-src 'none'");
  expect(await page.locator("script").count(), `script elements of ${address}`).toBe(0);
  expect(requested, `scripts ${address} asked for`).toEqual([]);
}

test("no reading page loads a script, and none breaks its policy", async ({
  page,
  pisati,
  newContext,
  baseURL,
}) => {
  await setSite(pisati, "reader", "on");
  const { blog } = await pagedBlog(page);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await eachOf(
      [...addresses.filter((each) => each !== "/uma/unlock"), "/read/search?q=zebra"],
      (address) => expectNoScript(reader, address),
    );
    // A query keeps the browser from showing the page it kept in the other format.
    await eachOf(["novel", "notebook"] as const, async (format) => {
      await setFormat(page, blog, format);
      await expectNoScript(reader, `/uma/bridge?${format}`);
      await expectNoScript(reader, `/uma/page/2?${format}`);
    });
    await setVisibility(page, blog, "password", blogPhrase);
    await expectNoScript(reader, "/uma/unlock");
    // The unlock form's answer to a wrong password.
    await reader.getByLabel("Password").fill(`${blogPhrase}!`);
    const answered = reader.waitForResponse((response) => response.request().method() === "POST");
    await reader.getByRole("button", { name: "Open the blog" }).click();
    expect((await answered).headers()["content-security-policy"]).toContain("script-src 'none'");
    await expect(reader.getByText("That password is not right.")).toBeVisible();
    expect(await reader.locator("script").count()).toBe(0);
    // The 404 page of an address that is no page at all.
    await expectNoScript(reader, "/nothing/at/all/here");
  });
});

test.describe("in single mode", () => {
  test.use({ environment: { PISATI_SITE_MODE: "single" } });

  test("the blog's home and a post, at the site's own address, load no script", async ({
    page,
    pisati,
    newContext,
    baseURL,
  }) => {
    await giveRole(pisati, "owner");
    await smallBlog(page);
    await asReader(newContext, baseURL ?? "", async (reader) => {
      await eachOf(["/", "/bridge"], (address) => expectNoScript(reader, address));
    });
  });
});

test.describe("with JavaScript off", () => {
  test("the theme form switches the theme, and brings the reader back to the page", async ({
    page,
    browser,
    baseURL,
  }) => {
    await pagedBlog(page);
    const context = await browser.newContext({ baseURL: baseURL ?? "", javaScriptEnabled: false });
    try {
      const reader = await context.newPage();
      await reader.goto("/uma/");
      await expect(reader.locator("html")).toHaveAttribute("data-theme", "auto");
      await reader.getByRole("button", { name: "Dark" }).click();
      await expect(reader).toHaveURL("/uma/");
      await expect(reader.locator("html")).toHaveAttribute("data-theme", "dark");
      await expect(reader.getByRole("button", { name: "Dark" })).toHaveAttribute(
        "aria-pressed",
        "true",
      );
      const cookies = await context.cookies();
      expect(cookies.find(({ name }) => name === themeCookie)?.value).toBe("dark");
      await reader.goto("/uma/archive");
      await expect(reader.locator("html")).toHaveAttribute("data-theme", "dark");
      await reader.getByRole("button", { name: "Light" }).click();
      await expect(reader).toHaveURL("/uma/archive");
      await expect(reader.locator("html")).toHaveAttribute("data-theme", "light");
    } finally {
      await context.close();
    }
  });
});

test("a feed link in the head answers XML", async ({ page, newContext, baseURL }) => {
  await pagedBlog(page);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await reader.goto("/uma/");
    const feeds = await reader.locator('head link[rel="alternate"]').all();
    const links = await Promise.all(
      feeds.map(async (feed) => ({
        type: (await feed.getAttribute("type")) ?? "",
        href: new URL((await feed.getAttribute("href")) ?? "", reader.url()).href,
      })),
    );
    await Promise.all(
      links.map(async ({ type, href }: Feed) => {
        const answer = await reader.request.get(href);
        expect(answer.status(), href).toBe(200);
        expect(answer.headers()["content-type"], href).toContain(type);
        expect(answer.headers()["content-type"], href).toContain("xml");
        expect(await answer.text(), href).toMatch(/^<\?xml /u);
      }),
    );
    expect(links.map(({ type }: Feed) => type).toSorted()).toEqual([
      "application/atom+xml",
      "application/rss+xml",
    ]);
  });
});

test("paging, Read more and tag links work by keyboard", async ({ page, newContext, baseURL }) => {
  await pagedBlog(page);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await reader.goto("/uma/");
    await reader.getByRole("link", { name: "Older posts" }).focus();
    await reader.keyboard.press("Enter");
    await expect(reader).toHaveURL("/uma/page/2");
    await reader.getByRole("link", { name: "Newer posts" }).focus();
    await reader.keyboard.press("Enter");
    await expect(reader).toHaveURL("/uma/");
    await reader.getByRole("link", { name: "Read more of “River walk”" }).focus();
    await reader.keyboard.press("Enter");
    await expect(reader).toHaveURL("/uma/river");
    await expect(reader.getByRole("heading", { level: 1 })).toHaveText("River walk");
    await reader.getByRole("link", { name: "#walking" }).first().focus();
    await reader.keyboard.press("Enter");
    await expect(reader).toHaveURL("/uma/tag/walking");
    await expect(reader.getByRole("heading", { level: 1 })).toHaveText("Posts tagged #walking");
  });
});
