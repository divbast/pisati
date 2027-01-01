// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The steps the mail specs share, each taken as a person takes it, from
// the pages and the messages Pisati sent: an address added to an account
// and confirmed from its mail, a blog's newsletter set, and a reader
// subscribed to it from the blog's page.

import type { Page } from "@playwright/test";

import { expect } from "./fixtures.ts";
import type { Mail } from "./mailbox.ts";
import { clickAndLoad } from "./navigation.ts";

/** The label of the field that takes a code of the app or a recovery code. */
export const codeLabel = "Code from your app, or a recovery code";

/**
 * Sends the email page's form for address, with code as the second step,
 * and leaves page on its answer, which says a link is on its way.
 */
export async function addAddress(page: Page, address: string, code: string): Promise<void> {
  await page.goto("/account/email");
  await page.getByLabel("Email address").fill(address);
  // An account with an address has a form that removes it, too, with a
  // field for the code of its own.
  const form = page.locator('form[action="/account/email"]');
  await form.getByLabel(codeLabel).fill(code);
  await clickAndLoad(page, form.getByRole("button", { name: /^(Add|Change) address$/u }));
  await expect(page.getByRole("status")).toContainText("Check your inbox.");
}

/**
 * The address of the first link in text that starts with prefix, once the
 * link works. Pisati stores a link's token only when the relay has
 * accepted its message, so for a moment the relay holds a mail whose link
 * does not work yet. No person opens a mail that fast; a test does.
 * Asking for the link's page changes nothing, as a mail client's preview
 * of it must not.
 */
export async function mailedLink(mail: Mail, text: string, prefix: string): Promise<string> {
  const link = mail.link(text, prefix);
  await expect(async () => {
    const page = await fetch(link, { signal: AbortSignal.timeout(5000) });
    expect(await page.text()).not.toContain("This link no longer works");
  }).toPass({ timeout: 10_000 });
  return link;
}

/**
 * Adds address to the account of page's session with code, takes the link
 * the confirmation mail carries, and confirms it, as the account's owner
 * does from the mail. It returns the link's address.
 */
export async function confirmAddress(
  page: Page,
  mail: Mail,
  address: string,
  code: string,
): Promise<string> {
  await addAddress(page, address, code);
  const confirm = await mail.arrives(address, "confirm your email address");
  const link = await mailedLink(mail, confirm.text, `${new URL(page.url()).origin}/_/email/`);
  await page.goto(link);
  await clickAndLoad(page, page.getByRole("button", { name: "Confirm" }));
  await expect(page.getByRole("status")).toContainText(
    `Done. ${address} is now your email address.`,
  );
  return link;
}

/** What a blog's newsletter is set to, besides being on. */
export interface Newsletter {
  readonly format?: "html" | "text";
  readonly length?: "full" | "excerpt";
  readonly hold?: string;
}

/** Turns on the newsletter of the blog id, set as newsletter says, and saves it. */
export async function turnNewsletterOn(
  page: Page,
  id: string,
  newsletter: Newsletter = {},
): Promise<void> {
  await page.goto(`/blogs/${id}/newsletter`);
  await page.locator("#newsletter-on").check();
  await page.locator(`#newsletter-format-${newsletter.format ?? "html"}`).check();
  await page.locator(`#newsletter-length-${newsletter.length ?? "full"}`).check();
  await page.locator("#hold").fill(newsletter.hold ?? "0");
  await clickAndLoad(page, page.getByRole("button", { name: "Save" }));
  await expect(page.getByRole("status")).toHaveText("Saved.");
}
