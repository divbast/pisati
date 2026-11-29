// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// What the browsers do with the policy's report endpoint. WebKit posts its
// reports to it at once, in the older application/csp-report format, and
// they are answered 204.

import { expecting } from "./cspwatch.ts";
import { expect, test } from "./fixtures.ts";

test("WebKit's report of a refused image is answered 204", async ({ page, browserName }) => {
  test.skip(browserName !== "webkit", "only WebKit posts its reports to the endpoint at once");
  await page.goto("/login");
  // The page's own violation, raised on purpose, is not the test's fault:
  // the watch leaves out the img-src violations of this page alone.
  await expecting(page, "img-src");
  const answer = page.waitForResponse((response) => response.url().endsWith("/_/csp-report"));
  await page.evaluate(() => {
    document.body.append(
      Object.assign(document.createElement("img"), { src: "https://example.invalid/pixel.png" }),
    );
  });
  expect((await answer).status()).toBe(204);
});
