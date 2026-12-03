// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The sign-in and security page's changes, with axe-core on each page: a
// password changed, with the current one confirmed and the new one's
// strength said as it is typed, then the offer to sign out everywhere
// else; the page that asks a session to confirm it is its user, and the
// step-up it takes; and a new set of recovery codes, shown until saved.
// None has a baseline yet.

import { setTimeout as sleep } from "node:timers/promises";

import type { Page } from "@playwright/test";

import { saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expect, expectNoAxeViolations, settle, test } from "./fixtures.ts";
import { signOut } from "./journeys.ts";
import { clickAndLoad } from "./navigation.ts";
import { totpCode } from "./totp.ts";
import { user } from "./users.ts";

/** The password uma signs in with, and the one she changes it to. */
const phrase = "a passphrase of some length";
const next = "another passphrase, longer still";

test.use({ users: [user("uma", phrase)] });

/**
 * Waits out the last seconds of a TOTP step, as setUpApp does, so that a
 * code read now still passes when it reaches the server.
 */
async function freshStep(): Promise<void> {
  const left = 30_000 - (Date.now() % 30_000);
  if (left < 5_000) {
    await sleep(left + 100);
  }
}

/** Signs uma in and sets up her app from the enrolment page; returns its key. */
async function enrolled(page: Page): Promise<string> {
  await signIn(page, "uma", phrase);
  await expect(page).toHaveURL("/enrol");
  await page.getByRole("link", { name: "Set up an authenticator app" }).click();
  const key = await setUpApp(page, phrase);
  await saveCodes(page);
  await expect(page).toHaveURL("/account");
  return key;
}

test("the account's page changes the password, then offers to sign out everywhere else", async ({
  page,
}) => {
  await enrolled(page);
  await settle(page);
  await expectNoAxeViolations(page);

  // Fields found by id, as enrol.spec.ts finds them beside axe-core.
  await page.locator("#change-password-current").fill(phrase);
  await page.locator("#new-password").fill(next);
  await expect(page.locator("#new-password-strength")).toBeVisible();
  await page.locator("#new-password-again").fill(`${next}!`);
  await page.getByRole("button", { name: "Change password" }).click();
  await expect(page.getByRole("alert")).toHaveText("The two passwords are different.");

  await page.locator("#change-password-current").fill(phrase);
  await page.locator("#new-password").fill(next);
  await page.locator("#new-password-again").fill(next);
  await page.getByRole("button", { name: "Change password" }).click();
  await expect(page).toHaveURL("/account?changed");
  await expect(
    page.getByText("Your sign-in methods changed. Sign out everywhere else too?"),
  ).toBeVisible();
  await settle(page);
  await expectNoAxeViolations(page);

  // Signed out, the old password is wrong, and the new one signs in.
  await signOut(page);
  await signIn(page, "uma", phrase);
  await expect(page.getByRole("alert")).toHaveText("The username or password is wrong.");
  await signIn(page, "uma", next);
  await expect(page).toHaveURL("/login/code");
});

test("the confirm page steps a session up, and sends it back to its page", async ({ page }) => {
  const key = await enrolled(page);
  await page.goto("/account/confirm?next=%2Faccount");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Confirm it's you");
  await settle(page);
  await expectNoAxeViolations(page);

  await page.locator("#confirm-password").fill(`${phrase}!`);
  await page.locator("#confirm-code").fill("000000");
  await page.getByRole("button", { name: "Confirm" }).click();
  await expect(page.getByRole("alert")).toHaveText("That password or code is wrong.");
  await settle(page);
  await expectNoAxeViolations(page);

  await freshStep();
  await page.locator("#confirm-password").fill(phrase);
  await page.locator("#confirm-code").fill(totpCode(key, Date.now()));
  await page.getByRole("button", { name: "Confirm" }).click();
  await expect(page).toHaveURL("/account");
});

test("a new set of recovery codes shows until it is saved", async ({ page }) => {
  await enrolled(page);
  await page.locator("#new-codes-current").fill(phrase);
  await clickAndLoad(page, page.getByRole("button", { name: "Make new codes" }));
  await expect(page).toHaveURL("/account/recovery-codes");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Save your recovery codes");
  const shown = await page.locator(".recovery-codes code").allTextContents();
  expect(shown).toHaveLength(10);
  await page.reload();
  expect(await page.locator(".recovery-codes code").allTextContents()).toEqual(shown);
  await settle(page);
  await expectNoAxeViolations(page);
  await saveCodes(page);
  await expect(page).toHaveURL("/account?changed");
  await expect(page.getByText("10 codes left")).toBeVisible();
});
