// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { writer } from "./blogs.ts";
import { expect } from "./fixtures.ts";
import { editor, newRich, test } from "./richkit.ts";

test.use({ users: [writer] });

// Tiptap reads a bold font weight by itself, and ProseMirror drops a
// stylesheet. Only Pisati's cleaner reads a line through the text.
test("paste keeps struck text from a style and discards the stylesheet", async ({ page }) => {
  await newRich(page);
  const area = editor(page);
  await area.focus();
  await area.evaluate((element) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData(
      "text/html",
      '<style>p {color: red}</style><p><span style="text-decoration-line: line-through">River</span></p>',
    );
    // Firefox creates its own empty transfer for a synthetic ClipboardEvent.
    const event = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(event, "clipboardData", { value: clipboardData });
    element.dispatchEvent(event);
  });
  await expect(area.locator("s")).toHaveText("River");
  await expect(area.locator("style, [style]")).toHaveCount(0);
  await expect(page.locator("#text")).toHaveValue("~~River~~");
});

// The unit tests hand the editor whole words. Only a real browser shows
// what a contenteditable does with each key.
test("Markdown typed key by key becomes formatting, and is written as typed", async ({ page }) => {
  await newRich(page);
  const area = editor(page);
  await area.focus();
  await page.keyboard.type("# Rivers");
  await page.keyboard.press("Enter");
  await page.keyboard.type("**deep** water #thames ");
  await page.keyboard.press("Enter");
  await page.keyboard.type("- one");
  await expect(area.locator("h1")).toHaveText("Rivers");
  await expect(area.locator("strong")).toHaveText("deep");
  await expect(area.locator("li")).toHaveText("one");
  await expect(page.locator("#text")).toHaveValue("# Rivers\n\n**deep** water #thames\n\n- one");
});
