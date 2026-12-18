// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The admin panel in each browser: every page loads with no JavaScript
// error, and passes axe-core in the light theme and the dark; the
// keyboard alone goes from the overview to suspending a blog with a
// reason; and the writer's blogs page tells of each standing.

import type { ConsoleMessage, Page } from "@playwright/test";

import { panelPages, inOrder, panelUsers, setStanding, setUpPanel, tabTo } from "./admin.ts";
import { expect, expectNoAxeViolations, settle, test, themeCookie } from "./fixtures.ts";
import { nextKey } from "./focus.ts";
import { startLight } from "./looks.ts";

startLight();
test.describe.configure({ timeout: 180_000 });

test.use({ users: [panelUsers, { scope: "test" }] });

/** Collects the JavaScript errors and console errors page raises. */
function watchErrors(page: Page): string[] {
  const seen: string[] = [];
  page.on("pageerror", (error: Readonly<Error>) => {
    seen.push(`error: ${error.message}`);
  });
  page.on("console", (message: Readonly<ConsoleMessage>) => {
    if (message.type() === "error") {
      seen.push(`console: ${message.text()}`);
    }
  });
  return seen;
}

test("every page of the panel loads without a script error and passes axe, light and dark", async ({
  page,
  pisati,
  newContext,
  context,
  baseURL,
}) => {
  const panel = await setUpPanel(page, pisati, newContext);
  const seen = watchErrors(page);
  await inOrder(["light", "dark"], async (theme) => {
    await context.addCookies([{ name: themeCookie, value: theme, url: baseURL ?? "" }]);
    await inOrder(panelPages(panel), async ([name, path, heading]) => {
      await page.goto(path);
      await expect(page.getByRole("heading", { level: 1 }), `${name} in ${theme}`).toHaveText(
        heading,
      );
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await settle(page);
      await expectNoAxeViolations(page);
    });
  });
  expect(seen, "script errors").toEqual([]);
});

test("the keyboard alone goes from the overview to suspending a blog with a reason", async ({
  page,
  pisati,
  newContext,
  browserName,
}) => {
  await setUpPanel(page, pisati, newContext);
  const key = nextKey(browserName);
  await page.goto("/admin");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Overview");

  const nav = page.getByRole("navigation", { name: "Admin" });
  await tabTo(page, key, nav.getByRole("link", { name: "Blogs", exact: true }));
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL("/admin/blogs");

  await tabTo(page, key, page.getByRole("link", { name: "uma", exact: true }));
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL("/admin/blogs/uma");

  const reason = page.getByLabel("Reason for the writer (optional)");
  await tabTo(page, key, reason);
  await page.keyboard.type("Posts that break the site's rules.");
  await tabTo(page, key, page.getByRole("button", { name: "Suspend the blog" }));
  await page.keyboard.press("Enter");

  await expect(page).toHaveURL(/\/admin\/blogs\/uma\?/u);
  await expect(page.getByRole("status")).toHaveText("The blog's standing was changed.");
  await expect(page.getByText("Reason: Posts that break the site's rules.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Make normal again" })).toBeVisible();
});

test("the writer's blogs page tells of a hidden, a suspended and a lifted blog", async ({
  page,
  pisati,
  newContext,
}) => {
  const { uma } = await setUpPanel(page, pisati, newContext);
  const lines = uma.locator("main li p");
  await uma.goto("/blogs");
  await expect(uma.getByText(/^An admin of the site/u)).toHaveCount(0);

  await setStanding(page, "Hide the blog", "Not for the lists.");
  await uma.goto("/blogs");
  await expect(uma.getByText(/^An admin of the site has hidden this blog/u)).toBeVisible();
  await expect(uma.getByText("Reason: Not for the lists.")).toBeVisible();

  await setStanding(page, "Suspend the blog", "Posts that break the site's rules.");
  await uma.goto("/blogs");
  await expect(uma.getByText(/^An admin of the site has suspended this blog/u)).toBeVisible();
  await expect(uma.getByText("Reason: Posts that break the site's rules.")).toBeVisible();
  await expect(lines.filter({ hasText: "has hidden this blog" })).toHaveCount(0);

  await setStanding(page, "Make normal again");
  await uma.goto("/blogs");
  await expect(
    uma.getByText(/^An admin of the site made this blog normal again on /u),
  ).toBeVisible();
  await expect(uma.getByText(/^Reason: /u)).toHaveCount(0);
});
