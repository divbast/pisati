// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Request } from "@playwright/test";

import { drawMaths, signedInWriter, writer } from "./blogs.ts";
import { expect } from "./fixtures.ts";
import { startLight } from "./looks.ts";
import { clickAndLoad } from "./navigation.ts";
import { loaded, send, writePost } from "./posts.ts";
import {
  chooseRich,
  command,
  editor,
  expectPublished,
  newRich,
  opened,
  richLook,
  written,
  riverPicture,
  servePicture,
  test,
} from "./richkit.ts";

test.use({ users: [writer] });
startLight();

test("a new rich post", async ({ page }) => {
  await newRich(page);
  await expect(page.getByRole("toolbar")).toHaveAccessibleDescription(
    "Maths is turned off for this blog.",
  );
  await expect(page.locator("[data-rich-maths-hint]")).toBeVisible();
  await richLook(page, "rich-new");
});

test("the first autosave and an explicit save keep the rich editor", async ({ page }) => {
  await newRich(page);
  await page.locator("#post-title").fill("On the river");
  const saved = written(page, "Water");
  await command(page, "bold").click();
  await page.keyboard.insertText("Water");
  await expect(editor(page).locator("strong")).toHaveText("Water");
  await saved;
  // The first autosave gives the post its address, once the page has
  // read the answer. A reload before that opens a new, empty post.
  await expect(page).toHaveURL(/\/posts\/[a-z2-7]+\/edit$/u);
  await page.reload();
  await expect(editor(page).locator("strong")).toHaveText("Water");
  await send(page, "save");
  await expect(editor(page).locator("strong")).toHaveText("Water");
});

test("an unsupported link stays editable in the plain field", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  const text = "[**a**](https://e.example)";
  const id = await writePost(page, blog, { title: "A link", text, date: "2026-12-24T18:30" });
  await chooseRich(page);
  await page.goto(`/posts/${id}/edit`);
  await expect(page.locator("[data-rich-note]")).toContainText("can't keep exactly");
  await expect(page.locator("#text")).toHaveValue(text);
  await richLook(page, "rich-fallback");
  await page.locator("#text").fill("Another link");
  await send(page, "save");
  await expect(page.locator("#text")).toHaveValue("Another link");
});

test("switching editors carries unsaved text in both directions", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  await page.goto(`/blogs/${blog}/write`);
  await page.locator("#text").fill("Before switching");
  await clickAndLoad(page, page.getByRole("button", { name: "Open in the rich editor" }));
  await expect(editor(page)).toHaveText("Before switching");
  await editor(page).fill("After switching");
  await clickAndLoad(page, page.getByRole("button", { name: "Open in the plain editor" }));
  await expect(page.locator("#text")).toBeVisible();
  await expect(page.locator("#text")).toHaveValue(/After switching/u);
});

test("opening a list leaves its Markdown and writer marker untouched", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  const text = "* water\n* sky";
  const id = await writePost(page, blog, { title: "A list", text });
  await chooseRich(page);
  await page.clock.install();
  const saves: string[] = [];
  page.on("request", (request: Pick<Request, "method" | "url">) => {
    if (request.method() === "POST" && new URL(request.url()).pathname.endsWith("/autosave"))
      saves.push(request.url());
  });
  await page.goto(`/posts/${id}/edit`);
  await editor(page).locator("li").last().click();
  await page.clock.runFor(5000);
  expect(saves).toEqual([]);
  await expect(page.locator("#text")).toHaveValue(text);
  await expect(page.locator("[name=wrote]")).toHaveValue("pad");
});

test("the first rich edit keeps the earlier text in history", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  const id = await writePost(page, blog, { title: "A walk", text: "High water" });
  await chooseRich(page);
  await page.goto(`/posts/${id}/edit`);
  await editor(page).fill("Low water");
  await send(page, "save");
  await opened(page, "Low water");
  await page.goto(`/posts/${id}/history`);
  await page.getByRole("link", { name: "Compare with now" }).last().click();
  await expect(page.locator(".comparison del").first()).toContainText("High");
});

test("without JavaScript a rich preference still gives a working pad", async ({
  page,
  context,
  newContext,
}) => {
  const blog = await newRich(page);
  const other = await newContext({ javaScriptEnabled: false });
  await other.addCookies(await context.cookies());
  const plain = await other.newPage();
  await plain.goto(`/blogs/${blog}/write`);
  await plain.locator("#text").fill("Written without JavaScript");
  await send(plain, "save");
  await expect(plain.locator("#text")).toHaveValue("Written without JavaScript");
});

test("a history traversal reconciles a silently restored textarea", async ({ page }) => {
  await newRich(page);
  // Two entries in one live document exercise the browser's native popstate.
  await page.evaluate(() => {
    history.pushState(null, "", "#writing");
  });
  await page.evaluate(() => {
    window.addEventListener(
      "popstate",
      () => {
        const box = document.querySelector<HTMLTextAreaElement>("#text");
        if (box) box.value = "Restored from history";
      },
      { once: true },
    );
  });
  await page.goBack();
  await expect(page.locator("#text")).toHaveValue("Restored from history");
  await expect(editor(page)).toHaveText("Restored from history");
  await expect(page.locator("[name=wrote]")).toHaveValue("pad");
});

test("returning from another page opens the browser's current form value", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  const stored = "Saved before leaving";
  const restored = "Retained by the browser";
  const id = await writePost(page, blog, { title: "Return", text: stored });
  await chooseRich(page);
  await page.goto(`/posts/${id}/edit`);
  await expect(editor(page)).toHaveText(stored);
  await page.evaluate((value: string) => {
    const box = document.querySelector<HTMLTextAreaElement>("#text");
    if (box) box.value = value;
  }, restored);
  await clickAndLoad(page, page.locator(`a[href="/posts/${id}/history"]`));
  await page.goBack({ waitUntil: "commit" });
  await expect(page).toHaveURL(`/posts/${id}/edit`);
  // Browsers may restore the field or load its server value. The mounted
  // document must agree with the field that this browser brought back.
  await loaded(page);
  await expect(editor(page)).toBeVisible();
  await expect
    .poll(() =>
      page.evaluate(() => {
        const box = document.querySelector<HTMLTextAreaElement>("#text");
        const area = document.querySelector('[data-rich-area] [contenteditable="true"]');
        return box?.hidden === true && area?.textContent === box.value ? box.value : "";
      }),
    )
    .toMatch(new RegExp(`^(?:${restored}|${stored})$`, "u"));
  await expect(page.locator("[name=wrote]")).toHaveValue("pad");
});

test("the maths field redraws a formula and marks a lone dollar", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  await drawMaths(page, blog);
  const text =
    "The area is $x$.\n\n<div>River</div>\n\n| River | Depth |\n| --- | --- |\n| Thames | Shallow |";
  const id = await writePost(page, blog, { title: "Water levels", text, date: "2026-12-24T18:30" });
  await chooseRich(page);
  await page.goto(`/posts/${id}/edit`);
  await editor(page).locator(".math-box").click();
  const tex = editor(page).locator(".rich-expression textarea");
  await expect(tex).toBeFocused();
  await richLook(page, "rich-draft");
  await tex.fill("y");
  await expect(editor(page).locator("math mi")).toHaveText("y");
  await tex.fill("$");
  await expect(tex).toHaveAttribute("aria-invalid", "true");
});

test("changing the code language changes its highlighting", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  const text = "```go\nfunc main() {}\n```";
  const id = await writePost(page, blog, { title: "Code", text });
  await chooseRich(page);
  await page.goto(`/posts/${id}/edit`);
  const tokens = editor(page).locator("code span[class]");
  await expect(tokens.first()).toBeVisible();
  const classes = () =>
    tokens.evaluateAll((nodes: readonly Pick<Element, "getAttribute">[]) =>
      nodes.map((node) => node.getAttribute("class")),
    );
  const before = await classes();
  // The language is taken as a whole word, when the writer leaves the field.
  const language = editor(page).locator(".rich-field input");
  await language.fill("python");
  await language.press("Enter");
  await expect
    .poll(async () => {
      const after = await classes();
      return after.length > 0 && JSON.stringify(after) !== JSON.stringify(before);
    })
    .toBe(true);
});

test("an https image is shown from its original address", async ({ page }) => {
  const { blog } = await signedInWriter(page);
  const id = await writePost(page, blog, { title: "Water", text: `![The river](${riverPicture})` });
  await chooseRich(page);
  await servePicture(page);
  await page.goto(`/posts/${id}/edit`);
  const picture = editor(page).getByRole("img", { name: "The river" });
  await expect(picture).toHaveAttribute("src", riverPicture);
  await expect
    .poll(() =>
      picture.evaluate((node) => (node instanceof HTMLImageElement ? node.naturalWidth : 0)),
    )
    .toBe(12);
});

test("publishing a final hashtag turns it into a tag link", async ({ page }) => {
  await newRich(page);
  await page.locator("#post-title").fill("River");
  await editor(page).fill("Beside the #river");
  await send(page, "publish");
  await opened(page, "#river");
  await page.goto("/uma/river");
  await expect(page.locator(".post-body").getByRole("link", { name: "#river" })).toHaveAttribute(
    "href",
    /\/uma\/tag\/river$/u,
  );
});

test("a rich post keeps its formatting through autosave, reload and publication", async ({
  page,
}) => {
  const blog = await newRich(page);
  await drawMaths(page, blog);
  await page.goto(`/blogs/${blog}/write`);
  const area = editor(page);
  await page.locator("#post-title").fill("Water levels");
  await area.focus();
  await command(page, "heading").click();
  await command(page, "heading-2").click();
  await page.keyboard.insertText("At the river");
  await page.keyboard.press("Enter");
  await command(page, "bold").click();
  await page.keyboard.insertText("High water");
  await command(page, "bold").click();
  await page.keyboard.press("Enter");
  await command(page, "bullet-list").click();
  await page.keyboard.insertText("Thames");
  await page.keyboard.press("Enter");
  await page.keyboard.press("Enter");
  await command(page, "link").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Address", { exact: true }).fill("https://e.example");
  await dialog.getByRole("button", { name: "Apply" }).click();
  await page.keyboard.press("Enter");
  await page.keyboard.insertText("#river ");
  await command(page, "maths").click();
  const tex = area.locator(".rich-expression textarea");
  await tex.fill("x");
  await expect(area.locator("math mi")).toHaveText("x");
  await tex.press("Escape");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("Enter");
  const saved = written(page, "|");
  await command(page, "table").click();
  await dialog.getByRole("button", { name: "Insert" }).click();
  await expect(area.locator("table")).toBeVisible();
  await saved;
  await expect(page).toHaveURL(/\/posts\/[a-z2-7]+\/edit$/u);
  await page.reload();
  await expect(area.locator("h2")).toHaveText("At the river");
  await expect(area.locator("strong")).toHaveText("High water");
  await expect(area.locator("li")).toHaveText("Thames");
  await expect(area.locator("table")).toBeVisible();
  await send(page, "publish");
  await opened(page, "At the river");
  await page.goto("/uma/water-levels");
  await expectPublished(page.locator(".post-body"));
});
