// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The keyboard's steps the keyboard specs share: the key that moves focus
// on, the order it moves in, and that each item it reaches shows it.

import type { Locator, Page } from "@playwright/test";

import { expect } from "./fixtures.ts";

/**
 * The key that moves focus to the next item. Safari's Tab skips links
 * unless its reader asks otherwise, and Option-Tab reaches every item,
 * so in WebKit Option-Tab is the reader's key for the whole order.
 */
export function nextKey(browserName: string): string {
  return browserName === "webkit" ? "Alt+Tab" : "Tab";
}

/**
 * Fails unless item, which has focus, shows it: the browser matches it as
 * :focus-visible, and draws its outline, as base.css gives one.
 */
export async function expectFocusShown(item: Locator): Promise<void> {
  const shown = await item.evaluate((element) => {
    const style = getComputedStyle(element);
    return {
      matches: element.matches(":focus-visible"),
      outline: style.outlineStyle !== "none" && style.outlineWidth !== "0px",
    };
  });
  expect(shown, "the focus is shown").toEqual({ matches: true, outline: true });
}

/**
 * Presses key once for each of items, and fails unless each press moves
 * focus to the next of them, which shows it. Each press needs the one
 * before it, so they go one at a time.
 */
export async function expectFocusOrder(
  page: Page,
  key: string,
  items: readonly Locator[],
): Promise<void> {
  const [item, ...rest] = items;
  if (item === undefined) {
    return;
  }
  await page.keyboard.press(key);
  await expect(item).toBeFocused();
  await expectFocusShown(item);
  await expectFocusOrder(page, key, rest);
}

/** What the header of a page in the signed-in layout holds, in order. */
export function header(page: Page): Locator[] {
  return [
    page.getByRole("link", { name: "Skip to content" }),
    page.getByRole("link", { name: "Pisati" }),
    page.getByRole("button", { name: "Light" }),
    page.getByRole("button", { name: "Dark" }),
    page.getByRole("button", { name: "Auto" }),
  ];
}

/**
 * What a reading page's header holds, in order: the skip link and the
 * theme form. A visitor with no session sees the home page and the
 * not-found page in this layout too.
 */
export function readingHeader(page: Page): Locator[] {
  return [
    page.getByRole("link", { name: "Skip to content" }),
    page.getByRole("button", { name: "Light" }),
    page.getByRole("button", { name: "Dark" }),
    page.getByRole("button", { name: "Auto" }),
  ];
}

/** A reading page's footer's link home. */
export function readingFooter(page: Page): Locator {
  return page.getByRole("link", { name: "Published on Pisati" });
}
