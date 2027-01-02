// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { signedInWriter, writer } from "./blogs.ts";
import { expect } from "./fixtures.ts";
import {
  copyOf,
  keptOffline,
  sameWriterElsewhere,
  savedLine,
  status,
  typeAndAutosave,
} from "./padkit.ts";
import { loaded, send, writePost } from "./posts.ts";
import { chooseRich, editor, test } from "./richkit.ts";

test.use({ users: [writer] });

test("offline rich replay keeps the unrevised Markdown in history", async ({ page, context }) => {
  const { blog } = await signedInWriter(page);
  const id = await writePost(page, blog, { title: "A walk", text: "Before" });
  await loaded(page);
  await typeAndAutosave(page, "Unrevised water");
  await chooseRich(page);
  await page.goto(`/posts/${id}/edit`);
  await expect(editor(page)).toHaveText("Unrevised water");
  await context.setOffline(true);
  await editor(page).fill("Changed");
  await expect(status(page)).toHaveText(keptOffline);
  await page.goto("about:blank");
  await context.setOffline(false);
  await page.goto(`/posts/${id}/edit`);
  // The page just left may have sent the text itself, as it can come back
  // online before it is gone.
  await expect.poll(() => copyOf(page, id)).toBeNull();
  await expect(editor(page)).toHaveText("Changed");
  await page.goto(`/posts/${id}/history`);
  await page.getByRole("link", { name: "Compare with now" }).first().click();
  await expect(page.locator(".comparison del").first()).toContainText("Unrevised");
});

test("Keep mine returns to the current document and undo history", async ({
  page,
  context,
  newContext,
}) => {
  const { blog } = await signedInWriter(page);
  const id = await writePost(page, blog, { title: "Water", text: "High water" });
  await chooseRich(page);
  await page.goto(`/posts/${id}/edit`);
  await expect(editor(page)).toBeVisible();
  const device = await sameWriterElsewhere(context, newContext);
  await device.goto(`/posts/${id}/edit`);
  await expect(editor(device)).toBeVisible();
  await context.setOffline(true);
  await editor(page).fill("Our river");
  await expect(status(page)).toHaveText(keptOffline);
  await editor(device).fill("Their river");
  await send(device, "save");
  const version = Number(await device.locator("[name=version]").inputValue());
  await context.setOffline(false);
  await page.getByRole("button", { name: "Keep mine" }).press("Enter");
  await expect(editor(page)).toBeFocused();
  await expect(editor(page)).toHaveText("Our river");
  await expect(status(page)).toHaveText(savedLine);
  await expect(page.locator("[name=version]")).toHaveValue(String(version + 1));
  await page.keyboard.press("ControlOrMeta+z");
  await expect(editor(page)).toHaveText("High water");
});

test("keeping the other version replaces the rich editor's text", async ({
  page,
  context,
  newContext,
}) => {
  const { blog } = await signedInWriter(page);
  const id = await writePost(page, blog, { title: "Water", text: "High water" });
  await chooseRich(page);
  await page.goto(`/posts/${id}/edit`);
  await expect(editor(page)).toBeVisible();
  const device = await sameWriterElsewhere(context, newContext);
  await device.goto(`/posts/${id}/edit`);
  await expect(editor(device)).toBeVisible();
  await context.setOffline(true);
  await editor(page).fill("Our river");
  await expect(status(page)).toHaveText(keptOffline);
  await editor(device).fill("Their river");
  await send(device, "save");
  await context.setOffline(false);
  const version = await device.locator("[name=version]").inputValue();
  await page.getByRole("button", { name: "Keep the other one" }).press("Enter");
  await expect(editor(page)).toBeFocused();
  await expect(page.locator("[name=version]")).toHaveValue(version);
  await expect(editor(page)).toHaveText("Their river");
});
