// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A blog's import page in each browser: the form and the result of
// importing three files, one of them refused, load with no JavaScript
// error and pass axe-core, in the light theme and the dark, and the
// result lists each file, the two made with a link to edit each draft.

import { inOrder } from "./admin.ts";
import { signedInWriter, writer, writerName } from "./blogs.ts";
import { expect, expectNoAxeViolations, settle, test, themeCookie } from "./fixtures.ts";
import { watchErrors } from "./scripterrors.ts";
import { showTheme, startLight } from "./looks.ts";

startLight();
test.describe.configure({ timeout: 180_000 });

test.use({ users: [writer] });

test("the import form and its result, three files with one refused, pass axe, light and dark", async ({
  page,
  context,
  baseURL,
}) => {
  const { blog } = await signedInWriter(page);
  const seen = watchErrors(page);
  await inOrder(["light", "dark"] as const, async (theme) => {
    await context.addCookies([{ name: themeCookie, value: theme, url: baseURL ?? "" }]);
    await page.goto(`/blogs/${blog}/import`);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(`Import into "${writerName}"`);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await settle(page);
    await expectNoAxeViolations(page);
  });
  await context.addCookies([{ name: themeCookie, value: "light", url: baseURL ?? "" }]);
  await page.goto(`/blogs/${blog}/import`);
  await page.locator("#import-files").setInputFiles([
    { name: "first.md", mimeType: "text/markdown", buffer: Buffer.from("# First\n\nA draft.\n") },
    {
      name: "second.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("Second\n\nAnother draft.\n"),
    },
    { name: "picture.png", mimeType: "image/png", buffer: Buffer.from([0x89, 0x50, 0x4e, 0x47]) },
  ]);
  await page.getByRole("button", { name: "Import" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    `Import into "${writerName}": 2 made, 1 refused`,
  );
  const results = page
    .getByRole("list")
    .filter({ has: page.getByText("first.md") })
    .getByRole("listitem");
  await expect(results).toHaveCount(3);
  await expect(results.filter({ hasText: "first.md" })).toContainText("made");
  await expect(results.filter({ hasText: "second.txt" })).toContainText("made");
  await expect(results.filter({ hasText: "picture.png" })).toContainText("refused");
  await expect(page.getByRole("link", { name: "Edit draft" })).toHaveCount(2);
  await inOrder(["light", "dark"] as const, async (theme) => {
    await showTheme(page, theme);
    await settle(page);
    await expectNoAxeViolations(page);
  });
  expect(seen, "script errors").toEqual([]);
});
