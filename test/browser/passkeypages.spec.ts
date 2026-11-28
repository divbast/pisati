// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pages of an account with a passkey, each in both themes, at a
// desktop's width and a phone's, with axe-core and the platform's
// baselines (looks.ts), on a Pisati served at localhost, as a passkey's
// ceremony needs: the sign-in and security page of an account with a
// passkey alone, its app's set-up a passkey's form, and its rename
// form's answer to a blank name; the second step of an account with an
// app and a passkey; and the page that asks for the passkey after a
// password that was right, of an account whose second factor is a
// passkey in place of an app. Only Chromium has
// the virtual authenticator that makes a passkey, as in passkey.spec.ts.

import type { Page } from "@playwright/test";

import { virtualAuthenticator } from "./authenticator.ts";
import { saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expectAtFault } from "./fielderror.ts";
import { expect, test } from "./fixtures.ts";
import { enrolByLink, phrase, savePassword, signOut } from "./journeys.ts";
import { expectEveryLook, reload, startLight } from "./looks.ts";
import { newcomer } from "./users.ts";

startLight();
test.describe.configure({ timeout: 120_000 });

const robin = newcomer("robin");
test.use({ host: "localhost", users: [[robin], { scope: "test" }] });

test.skip(
  ({ browserName }) => browserName !== "chromium",
  "only Chromium has a virtual authenticator",
);

/** The security page's section that lists the passkeys. */
function passkeys(page: Page): ReturnType<Page["locator"]> {
  return page.locator('section[aria-labelledby="passkeys-heading"]');
}

test("the security page of an account with a passkey alone", async ({ page, pisati }) => {
  await virtualAuthenticator(page);
  await enrolByLink(page, pisati, "pia");
  await page.getByRole("button", { name: "Create a passkey" }).click();
  await expect(page).toHaveURL("/account");
  await expect(passkeys(page)).toContainText("You have one passkey.");
  await expectEveryLook(page, "security-passkey", { retheme: reload });

  const name = passkeys(page).getByRole("listitem").locator('input[name="name"]');
  await name.fill("   ");
  await passkeys(page).getByRole("button", { name: "Rename" }).click();
  await expectAtFault([name], "Something required was left empty.");
});

/**
 * Sets robin up on page with a password and an app, then adds a passkey,
 * the current password first.
 */
async function appThenPasskey(page: Page): Promise<void> {
  await page.goto("/enrol");
  await savePassword(page, phrase);
  await setUpApp(page);
  await saveCodes(page);
  await page.locator("#add-passkey-current").fill(phrase);
  await passkeys(page).getByRole("button", { name: "Add a passkey" }).click();
  await page.getByLabel("Name").fill("Phone");
  await page.getByRole("button", { name: "Create a passkey" }).click();
  await expect(page).toHaveURL("/account?changed");
}

test("the second step of an account with an app and a passkey", async ({
  context,
  page,
  pisati,
}) => {
  const { cdp, id } = await virtualAuthenticator(page);
  await context.addCookies([{ name: "pisati-sid", value: robin.enrolment, url: pisati.url }]);
  await appThenPasskey(page);
  // Without the authenticator, the sign-in page's autofill answers
  // nothing, and the password signs in.
  await cdp.send("WebAuthn.removeVirtualAuthenticator", { authenticatorId: id });
  await signOut(page);
  await signIn(page, "robin", phrase);
  await expect(page).toHaveURL("/login/code");
  await expect(page.getByRole("button", { name: "Sign in with a passkey" })).toBeVisible();
  await expectEveryLook(page, "second-step-passkey");
});

test("the passkey asked for after a password, of an account with no app", async ({
  context,
  page,
  pisati,
}) => {
  const { cdp, id } = await virtualAuthenticator(page);
  await context.addCookies([{ name: "pisati-sid", value: robin.enrolment, url: pisati.url }]);
  await page.goto("/enrol");
  await savePassword(page, phrase);
  // The second factor may be a passkey in place of the app.
  await page.goto("/enrol");
  await page.getByRole("button", { name: "Create a passkey" }).click();
  await expect(page).toHaveURL(/\/account/u);
  await cdp.send("WebAuthn.removeVirtualAuthenticator", { authenticatorId: id });
  await signOut(page);
  await signIn(page, "robin", phrase);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Confirm it's you");
  await expect(page.getByRole("button", { name: "Sign in with a passkey" })).toBeVisible();
  await expectEveryLook(page, "prove-passkey");
});
