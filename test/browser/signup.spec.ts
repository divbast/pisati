// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Sign-up in each of its modes, and invites, with axe-core on each page:
// open, the sign-in page offers the sign-up page, whose account sets
// itself up and is signed in; by approval, the form asks for a note, and
// the applicant's enrolment ends on the page that says the application
// waits, and, once the operator approves it, the applicant signs in;
// closed, the sign-up page says so, and an admin's invite, made on
// its invites page and shown once, makes an account all the same. None
// has a baseline yet.

import type { Page } from "@playwright/test";

import { giveCode, saveCodes, setUpApp, signIn } from "./enrolment.ts";
import { expect, expectNoAxeViolations, settle, test } from "./fixtures.ts";
import { elsewhere, savePassword } from "./journeys.ts";
import type { Ran } from "./users.ts";

/** The password each account the tests make sets. */
const phrase = "a passphrase for a new account";

/** The URL pisati user create prints at the end of its one line. */
const printed = /: (\S+\/link\/[\w-]{43})\n$/u;

/** Checks the page has no axe-core violation, once it is at rest. */
async function axe(page: Page): Promise<void> {
  await settle(page);
  await expectNoAxeViolations(page);
}

/**
 * Sets up how the account of page's session signs in, from /enrol: the
 * password typed twice, then the app, then the codes saved. It returns
 * the app's key.
 */
async function enrol(page: Page): Promise<string> {
  await expect(page).toHaveURL("/enrol");
  await savePassword(page, phrase);
  await expect(page).toHaveURL("/enrol/totp");
  const key = await setUpApp(page);
  await saveCodes(page);
  return key;
}

test("an open sign-up makes an account at once, which sets itself up and is signed in", async ({
  page,
  pisati,
}) => {
  const set = await pisati.run(["settings", "set", "signup-mode", "open"]);
  expect(set.code, set.said).toBe(0);
  await page.goto("/login");
  await page.getByRole("link", { name: "Don't have an account? Sign up" }).click();
  await expect(page).toHaveURL("/signup");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Create an account");
  await axe(page);

  // A name of the wrong form is said beside its field.
  await page.getByLabel("Username").fill("Bad_Name");
  await page.getByRole("button", { name: "Continue" }).click();
  await expect(page.getByLabel("Username")).toHaveAttribute("aria-invalid", "true");
  await expect(page.getByLabel("Username")).toHaveValue("Bad_Name");
  await axe(page);

  await page.getByLabel("Username").fill("sam");
  await page.getByRole("button", { name: "Continue" }).click();
  await enrol(page);
  await expect(page).toHaveURL("/account");
});

test("an application asks for a note, and its enrolment ends on the page that says it waits", async ({
  page,
  pisati,
}) => {
  const set = await pisati.run(["settings", "set", "signup-mode", "approval"]);
  expect(set.code, set.said).toBe(0);
  await page.goto("/signup");
  await expect(
    page.getByText("An admin looks at each application. Tell them a little about yourself."),
  ).toBeVisible();
  await axe(page);

  // Spaces alone are no note.
  await page.getByLabel("Username").fill("pat");
  await page.getByLabel("Why do you want to join?").fill("   ");
  await page.getByRole("button", { name: "Apply" }).click();
  await expect(page.getByLabel("Why do you want to join?")).toHaveAttribute("aria-invalid", "true");
  await expect(page.getByLabel("Username")).not.toHaveAttribute("aria-invalid");
  await axe(page);

  await page.getByLabel("Why do you want to join?").fill("I write about birds.");
  await page.getByRole("button", { name: "Apply" }).click();
  const key = await enrol(page);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Your application is waiting");
  await axe(page);

  // Approved with the command line, it signs in.
  const listed = await pisati.run(["signup", "list"]);
  expect(listed.stdout, listed.said).toContain('"I write about birds."');
  const approved = await pisati.run(["signup", "approve", "pat"]);
  expect(approved.code, approved.said).toBe(0);
  await signIn(page, "pat", phrase);
  await giveCode(page, key);
  await expect(page).toHaveURL("/account");
});

/**
 * Makes the admin ada with pisati user create, sets it up from its
 * one-time link, then signs it in on page, so that its session is full
 * and has just stepped up.
 */
async function signInNewAdmin(
  page: Page,
  run: (args: readonly string[]) => Promise<Ran>,
): Promise<void> {
  const made = await run(["user", "create", "ada", "--role", "admin"]);
  expect(made.code, made.said).toBe(0);
  await page.goto(new URL(printed.exec(made.stdout)?.[1] ?? "").pathname);
  await page.getByRole("button", { name: "Continue" }).click();
  const key = await enrol(page);
  await expect(page).toHaveURL("/login");
  await signIn(page, "ada", phrase);
  await giveCode(page, key);
  await expect(page).toHaveURL("/account");
}

/**
 * Opens the invite link on page, a browser of its own, makes the account
 * ivy with it and sets it up; then checks that the link, used up, no
 * longer works.
 */
async function redeem(page: Page, link: string): Promise<void> {
  await page.goto(new URL(link).pathname);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("You're invited");
  await axe(page);
  await page.getByLabel("Username").fill("ivy");
  await page.getByRole("button", { name: "Continue" }).click();
  await enrol(page);
  await expect(page).toHaveURL("/account");
  await page.goto(new URL(link).pathname);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("This link doesn't work");
  await axe(page);
}

test("while sign-up is closed, an admin's invite makes an account all the same", async ({
  newContext,
  page,
  pisati,
}) => {
  await page.goto("/signup");
  await expect(
    page.getByText("This site isn't taking new accounts. You need an invite."),
  ).toBeVisible();
  await axe(page);

  await signInNewAdmin(page, pisati.run);
  await page.goto("/account/invites");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Invites");
  await expect(page.getByLabel("Expires after")).toHaveValue("7d");
  await expect(page.getByLabel("How many accounts it can make")).toHaveValue("1");
  await axe(page);
  await page.getByRole("button", { name: "Make an invite" }).click();
  const link = await page.getByLabel("Copy this link now. It won't be shown again.").inputValue();
  expect(link).toMatch(/\/invite\/[\w-]{43}$/u);
  await expect(page.getByText("0 accounts made")).toBeVisible();
  await axe(page);
  // The link is shown once: the page shown again holds it no more, and
  // has made no second invite.
  await page.reload();
  await expect(page.getByLabel("Copy this link now. It won't be shown again.")).toHaveCount(0);
  await expect(page.getByText("0 accounts made")).toHaveCount(1);

  await elsewhere(newContext, async (guest) => {
    await redeem(guest, link);
  });
  await page.goto("/account/invites");
  await expect(page.getByText("1 account made")).toBeVisible();
  await expect(page.getByText("No longer works")).toBeVisible();
});
