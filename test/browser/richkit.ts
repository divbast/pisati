// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Locator, Page, Route, WebError } from "@playwright/test";

import { signedInWriter } from "./blogs.ts";
import { expect, test as base } from "./fixtures.ts";
import { expectEveryLook } from "./looks.ts";
import { clickAndLoad } from "./navigation.ts";
import { autosaved } from "./padkit.ts";
import { loaded } from "./posts.ts";

export function editor(page: Page): Locator {
  return page.locator('[data-rich-area] [contenteditable="true"]').first();
}

export async function chooseRich(page: Page): Promise<void> {
  await page.goto("/account");
  await page.locator("#editor-rich").check();
  await clickAndLoad(page, page.locator("form:has(#editor-rich) button"));
  await expect(page.locator("#editor-rich")).toBeChecked();
}

export async function newRich(page: Page): Promise<string> {
  const { blog } = await signedInWriter(page);
  await chooseRich(page);
  await page.goto(`/blogs/${blog}/write`);
  await expect(editor(page)).toBeVisible();
  await loaded(page);
  return blog;
}

/**
 * Waits until the rich editor shows text: the post has opened, and no
 * request of its opening is still on its way. A journey that leaves the
 * page sooner fails now and then in WebKit. WebKit writes a console
 * error for a request that a navigation cuts off ("... due to access
 * control checks"), and Playwright's WebKit driver reports that line as
 * an uncaught script error. The page itself catches the failure and
 * loses nothing.
 */
export async function opened(page: Page, text: string): Promise<void> {
  await expect(editor(page)).toContainText(text);
}

/**
 * Waits until the text that holds part is stored and the editor's check
 * of it is answered. Both go out after the same pause, and a reload
 * while either is on its way fails in WebKit, as opened says. Start it
 * before the change and await it before leaving the page.
 */
export async function written(page: Page, part: string): Promise<void> {
  await Promise.all([autosaved(page, part), autosaved(page, part, "/editor/document")]);
}

export function command(page: Page, name: string): Locator {
  return page.locator(`[data-rich-do="${name}"]`);
}

/** Every rich journey must finish without an uncaught script error on any page. */
export const test = base.extend({
  context: async ({ context }, use) => {
    const errors: string[] = [];
    context.on("weberror", (failure: Pick<WebError, "error">) =>
      errors.push(failure.error().message),
    );
    await use(context);
    expect(errors, "uncaught script errors").toEqual([]);
  },
  newContext: async ({ newContext }, use) => {
    const errors: string[] = [];
    await use(async (options) => {
      const context = await newContext(options);
      context.on("weberror", (failure: Pick<WebError, "error">) =>
        errors.push(failure.error().message),
      );
      return context;
    });
    expect(errors, "uncaught script errors in another context").toEqual([]);
  },
});

export const riverPicture = "https://pictures.example/river.svg";

export async function servePicture(page: Page): Promise<void> {
  await page.route(riverPicture, (route: Readonly<Route>) =>
    route.fulfill({
      contentType: "image/svg+xml",
      body: '<svg xmlns="http://www.w3.org/2000/svg" width="12" height="8"></svg>',
    }),
  );
}

export async function richLook(page: Page, name: string): Promise<void> {
  await expectEveryLook(page, name, {
    masked: [page.locator("#slug-hint"), page.locator("input#date:not([value])")],
  });
}

export async function expectPublished(article: Locator): Promise<void> {
  await expect(article.locator("h2")).toHaveText("At the river");
  await expect(article.locator("strong")).toHaveText("High water");
  await expect(article.locator("li")).toHaveText("Thames");
  await expect(article.locator('a[href="https://e.example"]')).toBeVisible();
  await expect(article.getByRole("link", { name: "#river" })).toBeVisible();
  await expect(article.locator("math mi")).toHaveText("x");
  await expect(article.locator("table")).toBeVisible();
}
