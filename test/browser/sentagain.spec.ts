// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A form sent twice: in Chromium, with its virtual authenticator, an
// account with an app and a passkey, and no password, signs in with its
// passkey through the browser's autofill, as any sign-in leaves the browser with no flow cookie, then
// sends the form that sets up a new app twice with the same code, as a
// double click does, and once more after going back to it. Only the
// first counts the code: the others land where it did, and Pisati logs
// no failed try for them. None has a baseline.

import type { BrowserContext, Cookie, Page } from "@playwright/test";

import { virtualAuthenticator } from "./authenticator.ts";
import { saveCodes, setUpApp } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { savePassword, signOut } from "./journeys.ts";
import type { Pisati } from "./pisati.ts";
import { totpCode } from "./totp.ts";
import { newcomer } from "./users.ts";

/** An account not yet set up, whose session sets it up. */
const rae = newcomer("rae");

/** The password rae's set-up gives it, before it is removed. */
const phrase = "a passphrase before the passkey";

/** What Pisati logs for each try it counts as failed. */
const counted = "sign-in refused, and counted as a failed try for its name or its browser";

// A passkey's ceremony needs a domain name.
test.use({ host: "localhost", users: [[rae], { scope: "test" }] });

/**
 * How many tries Pisati has counted as failed so far, read once its log
 * has stopped growing for half a second: Pisati writes a request's record
 * as it answers it, and the log can reach the test after the answer.
 */
async function failedTries(pisati: Pisati): Promise<number> {
  let previous: string | undefined;
  await expect
    .poll(
      async () => {
        const now = await pisati.logged();
        const settled = now === previous;
        previous = now;
        return settled;
      },
      { intervals: [500], timeout: 15_000, message: "Pisati's log never stopped growing" },
    )
    .toBe(true);
  return (previous ?? "").split(counted).length - 1;
}

/** The flow cookies context holds. */
async function flowCookies(context: BrowserContext): Promise<Cookie[]> {
  return (await context.cookies()).filter((c) => c.name.endsWith("flow"));
}

/**
 * Waits out the last seconds of a TOTP step, so that a code read now
 * still passes when it reaches the server.
 */
async function freshStep(): Promise<void> {
  const left = 30_000 - (Date.now() % 30_000);
  if (left < 5_000) {
    await new Promise((resolve) => {
      setTimeout(resolve, left + 100);
    });
  }
}

/**
 * Sets rae up with a password, an app and a passkey, removes the
 * password, and signs in again with the passkey, so that the forms ask
 * for the app's code. It returns the app's key.
 */
async function codeAccount(page: Page, context: BrowserContext, url: string): Promise<string> {
  await context.addCookies([{ name: "pisati-sid", value: rae.enrolment, url }]);
  await page.goto("/enrol");
  await savePassword(page, phrase);
  const key = await setUpApp(page);
  await saveCodes(page);
  await page.locator("#add-passkey-current").fill(phrase);
  await page
    .getByRole("region", { name: "Passkeys" })
    .getByRole("button", { name: "Add a passkey" })
    .click();
  await page.getByLabel("Name").fill("Phone");
  await page.getByRole("button", { name: "Create a passkey" }).click();
  await expect(page).toHaveURL("/account?changed");
  await page.locator("#remove-password-current").fill(phrase);
  await page.getByRole("button", { name: "Remove password" }).click();
  await expect(page).toHaveURL("/account?changed");
  await signOut(page);
  // The sign-in page starts the browser's autofill as it loads, which the
  // virtual authenticator answers at once with the passkey.
  await page.goto("/login");
  await expect(page).toHaveURL("/account");
  return key;
}

/** Where an answer sends the browser, as its status and Location say. */
interface Sent {
  readonly status: number;
  readonly location: string;
}

/**
 * Sends the app's set-up form, with code in its one field, from page's
 * browser, as the form posts it, and returns where the answer sends it.
 */
async function sendSetUp(page: Page, url: string, code: string): Promise<Sent> {
  const field = page.locator("#set-up-totp-current");
  const name = (await field.getAttribute("name")) ?? "";
  const answer = await page.request.post("/account/totp", {
    data: new URLSearchParams({ [name]: code }).toString(),
    headers: {
      "Content-Type": "application/x-www-form-urlencoded",
      Origin: url,
      "Sec-Fetch-Site": "same-origin",
    },
    maxRedirects: 0,
  });
  return { status: answer.status(), location: answer.headers()["location"] ?? "" };
}

test("the app's set-up sent twice after a sign-in counts its code once", async ({
  page,
  context,
  pisati,
  browserName,
}) => {
  test.skip(browserName !== "chromium", "only Chromium has a virtual authenticator");
  await virtualAuthenticator(page);
  const key = await codeAccount(page, context, pisati.url);
  expect(await flowCookies(context), "the flow cookies after a sign-in").toEqual([]);
  const before = await failedTries(pisati);

  // Both with the cookies the browser had before the first: no flow.
  await freshStep();
  const code = totpCode(key, Date.now());
  const first = await sendSetUp(page, pisati.url, code);
  expect(first).toEqual({ status: 303, location: "/enrol/totp" });
  const kept = await flowCookies(context);
  expect(kept).toHaveLength(1);
  await context.clearCookies({ name: kept[0]?.name ?? "" });
  expect(await sendSetUp(page, pisati.url, code), "the second submit").toEqual(first);
  expect(await flowCookies(context), "the second submit's flow cookies").toEqual([]);

  // The browser kept the first's cookie, and goes on with it; then back
  // to the form, sent again with the same code from the page.
  await context.addCookies(kept);
  await page.goto(first.location);
  await expect(page.locator(".totp-key code")).toHaveText(/^[A-Z2-7]{32}$/u);
  await page.goto("/account");
  await page.locator("#set-up-totp-current").fill(code);
  await page
    .locator('form[action="/account/totp"]')
    .getByRole("button", { name: "Set up" })
    .click();
  await expect(page).toHaveURL("/enrol/totp");
  expect(await failedTries(pisati), "the tries counted as failed").toBe(before);
});
