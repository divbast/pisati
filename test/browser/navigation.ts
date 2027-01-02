// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// How the browser tests wait for a page to change: a click that leads to
// another page waits for that page, not the one it left; and, in WebKit
// on Linux alone, a navigation that hangs there is tried once more.

import { errors, type Locator, type Page, type TestInfo } from "@playwright/test";

/**
 * Only for a click that navigates: after one that does not, no load comes.
 *
 * Clicks target, which sends a form or follows a link, and waits until
 * the page it leads to has loaded. The wait starts before the click:
 * waitForLoadState after it may find the page it left, already loaded,
 * as WebKit holds it until the new page commits, which on a slow machine
 * comes well after the new page's answer.
 */
export async function clickAndLoad(page: Page, target: Locator): Promise<void> {
  await Promise.all([page.waitForEvent("load"), target.click()]);
}

/**
 * How long a navigation may take in WebKit on Linux before it is taken
 * for the hang of https://bugs.webkit.org/show_bug.cgi?id=325840: under
 * load, WebKit there sometimes never finishes a navigation to a page that
 * sends Cross-Origin-Opener-Policy, as every page of Pisati's does, though
 * the whole answer has arrived. A second navigation to the same address
 * finishes at once. A navigation here takes well under a second.
 */
const hangAfter = 20_000;

/** What page.goto takes after the address. */
type GotoOptions = Readonly<NonNullable<Parameters<Page["goto"]>[1]>>;

/**
 * Makes each page.goto on page, in WebKit on Linux alone, give up after
 * hangAfter and go once more, saying so in the test's output and its
 * annotations, so that every retry shows in a run's log. The time the
 * hang took is added to the test's limit: it is most of that limit, and
 * without it a test that needs more than the rest fails for the hang
 * alone. A second hang of the same navigation fails the test as any
 * navigation that never finishes does. A goto that
 * names a timeout of its own is left as it is. Remove this once the
 * WebKit that Playwright ships has the fix for WebKit bug 325840.
 */
export function retryHungNavigation(page: Page, browserName: string, testInfo: TestInfo): void {
  if (browserName !== "webkit" || process.platform !== "linux") {
    return;
  }
  const goto = page.goto.bind(page);
  page.goto = async (url: string, options?: GotoOptions) => {
    if (options?.timeout !== undefined) {
      return goto(url, options);
    }
    try {
      return await goto(url, { ...options, timeout: hangAfter });
    } catch (error) {
      if (!(error instanceof errors.TimeoutError)) {
        throw error;
      }
      const said = `page.goto(${url}) did not finish in ${hangAfter / 1000} s: WebKit on Linux, WebKit bug 325840; going once more`;
      console.warn(said);
      testInfo.annotations.push({ type: "webkit#325840", description: said });
      testInfo.setTimeout(testInfo.timeout + hangAfter);
      return goto(url, options);
    }
  };
}
