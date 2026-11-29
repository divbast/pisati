// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// After a sign-in with a recovery code, the enrolment page's passkey asks
// for the account's current password, as the app's set-up does. In
// Chromium alone, with its virtual authenticator, on a Pisati served at
// localhost, as a passkey's ceremony needs a domain name. It has no
// baseline.

import { virtualAuthenticator } from "./authenticator.ts";
import { saveCodes, setUpApp } from "./enrolment.ts";
import { expect, expectNoAxeViolations, settle, test } from "./fixtures.ts";
import { savePassword, signOut } from "./journeys.ts";
import { newcomer } from "./users.ts";

const rhea = newcomer("rhea");
const phrase = "a passphrase before the recovery";

test.use({ host: "localhost", users: [[rhea], { scope: "test" }] });

test("after a recovery, a passkey asks for the password, as the app does", async ({
  page,
  context,
  pisati,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "only Chromium has a virtual authenticator");
  await virtualAuthenticator(page);
  await context.addCookies([{ name: "pisati-sid", value: rhea.enrolment, url: pisati.url }]);
  await page.goto("/enrol");
  await savePassword(page, phrase);
  await setUpApp(page);
  const code = (await page.locator(".recovery-codes code").first().textContent()) ?? "";
  await saveCodes(page);
  await expect(page).toHaveURL("/account");
  await signOut(page);

  await page.goto("/login");
  await page.getByLabel("Username").fill(rhea.username);
  await page.getByLabel("Password").fill(phrase);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await page.getByLabel("Code", { exact: true }).fill(code);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Set up a new second step");
  const passkey = page.locator('form[action="/enrol/passkey"]');
  await expect(passkey.getByLabel("Password")).toBeVisible();
  await settle(page);
  await expectNoAxeViolations(page);
  await passkey.getByLabel("Password").fill(phrase);
  await passkey.getByRole("button", { name: "Create a passkey" }).click();
  await expect(page).toHaveURL("/enrol/recovery-codes");
});
