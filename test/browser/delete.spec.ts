// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The export of an account's data and the account's deletion, with
// axe-core on each page: the export downloaded as its zip from the
// security page's link; the delete page, which offers the export first,
// refuses a name that is not the account's, and deletes the account for
// its name in another case; after which the account no longer signs in.
// None has a baseline yet.

import type { Page } from "@playwright/test";

import { saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expect, expectNoAxeViolations, settle, test } from "./fixtures.ts";
import { user } from "./users.ts";

/** The password uma signs in with. */
const phrase = "a passphrase of some length";

test.use({ users: [user("uma", phrase)] });

/** Signs uma in and sets up her app from the enrolment page. */
async function enrolled(page: Page): Promise<void> {
  await signIn(page, "uma", phrase);
  await expect(page).toHaveURL("/enrol");
  await page.getByRole("link", { name: "Set up an authenticator app" }).click();
  await setUpApp(page, phrase);
  await saveCodes(page);
  await expect(page).toHaveURL("/account");
}

test("the account's data is exported, then the account is deleted at once", async ({ page }) => {
  await enrolled(page);

  await page.getByRole("link", { name: "Export your data" }).click();
  await expect(page).toHaveURL("/account/export");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Export your data");
  await settle(page);
  await expectNoAxeViolations(page);
  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Download" }).click();
  expect((await download).suggestedFilename()).toMatch(/^pisati-uma-\d{8}\.zip$/u);

  await page.goto("/account");
  await page.getByRole("link", { name: "Delete your account" }).click();
  await expect(page).toHaveURL("/account/delete");
  await expect(page.getByRole("link", { name: "Export your data first" })).toHaveAttribute(
    "href",
    "/account/export",
  );
  await settle(page);
  await expectNoAxeViolations(page);

  await page.getByLabel("Type your username to confirm").fill("bob");
  await page.getByRole("button", { name: "Delete my account" }).click();
  await expect(page.getByRole("alert")).toHaveText("That isn't your username.");
  await settle(page);
  await expectNoAxeViolations(page);

  await page.getByLabel("Type your username to confirm").fill("UMA");
  await page.getByRole("button", { name: "Delete my account" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Your account is deleted");
  await expect(page.getByText("Everything in it is gone.")).toBeVisible();
  await expect(page.getByRole("banner").getByRole("button", { name: "Sign out" })).toHaveCount(0);
  await settle(page);
  await expectNoAxeViolations(page);

  await signIn(page, "uma", phrase);
  await expect(page.getByRole("alert")).toHaveText("The username or password is wrong.");
});
