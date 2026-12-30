// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Page } from "@playwright/test";

import { drawMaths, writer } from "./blogs.ts";
import { expect } from "./fixtures.ts";
import { nextKey } from "./focus.ts";
import { command, editor, newRich, riverPicture, servePicture, test } from "./richkit.ts";

test.use({ users: [writer] });

test("one toolbar stop, arrow navigation, bold and Escape then Tab", async ({
  page,
  browserName,
}) => {
  await newRich(page);
  await page.locator("#post-title").focus();
  await page.keyboard.press(nextKey(browserName));
  await expect(command(page, "bold")).toBeFocused();
  await page.keyboard.press("ArrowRight");
  await expect(command(page, "italic")).toBeFocused();
  await page.keyboard.press(nextKey(browserName));
  await expect(editor(page)).toBeFocused();
  await page.keyboard.press("ControlOrMeta+b");
  await page.keyboard.insertText("Water");
  await expect(editor(page).locator("strong")).toHaveText("Water");
  await page.keyboard.press("Escape");
  await page.keyboard.press(nextKey(browserName));
  await expect(page.locator("#blog")).toBeFocused();
});

test("a writer uses the link, image and table panels by keyboard", async ({
  page,
  browserName,
}) => {
  await newRich(page);
  const tab = nextKey(browserName);
  const area = editor(page);
  await area.focus();
  await page.keyboard.press("ControlOrMeta+k");
  const dialog = page.getByRole("dialog");
  const address = dialog.locator('[data-rich-field="href"]');
  await expect(address).toBeFocused();
  await page.keyboard.insertText("ftp://e.example");
  await page.keyboard.press("Enter");
  await expectProblem(
    page,
    "href",
    "Use a relative address or an HTTP, HTTPS, mailto, Gopher, or Gemini link.",
  );
  await page.keyboard.press("ControlOrMeta+a");
  await page.keyboard.insertText("https://e.example");
  await expect(dialog.getByRole("alert")).toBeHidden();
  await page.keyboard.press(tab);
  await page.keyboard.press(tab);
  await page.keyboard.press("Enter");
  await expect(area.locator("a")).toHaveText("https://e.example");
  await page.keyboard.press("Shift+" + tab);
  await expect(command(page, "bold")).toBeFocused();
  await moveToCommand(page, "image");
  await page.keyboard.press("Enter");
  await useImagePanel(page, tab);
  await expect(dialog).toBeHidden();
  await page.keyboard.press("Shift+" + tab);
  await moveToCommand(page, "table");
  await page.keyboard.press("Enter");
  const columns = dialog.locator('[data-rich-field="columns"]');
  await expect(columns).toBeFocused();
  await requireCount(page, "columns");
  await requireCount(page, "rows");
  await columns.focus();
  await page.keyboard.press(tab);
  await page.keyboard.press(tab);
  await page.keyboard.press("Enter");
  await expect(area.locator("table")).toBeVisible();
  await expect(dialog).toBeHidden();
});

async function useImagePanel(page: Page, tab: string): Promise<void> {
  const dialog = page.getByRole("dialog");
  await expect(dialog.locator('[data-rich-field="src"]')).toBeFocused();
  await page.keyboard.insertText("http://pictures.example/water");
  await page.keyboard.press(tab);
  await page.keyboard.press(tab);
  await page.keyboard.press(tab);
  await page.keyboard.press("Enter");
  await expectProblem(page, "src", "Enter an HTTPS image address.");
  await servePicture(page);
  await page.keyboard.press("ControlOrMeta+a");
  await page.keyboard.insertText(riverPicture);
  await expect(dialog.getByRole("alert")).toBeHidden();
  await page.keyboard.press(tab);
  await page.keyboard.insertText("River");
  await page.keyboard.press("Enter");
  await expect(editor(page).getByRole("img", { name: "River" })).toBeVisible();
}

/** Traverse at most one complete toolbar, starting on any enabled button. */
async function moveToCommand(page: Page, action: string): Promise<void> {
  const button = command(page, action);
  const move = async (remaining: number): Promise<void> => {
    if (remaining === 0 || (await button.evaluate((element) => element === document.activeElement)))
      return;
    await page.keyboard.press("ArrowRight");
    await move(remaining - 1);
  };
  await move(await page.getByRole("toolbar").getByRole("button").count());
  await expect(button).toBeFocused();
}

test("a writer opens toolbar menus, chooses a heading and dismisses More", async ({
  page,
  browserName,
}) => {
  await newRich(page);
  await page.locator("#post-title").focus();
  await page.keyboard.press(nextKey(browserName));
  await moveToCommand(page, "heading");
  await page.keyboard.press("Enter");
  await expect(command(page, "heading-0")).toBeFocused();
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("Enter");
  await expect(editor(page).locator("h1")).toBeVisible();
  await page.keyboard.press("Shift+" + nextKey(browserName));
  await moveToCommand(page, "more");
  await page.keyboard.press("Enter");
  await expect(command(page, "code-block")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("menu")).toBeHidden();
  await expect(command(page, "more")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(command(page, "more")).toHaveAttribute("aria-expanded", "true");
  // Reopening the post without light dismissal must also close old controls.
  await page.locator("#blog").dispatchEvent("change");
  await expect(page.getByRole("menu")).toBeHidden();
  await expect(command(page, "more")).toHaveAttribute("aria-expanded", "false");
});

test("the formula field accepts TeX and returns focus by keyboard", async ({
  page,
  browserName,
}) => {
  const blog = await newRich(page);
  await drawMaths(page, blog);
  await page.goto(`/blogs/${blog}/write`);
  await expect(editor(page)).toBeVisible();
  await page.locator("#post-title").focus();
  await page.keyboard.press(nextKey(browserName));
  await moveToCommand(page, "maths");
  await page.keyboard.press("Enter");
  const tex = editor(page).getByRole("textbox", { name: "TeX" });
  await expect(tex).toBeFocused();
  await page.keyboard.insertText("z");
  await expect(editor(page).locator("math mi")).toHaveText("z");
  await page.keyboard.press("Escape");
  await expect(editor(page)).toBeFocused();
});

async function requireCount(page: Page, name: string): Promise<void> {
  const dialog = page.getByRole("dialog");
  const count = dialog.locator(`[data-rich-field="${name}"]`);
  const before = await count.inputValue();
  await count.fill("");
  await count.press("Enter");
  await expect(count).toBeFocused();
  await expect(count).toHaveJSProperty("required", true);
  expect(
    await count.evaluate((input: unknown) =>
      input instanceof HTMLInputElement ? input.validationMessage : "",
    ),
  ).not.toBe("");
  await count.fill(before);
}

async function expectProblem(page: Page, name: string, words: string): Promise<void> {
  const dialog = page.getByRole("dialog");
  const field = dialog.locator(`[data-rich-field="${name}"]`);
  await expect(field).toBeFocused();
  await expect(field).toHaveAttribute("aria-invalid", "true");
  await expect(dialog.getByRole("alert")).toBeVisible();
  await expect(dialog.getByRole("alert")).toHaveText(words);
  await expect(field).toHaveAccessibleDescription(words);
}
