// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The HTML mail itself, as a mail app shows it: the message Mailpit holds,
// its HTML part set as a page, checked with axe-core and with a baseline
// in each colour scheme the mail answers to, light and dark. The mails are
// the subscription's confirmation, and a newsletter, once with the whole
// post, which holds maths, code and an image, and once with the start of
// it and the link to the rest.

import type { BrowserContext, Page, Route } from "@playwright/test";

import { drawMaths, signedInWriter } from "./blogs.ts";
import { expect, expectNoAxeViolations, expectScreenshot, settle, test } from "./fixtures.ts";
import { elsewhere, phrase } from "./journeys.ts";
import { turnNewsletterOn, type Newsletter } from "./mailjourneys.ts";
import type { Mail, Message, Opened } from "./mailbox.ts";
import { clickAndLoad } from "./navigation.ts";
import { picture } from "./picture.ts";
import { writePost } from "./posts.ts";
import { setVisibility } from "./reading.ts";
import { user } from "./users.ts";

test.describe.configure({ timeout: 180_000 });

test.use({ users: [user("uma", phrase)], mailOn: true });

/** The host the mail is shown on, which the test answers for. */
const mailHost = "https://mail.example.test";

/** The host the post's image is said to be on, which the test answers for. */
const imageHost = "https://images.example.test";

/**
 * Shows the HTML of message, as Mailpit shows it, as a page, waits for
 * its image, and checks it with axe-core and a screenshot named for it in
 * each colour scheme.
 */
async function expectMailLooks(
  page: Page,
  mail: Mail,
  site: string,
  message: Message,
  name: string,
): Promise<void> {
  // The mail is a page of a host of its own, answered for here, on which
  // Pisati's policy does not hold, as it does not in a mail app; WebKit
  // loads no image through a route into a page set as content.
  const html = (await mail.rendered(message)).replaceAll(site, "http://127.0.0.1:8080");
  await page.route(`${mailHost}/`, (route: Readonly<Route>) =>
    route.fulfill({ contentType: "text/html", body: html }),
  );
  await page.goto(`${mailHost}/`);
  await expect
    .poll(() =>
      page.evaluate(() => {
        for (const image of document.images) {
          if (!image.complete || image.naturalWidth === 0) {
            return false;
          }
        }
        return true;
      }),
    )
    .toBe(true);
  await lookIn(page, "light", name);
  await lookIn(page, "dark", name);
}

/** Checks the page in the colour scheme scheme with axe-core, and against name's baseline. */
async function lookIn(page: Page, scheme: "light" | "dark", name: string): Promise<void> {
  await page.emulateMedia({ colorScheme: scheme });
  await settle(page);
  await expectNoAxeViolations(page);
  await expectScreenshot(page, `${name}-${scheme}.png`, { fullPage: true });
}

const post = [
  "The start of a post, with an image:",
  "",
  `![A blue square with a yellow circle](${imageHost}/square.png)`,
  "",
  "Some maths, $$E = mc^2$$, and some code:",
  "",
  "```go",
  "fmt.Println(1 + 1)",
  "```",
  "",
  "<!--more-->",
  "",
  "The rest of the post, after the mark.",
].join("\n");

/**
 * A public blog with its newsletter on, set as newsletter says, and a
 * reader who has asked to subscribe, as page's account, the writer's:
 * the blog's public ID, and the mail that asks the reader to confirm.
 */
async function askedToConfirm(
  page: Page,
  open: () => Promise<BrowserContext>,
  mail: Mail,
  newsletter: Newsletter,
): Promise<{ readonly blog: string; readonly confirm: Opened }> {
  await page.route(`${imageHost}/**`, (route: Readonly<Route>) =>
    route.fulfill({ contentType: "image/png", body: picture() }),
  );
  const { blog } = await signedInWriter(page);
  await drawMaths(page, blog);
  await setVisibility(page, blog, "public");
  await turnNewsletterOn(page, blog, newsletter);
  await elsewhere(open, async (reader) => {
    await reader.goto("/uma");
    await reader.getByLabel("Your email address").fill("reader@example.org");
    await clickAndLoad(reader, reader.getByRole("button", { name: "Subscribe" }));
  });
  return {
    blog,
    confirm: await mail.arrives("reader@example.org", "Confirm your subscription to uma"),
  };
}

/** Fails the test when it has no mail relay, and returns it. */
function relayOf(mail: Mail | null): Mail {
  if (mail === null) {
    throw new Error("the test has no mail relay");
  }
  return mail;
}

// The confirmation's HTML has no level-one heading, which axe-core's
// page-has-heading-one asks of a page. The check stays as it is: the test
// is expected to fail until the mail has one, and then fails, to say the
// expectation is over.
test.fail(
  "the subscription's confirmation mail",
  async ({ newContext, page, mail: relay, pisati }) => {
    const mail = relayOf(relay);
    const { confirm } = await askedToConfirm(page, newContext, mail, {});
    await expectMailLooks(page, mail, pisati.url, confirm, "mail-subscribe");
  },
);

test("the newsletter, whole and in part", async ({ newContext, page, mail: relay, pisati }) => {
  const mail = relayOf(relay);
  const { blog, confirm } = await askedToConfirm(page, newContext, mail, {
    format: "html",
    length: "full",
  });
  await elsewhere(newContext, async (reader) => {
    await reader.goto(mail.link(confirm.text, `${pisati.url}/_/subscription/`));
    await clickAndLoad(reader, reader.getByRole("button", { name: "Confirm subscription" }));
  });

  await writePost(page, blog, { title: "Whole", text: post }, "publish");
  const whole = await mail.arrives("reader@example.org", "Whole");
  expect(whole.html).toContain("fmt");
  await expectMailLooks(page, mail, pisati.url, whole, "mail-newsletter-full");

  await turnNewsletterOn(page, blog, { format: "html", length: "excerpt" });
  await writePost(page, blog, { title: "Part", text: post }, "publish");
  const part = await mail.arrives("reader@example.org", "Part");
  expect(part.html).toContain("Read the full post");
  await expectMailLooks(page, mail, pisati.url, part, "mail-newsletter-excerpt");
});
