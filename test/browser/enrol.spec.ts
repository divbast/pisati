// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Setting up how an account signs in, with axe-core on each page: a new
// account's password, typed twice, with its strength said as it is
// typed, then an authenticator app from its key, then its recovery
// codes; the sign-in with them, its code page and the page that says to
// start again; an applicant's waiting page; and another session of an
// account that proves the app one of its sessions set up. None has a
// baseline yet.

import type { BrowserContext, Page } from "@playwright/test";

import { giveCode, saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expect, expectNoAxeViolations, settle, test } from "./fixtures.ts";
import { totpCode } from "./totp.ts";
import { newcomer, user, type User } from "./users.ts";

/** The password the tests set and sign in with. */
const phrase = "a passphrase of some length";

const nina = newcomer("nina");
const pat = newcomer("pat", "pending");

// In the tuple form, value and options: Playwright reads a list whose
// second element is an object as that form, so a list of users is given
// in it.
test.use({ users: [[nina, pat, user("robin", phrase)], { scope: "test" }] });

/** Gives context someone's session that may only set its account up. */
async function enrolling(context: BrowserContext, url: string, someone: User): Promise<void> {
  // Over plain http, on loopback, the session cookie has no __Host- prefix.
  await context.addCookies([{ name: "pisati-sid", value: someone.enrolment, url }]);
}

/**
 * Sets the password on the enrolment page page shows, checking each of
 * its answers on the way: the strength line as the password is typed, and
 * both fields asked for again when they differ.
 */
async function setPassword(page: Page): Promise<void> {
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Set up how you sign in");
  await expect(page.getByRole("heading", { level: 2 })).toHaveText(
    "Use a password and an authenticator app",
  );
  // The fields found by their ids, not by their labels: in Playwright's
  // Firefox, a lookup by label on a page with a named region, beside
  // axe-core's run, crashes the page. axe-core checks their labels.
  const first = page.locator("#new-password");
  const again = page.locator("#new-password-again");
  const strength = page.locator("#new-password-strength");
  // The script has shown the line, empty.
  await expect(strength).not.toHaveAttribute("hidden");
  await settle(page);
  await expectNoAxeViolations(page);
  await first.fill("password");
  await expect(strength).toHaveText("Strength: very weak");
  await first.fill("k8#Qz!v2Lp@w9Rm$ and then some");
  await expect(strength).toHaveText("Strength: very strong");

  // Typed differently the second time, both are asked for again.
  await again.fill("k8#Qz!v2Lp@w9Rm$ and then less");
  await page.getByRole("button", { name: "Save password" }).click();
  await expect(page.getByRole("alert")).toHaveText("The two passwords are different.");
  await expect(first).toHaveValue("");
  await expect(again).toHaveValue("");

  await first.fill(phrase);
  await again.fill(phrase);
  await page.getByRole("button", { name: "Save password" }).click();
}

/**
 * Sets up the app on the TOTP page page shows, after a wrong code, which
 * the page refuses, then saves the codes after a finish without the box
 * ticked, which the page refuses too, and returns the key.
 */
async function setUpAppAndCodes(page: Page): Promise<string> {
  await expect(page).toHaveURL("/enrol/totp");
  await expect(page.getByRole("img", { name: "QR code for your authenticator app" })).toBeVisible();
  await settle(page);
  await expectNoAxeViolations(page);
  const shown = (await page.locator(".totp-key code").textContent()) ?? "";
  await page.getByLabel("Code", { exact: true }).fill(totpCode(shown, Date.now() + 3_600_000));
  await page.getByRole("button", { name: "Confirm" }).click();
  await expect(page.getByRole("alert")).toHaveText(
    "That code is wrong. Check that your phone's clock is right, and try the newest code.",
  );
  const key = await setUpApp(page);
  expect(key).toBe(shown);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Save your recovery codes");
  await expect(page.locator(".recovery-codes li")).toHaveCount(10);
  await settle(page);
  await expectNoAxeViolations(page);
  await page.getByRole("button", { name: "Finish" }).click();
  await expect(page.getByRole("alert")).toHaveText("Tick the box to say you've saved the codes.");
  await saveCodes(page);
  return key;
}

test("a new account sets a password and an app, saves its codes, and signs in with them", async ({
  context,
  page,
  pisati,
}) => {
  await enrolling(context, pisati.url, nina);
  await page.goto("/enrol");
  await setPassword(page);
  const key = await setUpAppAndCodes(page);
  await expect(page).toHaveURL("/account");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Sign-in and security");

  // Signed out, from the header, it signs in with the password and the
  // app's code.
  await page.getByRole("banner").getByRole("button", { name: "Sign out", exact: true }).click();
  await expect(page).toHaveURL("/");
  await signIn(page, "nina", phrase);
  await expect(page).toHaveURL("/login/code");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Enter your code");
  await settle(page);
  await expectNoAxeViolations(page);

  // A code sent once its step has gone says to start again.
  await context.clearCookies({ name: "pisati-flow" });
  await page.getByLabel("Code", { exact: true }).fill(totpCode(key, Date.now()));
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Start again");
  await settle(page);
  await expectNoAxeViolations(page);

  await signIn(page, "nina", phrase);
  await giveCode(page, key);
  await expect(page).toHaveURL("/account");
});

test("an applicant sets up how it signs in, and is told its application waits", async ({
  context,
  page,
  pisati,
}) => {
  await enrolling(context, pisati.url, pat);
  await page.goto("/enrol");
  await page.locator("#new-password").fill(phrase);
  await page.locator("#new-password-again").fill(phrase);
  await page.getByRole("button", { name: "Save password" }).click();
  await setUpApp(page);
  await saveCodes(page);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Your application is waiting");
  await expect(page.getByRole("button", { name: "Sign out" })).toHaveCount(0);
  await settle(page);
  await expectNoAxeViolations(page);
  await page.goto("/account");
  await expect(page).toHaveURL("/login?next=%2Faccount");
});

test("another session of an account proves the app one of its sessions set up", async ({
  browser,
  page,
  pisati,
}) => {
  await signIn(page, "robin", phrase);
  await expect(page).toHaveURL("/enrol");
  const other = await browser.newContext({ baseURL: pisati.url });
  try {
    const second = await other.newPage();
    await signIn(second, "robin", phrase);
    await expect(second).toHaveURL("/enrol");

    await page.getByRole("link", { name: "Set up an authenticator app" }).click();
    const key = await setUpApp(page, phrase);
    await saveCodes(page);
    await expect(page).toHaveURL("/account");

    await second.goto("/enrol");
    await expect(second.getByRole("heading", { level: 1 })).toHaveText("Confirm it's you");
    await settle(second);
    await expectNoAxeViolations(second);
    await second.getByLabel("Code", { exact: true }).fill(totpCode(key, Date.now() + 3_600_000));
    await second.getByRole("button", { name: "Confirm" }).click();
    await expect(second.getByRole("alert")).toHaveText("That isn't right. Check it and try again.");
    await second.getByLabel("Code", { exact: true }).fill(totpCode(key, Date.now()));
    await second.getByRole("button", { name: "Confirm" }).click();
    await expect(second).toHaveURL("/account");
  } finally {
    await other.close();
  }
});
