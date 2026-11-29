// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The content-security-policy watch on every browser context a test
// opens: each page reports each violation the browser raises to the test
// process at once, through a binding, so that nothing a page stores, and
// nothing that clears a page's storage, as Clear-Site-Data does at a
// sign-out or a deletion, can lose one. Not counted, in WebKit alone, are
// the inline style-src reports raised while a screenshot is taken
// (expectScreenshot): WebKit reports the style element Playwright adds to
// hide the text caret, which Pisati does not send. Every other violation
// counts, then as at any other time.

import type { BrowserContext, Page } from "@playwright/test";

declare global {
  interface Window {
    /** Reports one violation to the test process. */
    pisatiReportViolation?: (line: string) => Promise<void>;
    /** Set while a screenshot is taken. */
    pisatiShooting?: boolean;
    /** The directive whose violations a test raises on purpose, if any. */
    pisatiExpected?: string;
  }
}

/** The binding a page reports a violation through. */
const binding = "pisatiReportViolation" satisfies keyof Window;

/** The violations each watched context's pages have reported. */
const watched = new WeakMap<BrowserContext, string[]>();

/**
 * Has every page of context report each content-security-policy
 * violation it raises, but WebKit's inline style-src reports while a
 * screenshot is taken, to the test process, which violationsOf then
 * gives.
 */
export async function watchViolations(context: BrowserContext): Promise<void> {
  const webkit = context.browser()?.browserType().name() === "webkit";
  const seen: string[] = [];
  watched.set(context, seen);
  await context.exposeBinding(binding, (_source: unknown, line: unknown) => {
    if (typeof line === "string") {
      seen.push(line);
    }
  });
  await context.addInitScript(
    ({ dropCaret }: Readonly<{ dropCaret: boolean }>) => {
      document.addEventListener("securitypolicyviolation", (event: unknown) => {
        if (!(event instanceof SecurityPolicyViolationEvent)) {
          return;
        }
        const caret =
          dropCaret &&
          window.pisatiShooting === true &&
          event.effectiveDirective.startsWith("style-src") &&
          event.blockedURI === "inline";
        if (!caret && event.effectiveDirective !== window.pisatiExpected) {
          void window.pisatiReportViolation?.(
            `${event.effectiveDirective} blocked ${event.blockedURI}`,
          );
        }
      });
    },
    { dropCaret: webkit },
  );
}

/**
 * Waits until every report the open pages of context have raised has
 * reached the test process: a page's reports reach the test before the
 * answer to anything asked of the page after them. A page that has closed
 * has nothing more to report.
 */
export async function settleViolations(context: BrowserContext): Promise<void> {
  await Promise.all(context.pages().map((page) => page.evaluate(() => 0).catch(() => 0)));
}

/**
 * Returns each violation the pages of context, which watchViolations
 * watches, have reported, once every report they raised has arrived.
 */
export async function violationsOf(context: BrowserContext): Promise<readonly string[]> {
  await settleViolations(context);
  return [...(watched.get(context) ?? ["the context was never watched"])];
}

/**
 * Marks page as raising, on purpose, violations of directive: those are
 * not reported, and every other is.
 */
export async function expecting(page: Page, directive: string): Promise<void> {
  await page.evaluate((d) => {
    window.pisatiExpected = d;
  }, directive);
}

/** Marks page as being shot: its violations are not reported until shot. */
export async function shooting(page: Page): Promise<void> {
  await page.evaluate(() => {
    window.pisatiShooting = true;
  });
}

/** Marks page as shot: its violations are reported again. */
export async function shot(page: Page): Promise<void> {
  await page.evaluate(() => {
    window.pisatiShooting = false;
  });
}
