// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A blog's newsletter from its owner's side, each page in both themes, at a
// desktop's width and a phone's, with axe-core and the platform's
// baselines (looks.ts): the newsletter settings, off, saved, and paused by
// the site; the subscribers page, empty, with a member and a reader, and
// after one is removed; and a post's email page before the newsletter,
// as a draft, with a test sent, waiting, sent, and skipped.

import type { BrowserContext, Page } from "@playwright/test";

import { signedInWriter } from "./blogs.ts";
import { expect, test, themeCookie } from "./fixtures.ts";
import { elsewhere, enrolled, phrase } from "./journeys.ts";
import { expectEveryLook, phone, reload, startLight } from "./looks.ts";
import { confirmAddress, mailedLink, turnNewsletterOn } from "./mailjourneys.ts";
import type { Mail } from "./mailbox.ts";
import { clickAndLoad } from "./navigation.ts";
import type { Pisati } from "./pisati.ts";
import { editPost, writePost } from "./posts.ts";
import { setSite, setVisibility } from "./reading.ts";
import { totpCode } from "./totp.ts";
import { user } from "./users.ts";

startLight();
test.describe.configure({ timeout: 180_000 });

test.use({ users: [[user("uma", phrase), user("mina", phrase)], { scope: "test" }], mailOn: true });

/** Fails the test when it has no mail relay, and returns it. */
function relayOf(mail: Mail | null): Mail {
  if (mail === null) {
    throw new Error("the test has no mail relay");
  }
  return mail;
}

/** Has the reader at address subscribe to the blog from its page, as page, a visitor's, and confirm it from the mail. */
async function subscribe(page: Page, mail: Mail, base: string, address: string): Promise<void> {
  await page.goto("/uma");
  await page.getByLabel("Your email address").fill(address);
  await clickAndLoad(page, page.getByRole("button", { name: "Subscribe" }));
  const confirm = await mail.arrives(address, "Confirm your subscription to uma");
  await page.goto(await mailedLink(mail, confirm.text, `${base}/_/subscription/`));
  await clickAndLoad(page, page.getByRole("button", { name: "Confirm subscription" }));
  await expect(page.getByRole("status")).toContainText("You're subscribed to uma.");
}

/** The address of the email page of the post id. */
function emailPage(id: string): string {
  return `/posts/${id}/email`;
}

/** Looks at the newsletter's settings of the blog, off, saved, and paused by the site. */
async function settingsLooks(page: Page, pisati: Pisati, blog: string): Promise<void> {
  await page.goto(`/blogs/${blog}/newsletter`);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Email newsletter");
  await expect(page.getByText("Paused: subscriptions are off.")).toBeVisible();
  await expectEveryLook(page, "newsletter-off", { retheme: reload });

  await turnNewsletterOn(page, blog);
  await expectEveryLook(page, "newsletter-saved");

  await setSite(pisati, "subscriptions", "off");
  await page.goto(`/blogs/${blog}/newsletter`);
  await expect(
    page.getByText("Paused: the site's admins have turned email subscriptions off."),
  ).toBeVisible();
  await expectEveryLook(page, "newsletter-paused", { retheme: reload });
  await setSite(pisati, "subscriptions", "on");
}

/**
 * A member, mina, subscribes while the site is for its members alone,
 * and keeps the subscription once it is not; a reader subscribes after.
 */
async function memberAndReader(
  open: () => Promise<BrowserContext>,
  mail: Mail,
  pisati: Pisati,
): Promise<void> {
  await setSite(pisati, "members-only", "on");
  await elsewhere(open, async (member, context) => {
    await context.addCookies([{ name: themeCookie, value: "light", url: pisati.url }]);
    const { codes } = await enrolled(member, "mina");
    const [first] = codes;
    if (first === undefined) {
      throw new Error("the account has no recovery code");
    }
    await confirmAddress(member, mail, "mina@example.org", first);
    await member.goto("/uma");
    await clickAndLoad(
      member,
      member.getByRole("button", { name: "Subscribe with your account's address" }),
    );
    await expect(member.getByRole("status")).toContainText("You're subscribed.");
  });
  await setSite(pisati, "members-only", "off");
  await elsewhere(open, async (reader, context) => {
    await context.addCookies([{ name: themeCookie, value: "light", url: pisati.url }]);
    await subscribe(reader, mail, pisati.url, "reader@example.org");
  });
}

test("the newsletter's settings and its subscribers", async ({
  newContext,
  page,
  mail: relay,
  pisati,
}) => {
  const mail = relayOf(relay);
  const { blog } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  await settingsLooks(page, pisati, blog);

  await page.goto(`/blogs/${blog}/subscribers`);
  await expect(page.getByText("No one subscribes yet.")).toBeVisible();
  await expectEveryLook(page, "subscribers-empty", { retheme: reload });

  await memberAndReader(newContext, mail, pisati);
  await page.goto(`/blogs/${blog}/newsletter`);
  await expect(page.getByText("2 subscribers will receive the next post.")).toBeVisible();
  await page.goto(`/blogs/${blog}/subscribers`);
  await expect(page.getByRole("row")).toHaveCount(3);
  await expect(page.getByRole("rowheader", { name: "mina" })).toBeVisible();
  await expect(page.getByRole("rowheader", { name: "reader@example.org" })).toBeVisible();
  await expectEveryLook(page, "subscribers", { retheme: reload });
  // At a phone's width the table fits the screen, a long address broken
  // across lines, so that nothing scrolls sideways.
  const size = page.viewportSize();
  await page.setViewportSize(phone);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
    phone.width,
  );
  if (size !== null) {
    await page.setViewportSize(size);
  }

  await clickAndLoad(page, page.getByRole("button", { name: "Remove reader@example.org" }));
  await expect(page.getByRole("status")).toHaveText(
    "The subscriber is removed. They get no more posts.",
  );
  await expectEveryLook(page, "subscribers-removed");
});

/** Looks at the email page of a post published before the blog had a newsletter, and of a draft. */
async function neverAndDraft(page: Page, blog: string, before: string): Promise<string> {
  await page.goto(emailPage(before));
  await expect(
    page.getByText("Not emailed: it was published before this blog had a newsletter."),
  ).toBeVisible();
  await expectEveryLook(page, "post-email-never", { retheme: reload });

  // A draft goes out when it is first published; without an address the
  // account can send no test.
  const draft = await writePost(page, blog, { title: "Draft", text: "Not yet." }, "save");
  await page.goto(emailPage(draft));
  await expect(page.getByText("Emailed to subscribers when it is first published.")).toBeVisible();
  await expect(
    page.getByText("Add an email address to your account to send yourself a test."),
  ).toBeVisible();
  await expectEveryLook(page, "post-email-draft", { retheme: reload });
  return draft;
}

/** Looks at a post published with a wait, and at one marked not to be emailed. */
async function waitingAndSkipped(page: Page, blog: string): Promise<void> {
  const waiting = await writePost(page, blog, { title: "Waiting", text: "Soon." }, "publish");
  await page.goto(emailPage(waiting));
  await expect(page.getByText(/^Goes out to subscribers at /u)).toBeVisible();
  await expectEveryLook(page, "post-email-waiting", { retheme: reload });

  // With no wait from here on, a post marked not to be emailed is not,
  // when it is first published.
  await turnNewsletterOn(page, blog, { hold: "0" });
  const skipped = await writePost(page, blog, { title: "Skipped", text: "Quiet." }, "save");
  await page.goto(emailPage(skipped));
  await page.getByLabel("Don't email this post").check();
  await clickAndLoad(page, page.getByRole("button", { name: "Save" }));
  await expect(page.getByLabel("Don't email this post")).toBeChecked();
  await editPost(page, skipped, { title: "Skipped", text: "Quiet." }, "publish");
  await expect(async () => {
    await page.goto(emailPage(skipped));
    await expect(page.getByText("Not emailed. You chose not to email it.")).toBeVisible({
      timeout: 1000,
    });
  }).toPass();
  await expectEveryLook(page, "post-email-skipped", { retheme: reload });
}

test("a post's email page says where its newsletter stands", async ({
  newContext,
  page,
  mail: relay,
  pisati,
}) => {
  const mail = relayOf(relay);
  const { blog, key } = await signedInWriter(page);
  await setVisibility(page, blog, "public");
  const before = await writePost(page, blog, { title: "Before", text: "Long ago." }, "publish");
  await turnNewsletterOn(page, blog, { hold: "60" });
  await elsewhere(newContext, async (reader, context) => {
    await context.addCookies([{ name: themeCookie, value: "light", url: pisati.url }]);
    await subscribe(reader, mail, pisati.url, "reader@example.org");
  });
  const draft = await neverAndDraft(page, blog, before);

  // With an address the account can send a test, which comes marked as one.
  await confirmAddress(page, mail, "uma@example.org", totpCode(key, Date.now()));
  await page.goto(emailPage(draft));
  await clickAndLoad(page, page.getByRole("button", { name: "Send me a test" }));
  await expect(page.getByRole("status")).toHaveText("A test is on its way to uma@example.org.");
  await mail.arrives("uma@example.org", "[Test] Draft");
  await expectEveryLook(page, "post-email-tested");

  await waitingAndSkipped(page, blog);

  // With no wait it goes out at once.
  const sent = await writePost(page, blog, { title: "Now", text: "Here." }, "publish");
  await mail.arrives("reader@example.org", "Now");
  await expect(async () => {
    await page.goto(emailPage(sent));
    await expect(page.getByText("Emailed to 1 subscriber.")).toBeVisible({ timeout: 1000 });
  }).toPass();
  await expectEveryLook(page, "post-email-sent", { retheme: reload });
});
