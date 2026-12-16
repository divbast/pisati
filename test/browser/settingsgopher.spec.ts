// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A blog's settings page and its Gopher switch, in each theme, at a
// desktop's width and a phone's, with axe-core and the platform's
// baselines (looks.ts): on a site that serves Gopher, the address shown
// and the switch saved without JavaScript; a blog Gopher does not serve;
// and a site with no Gopher set up. The rest of the page is in
// blogpages.spec.ts.

import { signedInWriter, writer } from "./blogs.ts";
import { expect, test } from "./fixtures.ts";
import { expectEveryLook, reload, startLight } from "./looks.ts";
import { clickAndLoad } from "./navigation.ts";
import { setVisibility } from "./reading.ts";

startLight();
test.describe.configure({ timeout: 180_000 });

test.use({ users: [writer] });

const gopherHint = "Gopher is an older, text-only way to read. It is not encrypted.";
const gopherLabel = "Offer this blog over Gopher";
const gopherAddress = /^Gopher address: gopher:\/\/example\.org\//u;

test.describe("a blog's Gopher switch, on a site that serves Gopher", () => {
  test.use({ gopher: true });

  test("is on, shows the blog's address, and is looked at", async ({ page }) => {
    const { blog } = await signedInWriter(page);
    await page.goto(`/blogs/${blog}/settings`);
    await expect(page.getByRole("group", { name: "Gopher" })).toBeVisible();
    await expect(page.getByLabel(gopherLabel)).toBeChecked();
    await expect(page.getByText(gopherHint)).toBeVisible();
    await expect(page.getByText(gopherAddress)).toBeVisible();
    // Playwright's Firefox crashes in axe-core on this page when it is
    // looked at as first loaded, every time, and not after a reload. No
    // cause is known.
    await page.reload();
    await expectEveryLook(page, "settings-gopher", { retheme: reload });
  });

  test("a blog that is not public says it is not available over Gopher", async ({ page }) => {
    const { blog } = await signedInWriter(page);
    await setVisibility(page, blog, "private");
    await page.goto(`/blogs/${blog}/settings`);
    const refused = page.getByText(
      "This blog is not available over Gopher, because not everyone may read it.",
    );
    await expect(refused).toBeVisible();
    await expect(page.getByText(gopherAddress)).toHaveCount(0);
    await expectEveryLook(page, "settings-gopher-not-served", {
      retheme: reload,
    });
  });

  test.describe("without JavaScript", () => {
    test.use({ javaScriptEnabled: false });

    test("the switch is saved, and read back", async ({ page }) => {
      const { blog } = await signedInWriter(page);
      await page.goto(`/blogs/${blog}/settings`);
      await page.getByLabel(gopherLabel).uncheck();
      await clickAndLoad(page, page.getByRole("button", { name: "Save settings" }));
      await expect(page.getByRole("status")).toHaveText("Saved.");
      await expect(page.getByLabel(gopherLabel)).not.toBeChecked();
      await page.goto(`/blogs/${blog}/settings`);
      await expect(page.getByLabel(gopherLabel)).not.toBeChecked();
      await page.getByLabel(gopherLabel).check();
      await clickAndLoad(page, page.getByRole("button", { name: "Save settings" }));
      await expect(page.getByLabel(gopherLabel)).toBeChecked();
    });
  });
});

test("a blog's settings say Gopher is not set up when the site has no Gopher", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  await page.goto(`/blogs/${blog}/settings`);
  await expect(
    page.getByText("Gopher is not set up on this site, so this has no effect yet."),
  ).toBeVisible();
  await expect(page.getByText(gopherAddress)).toHaveCount(0);
});
