// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The sign-in form, answered: a wrong password gets the page again,
// saying so, and the right one, of an account with no second factor, a
// session that may only set one up. The sign-in and security page lists
// this browser's full session, and signs it out. None has a baseline yet.

import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

import type { Page } from "@playwright/test";

import { expect, expectNoAxeViolations, settle, test } from "./fixtures.ts";
import { serve } from "./pisati.ts";
import { newSession, signedIn, user } from "./users.ts";

/** The password robin signs in with. */
const phrase = "a passphrase of some length";

/** The full session of robin's that a test's browser may send. */
const robinsSession = newSession();

test.use({ users: [signedIn(user("robin", phrase), robinsSession)] });

/** Signs in from the sign-in page as robin, with typed, and waits for the answer. */
async function signIn(page: Page, typed: string): Promise<number> {
  await page.goto("/login");
  await page.getByLabel("Username").fill("robin");
  await page.getByLabel("Password").fill(typed);
  const answer = page.waitForResponse(
    (response) =>
      response.request().method() === "POST" && new URL(response.url()).pathname === "/login",
  );
  await page.getByRole("button", { name: "Sign in" }).click();
  return (await answer).status();
}

test("a wrong password gets the sign-in page again, saying so", async ({ page }) => {
  expect(await signIn(page, `${phrase}!`)).toBe(200);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Sign in");
  await expect(page.getByRole("alert")).toHaveText("The username or password is wrong.");
  await expect(page.getByLabel("Username")).toHaveValue("robin");
  await expect(page.getByLabel("Password")).toHaveValue("");
  // The pointer still rests where it clicked, and a button the new page
  // has there takes its hover colour.
  await settle(page);
  await expectNoAxeViolations(page);
});

test("the right password alone is sent to set up a second factor", async ({ page }) => {
  expect(await signIn(page, phrase)).toBe(303);
  await expect(page).toHaveURL("/enrol");
});

test("the sign-in and security page lists this browser's session, and signs it out", async ({
  context,
  page,
  pisati,
}) => {
  // Over plain http, on loopback, the session cookie has no __Host- prefix.
  await context.addCookies([{ name: "pisati-sid", value: robinsSession, url: pisati.url }]);
  await page.goto("/account");
  await expect(page).toHaveURL("/account");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Sign-in and security");
  await expect(page.getByRole("heading", { level: 2 })).toHaveText("Where you're signed in");
  // Found within main, not by the section's region and name: in
  // Playwright's Firefox, a region looked up by name beside axe-core's run
  // crashes the page.
  const session = page.getByRole("main").getByRole("listitem");
  await expect(session).toHaveCount(1);
  await expect(session).toHaveAttribute("aria-current", "true");
  await expect(session).toContainText("This browser");
  await settle(page);
  await expectNoAxeViolations(page);

  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL("/");
  await page.goto("/account");
  await expect(page).toHaveURL("/login?next=%2Faccount");
});

// The suite refuses a user Pisati would refuse, before anything serves, in
// Pisati's own words, rather than let a test fail later as if its password
// were wrong.
test("a test's user that Pisati refuses stops the test at once", async ({
  pisatiBinary,
  seedBinary,
}) => {
  const dir = await mkdtemp(join(tmpdir(), "pisati-browser-"));
  try {
    await expect(
      serve(pisatiBinary, seedBinary, dir, [user("admin", phrase)], async () => {
        await Promise.resolve();
      }),
    ).rejects.toThrow("Pisati keeps that name for itself");
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});
