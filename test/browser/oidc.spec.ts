// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Sign-in with an OpenID Connect provider, the whole flow in a browser:
// the sign-in page's button posts to Pisati, whose page sends the browser
// on to the provider with a meta refresh, as the strict CSP's
// form-action 'self' allows; the provider signs its user in and sends the
// browser back to the redirect URI, where Pisati checks the answer and
// signs the browser in. The provider is the suite's own fake, on
// loopback, which Pisati reaches as its issuer's host is exempt from the
// outbound guard. Chromium alone runs it: the flow is the same in every
// engine, and the other suites cover the pages it passes.

import { expect, test } from "./fixtures.ts";

test.use({ providerUser: { subject: "subject-1", preferred: "olive", amr: ["mfa"] } });

test.skip(
  ({ browserName }) => browserName !== "chromium",
  "the provider's flow runs in Chromium alone",
);

test("a first sign-in with the provider makes an account and signs it in", async ({
  page,
  pisati,
  provider,
}) => {
  if (provider === null) {
    throw new Error("the test has no provider");
  }
  const ran = await pisati.run(["settings", "set", "signup-mode", "open"]);
  expect(ran.code, ran.said).toBe(0);

  await page.goto("/login");
  const button = page.getByRole("button", { name: `Sign in with ${provider.name}` });
  await expect(button).toBeVisible();
  await button.click();

  // The meta refresh has gone to the provider, which has sent the browser
  // back, signed in, to its account's page.
  await expect(page).toHaveURL(/\/account$/u);
  await expect(page.getByRole("heading", { level: 1, name: "Sign-in and security" })).toBeVisible();
  await expect(page.getByText(`Linked to ${provider.name}`)).toBeVisible();
  expect(provider.exchanged()).toBe(1);

  // The callback's address held the code and the state: the browser went
  // on from it, and keeps neither in its address bar.
  expect(page.url()).not.toContain("code=");
});

test("the provider's page answers no-store, and sends no Referer on", async ({
  page,
  provider,
}) => {
  if (provider === null) {
    throw new Error("the test has no provider");
  }
  const answers: { status: number; cacheControl: string; referrerPolicy: string }[] = [];
  page.on("response", (response) => {
    if (new URL(response.url()).pathname === "/oidc/start") {
      const headers = response.headers();
      answers.push({
        status: response.status(),
        cacheControl: headers["cache-control"] ?? "",
        referrerPolicy: headers["referrer-policy"] ?? "",
      });
    }
  });
  await page.goto("/login");
  await page.getByRole("button", { name: `Sign in with ${provider.name}` }).click();
  // Sign-up is closed, as by default: the first sign-in is refused.
  await expect(
    page.getByText("This site isn't taking new accounts. You need an invite."),
  ).toBeVisible();
  expect(answers).toEqual([
    { status: 200, cacheControl: "no-store", referrerPolicy: "no-referrer" },
  ]);
});
