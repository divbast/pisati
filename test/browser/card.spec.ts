// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Response } from "@playwright/test";
import { withLoopbackPage } from "./appseed.ts";
import { inOrder } from "./admin.ts";
import { writer } from "./blogs.ts";
import { expect, expectNoAxeViolations, expectScreenshot, settle, test } from "./fixtures.ts";
import { themes } from "./looks.ts";
import { smallBlog } from "./readingblogs.ts";

const cardSize = { width: 600, height: 200 } as const;

test.use({ users: [writer] });
test.describe.configure({ timeout: 180_000 });

for (const theme of themes) {
  test(`published and unavailable cards in ${theme}`, async ({ page }) => {
    await smallBlog(page);
    await page.setViewportSize(cardSize);
    await page.emulateMedia({ colorScheme: theme });
    const errors: string[] = [];
    page.on("pageerror", (error: Readonly<Error>) => errors.push(error.message));
    await inOrder(
      [
        ["river", "post", "River walk"],
        ["missing", "unavailable", "This post isn't available."],
      ] as const,
      async ([slug, scene, title]) => {
        await page.goto(`/_/embed/uma/${slug}`);
        await expect(page.getByText(title, { exact: true })).toBeVisible();
        await settle(page);
        await expectNoAxeViolations(page);
        // The real authority is checked above the image comparison. A port
        // with proportional digits changes even the width of a mask.
        if (scene === "post") {
          const host = page.locator("footer bdi").last();
          await expect(host).toHaveText(new URL(page.url()).host);
          await host.evaluate((label) => {
            label.textContent = "127.0.0.1:54321";
          });
        }
        await expectScreenshot(page, `card-${scene}-${theme}.png`, { fullPage: true });
      },
    );
    expect(errors).toEqual([]);
  });
}

test("a sandboxed card opens its published post in a separate tab", async ({ page, baseURL }) => {
  await smallBlog(page);
  const post = new URL("/uma/river", baseURL);
  const embed = await page.request.get("/_/oembed", { params: { url: post.href } });
  expect(embed.ok()).toBe(true);
  const answer: unknown = await embed.json();
  if (
    typeof answer !== "object" ||
    answer === null ||
    !("html" in answer) ||
    typeof answer.html !== "string"
  ) {
    throw new Error("the oEmbed answer has no HTML");
  }
  const html = answer.html;
  await withLoopbackPage(`<!doctype html><title>Card reader</title>${html}`, async (origin) => {
    const fetchedStyle = page.waitForResponse(
      (response: Readonly<Response>) =>
        response.request().resourceType() === "stylesheet" &&
        new URL(response.url()).origin === post.origin,
    );
    await page.goto(origin);
    const frame = page.locator("iframe");
    await expect(frame).toHaveCount(1);
    await expect(frame).toHaveAttribute("width", String(cardSize.width));
    await expect(frame).toHaveAttribute("height", String(cardSize.height));
    await expect(frame).toHaveAttribute("sandbox", "allow-popups allow-popups-to-escape-sandbox");
    await expect(frame).toHaveAttribute("loading", "lazy");
    const card = frame.contentFrame();
    const style = card.locator('link[rel="stylesheet"]');
    await expect(style).toHaveAttribute("integrity", /^sha384-/u);
    await expect(style).toHaveAttribute("crossorigin", "anonymous");
    expect(await (await fetchedStyle).headerValue("access-control-allow-origin")).toBe("*");
    await expect(card.locator("main")).toHaveCSS("display", "flex");
    await expect(card.getByRole("heading", { name: "River walk" })).toBeVisible();
    const opened = page.waitForEvent("popup");
    await card.getByRole("link", { name: "Read post" }).click();
    const tab = await opened;
    await expect(tab).toHaveURL(post.href);
    await expect(tab.getByRole("heading", { name: "River walk" })).toBeVisible();
    expect(await tab.evaluate(() => window.opener === null)).toBe(true);
  });
});
