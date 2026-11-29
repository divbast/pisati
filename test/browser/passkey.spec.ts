// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Passkeys, on a Pisati served at localhost, as a passkey's ceremony
// needs a domain name. In Chromium, with its virtual authenticator, a
// CLI-made account enrols by its link with a passkey, then signs in
// through the browser's autofill and with the button, adds a second
// passkey, renames it, keeps its last one, sets up an app proved by its
// passkey, and steps up with one. Firefox
// and WebKit have no virtual authenticator, so there the sign-in and
// enrolment pages are checked to offer their passkeys. The sign-in page,
// and in Chromium the code page of an account with a passkey, are checked
// with axe as they render with their passkeys. None has a baseline yet.

import type { BrowserContext, CDPSession, Page } from "@playwright/test";

import { addAuthenticator, virtualAuthenticator } from "./authenticator.ts";
import { saveCodes, setUpApp } from "./enrolment.ts";
import { expect, expectNoAxeViolations, settle, test } from "./fixtures.ts";
import { savePassword, signOut } from "./journeys.ts";
import type { Pisati } from "./pisati.ts";
import { totpCode } from "./totp.ts";
import { newcomer } from "./users.ts";

/** An account not yet set up, whose session sets up its app beside pia's sign-in. */
const robin = newcomer("robin");

/** The password robin's set-up gives it. */
const phrase = "a passphrase beside the passkeys";

/**
 * Gives context robin's session, which may only set its account up. Over
 * plain http, on loopback, the session cookie has no __Host- prefix.
 */
async function enrolling(context: BrowserContext, url: string): Promise<void> {
  await context.addCookies([{ name: "pisati-sid", value: robin.enrolment, url }]);
}

// In the tuple form, value and options, as enrol.spec.ts gives its users.
test.use({ host: "localhost", users: [[robin], { scope: "test" }] });

/** The URL pisati user create prints at the end of its one line. */
const printed = /: (\S+\/link\/[\w-]{43})\n$/u;

/** The sign-in page's passkey button, and its other ceremonies'. */
const signInButton = { name: "Sign in with a passkey" } as const;

/**
 * Makes the account name with pisati user create, run as pisati runs
 * commands, and opens the link it prints, whose button sends the browser
 * to enrol.
 */
async function enrolByLink(page: Page, pisati: Pisati, name: string): Promise<void> {
  const made = await pisati.run(["user", "create", name]);
  expect(made.code, made.said).toBe(0);
  const link = printed.exec(made.stdout)?.[1] ?? "";
  expect(link.startsWith(`${pisati.url}/link/`), made.stdout).toBe(true);
  await page.goto(new URL(link).pathname);
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page).toHaveURL("/enrol");
}

/** The section of the sign-in and security page that lists the passkeys. */
function passkeys(page: Page): ReturnType<Page["getByRole"]> {
  return page.getByRole("region", { name: "Passkeys" });
}

/**
 * A CLI-made account, pia, set up by its link with a passkey: the link
 * signs no one in, so the browser goes to sign in next, where the page
 * starts the browser's autofill as it loads, which the virtual
 * authenticator answers at once with the new passkey. Then it signs out.
 */
async function enrolAndSignInByAutofill(page: Page, pisati: Pisati): Promise<void> {
  await enrolByLink(page, pisati, "pia");
  await settle(page);
  await expectNoAxeViolations(page);
  await page.getByRole("button", { name: "Create a passkey" }).click();
  await expect(page).toHaveURL("/account");
  await expect(passkeys(page)).toContainText(
    "You have one passkey. Add another, so you can still sign in if you lose this device.",
  );
  await settle(page);
  await expectNoAxeViolations(page);
  await signOut(page);
}

/**
 * The button: while the browser sets up robin's app, the sign-in page
 * starts no autofill, which would end that set-up; the button's ceremony
 * signs pia in, in its place.
 */
async function signInByButton(page: Page, context: BrowserContext, url: string): Promise<void> {
  await enrolling(context, url);
  await page.goto("/enrol");
  await savePassword(page, phrase);
  await expect(page).toHaveURL("/enrol/totp");
  await page.goto("/login");
  await expect(page.locator("form[data-passkey]")).not.toHaveAttribute("data-autofill");
  await page.getByRole("button", signInButton).click();
  await expect(page).toHaveURL("/account");
  await expect(passkeys(page)).toContainText("Last used ");
}

/**
 * A second passkey, on a second device, a security key, as the first
 * refuses another for an account it holds one of: the current passkey
 * first, then the new one's ceremony on the page that adds it, named
 * there. Then it is renamed.
 */
async function addAndRename(page: Page, cdp: CDPSession): Promise<void> {
  await addAuthenticator(cdp, "usb");
  await passkeys(page).getByRole("button", { name: "Add a passkey" }).click();
  await expect(page).toHaveURL("/account/passkeys/new");
  await settle(page);
  await expectNoAxeViolations(page);
  await page.getByLabel("Name").fill("Work laptop");
  await page.getByRole("button", { name: "Create a passkey" }).click();
  await expect(page).toHaveURL("/account?changed");
  await expect(passkeys(page)).toContainText("Work laptop");
  await expect(passkeys(page)).not.toContainText("You have one passkey");
  const second = passkeys(page).getByRole("listitem").filter({ hasText: "Work laptop" });
  await second.getByLabel("Name").fill("Old laptop");
  await second.getByRole("button", { name: "Rename" }).click();
  await expect(page).toHaveURL("/account");
  await expect(passkeys(page)).toContainText("Old laptop");
}

/** One passkey removed, and the last one kept. */
async function removeAndKeepTheLast(page: Page): Promise<void> {
  await passkeys(page)
    .getByRole("listitem")
    .filter({ hasText: "Old laptop" })
    .getByRole("button", { name: "Remove" })
    .click();
  await expect(page).toHaveURL("/account?changed");
  await expect(passkeys(page).getByRole("listitem")).toHaveCount(1);
  await passkeys(page).getByRole("listitem").getByRole("button", { name: "Remove" }).click();
  await expect(passkeys(page)).toContainText(
    "This is your only way to sign in, so it can't be removed.",
  );
  await expect(passkeys(page).getByRole("listitem")).toHaveCount(1);
}

/**
 * An account with passkeys alone sets up an app from its security page,
 * which asks for one of its passkeys first; the app's page asks for no
 * password, as it has none, and, with no password, the account has no
 * recovery codes to save.
 */
async function setUpAppByPasskey(page: Page): Promise<void> {
  const app = page.getByRole("region", { name: "Authenticator app" });
  await expect(app).toContainText("Not set up");
  await app.getByRole("button", { name: "Set up" }).click();
  await expect(page).toHaveURL("/enrol/totp");
  await expect(page.locator("#current-password")).toHaveCount(0);
  const key = (await page.locator(".totp-key code").textContent()) ?? "";
  expect(key).toMatch(/^[A-Z2-7]{32}$/u);
  await page.getByLabel("Code", { exact: true }).fill(totpCode(key, Date.now()));
  await page.getByRole("button", { name: "Confirm" }).click();
  await expect(page).toHaveURL("/account?changed");
  await expect(page.getByRole("region", { name: "Authenticator app" })).toContainText("On");
}

test("a passkey enrols, signs in, is added, renamed and kept, sets up an app, and steps up", async ({
  page,
  context,
  pisati,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "only Chromium has a virtual authenticator");
  const { cdp } = await virtualAuthenticator(page);
  await enrolAndSignInByAutofill(page, pisati);
  await signInByButton(page, context, pisati.url);
  await addAndRename(page, cdp);
  await removeAndKeepTheLast(page);
  await setUpAppByPasskey(page);
  // A step-up, from the page that asks for one, back to where it was asked.
  await page.goto("/account/confirm?next=%2Faccount%2Finvites");
  await settle(page);
  await expectNoAxeViolations(page);
  await page.getByRole("button", signInButton).click();
  await expect(page).toHaveURL("/account/invites");
});

test("the sign-in and enrolment pages offer their passkeys", async ({
  page,
  context,
  pisati,
  browserName,
}) => {
  test.skip(
    browserName === "webkit" && process.platform === "linux",
    "Playwright's WebKit on Linux has no WebAuthn, so the page shows no passkey button; Chromium covers the ceremony and the Mac's WebKit the look",
  );
  await page.goto("/login");
  await expect(page.getByRole("button", signInButton)).toBeVisible();
  await settle(page);
  await expectNoAxeViolations(page);
  await expect(
    page.getByRole("heading", { name: "Or use your username and password" }),
  ).toBeVisible();
  await expect(page.locator("#username")).toHaveAttribute("autocomplete", "username webauthn");

  await enrolling(context, pisati.url);
  await page.goto("/enrol");
  await expect(page.getByRole("button", { name: "Create a passkey" })).toBeVisible();
});

test("the code page of an account with a passkey offers it beside the code", async ({
  page,
  context,
  pisati,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "only Chromium has a virtual authenticator");
  const { cdp, id: phone } = await virtualAuthenticator(page);

  // robin sets a password and an app up, then adds a passkey, its
  // current password first.
  await enrolling(context, pisati.url);
  await page.goto("/enrol");
  await savePassword(page, phrase);
  await setUpApp(page);
  await saveCodes(page);
  await expect(page).toHaveURL("/account");
  await page.locator("#add-passkey-current").fill(phrase);
  await passkeys(page).getByRole("button", { name: "Add a passkey" }).click();
  await page.getByLabel("Name").fill("Phone");
  await page.getByRole("button", { name: "Create a passkey" }).click();
  await expect(page).toHaveURL("/account?changed");

  // Without its authenticator, the browser's autofill on the sign-in page
  // answers nothing, so robin signs in with its password, and the code
  // page offers the passkey beside the code.
  await cdp.send("WebAuthn.removeVirtualAuthenticator", { authenticatorId: phone });
  await signOut(page);
  await page.goto("/login");
  await page.getByLabel("Username").fill(robin.username);
  await page.getByLabel("Password").fill(phrase);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page).toHaveURL("/login/code");
  await expect(page.getByRole("button", signInButton)).toBeVisible();
  await settle(page);
  await expectNoAxeViolations(page);
});

test("an account with an app and a passkey, and no password, confirms with either", async ({
  page,
  context,
  pisati,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "only Chromium has a virtual authenticator");
  await virtualAuthenticator(page);
  await enrolling(context, pisati.url);
  await page.goto("/enrol");
  await savePassword(page, phrase);
  await setUpApp(page);
  await saveCodes(page);
  await page.locator("#add-passkey-current").fill(phrase);
  await passkeys(page).getByRole("button", { name: "Add a passkey" }).click();
  await page.getByLabel("Name").fill("Phone");
  await page.getByRole("button", { name: "Create a passkey" }).click();
  await expect(page).toHaveURL("/account?changed");
  await page.locator("#remove-password-current").fill(phrase);
  await page.getByRole("button", { name: "Remove password" }).click();
  await expect(page).toHaveURL("/account?changed");

  // Each form that asks for the app's code offers the passkey beside it.
  const app = page.getByRole("region", { name: "Authenticator app" });
  await expect(app.locator("#remove-totp-current")).toBeVisible();
  const removal = app.locator('form[action="/account/totp/remove"][data-passkey]');
  const withPasskey = { name: "Or confirm it's you with a passkey" } as const;
  await expect(removal.getByRole("button", withPasskey)).toBeVisible();
  await settle(page);
  await expectNoAxeViolations(page);
  await removal.getByRole("button", withPasskey).click();
  await expect(page).toHaveURL("/account?changed");
  await expect(app).toContainText("Not set up");
});
