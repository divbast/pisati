// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// How the browser tests wait for a page to change: a click that leads to
// another page waits for that page, not the one it left.

import type { Locator, Page } from "@playwright/test";

/**
 * Clicks target, which sends a form or follows a link, and waits until
 * the page it leads to has loaded. The wait starts before the click:
 * waitForLoadState after it may find the page it left, already loaded,
 * as WebKit holds it until the new page commits, which on a slow machine
 * comes well after the new page's answer.
 */
export async function clickAndLoad(page: Page, target: Locator): Promise<void> {
  await Promise.all([page.waitForEvent("load"), target.click()]);
}
