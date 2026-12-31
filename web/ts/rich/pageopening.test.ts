// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Schema, type Node as PMNode } from "@tiptap/pm/model";
import { expect, it, vi } from "vite-plus/test";
import type { Answer } from "./browser.ts";
import { enhanceRich, type Mount } from "./page.ts";
import { article, FakeBrowser, kept, padPage } from "./richfixture.ts";
import { schema } from "./schema.ts";

async function settle() {
  await new Promise((resolve) => {
    setTimeout(resolve, 0);
  });
}

function opening() {
  padPage();
  const browser = new FakeBrowser();
  const box = document.querySelector("textarea");
  const note = document.querySelector("[data-rich-note]");
  if (!box || !note) throw new Error("No pad");
  const view: { text: string; change: (doc: PMNode) => void } = { text: "", change() {} };
  const mount: Mount = {
    setDoc(doc) {
      view.text = doc.textContent;
    },
    onChange(run) {
      view.change = run;
    },
    focus() {},
    destroy() {},
  };
  const start = () => {
    enhanceRich(document, browser, () => mount);
  };
  return { browser, box, note, view, start };
}

it("opens the text a browser restored, with no event, while the post was opening", async () => {
  const { browser, box, view, start } = opening();
  const check = Promise.withResolvers<Answer>();
  browser.answers.push(article("old"), check.promise, article("restored"), kept);
  start();
  await settle();
  box.value = "restored";
  check.resolve(kept);
  await settle();
  expect(browser.sent[2]?.fields["text"]).toBe("restored");
  expect(view.text).toBe("restored");
  expect(box.hidden).toBe(true);
});

it("says so, and logs the fault, when it can no longer write the text", async () => {
  const { browser, box, note, view, start } = opening();
  const log = vi.spyOn(console, "error").mockImplementation(() => {});
  browser.answers.push(article("old"), kept);
  start();
  await settle();
  const other = new Schema({ nodes: { doc: { content: "odd*" }, odd: {}, text: {} } });
  view.change(other.node("doc", null, other.node("odd")));
  expect(note.textContent).toBe("Stopped");
  expect(log).toHaveBeenCalledOnce();
  expect(box.value).toBe("old\n");
  log.mockRestore();
  view.change(schema.node("doc", null, schema.node("paragraph", null, schema.text("new"))));
  expect(note.textContent).toBe("");
  expect(box.value).toBe("new");
});
