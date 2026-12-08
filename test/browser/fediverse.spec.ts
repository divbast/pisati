// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The Follow form, as a reader with JavaScript off takes it, by keyboard
// alone, on a site that federates (front.ts): it is sent once and answered
// with the form again, with what is wrong said first. And no page that a
// reader of a federating blog reaches loads a script, the Follow form's
// answers included; no content-security-policy violation is raised, which
// the suite's watcher sees only where JavaScript runs, so the form's
// answer is also checked in a context that runs it. The watcher is
// blind to the JavaScript-off context: its script never runs there.

import type { Request } from "@playwright/test";

import { signedInWriter, writer } from "./blogs.ts";
import { addReactions } from "./fedseed.ts";
import { counted, expectNoScript, origin, reactions } from "./fediverse.ts";
import { expect, test } from "./fixtures.ts";
import { nextKey } from "./focus.ts";
import { loaded } from "./posts.ts";
import { asReader, dateOf, eachOf, publishMany, setSite, setVisibility } from "./reading.ts";

test.describe.configure({ timeout: 180_000 });
test.use({ users: [writer], origin });

test("the Follow form works by keyboard with JavaScript off, and sends the form once", async ({
  page,
  pisati,
  newContext,
  baseURL,
  browserName,
}) => {
  await setSite(pisati, "federation", "on");
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  const blocked = await pisati.run(["federation", "block", "refused.example"]);
  expect(blocked.code, blocked.said).toBe(0);
  await asReader(
    () => newContext({ javaScriptEnabled: false }),
    baseURL ?? "",
    async (reader) => {
      const posted: string[] = [];
      reader.on("request", (request: Readonly<Request>) => {
        if (request.method() === "POST") {
          posted.push(request.url());
        }
      });
      await reader.goto("/uma/");
      const field = reader.getByLabel("Your fediverse address");
      // Tab moves on from the top of the page, through its links, to the field.
      const key = nextKey(browserName);
      await expect(async () => {
        await reader.keyboard.press(key);
        await expect(field).toBeFocused({ timeout: 100 });
      }).toPass();
      await reader.keyboard.type("@you@refused.example");
      await reader.keyboard.press(key);
      await expect(reader.getByRole("button", { name: "Follow" })).toBeFocused();
      await reader.keyboard.press("Enter");
      await expect(reader.getByRole("alert")).toHaveText(
        "Your server could not be found, or did not answer. Check the address and try again.",
      );
      await loaded(reader);
      expect(posted).toEqual([`${origin}/_/follow`]);
      // The answer is the form again, with what was typed kept, and nothing needs a script.
      await expect(reader.getByLabel("Your fediverse address")).toHaveValue("@you@refused.example");
      expect(await reader.locator("script").count()).toBe(0);
    },
  );
});

test("no page of a federating blog loads a script", async ({
  page,
  pisati,
  newContext,
  baseURL,
}) => {
  await setSite(pisati, "federation", "on");
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  await publishMany(
    page,
    blog,
    Object.values(counted).map((post, i) => ({
      title: post.title,
      slug: post.slug,
      text: post.text,
      date: dateOf(i),
    })),
  );
  addReactions(pisati, blog, reactions);
  await asReader(newContext, baseURL ?? "", async (reader) => {
    await eachOf(
      [
        "/uma/",
        `/uma/${counted.many.slug}`,
        `/uma/${counted.one.slug}`,
        `/uma/${counted.none.slug}`,
      ],
      (address) => expectNoScript(reader, address),
    );
    // The form's answer to text that is no address.
    await reader.goto("/uma/");
    await reader.getByLabel("Your fediverse address").fill("no address");
    const answered = reader.waitForResponse((response) => response.request().method() === "POST");
    await reader.getByRole("button", { name: "Follow" }).click();
    expect((await answered).headers()["content-security-policy"]).toContain("script-src 'none'");
    await expect(reader.getByRole("alert")).toBeVisible();
    await loaded(reader);
    expect(await reader.locator("script").count()).toBe(0);
  });
});
