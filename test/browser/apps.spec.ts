// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Page } from "@playwright/test";
import { createHash, randomBytes } from "node:crypto";
import { tabTo } from "./admin.ts";
import { allowBlogs, giveRole, makeBlog, signedInWriter, writer } from "./blogs.ts";
import { giveCode } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { nextKey } from "./focus.ts";
import { phrase, signOut } from "./journeys.ts";
import { expectEveryLook, reload, startLight } from "./looks.ts";
import { setSite, setVisibility } from "./reading.ts";
import { fillTokenQuota, withLoopbackPage } from "./appseed.ts";

const client = "http://127.0.0.1/";
const callback = client + "callback";
const authorize = "/_/indieauth/authorize";

function address(
  scope: string,
  redirect = callback,
  verifier = randomBytes(32).toString("base64url"),
): string {
  const challenge = createHash("sha256").update(verifier).digest("base64url");
  return (
    authorize +
    "?" +
    new URLSearchParams({
      client_id: client,
      redirect_uri: redirect,
      response_type: "code",
      code_challenge_method: "S256",
      code_challenge: challenge,
      scope,
      state: "writing",
    }).toString()
  );
}

startLight();
test.use({ users: [writer] });
test.describe.configure({ timeout: 180_000 });

for (const scene of ["one", "several", "identity", "quota"] as const) {
  test(`app consent with ${scene}`, async ({ page, pisati }) => {
    await setSite(pisati, "apps", "on");
    const { blog } = await signedInWriter(page);
    await setVisibility(page, blog, "public");
    if (scene === "several") {
      await allowBlogs(pisati, 2);
      await setVisibility(page, await makeBlog(page, "notes"), "public");
    }
    if (scene === "quota") fillTokenQuota(pisati.database, writer.username);
    const seen: string[] = [];
    page.on("pageerror", (error: Readonly<Error>) => seen.push(error.message));
    await page.goto(address(scene === "identity" ? "profile" : "draft media"));
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(
      scene === "several"
        ? "The app at 127.0.0.1 wants to use one of your blogs"
        : 'The app at 127.0.0.1 wants to use your blog "uma"',
    );
    await expect(page.getByText("This app runs on your own computer.")).toBeVisible();
    if (scene === "several") {
      const choices = page.getByRole("group", { name: "Blog", exact: true });
      await expect(choices.getByRole("radio", { name: "uma" })).toBeVisible();
      await expect(choices.getByRole("radio", { name: "notes" })).toBeVisible();
    }
    if (scene === "identity") {
      await expect(page.getByText("It also learns the blog's title and address.")).toBeVisible();
      await expect(page.getByRole("button", { name: "Let it know this is my blog" })).toBeVisible();
    } else {
      await expect(page.getByRole("checkbox", { name: "draft" })).toBeChecked();
      await expect(page.getByText(/which this site doesn't give: media/u)).toBeVisible();
    }
    if (scene === "quota") {
      await expect(page.getByRole("alert")).toContainText("You have 25 tokens.");
      await expect(page.getByRole("button", { name: "Allow", exact: true })).toHaveCount(0);
    }
    await expectEveryLook(page, `app-consent-${scene}`, { retheme: reload });
    expect(seen).toEqual([]);
  });
}

test("app errors, the token form and the operator's apps setting", async ({ page, pisati }) => {
  await giveRole(pisati, "owner");
  await setSite(pisati, "apps", "on");
  await signedInWriter(page);
  const seen: string[] = [];
  page.on("pageerror", (error: Readonly<Error>) => seen.push(error.message));
  await page.goto(authorize);
  await expect(
    page.getByText("The app's request doesn't say which app it is, or where to return you."),
  ).toBeVisible();
  await expectEveryLook(page, "app-error", { retheme: reload });
  await page.goto("/account/tokens/new");
  await expect(page.getByRole("checkbox", { name: "draft" })).toHaveAccessibleDescription(
    "make new posts and pages as drafts only",
  );
  await expectEveryLook(page, "app-token-form", { retheme: reload });
  await page.goto("/admin/settings");
  await expect(
    page
      .getByRole("group", { name: "Writers can approve writing apps apps" })
      .getByRole("radio", { name: "On" }),
  ).toBeChecked();
  await expectEveryLook(page, "app-settings", { retheme: reload });
  expect(seen).toEqual([]);
});

test("a faulty app request returns to the app after signing in", async ({ page, pisati }) => {
  await setSite(pisati, "apps", "on");
  const { key } = await signedInWriter(page);
  await signOut(page);
  await withLoopbackPage("<title>Writing app</title>", async (origin) => {
    const faulty = address("draft", origin + "/callback").replace("response_type=code", "");
    await page.goto(faulty);
    await page.getByLabel("Username").fill(writer.username);
    await page.getByLabel("Password").fill(phrase);
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
    await giveCode(page, key);
    await expect(page).toHaveTitle("Writing app");
    expect(new URL(page.url()).searchParams.get("error")).toBe("unsupported_response_type");
  });
});

/** Keep the grant live while its two calendar dates stay fixed in screenshots. */
async function stillTokenDates(page: Page): Promise<void> {
  async function show(label: string, date: string): Promise<void> {
    const line = page.getByRole("listitem").getByText(new RegExp(`^${label} `, "u"));
    await expect(line).toHaveText(new RegExp(`^${label} \\d{1,2} [A-Z][a-z]{2}(?: \\d{4})?$`, "u"));
    await line.evaluate((element, text) => {
      element.textContent = text;
    }, `${label} ${date}`);
  }
  await Promise.all([show("made", "19 Dec"), show("ends", "19 Mar 2027")]);
}

test("a writer approves draft access with the keyboard and JavaScript disabled", async ({
  page,
  pisati,
  newContext,
  browserName,
}) => {
  await setSite(pisati, "apps", "on");
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  const context = await newContext({ javaScriptEnabled: false });
  await context.addCookies(await page.context().cookies());
  const consent = await context.newPage();
  await withLoopbackPage("<title>Writing app</title>", async (origin) => {
    const redirect = origin + "/callback";
    const verifier = randomBytes(32).toString("base64url");
    await consent.goto(address("draft", redirect, verifier));
    await expect(consent.getByRole("checkbox", { name: "draft" })).toBeChecked();
    await tabTo(
      consent,
      nextKey(browserName),
      consent.getByRole("button", { name: "Allow", exact: true }),
    );
    await consent.keyboard.press("Enter");
    await expect(consent).toHaveTitle("Writing app");
    const returned = new URL(consent.url());
    expect(returned.searchParams.has("code")).toBe(true);
    expect(returned.searchParams.get("state")).toBe("writing");
    const grant = await fetch(new URL("/_/indieauth/token", page.url()), {
      method: "POST",
      body: new URLSearchParams({
        grant_type: "authorization_code",
        code: returned.searchParams.get("code") ?? "",
        client_id: client,
        redirect_uri: redirect,
        code_verifier: verifier,
      }),
    });
    expect(grant.status).toBe(200);
    await grant.body?.cancel();
  });
  const seen: string[] = [];
  page.on("pageerror", (error: Readonly<Error>) => seen.push(error.message));
  await page.goto("/account/tokens");
  await expect(page.getByText("127.0.0.1, an app", { exact: true })).toBeVisible();
  await expect(page.getByText(/draft/u).first()).toBeVisible();
  await stillTokenDates(page);
  await expectEveryLook(page, "app-token-list", { retheme: { again: stillTokenDates } });
  expect(seen).toEqual([]);
});

test("the writer can refuse a writing app or confirm only their blog identity", async ({
  page,
  pisati,
}) => {
  await setSite(pisati, "apps", "on");
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  await withLoopbackPage("<title>Writing app</title>", async (origin) => {
    const redirect = origin + "/callback";
    await page.goto(address("draft", redirect));
    await page.getByRole("button", { name: "Refuse" }).click();
    await expect(page).toHaveTitle("Writing app");
    const refusal = new URL(page.url()).searchParams;
    expect(refusal.get("error")).toBe("access_denied");
    expect(refusal.has("code")).toBe(false);
    expect(refusal.get("state")).toBe("writing");

    await page.goto(address("profile", redirect));
    await page.getByRole("button", { name: "Let it know this is my blog" }).click();
    await expect(page).toHaveTitle("Writing app");
    const identity = new URL(page.url()).searchParams;
    expect(identity.has("code")).toBe(true);
    expect(identity.has("error")).toBe(false);
    expect(identity.get("state")).toBe("writing");
  });
  await page.goto("/account/tokens");
  await expect(page.getByText("You have no tokens.")).toBeVisible();
});
