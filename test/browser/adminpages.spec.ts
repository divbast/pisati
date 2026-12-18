// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pages of the admin panel, each in both themes, at a desktop's
// width and a phone's, with axe-core and the platform's baselines
// (looks.ts); and the writer's blogs page with each standing an admin
// gives her blog.

import { inOrder, panelPages, panelUsers, setStanding, setUpPanel } from "./admin.ts";
import { test } from "./fixtures.ts";
import { expectEveryLook, reload, startLight } from "./looks.ts";

startLight();
test.describe.configure({ timeout: 240_000 });

test.use({ users: [panelUsers, { scope: "test" }] });

test("the panel's pages", async ({ page, pisati, newContext }) => {
  const panel = await setUpPanel(page, pisati, newContext);
  await inOrder(panelPages(panel), async ([name, path]) => {
    await page.goto(path);
    await expectEveryLook(page, `admin-${name}`, { retheme: reload });
  });
});

test("the writer's blogs page in each standing", async ({ page, pisati, newContext }) => {
  const { uma } = await setUpPanel(page, pisati, newContext);
  await uma.goto("/blogs");
  await expectEveryLook(uma, "blogs-normal", { retheme: reload });

  await setStanding(page, "Hide the blog", "Not for the lists.");
  await uma.goto("/blogs");
  await expectEveryLook(uma, "blogs-hidden", { retheme: reload });

  await setStanding(page, "Suspend the blog", "Posts that break the site's rules.");
  await uma.goto("/blogs");
  await expectEveryLook(uma, "blogs-suspended", { retheme: reload });

  await setStanding(page, "Make normal again");
  await uma.goto("/blogs");
  // The line says the day it was lifted, without a year.
  await expectEveryLook(uma, "blogs-lifted", {
    retheme: reload,
    masked: [uma.getByText(/^An admin of the site made this blog normal again on /u)],
  });
});
