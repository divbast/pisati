// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The JavaScript errors a page raises, for the specs that check a page
// loads with none.

import type { ConsoleMessage, Page } from "@playwright/test";

/** Collects the JavaScript errors and console errors page raises. */
export function watchErrors(page: Page): string[] {
  const seen: string[] = [];
  page.on("pageerror", (error: Readonly<Error>) => {
    seen.push(`error: ${error.message}`);
  });
  page.on("console", (message: Readonly<ConsoleMessage>) => {
    if (message.type() === "error") {
      seen.push(`console: ${message.text()}`);
    }
  });
  return seen;
}
