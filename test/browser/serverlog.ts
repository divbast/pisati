// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// What the browser suite does with the log of each test's Pisati: attaches
// it to a test that failed, and fails a test whose Pisati logged that an
// account's security log no longer matches what it wrote.

import { existsSync } from "node:fs";
import { readFile } from "node:fs/promises";
import { join } from "node:path";

import { expect, type TestInfo } from "@playwright/test";

/**
 * Attaches what Pisati logged in dir to the test, if it logged at all.
 * It is attached by its path, which copies the whole log into the test's
 * output directory, which browser.yml keeps: an attachment's body is
 * written nowhere, and the list reporter shows only its first lines.
 */
export async function attachLog(testInfo: TestInfo, dir: string): Promise<void> {
  const path = join(dir, "pisati.log");
  if (!existsSync(path)) {
    return;
  }
  await testInfo.attach("pisati.log", { path, contentType: "text/plain" });
}

/**
 * What Pisati logs when an account's security log is not as Pisati wrote
 * it, which it checks each time the sign-in and security page lists one.
 */
const chainBroken = "security log no longer matches what Pisati wrote";

/**
 * Fails the test when the Pisati that served it, in dir, logged that an
 * account's security log no longer matches what it wrote: every account
 * the suite makes, the ones written before Pisati starts among them, has
 * a log Pisati itself began, so a page that lists one finds it whole.
 * What it logged is attached to the test that fails.
 */
export async function expectChainsHeld(testInfo: TestInfo, dir: string): Promise<void> {
  const path = join(dir, "pisati.log");
  const logged = existsSync(path) ? await readFile(path, "utf8") : "";
  if (logged.includes(chainBroken)) {
    await attachLog(testInfo, dir);
  }
  expect(logged, "Pisati's log").not.toContain(chainBroken);
}
