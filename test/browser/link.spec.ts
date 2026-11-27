// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A one-time link that pisati user create prints, beside the pisati serve
// that runs, with axe-core on its page: showing the page spends nothing;
// its button sends the browser to set up how the account signs in; the
// set-up's finish ends that session and sends the browser to sign in,
// where the password and the app's code sign in; and the link, used,
// says it no longer works. None has a baseline yet.

import { giveCode, saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expect, expectNoAxeViolations, settle, test } from "./fixtures.ts";

/** The password the test sets and signs in with. */
const phrase = "a passphrase for the one-time link";

/** The URL pisati user create prints at the end of its one line. */
const printed = /: (\S+\/link\/[\w-]{43})\n$/u;

test("a link from pisati user create sets up the account, and the browser then signs in", async ({
  page,
  pisati,
}) => {
  const made = await pisati.run(["user", "create", "lior"]);
  expect(made.code, made.said).toBe(0);
  const link = printed.exec(made.stdout)?.[1] ?? "";
  expect(link.startsWith(`${pisati.url}/link/`), made.stdout).toBe(true);
  const path = new URL(link).pathname;

  await page.goto(path);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Set up sign-in for lior");
  await expect(
    page.getByText("This link works once. Continue to set up how you sign in."),
  ).toBeVisible();
  await settle(page);
  await expectNoAxeViolations(page);
  // Shown again, as a chat's preview would show it first, it still works.
  await page.reload();
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page).toHaveURL("/enrol");

  // Found by their ids, as the fields of enrol.spec.ts are.
  await page.locator("#new-password").fill(phrase);
  await page.locator("#new-password-again").fill(phrase);
  await page.getByRole("button", { name: "Save password" }).click();
  await expect(page).toHaveURL("/enrol/totp");
  const key = await setUpApp(page);
  await saveCodes(page);
  // The link signs no one in: the browser signs in with what it set up.
  await expect(page).toHaveURL("/login");
  await signIn(page, "lior", phrase);
  await giveCode(page, key);
  await expect(page).toHaveURL("/account");

  await page.goto(path);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("This link doesn't work");
  await settle(page);
  await expectNoAxeViolations(page);
});
