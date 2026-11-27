// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The steps a browser test takes to set up an authenticator app and sign
// in with it, as a person does, from the pages alone.

import type { Page } from "@playwright/test";

import { expect } from "./fixtures.ts";
import { totpCode } from "./totp.ts";

/**
 * Sets up an app from the page that sets one up, which page shows: reads
 * the key the page writes, and confirms it with the code of the step
 * before now's, as a phone a little slow shows it, so that now's code
 * still signs in after. It returns the key once the codes page shows.
 */
export async function setUpApp(page: Page): Promise<string> {
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Set up an authenticator app");
  const key = (await page.locator(".totp-key code").textContent()) ?? "";
  expect(key).toMatch(/^[A-Z2-7]{32}$/u);
  await page.getByLabel("Code", { exact: true }).fill(totpCode(key, Date.now() - 30_000));
  await page.getByRole("button", { name: "Confirm" }).click();
  await expect(page).toHaveURL("/enrol/recovery-codes");
  return key;
}

/** Ticks the box that says the codes are saved, and finishes. */
export async function saveCodes(page: Page): Promise<void> {
  await page.getByLabel("I have saved these codes").check();
  await page.getByRole("button", { name: "Finish" }).click();
}

/**
 * Signs in from the sign-in page as username with password, and waits
 * for the page that answers.
 */
export async function signIn(page: Page, username: string, password: string): Promise<void> {
  await page.goto("/login");
  await page.getByLabel("Username").fill(username);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForLoadState();
}

/** Gives the code page the app's code now, for key, and sends it. */
export async function giveCode(page: Page, key: string): Promise<void> {
  await expect(page).toHaveURL("/login/code");
  await page.getByLabel("Code", { exact: true }).fill(totpCode(key, Date.now()));
  await page.getByRole("button", { name: "Sign in" }).click();
}
