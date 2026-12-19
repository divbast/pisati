// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pages of the account's API tokens in each browser: the list, the
// form that makes a token and the page that shows it once load with no
// JavaScript error and pass axe-core, in the light theme and the dark;
// the shown page's looks (looks.ts), its token and end date hidden, as
// they are new on each run; and the keyboard alone goes from the account
// page to a made token and to revoking it.

import type { Page } from "@playwright/test";

import { inOrder, tabTo } from "./admin.ts";
import { signedInWriter, writer } from "./blogs.ts";
import { expect, expectNoAxeViolations, settle, test, themeCookie } from "./fixtures.ts";
import { watchErrors } from "./scripterrors.ts";
import { nextKey } from "./focus.ts";
import { expectEveryLook, showTheme, startLight } from "./looks.ts";

startLight();
test.describe.configure({ timeout: 180_000 });

test.use({ users: [writer] });

/** Makes a token named name that may read, on the form's page, and leaves page on the page that shows it. */
async function makeToken(page: Page, name: string): Promise<void> {
  await page.goto("/account/tokens/new");
  await page.getByLabel("Name", { exact: true }).fill(name);
  await page.locator("#token-scope-read").check();
  await page.getByRole("button", { name: "Make token" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Your new token");
}

test("the token pages load without a script error and pass axe, light and dark", async ({
  page,
  context,
  baseURL,
}) => {
  await signedInWriter(page);
  const seen = watchErrors(page);
  await inOrder(["light", "dark"] as const, async (theme) => {
    await context.addCookies([{ name: themeCookie, value: theme, url: baseURL ?? "" }]);
    await inOrder(
      [
        ["/account/tokens", "Tokens"],
        ["/account/tokens/new", "New token"],
      ] as const,
      async ([path, heading]) => {
        await page.goto(path);
        await expect(page.getByRole("heading", { level: 1 }), `${path} in ${theme}`).toHaveText(
          heading,
        );
        await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
        await settle(page);
        await expectNoAxeViolations(page);
      },
    );
  });
  await context.addCookies([{ name: themeCookie, value: "light", url: baseURL ?? "" }]);
  await makeToken(page, "backup script");
  await inOrder(["light", "dark"] as const, async (theme) => {
    await showTheme(page, theme);
    await settle(page);
    await expectNoAxeViolations(page);
  });
  await page.goto("/account/tokens");
  await expect(page.getByText("backup script")).toBeVisible();
  await settle(page);
  await expectNoAxeViolations(page);
  expect(seen, "script errors").toEqual([]);
});

test("the page that shows a new token, once", async ({ page }) => {
  await signedInWriter(page);
  await makeToken(page, "backup script");
  const token = page.locator("#new-token");
  await expect(token).toHaveAttribute("readonly", "");
  await expect(token).not.toHaveValue("");
  // The token and the day it ends are new on each run, and shown once: a
  // reload would make another.
  await expectEveryLook(page, "token-shown", {
    masked: [token, page.getByText(/^Ends on /u)],
  });
});

test("the keyboard alone goes from the account page to a made token and revokes it", async ({
  page,
  browserName,
}) => {
  await signedInWriter(page);
  await page.goto("/account");
  const key = nextKey(browserName);
  await tabTo(page, key, page.getByRole("link", { name: "Tokens", exact: true }));
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL("/account/tokens");

  await tabTo(page, key, page.getByRole("link", { name: "New token", exact: true }));
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL("/account/tokens/new");

  await tabTo(page, key, page.locator("#token-name"));
  await page.keyboard.type("backup script");
  await tabTo(page, key, page.locator("#token-scope-read"));
  await page.keyboard.press("Space");
  await expect(page.locator("#token-scope-read")).toBeChecked();
  await tabTo(page, key, page.getByRole("button", { name: "Make token" }));
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Your new token");

  await tabTo(page, key, page.getByRole("link", { name: "Back to tokens" }));
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL("/account/tokens");
  await expect(page.getByText("backup script")).toBeVisible();

  await tabTo(page, key, page.getByRole("button", { name: "Revoke" }));
  await page.keyboard.press("Enter");
  await expect(page.getByText(/^revoked /u)).toBeVisible();
  await expect(page.getByRole("button", { name: "Revoke" })).toHaveCount(0);
});
