// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Each form's answer to what is wrong with it, as WCAG 2.2's SC 3.3.1
// asks (fielderror.ts): the field at fault is marked invalid, and the
// text that says what is wrong sits beside it and describes it; the other
// fields are not marked. The setup form's is checked in setup.spec.ts;
// the forms that remove the password and the app, which only an account
// with a passkey reaches, in Chromium alone, which can make one.
// Fields are found by their ids, as enrol.spec.ts finds them beside
// axe-core. No answer here has a baseline.

import type { Page } from "@playwright/test";

import { virtualAuthenticator } from "./authenticator.ts";
import { giveCode, saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expectAtFault, expectNotAtFault } from "./fielderror.ts";
import { expect, test } from "./fixtures.ts";
import { appThenPasskey, elsewhere, enrolled, phrase, signOut } from "./journeys.ts";
import { clickAndLoad } from "./navigation.ts";
import { totpCode } from "./totp.ts";
import { newcomer, user } from "./users.ts";

/** A code the app shows an hour from now, which is wrong now. */
function wrongCode(key: string): string {
  return totpCode(key, Date.now() + 3_600_000);
}

/** Sends the form of the button named name on page. */
async function send(page: Page, name: string): Promise<void> {
  await clickAndLoad(page, page.getByRole("button", { name, exact: true }));
}

/** What the forms that ask for the current password say of a wrong one. */
const wrongCurrent = "That password or code is wrong.";

/** A new password long enough. */
const longer = "another passphrase, longer still";

/** The same with one letter less, as it is typed again wrongly. */
const longerLess = longer.slice(1);

/**
 * Fills the form that changes the password on page with current, and
 * the new password typed as first, then as again, and sends it.
 */
async function changePassword(
  page: Page,
  current: string,
  first: string,
  again: string,
): Promise<void> {
  await page.locator("#change-password-current").fill(current);
  await page.locator("#new-password").fill(first);
  await page.locator("#new-password-again").fill(again);
  await send(page, "Change password");
}

/**
 * The security page's forms on page, each sent wrong once: three wrong
 * current passwords in all, fewer than the throttle lets through. The
 * forms that remove the password or the app are left out: this account's
 * rules refuse either removal before its current password is checked.
 */
async function securityForms(page: Page): Promise<void> {
  const current = page.locator("#change-password-current");
  const first = page.locator("#new-password");
  const again = page.locator("#new-password-again");
  await changePassword(page, `${phrase}!`, longer, longer);
  await expectAtFault([current], wrongCurrent);
  await expectNotAtFault([first, again]);
  await changePassword(page, phrase, longer, longerLess);
  await expectAtFault([again], "The two passwords are different.");
  await expectNotAtFault([current, first]);
  await changePassword(page, phrase, "too short", "too short");
  await expectAtFault([first], "Use at least 15 characters.");
  await page.locator("#set-up-totp-current").fill(`${phrase}!`);
  await send(page, "Set up");
  await expectAtFault([page.locator("#set-up-totp-current")], wrongCurrent);
  await page.locator("#new-codes-current").fill(`${phrase}!`);
  await send(page, "Make new codes");
  await expectAtFault([page.locator("#new-codes-current")], wrongCurrent);
}

test.describe("with uma, who signs in with a password", () => {
  test.use({ users: [user("uma", phrase)] });

  test("the sign-in form and its second step say which field was wrong", async ({ page }) => {
    await signIn(page, "uma", `${phrase}!`);
    await expectAtFault(
      [page.locator("#username"), page.locator("#password")],
      "The username or password is wrong.",
    );
    const { key } = await enrolled(page, "uma");
    await signOut(page);
    await signIn(page, "uma", phrase);
    await expect(page).toHaveURL("/login/code");
    await page.locator("#code").fill("not a code");
    await send(page, "Sign in");
    await expectAtFault([page.locator("#code")], "Something you entered isn't in the right form.");
    await page.locator("#code").fill(wrongCode(key));
    await send(page, "Sign in");
    await expectAtFault([page.locator("#code")], "That code is wrong. You have 4 more tries.");
    await giveCode(page, key);
    await expect(page).toHaveURL("/account");
  });

  test("the step-up form says both of its fields may be wrong", async ({ page }) => {
    await enrolled(page, "uma");
    await page.goto("/account/confirm?next=%2Faccount");
    await page.locator("#confirm-password").fill(`${phrase}!`);
    await page.locator("#confirm-code").fill("000000");
    await send(page, "Confirm");
    await expectAtFault(
      [page.locator("#confirm-password"), page.locator("#confirm-code")],
      wrongCurrent,
    );
  });

  test("each form of the security page says which of its fields was wrong", async ({ page }) => {
    await enrolled(page, "uma");
    await securityForms(page);
  });

  test("the delete page says the name typed is not the account's", async ({ page }) => {
    await enrolled(page, "uma");
    await page.goto("/account/delete");
    await page.locator("#delete-username").fill("bob");
    await send(page, "Delete my account");
    await expectAtFault([page.locator("#delete-username")], "That isn't your username.");
  });
});

const nina = newcomer("nina");

/**
 * The enrolment's password form on page, sent with a password too short,
 * then two that differ, then phrase twice.
 */
async function passwordForm(page: Page): Promise<void> {
  const [first, again] = [page.locator("#new-password"), page.locator("#new-password-again")];
  await first.fill("too short");
  await again.fill("too short");
  await send(page, "Save password");
  await expectAtFault([first], "Use at least 15 characters.");
  await expectNotAtFault([again]);
  await first.fill(phrase);
  await again.fill(`${phrase}!`);
  await send(page, "Save password");
  await expectAtFault([again], "The two passwords are different.");
  await expectNotAtFault([first]);
  await first.fill(phrase);
  await again.fill(phrase);
  await send(page, "Save password");
}

/** The app's page on page, sent a wrong code, then the codes' page, sent unticked. */
async function appAndCodes(page: Page): Promise<void> {
  await expect(page).toHaveURL("/enrol/totp");
  const key = (await page.locator(".totp-key code").textContent()) ?? "";
  await page.locator("#code").fill(wrongCode(key));
  await send(page, "Confirm");
  await expectAtFault(
    [page.locator("#code")],
    "That code is wrong. Check that your phone's clock is right, and try the newest code.",
  );
  await setUpApp(page);
  await send(page, "Finish");
  await expectAtFault(
    [page.locator("#codes-saved")],
    "Tick the box to say you've saved the codes.",
  );
  await saveCodes(page);
  await expect(page).toHaveURL("/account");
}

/**
 * robin's app set up on page with a wrong current password first, then
 * the proof second, robin's other session, asks for, sent a wrong code.
 */
async function appThenProof(page: Page, second: Page): Promise<void> {
  await page.getByRole("link", { name: "Set up an authenticator app" }).click();
  const key = (await page.locator(".totp-key code").textContent()) ?? "";
  await page.locator("#current-password").fill(`${phrase}!`);
  await page.locator("#code").fill(totpCode(key, Date.now()));
  await send(page, "Confirm");
  await expectAtFault([page.locator("#current-password")], wrongCurrent);
  await expectNotAtFault([page.locator("#code")]);
  await setUpApp(page, phrase);
  await saveCodes(page);
  await second.goto("/enrol");
  await second.locator("#code").fill(wrongCode(key));
  await send(second, "Confirm");
  await expectAtFault([second.locator("#code")], "That isn't right. Check it and try again.");
}

test.describe("with a new account and robin, who signs in with a password", () => {
  test.use({ users: [[nina, user("robin", phrase)], { scope: "test" }] });

  test("the enrolment's forms say which field was wrong", async ({ context, page, pisati }) => {
    await context.addCookies([{ name: "pisati-sid", value: nina.enrolment, url: pisati.url }]);
    await page.goto("/enrol");
    await passwordForm(page);
    await appAndCodes(page);
  });

  test("the app's set-up and another session's proof say which field was wrong", async ({
    newContext,
    page,
  }) => {
    await signIn(page, "robin", phrase);
    await elsewhere(newContext, async (second) => {
      await signIn(second, "robin", phrase);
      await expect(second).toHaveURL("/enrol");
      await appThenProof(page, second);
    });
  });
});

test("a sign-up's username says what is wrong with it beside it", async ({ page, pisati }) => {
  const set = await pisati.run(["settings", "set", "signup-mode", "open"]);
  expect(set.code, set.said).toBe(0);
  await page.goto("/signup");
  await page.locator("#username").fill("admin");
  await send(page, "Continue");
  await expectAtFault([page.locator("#username")], "That username is reserved. Choose another.");
});

/**
 * The removal forms on page, for an account with a password, an app and a
 * passkey: a wrong current password on the password's removal; then, the
 * password removed, a wrong code on the app's removal, which now asks for
 * the app's code, from key.
 */
async function removalForms(page: Page, key: string): Promise<void> {
  await page.locator("#remove-password-current").fill(`${phrase}!`);
  await send(page, "Remove password");
  await expectAtFault([page.locator("#remove-password-current")], wrongCurrent);
  await page.locator("#remove-password-current").fill(phrase);
  await send(page, "Remove password");
  await expect(page).toHaveURL("/account?changed");
  await page.locator("#remove-totp-current").fill(wrongCode(key));
  await clickAndLoad(page, page.locator("form:has(#remove-totp-current)").getByRole("button"));
  await expectAtFault([page.locator("#remove-totp-current")], wrongCurrent);
}

test.describe("at localhost, with a passkey", () => {
  const robin = newcomer("robin");
  test.use({ host: "localhost", users: [[robin], { scope: "test" }] });

  test("the forms that remove the password and the app say which field was wrong", async ({
    browserName,
    context,
    page,
    pisati,
  }) => {
    test.skip(browserName !== "chromium", "only Chromium has a virtual authenticator");
    await virtualAuthenticator(page);
    await context.addCookies([{ name: "pisati-sid", value: robin.enrolment, url: pisati.url }]);
    await removalForms(page, await appThenPasskey(page));
  });
});
