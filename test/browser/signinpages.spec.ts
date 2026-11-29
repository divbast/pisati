// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The sign-in's pages, each in both themes, at a desktop's width and a
// phone's, with axe-core and the platform's baselines (looks.ts): the
// sign-in page with its passkey, at localhost, and with an OIDC
// provider's button; the second step; the sign-in held back after too
// many wrong tries; and the page that says to start again. Without a
// baseline: a turned-off account's answers are the very pages a wrong
// password and a wrong code get, so they tell nothing of its state.

import type { Page } from "@playwright/test";

import { giveCode, signIn } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { enrolled, phrase, signOut } from "./journeys.ts";
import { expectEveryLook, startLight } from "./looks.ts";
import type { Pisati } from "./pisati.ts";
import { totpCode } from "./totp.ts";
import { user } from "./users.ts";

startLight();
test.describe.configure({ timeout: 120_000 });

test.describe("at localhost, where the site offers passkeys", () => {
  test.use({ host: "localhost" });

  test("the sign-in page with its passkey", async ({ page, browserName }) => {
    test.skip(
      browserName === "webkit" && process.platform === "linux",
      "Playwright's WebKit on Linux has no WebAuthn, so the page shows no passkey button; Chromium covers the ceremony and the Mac's WebKit the look",
    );
    await page.goto("/login");
    await expect(page.getByRole("button", { name: "Sign in with a passkey" })).toBeVisible();
    await expectEveryLook(page, "sign-in-passkey");
  });
});

test.describe("with an OIDC provider", () => {
  test.use({ providerUser: { subject: "subject-1", preferred: "olive", amr: ["mfa"] } });

  test("the sign-in page with the provider's button", async ({ page, provider }) => {
    await page.goto("/login");
    await expect(
      page.getByRole("button", { name: `Sign in with ${provider?.name ?? ""}` }),
    ).toBeVisible();
    await expectEveryLook(page, "sign-in-provider");
  });
});

/** The main content of page, as the server wrote it, to tell two answers apart. */
function mainOf(page: Page): Promise<string> {
  return page.locator("main").innerHTML();
}

/**
 * uma, set up with an app, and robin, with a password alone, signed in
 * wrong on page, then turned off and signed in right: each answer of the
 * turned-off accounts is the page the wrong attempt got.
 */
async function refusedAlike(page: Page, pisati: Pisati): Promise<void> {
  const { key } = await enrolled(page, "uma");
  await signOut(page);
  await signIn(page, "robin", `${phrase}!`);
  const wrongPassword = await mainOf(page);
  await signIn(page, "uma", phrase);
  await page.getByLabel("Code", { exact: true }).fill(totpCode(key, Date.now() + 3_600_000));
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("alert")).toHaveText("That code is wrong. You have 4 more tries.");
  const wrongCode = await mainOf(page);

  await Promise.all(
    ["robin", "uma"].map(async (name) => {
      const off = await pisati.run(["user", "disable", name]);
      expect(off.code, off.said).toBe(0);
    }),
  );
  await signIn(page, "robin", phrase);
  expect(await mainOf(page)).toBe(wrongPassword);
  await signIn(page, "uma", phrase);
  await giveCode(page, key);
  await expect(page.getByRole("alert")).toBeVisible();
  expect(await mainOf(page)).toBe(wrongCode);
}

test.describe("with uma and robin, who sign in with a password", () => {
  test.use({ users: [[user("uma", phrase), user("robin", phrase)], { scope: "test" }] });

  test("the second step, and the page that says to start again", async ({ context, page }) => {
    const { key } = await enrolled(page, "uma");
    await signOut(page);
    await signIn(page, "uma", phrase);
    await expect(page).toHaveURL("/login/code");
    await expectEveryLook(page, "second-step");

    await context.clearCookies({ name: "pisati-flow" });
    await page.getByLabel("Code", { exact: true }).fill(totpCode(key, Date.now()));
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Start again");
    await expectEveryLook(page, "start-again");
  });

  test("the sign-in held back after too many wrong tries", async ({ page }) => {
    await page.goto("/login");
    await expect
      .poll(
        async () => {
          await signIn(page, "robin", `${phrase}!`);
          return page.getByRole("alert").textContent();
        },
        { message: "the sign-in was never held back", timeout: 60_000 },
      )
      .toMatch(/^Too many tries\. Try again in \d+ seconds?\.$/u);
    await expectEveryLook(page, "throttled");
  });

  test("a turned-off account gets the pages a wrong password and a wrong code get", async ({
    page,
    pisati,
  }) => {
    await refusedAlike(page, pisati);
  });
});
