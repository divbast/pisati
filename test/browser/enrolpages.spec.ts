// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The enrolment's pages, each in both themes, at a desktop's width and a
// phone's, with axe-core and the platform's baselines (looks.ts): the
// choice of a passkey or a password, at localhost; the password's step,
// both fields filled and the strength line at rest; the authenticator
// app's page and the recovery codes', each with what is new on each run
// masked; an applicant's page that says its application waits; another
// session's proof of the app; and the page after a recovery code.

import type { BrowserContext } from "@playwright/test";

import { saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { elsewhere, enrolled, phrase } from "./journeys.ts";
import { expectEveryLook, reload, startLight, typeNewPassword } from "./looks.ts";
import { newcomer, user, type User } from "./users.ts";

startLight();
test.describe.configure({ timeout: 120_000 });

const nina = newcomer("nina");
const pat = newcomer("pat", "pending");

/** Gives context someone's session that may only set its account up. */
async function enrolling(context: BrowserContext, url: string, someone: User): Promise<void> {
  await context.addCookies([{ name: "pisati-sid", value: someone.enrolment, url }]);
}

test.describe("at localhost, where the site offers passkeys", () => {
  test.use({ host: "localhost", users: [[nina], { scope: "test" }] });

  test("the choice of a passkey or a password", async ({ context, page, pisati }) => {
    await enrolling(context, pisati.url, nina);
    await page.goto("/enrol");
    await expect(page.getByRole("button", { name: "Create a passkey" })).toBeVisible();
    await expectEveryLook(page, "enrol-choose", { retheme: reload });
  });
});

test.describe("with a new account and an applicant", () => {
  test.use({ users: [[nina, pat], { scope: "test" }] });

  test("the password's step, the app's page and the recovery codes'", async ({
    context,
    page,
    pisati,
  }) => {
    await enrolling(context, pisati.url, nina);
    await page.goto("/enrol");
    await typeNewPassword(page, phrase);
    await expectEveryLook(page, "enrol-password", {
      retheme: { again: (again) => typeNewPassword(again, phrase) },
    });

    await page.getByRole("button", { name: "Save password" }).click();
    await expect(page).toHaveURL("/enrol/totp");
    // The key, new on each run, shown as one key always is: a mask of
    // its box leaves the edge of its first letter, which Firefox draws a
    // pixel outside it. setUpApp reads the key from the page, so it is
    // put back first.
    const key = page.locator(".totp-key code");
    const shown = (await key.textContent()) ?? "";
    await key.evaluate((element) => {
      element.textContent = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
    });
    await expectEveryLook(page, "enrol-totp", {
      masked: [page.getByRole("img", { name: "QR code for your authenticator app" })],
    });
    await key.evaluate((element, original: string) => {
      element.textContent = original;
    }, shown);
    await setUpApp(page);
    await expectEveryLook(page, "enrol-recovery-codes", {
      masked: [page.locator(".recovery-codes")],
    });
  });

  test("an applicant's page that says its application waits", async ({ context, page, pisati }) => {
    await enrolling(context, pisati.url, pat);
    await page.goto("/enrol");
    await page.locator("#new-password").fill(phrase);
    await page.locator("#new-password-again").fill(phrase);
    await page.getByRole("button", { name: "Save password" }).click();
    await setUpApp(page);
    await saveCodes(page);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Your application is waiting");
    await expectEveryLook(page, "waiting");
  });
});

test.describe("with robin and uma, who sign in with a password", () => {
  test.use({ users: [[user("robin", phrase), user("uma", phrase)], { scope: "test" }] });

  test("another session's proof of the app one of its sessions set up", async ({
    browser,
    page,
    pisati,
  }) => {
    await signIn(page, "robin", phrase);
    await elsewhere(
      () => browser.newContext({ baseURL: pisati.url }),
      async (second) => {
        await signIn(second, "robin", phrase);
        await page.getByRole("link", { name: "Set up an authenticator app" }).click();
        await setUpApp(page, phrase);
        await saveCodes(page);
        await second.goto("/enrol");
        await expect(second.getByRole("heading", { level: 1 })).toHaveText("Confirm it's you");
        await expectEveryLook(second, "enrol-prove");
      },
    );
  });

  test("the page after a sign-in with a recovery code", async ({ page }) => {
    const { codes } = await enrolled(page, "uma");
    await page.getByRole("banner").getByRole("button", { name: "Sign out", exact: true }).click();
    await signIn(page, "uma", phrase);
    await page.getByLabel("Code", { exact: true }).fill(codes[0] ?? "");
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Set up a new second step");
    await expectEveryLook(page, "enrol-recover");
  });
});
