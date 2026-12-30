// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pages of an account signed in, each in both themes, at a desktop's
// width and a phone's, with axe-core and the platform's baselines
// (looks.ts): the sign-in and security page with two sessions, its
// security log and both notices that name a browser, the change of
// password's fields filled and its strength line at rest; the step-up;
// and the export, delete and deleted pages.

import type { BrowserContext, Page } from "@playwright/test";

import { giveCode, signIn } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { elsewhere, enrolled, phrase } from "./journeys.ts";
import { expectEveryLook, startLight, typeNewPassword } from "./looks.ts";
import { totpCode } from "./totp.ts";
import { user } from "./users.ts";

startLight();
test.describe.configure({ timeout: 120_000 });

test.use({ users: [user("uma", phrase)] });

/**
 * Another browser's sign-in of uma, whose password is right, left at the
 * second step: then this one, page, signs out everywhere else, which
 * ends it, and the account gets the notice that its password was given
 * without the code. Then a third browser signs in with the app's code
 * from key, new to the account, which gets the notice of a new browser.
 */
async function noticesAndSessions(
  page: Page,
  open: () => Promise<BrowserContext>,
  key: string,
): Promise<void> {
  await elsewhere(open, async (second) => {
    await signIn(second, "uma", phrase);
    await expect(second).toHaveURL("/login/code");
    await page.getByRole("button", { name: "Sign out everywhere else" }).click();
    await expect(page).toHaveURL(/\/account/u);
  });
  await elsewhere(open, async (third) => {
    await signIn(third, "uma", phrase);
    await giveCode(third, key);
    await expect(third).toHaveURL("/account");
  });
  await page.goto("/account");
}

test("the sign-in and security page, with its sessions, log and notices", async ({
  newContext,
  page,
}) => {
  const { key } = await enrolled(page, "uma");
  await noticesAndSessions(page, newContext, key);
  await expect(page.locator("#editor-pad")).toBeChecked();
  await expect(page.getByText(/^Someone gave your password on /u)).toBeVisible();
  await expect(page.getByText(/^New sign-in on /u)).toBeVisible();
  // This browser's session first, though the third was used since.
  const sessions = page
    .locator('section[aria-labelledby="sessions-heading"]')
    .getByRole("listitem");
  await expect(sessions).toHaveCount(2);
  await expect(sessions.first()).toHaveAttribute("aria-current", "true");
  const next = "another passphrase, longer still";
  await typeNewPassword(page, next);
  await expectEveryLook(page, "security", {
    retheme: { again: (again) => typeNewPassword(again, next) },
  });
});

/** Signs uma in on page, sets her app up, and steps up through the confirm page. */
async function steppedUp(page: Page): Promise<void> {
  const { key } = await enrolled(page, "uma");
  await page.goto("/account/confirm?next=%2Faccount%2Fexport");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Confirm it's you");
  await expectEveryLook(page, "step-up");
  await page.locator("#confirm-password").fill(phrase);
  await page.locator("#confirm-code").fill(totpCode(key, Date.now()));
  await page.getByRole("button", { name: "Confirm" }).click();
  await expect(page).toHaveURL("/account/export");
}

test("the step-up, and the export, delete and deleted pages", async ({ page }) => {
  await steppedUp(page);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Export your data");
  await expectEveryLook(page, "export");
  await page.goto("/account/delete");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Delete your account");
  await expectEveryLook(page, "delete");
  await page.getByLabel("Type your username to confirm").fill("uma");
  await page.getByRole("button", { name: "Delete my account" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Your account is deleted");
  await expectEveryLook(page, "deleted");
});
