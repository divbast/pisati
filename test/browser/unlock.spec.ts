// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A password blog's unlock, in every browser: a reader sent to the form
// from any address of the blog, a wrong password and then the right one,
// the reader then reading three addresses with no form, another browser
// still sent to it, and the writer's change of the password ending the
// unlock of a reader who had it.

import type { Page } from "@playwright/test";

import { writer } from "./blogs.ts";
import { expect, test } from "./fixtures.ts";
import { asReader, eachOf, setVisibility, blogPhrase } from "./reading.ts";
import { smallBlog } from "./readingblogs.ts";

test.use({ users: [writer] });

/**
 * Fills the unlock form page shows with typed, sends it, and returns once
 * the page the answer leads to has loaded. A click can return before the
 * browser sends the form, and an address opened then cancels it.
 */
async function typeIn(page: Page, typed: string): Promise<void> {
  await page.getByLabel("Password").fill(typed);
  const answered = page.waitForResponse(
    (r) => r.request().method() === "POST" && new URL(r.url()).pathname.endsWith("/unlock"),
  );
  const loaded = page.waitForEvent("load");
  await page.getByRole("button", { name: "Open the blog" }).click();
  await Promise.all([answered, loaded]);
}

/** Fails unless page, at address, was sent to the blog's unlock form, that returns to address. */
async function expectAskedFor(page: Page, address: string): Promise<void> {
  await page.goto(address);
  await expect(page).toHaveURL(`/uma/unlock?next=${encodeURIComponent(address)}`);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("uma is protected");
}

test("the wrong password, then the right one, which opens the address asked for", async ({
  page,
  newContext,
  baseURL,
}) => {
  const { blog } = await smallBlog(page);
  await setVisibility(page, blog, "password", blogPhrase);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await expectAskedFor(reader, "/uma/bridge");
    await typeIn(reader, `${blogPhrase}!`);
    await expect(reader.getByText("That password is not right.")).toBeVisible();
    await expect(reader.getByLabel("Password")).toHaveValue("");
    await typeIn(reader, blogPhrase);
    await expect(reader).toHaveURL("/uma/bridge");
    await expect(reader.getByRole("heading", { level: 1 })).toHaveText("The old bridge");
  });
});

test("an unlocked reader reads three addresses with no form, and another browser still gets it", async ({
  page,
  newContext,
  baseURL,
}) => {
  const { blog } = await smallBlog(page);
  await setVisibility(page, blog, "password", blogPhrase);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await expectAskedFor(reader, "/uma/");
    await typeIn(reader, blogPhrase);
    await expect(reader).toHaveURL("/uma/");
    await eachOf(
      [
        ["/uma/bridge", "The old bridge"],
        ["/uma/archive", "Archive"],
        ["/uma/tag/walking", "Posts tagged #walking"],
      ] as const,
      async ([address, heading]) => {
        await reader.goto(address);
        await expect(reader).toHaveURL(address);
        await expect(reader.getByRole("heading", { level: 1 })).toHaveText(heading);
        await expect(reader.getByLabel("Password")).toHaveCount(0);
      },
    );
    await asReader(newContext, baseURL ?? "", async (other) => {
      await expectAskedFor(other, "/uma/bridge");
    });
  });
});

test("changing the blog's password in another browser ends an unlock", async ({
  page,
  newContext,
  baseURL,
}) => {
  const { blog } = await smallBlog(page);
  await setVisibility(page, blog, "password", blogPhrase);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await expectAskedFor(reader, "/uma/");
    await typeIn(reader, blogPhrase);
    await reader.goto("/uma/bridge");
    await expect(reader.getByRole("heading", { level: 1 })).toHaveText("The old bridge");
    const changed = `${blogPhrase}, changed`;
    await setVisibility(page, blog, "password", changed);
    await expectAskedFor(reader, "/uma/evening");
    await typeIn(reader, blogPhrase);
    await expect(reader.getByText("That password is not right.")).toBeVisible();
    await typeIn(reader, changed);
    await expect(reader).toHaveURL("/uma/evening");
  });
});
