// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The longer ways to a page that the page, flow and keyboard specs share,
// each taken as a person takes it, from the pages alone: an account set
// up from the enrolment page, an account the command line made, and a
// second browser beside the first.

import type { BrowserContext, Page } from "@playwright/test";

import { saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { settleViolations } from "./cspwatch.ts";
import { expect } from "./fixtures.ts";
import { clickAndLoad } from "./navigation.ts";
import type { Pisati } from "./pisati.ts";

/** The password the specs set and sign in with. */
export const phrase = "a passphrase of some length";

/** The URL pisati user create prints at the end of its one line. */
const printed = /: (\S+\/link\/[\w-]{43})\n$/u;

/** What an account set up with an app keeps: the app's key and its recovery codes. */
export interface Enrolled {
  readonly key: string;
  readonly codes: readonly string[];
}

/**
 * Sets up the app on the TOTP page page shows, the current password
 * current first when the page asks for one, as setUpApp does, then reads
 * the recovery codes and saves them.
 */
async function appAndCodes(page: Page, current: string): Promise<Enrolled> {
  const key = await setUpApp(page, current);
  const codes = await page.locator(".recovery-codes code").allTextContents();
  expect(codes).toHaveLength(10);
  await saveCodes(page);
  return { key, codes };
}

/**
 * Signs username in with phrase, an account with a password alone, and
 * sets up its app from the enrolment page, which sends it to its sign-in
 * and security page.
 */
export async function enrolled(page: Page, username: string): Promise<Enrolled> {
  await signIn(page, username, phrase);
  await expect(page).toHaveURL("/enrol");
  await page.getByRole("link", { name: "Set up an authenticator app" }).click();
  const done = await appAndCodes(page, phrase);
  await expect(page).toHaveURL("/account");
  return done;
}

/**
 * Sets password on the enrolment's password step page shows: typed into
 * both fields, then saved.
 */
export async function savePassword(page: Page, password: string): Promise<void> {
  await page.locator("#new-password").fill(password);
  await page.locator("#new-password-again").fill(password);
  await page.getByRole("button", { name: "Save password" }).click();
}

/**
 * Sets up a new account from the enrolment page page shows: phrase typed
 * twice, then the app, then the codes saved.
 */
export async function enrolNew(page: Page): Promise<Enrolled> {
  await expect(page).toHaveURL("/enrol");
  await savePassword(page, phrase);
  await expect(page).toHaveURL("/enrol/totp");
  return appAndCodes(page, "");
}

/**
 * Signs page's session out with the header's button, as a person does, and
 * waits for the page that follows: a visit begun before it can stop the
 * browser from sending the form, and the session then lives on.
 */
export async function signOut(page: Page): Promise<void> {
  await clickAndLoad(
    page,
    page.getByRole("banner").getByRole("button", { name: "Sign out", exact: true }),
  );
}

/**
 * Sets up the new account of page's session, at the enrolment page, with
 * phrase and an app, then adds a passkey named Phone from its security
 * page, the current password first, which a virtual authenticator makes.
 * It returns the app's key.
 */
export async function appThenPasskey(page: Page): Promise<string> {
  await page.goto("/enrol");
  await savePassword(page, phrase);
  const key = await setUpApp(page);
  await saveCodes(page);
  await page.locator("#add-passkey-current").fill(phrase);
  await page
    .locator('section[aria-labelledby="passkeys-heading"]')
    .getByRole("button", { name: "Add a passkey" })
    .click();
  await page.getByLabel("Name").fill("Phone");
  await page.getByRole("button", { name: "Create a passkey" }).click();
  await expect(page).toHaveURL("/account?changed");
  return key;
}

/**
 * Makes the account name, of role, with pisati user create, and returns
 * the path of the one-time link it prints.
 */
export async function madeByCLI(pisati: Pisati, name: string, role = "user"): Promise<string> {
  const made = await pisati.run(["user", "create", name, "--role", role]);
  expect(made.code, made.said).toBe(0);
  const link = printed.exec(made.stdout)?.[1] ?? "";
  expect(link.startsWith(`${pisati.url}/link/`), made.stdout).toBe(true);
  return new URL(link).pathname;
}

/**
 * Makes the account name, of role, with pisati user create, opens its
 * link on page and continues, to the enrolment page.
 */
export async function enrolByLink(
  page: Page,
  pisati: Pisati,
  name: string,
  role = "user",
): Promise<void> {
  await page.goto(await madeByCLI(pisati, name, role));
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page).toHaveURL("/enrol");
}

/**
 * Runs use with a page in the new browser context that open opens, as a
 * second browser shares no cookie with the first, and closes it after.
 */
export async function elsewhere(
  open: () => Promise<BrowserContext>,
  use: (page: Page, context: BrowserContext) => Promise<void>,
): Promise<void> {
  const context = await open();
  try {
    await use(await context.newPage(), context);
  } finally {
    // Every violation its pages raised reaches the test before it closes.
    await settleViolations(context);
    await context.close();
  }
}
