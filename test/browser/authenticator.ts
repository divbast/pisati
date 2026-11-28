// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Chromium's virtual authenticators, through the DevTools protocol, which
// the passkey specs make passkeys with: Firefox and WebKit have none.

import type { CDPSession, Page } from "@playwright/test";

/**
 * Adds an authenticator on transport through cdp, as a phone's own is:
 * CTAP2, holding resident keys, and verifying its user, who is always
 * verified. "internal" is the phone's own, of which Chrome has one at
 * most; "usb" a security key, a second device. It returns its ID.
 */
export async function addAuthenticator(
  cdp: CDPSession,
  transport: "internal" | "usb",
): Promise<string> {
  const { authenticatorId } = await cdp.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2",
      transport,
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
    },
  });
  return authenticatorId;
}

/**
 * Gives page a virtual authenticator, a phone's own, and returns the
 * session that holds it and its ID, by which it is removed.
 */
export async function virtualAuthenticator(
  page: Page,
): Promise<{ readonly cdp: CDPSession; readonly id: string }> {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  return { cdp, id: await addAuthenticator(cdp, "internal") };
}
