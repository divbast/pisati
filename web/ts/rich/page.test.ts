// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Node as PMNode } from "@tiptap/pm/model";
import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";
import type { Answer } from "./browser.ts";
import { mountOn } from "./mount.ts";
import { enhanceRich, type Mount } from "./page.ts";
import { pause } from "./readback.ts";
import { article, FakeBrowser, kept, ok, post } from "./richfixture.ts";

class View implements Mount {
  text = "";
  focused = false;
  change?: (doc: PMNode) => void;
  setDoc(doc: PMNode) {
    this.text = doc.textContent;
  }
  onChange(run: (doc: PMNode) => void) {
    this.change = run;
  }
  focus() {
    this.focused = true;
  }
  destroy() {
    this.text = "";
  }
}

function element<T extends HTMLElement = HTMLElement>(selector: string, kind?: new () => T): T {
  const el = document.querySelector<T>(selector);
  if (el === null || (kind !== undefined && !(el instanceof kind))) throw new Error(selector);
  return el;
}

function visible(rich: boolean) {
  expect(box.hidden).toBe(rich);
  for (const name of ["area", "toolbar", "hint"])
    expect(element("[data-rich-" + name + "]").hidden).toBe(!rich);
}

let browser: FakeBrowser;
let view: View;
let form: HTMLFormElement;
let box: HTMLTextAreaElement;
let wrote: HTMLInputElement;
let inputs: number;

beforeEach(() => {
  vi.useFakeTimers();
  browser = new FakeBrowser();
  view = new View();
  document.body.innerHTML = `<form data-pad data-rich data-rich-version="1" data-rich-label="Words"
  data-rich-endpoint="/blogs/{blog}/editor/" data-rich-different="Different" data-rich-failed="Failed" data-rich-code-font="Code" data-rich-read-back="Read back">
  <textarea name="text" id="text">old
</textarea><input type="hidden" name="wrote" value="pad">
  <div hidden data-rich-toolbar></div><div hidden data-rich-area></div><p id="hint" hidden data-rich-hint></p><p data-rich-note></p>
  <select name="blog"><option>a</option><option>b</option></select>
  <input name="lang" value="ar"><input type="radio" name="dir" value="rtl" checked>
  <input type="radio" name="font" value="sans" checked><input type="radio" name="font" value="code">
  </form>`;
  form = element("form", HTMLFormElement);
  box = element("#text", HTMLTextAreaElement);
  wrote = element("[name=wrote]", HTMLInputElement);
  inputs = 0;
  form.addEventListener("input", (event: { readonly target: unknown }) => {
    if (event.target !== box && event.target !== element("[data-rich-area]")) return;
    inputs += 1;
  });
});
afterEach(() => {
  vi.useRealTimers();
});

const settle = () => vi.advanceTimersByTimeAsync(0);
function start(...answers: readonly Answer[]) {
  browser.answers.push(...answers);
  enhanceRich(document, browser, () => view);
  return settle();
}

it("takes over only once the post is opened", async () => {
  const check = Promise.withResolvers<Answer>();
  box.focus();
  browser.answers.push(article("old"), check.promise);
  await start();
  visible(false);
  check.resolve(kept);
  await settle();
  visible(true);
  expect(view.focused).toBe(true);
  const area = element("[data-rich-area]");
  expect(area.getAttribute("aria-label")).toBe("Words");
  expect(area.getAttribute("aria-describedby")).toBe("hint");
  expect(area.lang).toBe("ar");
  expect(area.dir).toBe("rtl");
  expect(area.classList.contains("font-sans")).toBe(true);
});

it("opening and adding an empty last paragraph write nothing", async () => {
  await start(article("old"), kept);
  expect(view.text).toBe("old");
  view.change?.(post("old", "", ""));
  element("[data-rich-area]").dispatchEvent(new Event("input", { bubbles: true }));
  expect(box.value).toBe("old\n");
  expect(inputs).toBe(0);
  expect(wrote.value).toBe("pad");
});

it("a change writes the field once for each new Markdown", async () => {
  await start(article("old"), kept);
  view.change?.(post("new"));
  view.change?.(post("new", ""));
  expect(box.value).toBe("new");
  expect(inputs).toBe(1);
  expect(wrote.value).toBe("rich");
});

it.each([
  [true, "Different"],
  [false, "Failed"],
] as const)("leaves a refused rich save intact on fallback (%s)", async (different, message) => {
  wrote.value = "rich";
  await start(article("old"), different ? ok({ kept: false }) : ok(null));
  visible(false);
  expect(element("[data-rich-note]").textContent).toBe(message);
  expect(wrote.value).toBe("rich");
  box.dispatchEvent(new Event("input", { bubbles: true }));
  expect(wrote.value).toBe("pad");
});

it.each(["pad", "rich"])("a %s fill reopens without changing its origin", async (origin) => {
  wrote.value = "rich";
  await start(article("old"), kept);
  expect(wrote.value).toBe("rich");
  box.value = "replacement";
  wrote.value = origin;
  browser.answers.push(article("replacement"), kept);
  form.dispatchEvent(new Event("pisati-pad-filled"));
  visible(false);
  expect(wrote.value).toBe(origin);
  await settle();
  visible(true);
  expect(view.text).toBe("replacement");
  expect(browser.sent[2]?.fields["text"]).toBe("replacement");
});

function font(value: string) {
  element("[name=font][value=" + value + "]").click();
}

it("the Code font gives the text box back and another font reopens it", async () => {
  await start(article("old"), kept);
  font("code");
  visible(false);
  expect(element("[data-rich-note]").textContent).toBe("Code");
  browser.answers.push(article("old"), kept);
  font("sans");
  await settle();
  visible(true);
  expect(element("[data-rich-note]").textContent).toBe("");
});

it("another blog asks again and ignores the first answer", async () => {
  const check = Promise.withResolvers<Answer>();
  browser.answers.push(article("old"), check.promise);
  await start();
  browser.answers.push(article("new"), kept);
  const blog = element("select", HTMLSelectElement);
  blog.value = "b";
  blog.dispatchEvent(new Event("change", { bubbles: true }));
  await settle();
  expect(browser.sent[2]?.url).toBe("/blogs/b/editor/document");
  check.resolve(kept);
  await settle();
  expect(view.text).toBe("new");
});

it("an edit while opening keeps the text box", async () => {
  const check = Promise.withResolvers<Answer>();
  browser.answers.push(article("old"), check.promise);
  await start();
  box.value = "mine";
  box.dispatchEvent(new Event("input", { bubbles: true }));
  check.resolve(kept);
  await settle();
  visible(false);
  expect(box.value).toBe("mine");
  expect(view.text).toBe("");
});

it("a mount that throws leaves the text box", async () => {
  browser.answers.push(article("old"), kept);
  enhanceRich(document, browser, () => {
    throw new Error("mount");
  });
  await settle();
  visible(false);
  expect(element("[data-rich-note]").textContent).toBe("Failed");
});

it("names the editable textbox and describes it with the hint", async () => {
  browser.answers.push(article("old"), kept);
  enhanceRich(document, browser, mountOn);
  await settle();
  const editable = element('[role="textbox"][contenteditable="true"]');
  expect(editable.textContent).toBe("old");
  expect(editable.getAttribute("aria-multiline")).toBe("true");
  expect(editable.getAttribute("aria-label")).toBe("Words");
  expect(editable.getAttribute("aria-describedby")).toBe("hint");
  font("code");
  expect(editable.isConnected).toBe(false);
});

it("a new fill supersedes a pending opening even with the same text", async () => {
  const check = Promise.withResolvers<Answer>();
  browser.answers.push(article("old"), check.promise);
  await start();
  browser.answers.push(article("old"), kept);
  form.dispatchEvent(new Event("pisati-pad-filled"));
  await settle();
  check.resolve(ok({ kept: false }));
  await settle();
  visible(true);
  expect(element("[data-rich-note]").textContent).toBe("");
});

it("a late opening cannot take over from Code", async () => {
  const check = Promise.withResolvers<Answer>();
  browser.answers.push(article("old"), check.promise);
  await start();
  font("code");
  check.resolve(kept);
  await settle();
  visible(false);
  expect(element("[data-rich-note]").textContent).toBe("Code");
});

it.each(["pageshow", "popstate"])(
  "reopens text restored after %s without changing its source",
  async (event) => {
    wrote.value = "rich";
    await start(article("old"), kept);
    const stale = view.change;
    browser.answers.push(article("restored"), kept);
    window.dispatchEvent(new Event(event));
    box.value = "restored";
    await settle();
    expect(view.text).toBe("restored");
    expect(browser.sent[2]?.fields["text"]).toBe("restored");
    stale?.(post("late"));
    expect(box.value).toBe("restored");
    expect(wrote.value).toBe("rich");
    expect(inputs).toBe(0);
  },
);

it("a change cannot overwrite a silently replaced field before history events arrive", async () => {
  await start(article("old"), kept);
  box.value = "restored";
  view.change?.(post("late"));
  expect(box.value).toBe("restored");
  expect(inputs).toBe(0);
  expect(wrote.value).toBe("pad");
  visible(false);
});

it("history without a replacement keeps the editor and its changes", async () => {
  await start(article("old"), kept);
  window.dispatchEvent(new Event("pageshow"));
  await settle();
  expect(box.value).toBe("old\n");
  view.change?.(post("new"));
  window.dispatchEvent(new Event("popstate"));
  await settle();
  expect(browser.sent).toHaveLength(2);
  expect(inputs).toBe(1);
  expect(box.value).toBe("new");
  visible(true);
});

it("shows the read-back notice and takes it back", async () => {
  await start(article("old"), kept);
  view.change?.(post("first"));
  browser.answers.push(ok({ doc: post("other").toJSON() as unknown }));
  await vi.advanceTimersByTimeAsync(pause);
  expect(browser.sent.at(-1)?.url).toBe("/blogs/a/editor/document");
  expect(element("[data-rich-note]").textContent).toBe("Read back");
  view.change?.(post("new"));
  browser.answers.push(ok({ doc: post("new").toJSON() as unknown }));
  await vi.advanceTimersByTimeAsync(pause);
  expect(element("[data-rich-note]").textContent).toBe("");
});
