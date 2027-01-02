// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The keyboard alone on the pad and on a blog's settings: the order focus
// moves in, on to the end of the form and back, each item showing its
// focus (focus.ts). Fields are found by their ids. A date field takes
// several presses to cross, one for each of its parts, as many as the
// browser gives it, and shows its ring while focus is in any of them.

import type { Locator, Page } from "@playwright/test";

import { signedInWriter, writer } from "./blogs.ts";
import { expect, test } from "./fixtures.ts";
import { expectFocusShown, header, nextKey } from "./focus.ts";
import { loaded } from "./posts.ts";
import { command, editor, newRich, test as richTest } from "./richkit.ts";

test.use({ users: [writer] });

/** One stop of the order: an item, or a field with parts, which takes several presses. */
type Stop = Locator | { readonly parts: Locator };

/** The most presses a field with parts may take to cross: a date and time has six. */
const mostParts = 8;

/** Whether item has the focus. */
function focused(item: Locator): Promise<boolean> {
  return item.evaluate((element) => element === document.activeElement);
}

/** Presses key until item no longer has the focus, at most left more times. */
async function leave(page: Page, key: string, item: Locator, left: number): Promise<void> {
  if (!(await focused(item))) {
    return;
  }
  if (left === 0) {
    throw new Error(`the focus stayed in a field after ${mostParts} presses`);
  }
  await page.keyboard.press(key);
  await leave(page, key, item, left - 1);
}

/**
 * Fails unless field, a field with parts, which has focus, draws its
 * focus ring: such a field shows it whenever focus is in it, as browsers
 * don't always match a focused part as :focus-visible.
 */
async function expectRingWhileFocused(field: Locator): Promise<void> {
  const shown = await field.evaluate((element) => {
    const style = getComputedStyle(element);
    return {
      matches: element.matches(":focus-within"),
      outline: style.outlineStyle !== "none" && style.outlineWidth !== "0px",
    };
  });
  expect(shown, "the focus is shown").toEqual({ matches: true, outline: true });
}

/**
 * Presses key for each of stops, and fails unless each press, or each
 * run of presses across the parts of the stop before, moves the focus to
 * the next stop, which shows it.
 */
async function expectStops(
  page: Page,
  key: string,
  stops: readonly Stop[],
  within?: Locator,
): Promise<void> {
  const [stop, ...rest] = stops;
  if (stop === undefined) {
    return;
  }
  await page.keyboard.press(key);
  if (within !== undefined) {
    await leave(page, key, within, mostParts);
  }
  const item = "parts" in stop ? stop.parts : stop;
  await expect(item).toBeFocused();
  await ("parts" in stop ? expectRingWhileFocused(item) : expectFocusShown(item));
  await expectStops(page, key, rest, "parts" in stop ? stop.parts : undefined);
}

/** Fails unless focus moves through page's header, then stops, and back again. */
async function expectOrder(page: Page, browserName: string, stops: readonly Stop[]): Promise<void> {
  const order = [...header(page), ...stops];
  const key = nextKey(browserName);
  await expectStops(page, key, order);
  const last = order.at(-1);
  const back = order.toReversed().slice(1);
  await expectStops(
    page,
    `Shift+${key}`,
    back,
    last !== undefined && "parts" in last ? last.parts : undefined,
  );
}

/** The header's button that signs a session out. */
function signOutButton(page: Page): Locator {
  return page.getByRole("banner").getByRole("button", { name: "Sign out", exact: true });
}

/** The button named name, exactly. */
function button(page: Page, name: string): Locator {
  return page.getByRole("button", { name, exact: true });
}

/** The radio button of the group name that is checked, which is the group's one stop. */
function chosen(page: Page, name: string): Locator {
  return page.locator(`input[type="radio"][name="${name}"]:checked`);
}

function writingStops(page: Page, writing: readonly Locator[], switchTo: string): Stop[] {
  return [
    signOutButton(page),
    page.locator("#post-title"),
    ...writing,
    page.locator("#blog"),
    chosen(page, "kind"),
    page.locator("#menu"),
    chosen(page, "font"),
    page.locator("#lang"),
    chosen(page, "dir"),
    page.locator("#slug"),
    { parts: page.locator("#date") },
    button(page, "Save"),
    button(page, "Preview"),
    button(page, "Publish"),
    button(page, switchTo),
  ];
}

test("focus moves through the pad: title, text, settings, Save, Preview, Publish", async ({
  page,
  browserName,
}) => {
  const { blog } = await signedInWriter(page);
  await page.goto(`/blogs/${blog}/write`);
  await loaded(page);
  await expectOrder(
    page,
    browserName,
    writingStops(page, [page.locator("#text")], "Open in the rich editor"),
  );
});

richTest(
  "focus moves through the whole rich writing page in both directions",
  async ({ page, browserName }) => {
    await newRich(page);
    await expectOrder(
      page,
      browserName,
      writingStops(page, [command(page, "bold"), editor(page)], "Open in the plain editor"),
    );
  },
);

test("focus moves through a blog's settings", async ({ page, browserName }) => {
  const { blog } = await signedInWriter(page);
  await page.goto(`/blogs/${blog}/settings`);
  await loaded(page);
  await expectOrder(page, browserName, [
    signOutButton(page),
    page.getByRole("main").getByRole("link", { name: "Posts" }),
    page.locator("#title"),
    page.locator("#description"),
    chosen(page, "visibility"),
    page.locator("#blog-password"),
    chosen(page, "format"),
    page.locator("#lang"),
    chosen(page, "dir"),
    page.locator("#zone"),
    page.locator("#maths"),
    page.locator("#signature"),
    page.locator("#accent"),
    chosen(page, "width"),
    chosen(page, "scheme"),
    page.locator("#verification"),
    chosen(page, "feed"),
    page.locator("#gopher"),
    button(page, "Save settings"),
    page.locator("#css"),
    button(page, "Save CSS"),
    page.getByRole("link", { name: "Delete this blog" }),
  ]);
});
