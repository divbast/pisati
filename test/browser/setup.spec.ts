// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A new site, with axe-core on each page: given a setup token, its setup
// page makes the owner, who sets up how it signs in as any account does,
// and the page is then gone; given none, every page says the site is not
// set up yet, until the owner pisati user create makes sets itself up by
// its link. None has a baseline yet.

import type { Page } from "@playwright/test";

import { giveCode, saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expect, expectNoAxeViolations, settle, test } from "./fixtures.ts";

/** The password the owner sets and signs in with. */
const phrase = "a passphrase for the site's owner";

/** The URL pisati user create prints at the end of its one line. */
const printed = /: (\S+\/link\/[\w-]{43})\n$/u;

/**
 * Sends the setup page that page shows a wrong token, with the name owen,
 * and checks the page that answers: it says so beside the token's field,
 * which is marked at fault and described by it, the username's not; it
 * keeps the name, and not the token.
 */
async function sendWrongToken(page: Page): Promise<void> {
  await page.getByLabel("Setup token").fill(`${"A".repeat(42)}E=`);
  await page.getByLabel("Username").fill("owen");
  await page.getByRole("button", { name: "Set up" }).click();
  await expect(page.getByRole("alert")).toHaveText("That setup token is wrong.");
  await expect(page.getByLabel("Setup token")).toHaveAttribute("aria-invalid", "true");
  await expect(page.getByLabel("Setup token")).toHaveAccessibleDescription(
    "That setup token is wrong.",
  );
  await expect(page.getByLabel("Username")).not.toHaveAttribute("aria-invalid");
  await expect(page.getByLabel("Username")).toHaveValue("owen");
  await expect(page.getByLabel("Setup token")).toHaveValue("");
}

test("the setup page makes the owner, who sets up how it signs in, and is then gone", async ({
  page,
  pisati,
}) => {
  const shown = await page.goto("/setup");
  expect(shown?.status()).toBe(200);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Set up this site");
  await settle(page);
  await expectNoAxeViolations(page);

  // The token's field is text, which no password manager keeps.
  await expect(page.getByLabel("Setup token")).toHaveAttribute("type", "text");
  await expect(page.getByLabel("Setup token")).toHaveAttribute("autocomplete", "one-time-code");

  await sendWrongToken(page);
  await settle(page);
  await expectNoAxeViolations(page);

  // Pasted with space around it, which is trimmed.
  await page.getByLabel("Setup token").fill(` ${pisati.setupToken} `);
  await page.getByRole("button", { name: "Set up" }).click();
  await expect(page).toHaveURL("/enrol");
  await page.locator("#new-password").fill(phrase);
  await page.locator("#new-password-again").fill(phrase);
  await page.getByRole("button", { name: "Save password" }).click();
  await expect(page).toHaveURL("/enrol/totp");
  const key = await setUpApp(page);
  await saveCodes(page);
  // The setup token is no one-time link: its enrolment signs the owner in.
  await expect(page).toHaveURL("/account");

  const gone = await page.goto("/setup");
  expect(gone?.status()).toBe(404);
  await page.getByRole("banner").getByRole("button", { name: "Sign out", exact: true }).click();
  await expect(page).toHaveURL("/");
  await signIn(page, "owen", phrase);
  await giveCode(page, key);
  await expect(page).toHaveURL("/account");
});

test.describe("with no setup token", () => {
  test.use({ setUp: "none" });

  test("every page says the site is not set up, until the owner the command line made sets itself up", async ({
    page,
    pisati,
  }) => {
    const signInPage = await page.goto("/login");
    expect(signInPage?.status()).toBe(503);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("This site isn't set up yet");
    const homePage = await page.goto("/");
    expect(homePage?.status()).toBe(503);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("This site isn't set up yet");
    await expect(
      page.getByText("Its owner hasn't finished setting it up. Try again later."),
    ).toBeVisible();
    await settle(page);
    await expectNoAxeViolations(page);
    const setup = await page.goto("/setup");
    expect(setup?.status()).toBe(404);

    const made = await pisati.run(["user", "create", "olga", "--role", "owner"]);
    expect(made.code, made.said).toBe(0);
    const link = printed.exec(made.stdout)?.[1] ?? "";
    await page.goto(new URL(link).pathname);
    await page.getByRole("button", { name: "Continue" }).click();
    await expect(page).toHaveURL("/enrol");
    await page.locator("#new-password").fill(phrase);
    await page.locator("#new-password-again").fill(phrase);
    await page.getByRole("button", { name: "Save password" }).click();
    const key = await setUpApp(page);
    await saveCodes(page);
    // Set up: its pages are served again.
    await expect(page).toHaveURL("/login");
    await signIn(page, "olga", phrase);
    await giveCode(page, key);
    await expect(page).toHaveURL("/account");
    const home = await page.goto("/");
    expect(home?.status()).toBe(200);
  });
});
