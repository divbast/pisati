// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The main ways through the account pages, in every browser, from the
// pages alone: a new account sets a password and an app, from the code
// computed from the key its page shows, signs out, the answer clearing
// the site's data, and signs in with its password and code; a sign-in
// with a recovery code reaches the page that sets up a new second step,
// and sets one up; and a session steps up, then signs another out.

import type { BrowserContext, Page } from "@playwright/test";

import { giveCode, saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { elsewhere, enrolled, enrolNew, phrase, signOut } from "./journeys.ts";
import { totpCode } from "./totp.ts";
import { newcomer, user } from "./users.ts";

const nina = newcomer("nina");

/**
 * Signs page's session out with the header's button, and fails unless
 * the session cookie is gone and the account's page sends the browser to
 * sign in; and, in Chromium and Firefox, unless the answer asks, with
 * Clear-Site-Data, that the site's data be cleared, and the storage the
 * page set before is gone. Playwright's WebKit neither shows that header
 * nor applies it: the storage, local, session or cached, outlives the
 * sign-out there, so only the cookie is checked.
 */
async function signedOutClearingData(
  page: Page,
  context: BrowserContext,
  browserName: string,
): Promise<void> {
  await page.evaluate(() => {
    localStorage.setItem("pisati-flows-mark", "set before the sign-out");
  });
  const answer = page.waitForResponse(
    (response) =>
      response.request().method() === "POST" && new URL(response.url()).pathname === "/logout",
  );
  await signOut(page);
  const headers = await (await answer).allHeaders();
  await expect(page).toHaveURL("/");
  if (browserName !== "webkit") {
    expect(headers["clear-site-data"]).toBe('"cache", "storage"');
    expect(await page.evaluate(() => localStorage.getItem("pisati-flows-mark"))).toBeNull();
  }
  const kept = (await context.cookies()).map(({ name }) => name);
  expect(kept).not.toContain("pisati-sid");
  await page.goto("/account");
  await expect(page).toHaveURL("/login?next=%2Faccount");
}

test.describe("with a new account", () => {
  test.use({ users: [[nina], { scope: "test" }] });

  test("a new account enrols, signs out, and signs in with its password and code", async ({
    browserName,
    context,
    page,
    pisati,
  }) => {
    await context.addCookies([{ name: "pisati-sid", value: nina.enrolment, url: pisati.url }]);
    await page.goto("/enrol");
    const { key } = await enrolNew(page);
    await expect(page).toHaveURL("/account");

    await signedOutClearingData(page, context, browserName);

    await signIn(page, "nina", phrase);
    await giveCode(page, key);
    await expect(page).toHaveURL("/account");
  });
});

test.describe("with uma, who signs in with a password", () => {
  test.use({ users: [user("uma", phrase)] });

  test("a recovery code signs in to the page that sets up a new second step", async ({ page }) => {
    const { codes } = await enrolled(page, "uma");
    await signOut(page);
    await signIn(page, "uma", phrase);
    await page.locator("#code").fill(codes[0] ?? "");
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
    await expect(page).toHaveURL("/enrol");
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Set up a new second step");
    await page.getByRole("link", { name: "Set up an authenticator app" }).click();
    await setUpApp(page, phrase);
    await saveCodes(page);
    await expect(page).toHaveURL(/\/account/u);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Sign-in and security");
  });

  test("a session steps up, then signs another session out", async ({ newContext, page }) => {
    const { key, codes } = await enrolled(page, "uma");
    await elsewhere(newContext, async (second) => {
      // A recovery code, so that the app's code of this step, which
      // can be used once, is left for the step-up.
      await signIn(second, "uma", phrase);
      await second.locator("#code").fill(codes[0] ?? "");
      await second.getByRole("button", { name: "Sign in", exact: true }).click();
      await expect(second).toHaveURL("/enrol");

      await page.goto("/account/confirm?next=%2Faccount");
      await page.locator("#confirm-password").fill(phrase);
      await page.locator("#confirm-code").fill(totpCode(key, Date.now()));
      await page.getByRole("button", { name: "Confirm" }).click();
      await expect(page).toHaveURL("/account");
      const sessions = page.locator('section[aria-labelledby="sessions-heading"]');
      await expect(sessions.getByRole("listitem")).toHaveCount(2);
      await sessions.locator("li:not([aria-current])").getByRole("button").click();
      await expect(sessions.getByRole("listitem")).toHaveCount(1);

      await second.goto("/account");
      await expect(second).toHaveURL("/login?next=%2Faccount");
    });
  });
});
