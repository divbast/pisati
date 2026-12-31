// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// An account's email address, from its page and from the links mailed to
// it, each page in both themes, at a desktop's width and a phone's, with
// axe-core and the platform's baselines (looks.ts): the email page with no
// address, with one waiting to be confirmed and with one set; the confirm
// page, the page that says it is done, and the page of a link that no
// longer works; and the report page and its answer. The test is the
// flow too: an address added, confirmed from its mail, changed, and the
// change reported from the notice that went to the old address, which
// undoes it and signs the account out.

import type { Page } from "@playwright/test";

import { giveCode, signIn } from "./enrolment.ts";
import { expect, test } from "./fixtures.ts";
import { enrolled, phrase } from "./journeys.ts";
import { expectEveryLook, reload, startLight } from "./looks.ts";
import type { Mail } from "./mailbox.ts";
import { addAddress, mailedLink } from "./mailjourneys.ts";
import { clickAndLoad } from "./navigation.ts";
import { user } from "./users.ts";

startLight();
test.describe.configure({ timeout: 120_000 });

test.use({ users: [user("uma", phrase)], mailOn: true });

const old = "uma@example.org";
const next = "uma@example.net";

/**
 * Adds old to the account of page's session, with the recovery code code,
 * and confirms it from its mail, looking at each page on the way. It
 * returns the confirm link.
 */
async function addedAndConfirmed(
  page: Page,
  mail: Mail,
  site: string,
  code: string,
): Promise<string> {
  await page.goto("/account/email");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Email");
  await expect(page.getByText("No email address.")).toBeVisible();
  await expectEveryLook(page, "email-none", { retheme: reload });

  // An address that waits for its link, which the mail carries.
  await addAddress(page, old, code);
  await expect(page.getByText(`We sent a link to ${old}.`)).toBeVisible();
  await expectEveryLook(page, "email-pending");
  const confirm = await mail.arrives(old, "confirm your email address");
  const link = await mailedLink(mail, confirm.text, `${site}/_/email/`);
  await page.goto(link);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Confirm your email address");
  await expectEveryLook(page, "email-confirm", { retheme: reload });
  await clickAndLoad(page, page.getByRole("button", { name: "Confirm" }));
  await expect(page.getByRole("status")).toHaveText(`Done. ${old} is now your email address.`);
  await expectEveryLook(page, "email-confirmed");
  return link;
}

/** Looks at the address as set, and at the link that confirmed it, which works once. */
async function setAndSpent(page: Page, link: string): Promise<void> {
  await page.goto(link);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("This link no longer works");
  await expectEveryLook(page, "link-gone", { retheme: reload });
  await page.goto("/account/email");
  await expect(page.getByText(`Your email address is ${old}.`)).toBeVisible();
  await expectEveryLook(page, "email-set", { retheme: reload });
}

/**
 * Changes the address to next with the recovery code code, confirms it
 * from its mail, and returns the link the old address's notice carries
 * to report the change.
 */
async function changed(page: Page, mail: Mail, site: string, code: string): Promise<string> {
  await addAddress(page, next, code);
  const changing = await mail.arrives(old, "your email address is changing");
  const newConfirm = await mail.arrives(next, "confirm your email address");
  await page.goto(await mailedLink(mail, newConfirm.text, `${site}/_/email/`));
  await clickAndLoad(page, page.getByRole("button", { name: "Confirm" }));
  await expect(page.getByRole("status")).toHaveText(`Done. ${next} is now your email address.`);
  return mailedLink(mail, changing.text, `${site}/_/email-report/`);
}

test("an address is added, confirmed, changed and, from the old address's notice, put back", async ({
  page,
  mail,
  pisati,
}) => {
  if (mail === null) {
    throw new Error("the test has no mail relay");
  }
  const { key, codes } = await enrolled(page, "uma");
  const [first, second] = codes;
  if (first === undefined || second === undefined) {
    throw new Error("the account has fewer than two recovery codes");
  }
  await setAndSpent(page, await addedAndConfirmed(page, mail, pisati.url, first));
  const report = await changed(page, mail, pisati.url, second);

  await page.goto(report);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Report an email change");
  await expectEveryLook(page, "email-report", { retheme: reload });
  await clickAndLoad(page, page.getByRole("button", { name: "Report it" }));
  await expect(page.getByRole("status")).toContainText("Thank you. The change is undone");
  await expectEveryLook(page, "email-reported");

  // Every session is out; the account has its old address again.
  await page.goto("/account/email");
  await expect(page).toHaveURL(/\/login/u);
  await signIn(page, "uma", phrase);
  await giveCode(page, key);
  await page.goto("/account/email");
  await expect(page.getByText(`Your email address is ${old}.`)).toBeVisible();
});
