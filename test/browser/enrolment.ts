// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The steps a browser test takes to set up an authenticator app and sign
// in with it, as a person does, from the pages alone.

import { setTimeout as sleep } from "node:timers/promises";

import type { Page } from "@playwright/test";

import { expect } from "./fixtures.ts";
import { clickAndLoad } from "./navigation.ts";
import { totpCode } from "./totp.ts";

/**
 * Sets up an app from the page that sets one up, which page shows: reads
 * the key the page writes, and confirms it with the code of the step
 * before now's, as a phone a little slow shows it, so that now's code
 * still signs in after. An account set up before confirms its current
 * password, current, on the same form, which asks for it; a first
 * enrolment, current "", is asked for none. It returns the key once the
 * codes page shows.
 */
export async function setUpApp(page: Page, current = ""): Promise<string> {
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Set up an authenticator app");
  // The key sits far down the page: read it once the page has loaded whole.
  await page.waitForLoadState("load");
  const key = (await page.locator(".totp-key code").textContent()) ?? "";
  expect(key).toMatch(/^[A-Z2-7]{32}$/u);
  // Found by its id, as the fields of enrol.spec.ts are.
  const field = page.locator("#current-password");
  if (current === "") {
    await expect(field).toHaveCount(0);
  } else {
    await field.fill(current);
  }
  // The step before now's code is refused once the next step begins, so
  // none is sent in the last seconds of a step: they are waited out.
  const left = 30_000 - (Date.now() % 30_000);
  if (left < stepMargin) {
    await sleep(left + 100);
  }
  await page.getByLabel("Code", { exact: true }).fill(totpCode(key, Date.now() - 30_000));
  await clickAndLoad(page, page.getByRole("button", { name: "Confirm" }));
  await expect(page).toHaveURL("/enrol/recovery-codes");
  return key;
}

// How long before a step ends setUpApp sends no code, in milliseconds:
// more than a code takes to reach the server, in any engine.
const stepMargin = 5_000;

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
  // Exactly: at localhost the page has "Sign in with a passkey" too.
  await clickAndLoad(page, page.getByRole("button", { name: "Sign in", exact: true }));
}

/** Gives the code page the app's code now, for key, and sends it. */
export async function giveCode(page: Page, key: string): Promise<void> {
  await expect(page).toHaveURL(/\/login\/code(?:\?|$)/u);
  await page.getByLabel("Code", { exact: true }).fill(totpCode(key, Date.now()));
  await page.getByRole("button", { name: "Sign in" }).click();
}
