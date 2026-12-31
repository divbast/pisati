// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A password reset by email, each page in both themes, at a desktop's
// width and a phone's, with axe-core and the platform's baselines
// (looks.ts): the request page, its answer, and the page of the mailed
// link, for an account whose second factor is an app and, in Chromium
// alone, which has the virtual authenticator, for one whose is a passkey.
// The first test is the flow too: a link asked for, mailed, opened, the
// new password saved with the app's code, and the new password signs in.

import type { Page } from "@playwright/test";

import { virtualAuthenticator } from "./authenticator.ts";
import { signIn } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { enrolled, phrase, savePassword, signOut } from "./journeys.ts";
import { expectEveryLook, reload, startLight } from "./looks.ts";
import type { Mail } from "./mailbox.ts";
import { confirmAddress, mailedLink } from "./mailjourneys.ts";
import { clickAndLoad } from "./navigation.ts";
import { totpCode } from "./totp.ts";
import { newcomer, user } from "./users.ts";

startLight();
test.describe.configure({ timeout: 120_000 });

const address = "uma@example.org";
const next = "a new passphrase, just as long";

/** Asks for a link on the reset page for who, and returns the link the mail carries to address. */
async function linkMailed(
  page: Page,
  mail: Mail,
  site: string,
  who: string,
  to: string,
): Promise<string> {
  await page.goto("/login/reset");
  await page.getByLabel("Username or email address").fill(who);
  await clickAndLoad(page, page.getByRole("button", { name: "Send me a link" }));
  const sent = await mail.arrives(to, "reset your password");
  return mailedLink(mail, sent.text, `${site}/login/reset/`);
}

test.describe("an account with an app", () => {
  test.use({ users: [user("uma", phrase)], mailOn: true });

  test("the password is reset with the mailed link and the app's code", async ({
    page,
    mail,
    pisati,
  }) => {
    if (mail === null) {
      throw new Error("the test has no mail relay");
    }
    const { key, codes } = await enrolled(page, "uma");
    const [first, second] = codes;
    if (first === undefined || second === undefined) {
      throw new Error("the account has fewer than two recovery codes");
    }
    await confirmAddress(page, mail, address, first);
    await signOut(page);

    await page.goto("/login");
    await page.getByRole("link", { name: "Forgot your password?" }).click();
    await expect(page).toHaveURL("/login/reset");
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Reset your password");
    await expectEveryLook(page, "reset-request", { retheme: reload });

    const link = await linkMailed(page, mail, pisati.url, "uma", address);
    await expectEveryLook(page, "reset-sent");
    await page.goto(link);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Choose a new password");
    await expectEveryLook(page, "reset-form", { retheme: reload });

    await page.getByLabel("New password").fill(next);
    await page.getByLabel("Code from your app, or a recovery code").fill(totpCode(key, Date.now()));
    await clickAndLoad(page, page.getByRole("button", { name: "Save new password" }));
    await expect(
      page.getByText("Your password is changed and every session is signed out."),
    ).toBeVisible();
    await expectEveryLook(page, "reset-done");
    await signedInWithNew(page, second, link);
  });
});

/**
 * The old password is no longer one; the new one signs in, with the
 * recovery code code, which sends the account to set its sign-in methods
 * up again; and the link has worked once.
 */
async function signedInWithNew(page: Page, code: string, link: string): Promise<void> {
  await signIn(page, "uma", phrase);
  await expect(page).not.toHaveURL(/\/account/u);
  await signIn(page, "uma", next);
  await expect(page).toHaveURL("/login/code");
  await page.getByLabel("Code", { exact: true }).fill(code);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL("/enrol");
  await page.goto(link);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("This link no longer works");
}

test.describe("an account with a passkey", () => {
  const robin = newcomer("robin");
  test.use({ host: "localhost", users: [[robin], { scope: "test" }], mailOn: true });
  test.skip(
    ({ browserName }) => browserName !== "chromium",
    "only Chromium has a virtual authenticator",
  );

  test("the page of the mailed link asks for a passkey", async ({
    context,
    page,
    mail,
    pisati,
  }) => {
    if (mail === null) {
      throw new Error("the test has no mail relay");
    }
    await virtualAuthenticator(page);
    await context.addCookies([{ name: "pisati-sid", value: robin.enrolment, url: pisati.url }]);
    await page.goto("/enrol");
    await savePassword(page, phrase);
    // The second factor is a passkey, in place of an app.
    await page.goto("/enrol");
    await page.getByRole("button", { name: "Create a passkey" }).click();
    await expect(page).toHaveURL(/\/account/u);
    await confirmedWithPasskey(page, mail, pisati.url);
    await signOut(page);

    await page.goto(await linkMailed(page, mail, pisati.url, "robin", "robin@example.org"));
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Choose a new password");
    await expect(page.getByText("Then confirm with one of your passkeys.")).toBeVisible();
    await expectEveryLook(page, "reset-form-passkey", { retheme: reload });
  });
});

/** Adds robin@example.org to the account of page's session, which the passkey confirms, and confirms it from its mail. */
async function confirmedWithPasskey(page: Page, mail: Mail, site: string): Promise<void> {
  await page.goto("/account/email");
  await page.getByLabel("Email address").fill("robin@example.org");
  await page.getByRole("button", { name: "Add address" }).click();
  await expect(page.getByRole("status")).toContainText("Check your inbox.");
  const confirm = await mail.arrives("robin@example.org", "confirm your email address");
  await page.goto(await mailedLink(mail, confirm.text, `${site}/_/email/`));
  await clickAndLoad(page, page.getByRole("button", { name: "Confirm" }));
  await expect(page.getByRole("status")).toContainText("is now your email address");
  await page.goto("/account");
}
