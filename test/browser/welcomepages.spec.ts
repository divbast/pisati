// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pages before an account signs in, each in both themes, at a
// desktop's width and a phone's, with axe-core and the platform's
// baselines (looks.ts): the setup page and the page of a site not set
// up; a one-time link, and the same link once used; the sign-up page in
// each mode; and an admin's invites page, with an invite just made, and
// the page its link opens.

import { giveCode, signIn } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { enrolByLink, enrolNew, madeByCLI, phrase } from "./journeys.ts";
import { expectEveryLook, startLight } from "./looks.ts";

startLight();
test.describe.configure({ timeout: 120_000 });

test("the setup page", async ({ page }) => {
  const shown = await page.goto("/setup");
  expect(shown?.status()).toBe(200);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Set up this site");
  await expectEveryLook(page, "setup");
});

test.describe("with no setup token", () => {
  test.use({ setUp: "none" });

  test("the page of a site not set up", async ({ page }) => {
    const shown = await page.goto("/login");
    expect(shown?.status()).toBe(503);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("This site isn't set up yet");
    await expectEveryLook(page, "not-set-up");
  });
});

test("a one-time link's page, and the same link once used", async ({ page, pisati }) => {
  const link = await madeByCLI(pisati, "lior");
  await page.goto(link);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Set up sign-in for lior");
  await expectEveryLook(page, "link");
  await page.getByRole("button", { name: "Continue" }).click();
  await enrolNew(page);
  await expect(page).toHaveURL("/login");
  await page.goto(link);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("This link doesn't work");
  await expectEveryLook(page, "dead-link");
});

test("the sign-up page while sign-up is closed, by approval, and open", async ({
  page,
  pisati,
}) => {
  await page.goto("/signup");
  await expect(
    page.getByText("This site isn't taking new accounts. You need an invite."),
  ).toBeVisible();
  await expectEveryLook(page, "sign-up-closed");

  const approval = await pisati.run(["settings", "set", "signup-mode", "approval"]);
  expect(approval.code, approval.said).toBe(0);
  await page.goto("/signup");
  await expect(page.getByLabel("Why do you want to join?")).toBeVisible();
  await expectEveryLook(page, "sign-up-approval");

  const open = await pisati.run(["settings", "set", "signup-mode", "open"]);
  expect(open.code, open.said).toBe(0);
  await page.goto("/signup");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Create an account");
  await expectEveryLook(page, "sign-up-open");
});

test("an admin's invites page, with an invite just made, and the page its link opens", async ({
  browser,
  page,
  pisati,
}) => {
  await enrolByLink(page, pisati, "ada", "admin");
  const { key } = await enrolNew(page);
  await signIn(page, "ada", phrase);
  await giveCode(page, key);
  await page.goto("/account/invites");
  await page.getByRole("button", { name: "Make an invite" }).click();
  const shown = page.getByLabel("Copy this link now. It won't be shown again.");
  const link = await shown.inputValue();
  expect(link).toMatch(/\/invite\/[\w-]{43}$/u);
  await expectEveryLook(page, "invites", { masked: [shown] });

  const guest = await browser.newContext({ baseURL: pisati.url });
  try {
    const invited = await guest.newPage();
    await invited.goto(new URL(link).pathname);
    await expect(invited.getByRole("heading", { level: 1 })).toHaveText("You're invited");
    await expectEveryLook(invited, "invite");
  } finally {
    await guest.close();
  }
});
