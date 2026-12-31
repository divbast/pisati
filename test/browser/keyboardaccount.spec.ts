// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The keyboard alone on the account pages: the order focus moves in, on
// to the end of the page and back, each item showing its focus
// (focus.ts): the sign-in page with its passkey, at localhost; the second
// step; the enrolment's password step; and the sign-in and security
// page. Fields are found by their ids, as enrol.spec.ts finds them.

import type { Locator, Page } from "@playwright/test";

import { signIn } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { expectFocusOrder, header, nextKey } from "./focus.ts";
import { enrolled, phrase } from "./journeys.ts";
import { newcomer, user } from "./users.ts";

/**
 * Fails unless focus moves through page's header, then content, in that
 * order, with browserName's key, and back again with Shift.
 */
async function expectOrder(
  page: Page,
  browserName: string,
  content: readonly Locator[],
): Promise<void> {
  const order = [...header(page), ...content];
  const key = nextKey(browserName);
  await expectFocusOrder(page, key, order);
  await expectFocusOrder(page, `Shift+${key}`, order.toReversed().slice(1));
}

/** The header's button that signs a session out. */
function signOutButton(page: Page): Locator {
  return page.getByRole("banner").getByRole("button", { name: "Sign out", exact: true });
}

/** The button named name, exactly. */
function button(page: Page, name: string): Locator {
  return page.getByRole("button", { name, exact: true });
}

test.describe("at localhost, where the site offers passkeys", () => {
  test.use({ host: "localhost" });

  test("focus moves through the sign-in page, its passkey first", async ({ page, browserName }) => {
    test.skip(
      browserName === "webkit" && process.platform === "linux",
      "Playwright's WebKit on Linux has no WebAuthn, so the page shows no passkey button; Chromium covers the ceremony and the Mac's WebKit the look",
    );
    await page.goto("/login");
    await expect(button(page, "Sign in with a passkey")).toBeVisible();
    await expectOrder(page, browserName, [
      button(page, "Sign in with a passkey"),
      page.locator("#username"),
      page.locator("#password"),
      button(page, "Sign in"),
    ]);
  });
});

/**
 * The sign-in and security page's content of an account with a password,
 * an app and recovery codes, and one notice, in the order focus moves.
 */
function securityPageOrder(page: Page): Locator[] {
  return [
    signOutButton(page),
    button(page, "Dismiss"),
    page.locator("#editor-pad"),
    page.locator("form:has(#editor-pad) button"),
    page.locator("#change-password-current"),
    page.locator("#new-password"),
    page.locator("#new-password-again"),
    button(page, "Change password"),
    page.locator("#remove-password-current"),
    button(page, "Remove password"),
    page.locator("#set-up-totp-current"),
    button(page, "Set up"),
    page.locator("#remove-totp-current"),
    page.locator("form:has(#remove-totp-current)").getByRole("button"),
    page.locator("#new-codes-current"),
    button(page, "Make new codes"),
    button(page, "Sign out everywhere else"),
    page.getByRole("link", { name: "Your blogs" }),
    page.getByRole("link", { name: "Tokens", exact: true }),
    page.getByRole("link", { name: "Export your data" }),
    page.getByRole("link", { name: "Delete your account" }),
  ];
}

const nina = newcomer("nina");

test.describe("with a new account and uma, who signs in with a password", () => {
  test.use({ users: [[nina, user("uma", phrase)], { scope: "test" }] });

  test("focus moves through the enrolment's password step", async ({
    context,
    page,
    pisati,
    browserName,
  }) => {
    await context.addCookies([{ name: "pisati-sid", value: nina.enrolment, url: pisati.url }]);
    await page.goto("/enrol");
    await expectOrder(page, browserName, [
      signOutButton(page),
      page.locator("#new-password"),
      page.locator("#new-password-again"),
      button(page, "Save password"),
    ]);
  });

  test("focus moves through the second step", async ({ page, browserName }) => {
    await enrolled(page, "uma");
    await signOutButton(page).click();
    await signIn(page, "uma", phrase);
    await expect(page).toHaveURL("/login/code");
    await expectOrder(page, browserName, [page.locator("#code"), button(page, "Sign in")]);
  });

  test("focus moves through the sign-in and security page", async ({ page, browserName }) => {
    await enrolled(page, "uma");
    await expectOrder(page, browserName, securityPageOrder(page));
  });
});
