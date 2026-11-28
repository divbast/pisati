// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The main ways through the account pages, in every browser, from the
// pages alone: a new account sets a password and an app, from the code
// computed from the key its page shows, signs out, the answer clearing
// the site's data, and signs in with its password and code; a sign-in
// with a recovery code reaches the page that sets up a new second step,
// and sets one up; and a session steps up, then signs another out.

import { giveCode, saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { elsewhere, enrolled, enrolNew, phrase } from "./journeys.ts";
import { totpCode } from "./totp.ts";
import { newcomer, user } from "./users.ts";

const nina = newcomer("nina");

test.describe("with a new account", () => {
  test.use({ users: [[nina], { scope: "test" }] });

  test("a new account enrols, signs out, and signs in with its password and code", async ({
    context,
    page,
    pisati,
  }) => {
    await context.addCookies([{ name: "pisati-sid", value: nina.enrolment, url: pisati.url }]);
    await page.goto("/enrol");
    const { key } = await enrolNew(page);
    await expect(page).toHaveURL("/account");

    // Sent with the context's own cookies, this browser's sign-out, read
    // as Pisati answers it: WebKit shows Playwright no Clear-Site-Data.
    const answer = await context.request.post("/logout", {
      form: {},
      headers: { Origin: pisati.url },
      maxRedirects: 0,
    });
    expect(answer.status()).toBe(303);
    expect(answer.headers()["clear-site-data"]).toBe('"cache", "storage"');
    const kept = (await context.cookies()).map(({ name }) => name);
    expect(kept).not.toContain("pisati-sid");
    await page.goto("/account");
    await expect(page).toHaveURL("/login?next=%2Faccount");

    await signIn(page, "nina", phrase);
    await giveCode(page, key);
    await expect(page).toHaveURL("/account");
  });
});

test.describe("with uma, who signs in with a password", () => {
  test.use({ users: [user("uma", phrase)] });

  test("a recovery code signs in to the page that sets up a new second step", async ({ page }) => {
    const { codes } = await enrolled(page, "uma");
    await page.getByRole("banner").getByRole("button", { name: "Sign out", exact: true }).click();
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

  test("a session steps up, then signs another session out", async ({ browser, page, pisati }) => {
    const { key, codes } = await enrolled(page, "uma");
    await elsewhere(
      () => browser.newContext({ baseURL: pisati.url }),
      async (second) => {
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
      },
    );
  });
});
