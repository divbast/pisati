// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pages of a sign-in with the OIDC provider, the suite's fake
// (provider.ts): the page a first sign-in chooses a username on, when
// the provider's suggests one Pisati keeps for itself, in both themes, at
// a desktop's width and a phone's, with axe-core and the platform's
// baselines (looks.ts), and what it says of a name it refuses, beside
// the field; and the page that sends the browser on to the provider, with
// axe-core, held where it is by an answer of 204 from the provider, as
// it has no baseline: its meta refresh leaves it at once.

import { expectAtFault } from "./fielderror.ts";
import type { Route } from "@playwright/test";

import { expect, expectNoAxeViolations, settle, test } from "./fixtures.ts";
import { expectEveryLook, startLight } from "./looks.ts";

startLight();
test.describe.configure({ timeout: 120_000 });

test.use({ providerUser: { subject: "subject-1", preferred: "admin", amr: ["mfa"] } });

test("the page a first sign-in chooses a username on", async ({ page, pisati, provider }) => {
  const open = await pisati.run(["settings", "set", "signup-mode", "open"]);
  expect(open.code, open.said).toBe(0);
  await page.goto("/login");
  await page.getByRole("button", { name: `Sign in with ${provider?.name ?? ""}` }).click();
  await expect(page).toHaveURL(/\/oidc\/username$/u);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Choose a username");
  await expectEveryLook(page, "choose-username");

  await page.locator("#username").fill("admin");
  await page.getByRole("button", { name: "Continue" }).click();
  await expectAtFault([page.locator("#username")], "That username is reserved. Choose another.");
});

test("the page that sends the browser on to the provider", async ({ page, provider }) => {
  const issuer = provider?.issuer ?? "";
  await page.route(`${issuer}/authorize**`, (route: Readonly<Route>) =>
    route.fulfill({ status: 204 }),
  );
  await page.goto("/login");
  const answer = page.waitForResponse((response) => response.url().endsWith("/oidc/start"));
  await page.getByRole("button", { name: `Sign in with ${provider?.name ?? ""}` }).click();
  expect((await answer).status()).toBe(200);
  await expect(page).toHaveURL(/\/oidc\/start$/u);
  await expect(page.getByRole("heading", { level: 1 }).getByRole("link")).toHaveAttribute(
    "href",
    new RegExp(`^${issuer}/authorize\\?`, "u"),
  );
  // WebKit starts the navigation's fade before the provider's answer.
  await settle(page);
  await expectNoAxeViolations(page);
});
