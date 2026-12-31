// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Subscribing to a blog by email, each page in both themes, at a desktop's
// width and a phone's, with axe-core and the platform's baselines
// (looks.ts): the form in a blog's footer and the one a post places; the
// answers to an address that is no address and to one that is; the pages
// of the mailed links that confirm and that unsubscribe, and their
// answers; and, on a site for its members alone, a member's one-button
// form and the line that asks for an address first. The first test is the
// flow too: a reader subscribes and confirms from the mail, a post is
// published with no wait and reaches both readers, one unsubscribes from
// the newsletter's link, and the next post reaches the other alone.

import type { BrowserContext, Page } from "@playwright/test";

import { signedInWriter } from "./blogs.ts";
import { expect, test, themeCookie } from "./fixtures.ts";
import { elsewhere, enrolled, phrase } from "./journeys.ts";
import { expectEveryLook, reload, startLight } from "./looks.ts";
import { confirmAddress, mailedLink, turnNewsletterOn } from "./mailjourneys.ts";
import type { Mail } from "./mailbox.ts";
import { clickAndLoad } from "./navigation.ts";
import { writePost } from "./posts.ts";
import { setSite, setVisibility } from "./reading.ts";
import { user } from "./users.ts";

startLight();
test.describe.configure({ timeout: 120_000 });

test.use({ users: [[user("uma", phrase), user("mina", phrase)], { scope: "test" }], mailOn: true });

/** Fails the test when it has no mail relay, and returns it. */
function relayOf(mail: Mail | null): Mail {
  if (mail === null) {
    throw new Error("the test has no mail relay");
  }
  return mail;
}

/** Opens a browser of a reader on the light theme, runs use with its page, and closes it. */
async function asVisitor(
  open: () => Promise<BrowserContext>,
  url: string,
  use: (page: Page) => Promise<void>,
): Promise<void> {
  await elsewhere(open, async (page, context) => {
    await context.addCookies([{ name: themeCookie, value: "light", url }]);
    await use(page);
  });
}

/** Subscribes address from the footer form of the blog page shows, and returns the link its mail carries. */
async function subscribeFromFooter(
  page: Page,
  mail: Mail,
  base: string,
  address: string,
): Promise<string> {
  await page.goto("/uma");
  await page.getByLabel("Your email address").fill(address);
  await clickAndLoad(page, page.getByRole("button", { name: "Subscribe" }));
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Check your inbox");
  const confirm = await mail.arrives(address, "Confirm your subscription to uma");
  return mailedLink(mail, confirm.text, `${base}/_/subscription/`);
}

/** Looks at the blog's two forms, then at the answer to text that is no address. */
async function formsAndRefusal(reader: Page): Promise<void> {
  await reader.goto("/uma");
  await expect(reader.getByRole("heading", { name: "Get new posts by email" })).toBeVisible();
  await expectEveryLook(reader, "subscribe-footer", { retheme: reload });
  await reader.goto("/uma/welcome");
  await expect(reader.getByRole("heading", { name: "Get new posts by email" })).toHaveCount(1);
  await expectEveryLook(reader, "subscribe-in-post", { retheme: reload });

  // Text that is no address, sent past the browser's own check, says so
  // and shows the form again.
  await reader.goto("/uma");
  await reader.locator("form.subscribe-form").evaluate((form: HTMLFormElement) => {
    form.noValidate = true;
  });
  await reader.getByLabel("Your email address").fill("not an address");
  await clickAndLoad(reader, reader.getByRole("button", { name: "Subscribe" }));
  await expect(reader.getByRole("alert")).toHaveText("Type an address such as you@example.org.");
  await expectEveryLook(reader, "subscribe-invalid", { retheme: "attributes" });
}

/** Subscribes reader@example.org, looking at each page of the way, and confirms it. */
async function subscribedWithLooks(reader: Page, mail: Mail, base: string): Promise<void> {
  await reader.getByLabel("Your email address").fill("reader@example.org");
  await clickAndLoad(reader, reader.getByRole("button", { name: "Subscribe" }));
  await expect(reader.getByRole("status")).toContainText("a link to confirm is on its way");
  await expectEveryLook(reader, "subscribe-sent");
  const confirm = await mail.arrives("reader@example.org", "Confirm your subscription to uma");
  await reader.goto(await mailedLink(mail, confirm.text, `${base}/_/subscription/`));
  await expect(reader.getByRole("heading", { level: 1 })).toHaveText("Subscribe to uma?");
  await expectEveryLook(reader, "subscribe-confirm", { retheme: reload });
  await clickAndLoad(reader, reader.getByRole("button", { name: "Confirm subscription" }));
  await expect(reader.getByRole("status")).toContainText("You're subscribed to uma.");
  await expectEveryLook(reader, "subscribe-confirmed");
}

/** Opens the unsubscribe link, looking at its page and its answer, and presses its button. */
async function unsubscribedWithLooks(reader: Page, link: string): Promise<void> {
  await reader.goto(link);
  await expect(reader.getByRole("heading", { level: 1 })).toHaveText("Unsubscribe");
  await expectEveryLook(reader, "unsubscribe", { retheme: reload });
  await clickAndLoad(reader, reader.getByRole("button", { name: "Unsubscribe" }));
  await expect(reader.getByRole("status")).toHaveText(
    "You're unsubscribed. You will get no more posts from this blog.",
  );
  await expectEveryLook(reader, "unsubscribed");
}

test("readers subscribe from the blog, a post reaches them, and one unsubscribes", async ({
  newContext,
  page,
  mail: relay,
  pisati,
}) => {
  const mail = relayOf(relay);
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  await turnNewsletterOn(page, blog);
  const welcome = 'A first post.\n\n<div data-pisati="subscribe"></div>\n\nThat is all.';
  await writePost(page, blog, { title: "Welcome", slug: "welcome", text: welcome }, "publish");

  await asVisitor(newContext, pisati.url, async (reader) => {
    await formsAndRefusal(reader);
    await subscribedWithLooks(reader, mail, pisati.url);
  });
  await asVisitor(newContext, pisati.url, async (other) => {
    await other.goto(await subscribeFromFooter(other, mail, pisati.url, "other@example.org"));
    await clickAndLoad(other, other.getByRole("button", { name: "Confirm subscription" }));
    await expect(other.getByRole("status")).toContainText("You're subscribed to uma.");
  });

  await writePost(page, blog, { title: "First news", text: "Something happened." }, "publish");
  const mailed = await mail.arrives("reader@example.org", "First news");
  await mail.arrives("other@example.org", "First news");
  expect(mailed.headers["list-unsubscribe-post"]).toEqual(["List-Unsubscribe=One-Click"]);
  await asVisitor(newContext, pisati.url, async (reader) => {
    await unsubscribedWithLooks(
      reader,
      await mailedLink(mail, mailed.text, `${pisati.url}/_/unsubscribe/`),
    );
  });

  // The other reader's copy of the next post has come: had the first
  // reader's been sent, it would have come with it.
  await writePost(page, blog, { title: "Second news", text: "More happened." }, "publish");
  await mail.arrives("other@example.org", "Second news");
  const held = await mail.messages();
  expect(
    held.filter((each) => each.to.includes("reader@example.org") && each.subject === "Second news"),
  ).toEqual([]);
});

test("on a site for its members, a member subscribes with the account's address", async ({
  newContext,
  page,
  mail: relay,
  pisati,
}) => {
  const mail = relayOf(relay);
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  await turnNewsletterOn(page, blog);
  await setSite(pisati, "members-only", "on");

  await elsewhere(newContext, async (member, context) => {
    await context.addCookies([{ name: themeCookie, value: "light", url: pisati.url }]);
    const { codes } = await enrolled(member, "mina");
    const [first] = codes;
    if (first === undefined) {
      throw new Error("the account has no recovery code");
    }
    // With no address, the form is a line that asks for one first.
    await member.goto("/uma");
    await expect(
      member.getByRole("link", {
        name: "To subscribe, add an email address to your account first.",
      }),
    ).toBeVisible();
    await expectEveryLook(member, "subscribe-add-address", { retheme: reload });

    await confirmAddress(member, mail, "mina@example.org", first);
    await member.goto("/uma");
    await expect(
      member.getByRole("button", { name: "Subscribe with your account's address" }),
    ).toBeVisible();
    await expectEveryLook(member, "subscribe-member", { retheme: reload });
    await clickAndLoad(
      member,
      member.getByRole("button", { name: "Subscribe with your account's address" }),
    );
    await expect(member.getByRole("status")).toHaveText(
      "You're subscribed. Each new post will reach your account's email address.",
    );
    await expectEveryLook(member, "subscribed-member", { retheme: "attributes" });
  });
});

test("an address with letters beyond ASCII before the @ is taken", async ({
  newContext,
  page,
  pisati,
}) => {
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  await turnNewsletterOn(page, blog);

  // The browser's own check refuses such an address, so the form leaves
  // the check to the server.
  await asVisitor(newContext, pisati.url, async (reader) => {
    await reader.goto("/uma");
    await reader.getByLabel("Your email address").fill("élodie@example.org");
    await clickAndLoad(reader, reader.getByRole("button", { name: "Subscribe" }));
    await expect(reader.getByRole("status")).toContainText("a link to confirm is on its way");
  });
});
