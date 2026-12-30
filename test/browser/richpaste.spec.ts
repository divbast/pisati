// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { writer } from "./blogs.ts";
import { expect } from "./fixtures.ts";
import { editor, newRich, test } from "./richkit.ts";

test.use({ users: [writer] });

test("paste keeps bold from a style and discards the stylesheet", async ({ page }) => {
  await newRich(page);
  const area = editor(page);
  await area.focus();
  await area.evaluate((element) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData(
      "text/html",
      '<style>p {color: red}</style><p><span style="font-weight: bold">River</span></p>',
    );
    // Firefox creates its own empty transfer for a synthetic ClipboardEvent.
    const event = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(event, "clipboardData", { value: clipboardData });
    element.dispatchEvent(event);
  });
  await expect(area.locator("strong")).toHaveText("River");
  await expect(area.locator("style, [style]")).toHaveCount(0);
});
