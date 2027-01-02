// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Editor } from "@tiptap/core";
import { onTestFinished } from "vite-plus/test";
import { mountOn } from "./mount.ts";

import type { Answer, RichBrowser } from "./browser.ts";
import { schema } from "./schema.ts";

export function post(...lines: readonly string[]) {
  return schema.node(
    "doc",
    null,
    lines.map((line) => schema.node("paragraph", null, line ? schema.text(line) : undefined)),
  );
}

export function ok(body: unknown): Answer {
  return { status: 200, body, retryAfter: 0 };
}

export function article(text: string) {
  return ok({ version: 1, maths: true, doc: post(text, "").toJSON() as unknown });
}

export const kept = ok({ kept: true });

export class FakeBrowser implements RichBrowser {
  readonly sent: { readonly url: string; readonly fields: Readonly<Record<string, string>> }[] = [];
  readonly answers: (Answer | Promise<Answer>)[] = [];

  post(url: string, fields: Readonly<Record<string, string>>) {
    this.sent.push({ url, fields });
    return Promise.resolve(this.answers.shift() ?? { status: 0, body: null, retryAfter: 0 });
  }

  later(ms: number, run: () => void) {
    const id = window.setTimeout(run, ms);
    return () => {
      window.clearTimeout(id);
    };
  }
}

export function press(element: HTMLElement, key: string, ctrlKey = false) {
  return element.dispatchEvent(
    new KeyboardEvent("keydown", { key, ctrlKey, bubbles: true, cancelable: true }),
  );
}

export function button(name: string): HTMLButtonElement {
  const item = document.querySelector<HTMLButtonElement>(`[data-rich-do="${name}"]`);
  if (!item) throw new Error(name);
  return item;
}

function buttons(commands: string) {
  return commands
    .split(" ")
    .map(
      (name) =>
        `<button type="button" data-rich-do="${name}" aria-label="${name}">${name}</button>`,
    )
    .join("");
}

const cancel = '<button data-rich-act="cancel">Cancel</button>';
const insert = '<button data-rich-act="insert">Insert</button>';
const title = '<input data-rich-field="title">';

export function editing(doc = post(""), maths = true) {
  document.body.innerHTML = `<form data-rich-schemes="https mailto" data-rich-maths-off="off" data-rich-marker-more="excerpt" data-rich-html="source" data-rich-in-table="cell" data-rich-maths-selection="selection" data-rich-tex="TeX" data-rich-own-line="own line" data-rich-stale="stale" data-rich-code-stale="colours" data-rich-one-line="line" data-rich-not-one="one" data-rich-language="Language" data-rich-plain="plain"
    data-rich-footnote="Footnote {label}" data-rich-footnote-missing="missing" data-rich-footnote-unused="unused">
    <div data-rich-toolbar role="toolbar">${buttons("bold italic strike heading bullet-list ordered-list task-list quote code maths link image table footnote rule more undo redo")}</div>
    <div data-rich-menu="heading" id="rich-menu-heading" role="menu" popover>${buttons("heading-0 heading-2")}</div>
    <div data-rich-menu="more" id="rich-menu-more" role="menu" popover>${buttons("code-block maths-block html-block more-line no-signature email-sign-up")}</div>
    <p id="rich-maths-hint" data-rich-maths-hint hidden>off</p>
    <div data-rich-area></div><p data-rich-note></p></form>
    <dialog data-rich-panel="link"><input type="url" data-rich-field="href"><p id="link-error" data-rich-address-problem hidden>Link problem</p>${title}<button data-rich-act="apply">Apply</button><button data-rich-act="remove">Remove</button>${cancel}</dialog>
    <dialog data-rich-panel="image"><input data-rich-field="src"><p id="image-error" data-rich-address-problem hidden>Image problem</p><input data-rich-field="alt">${title}${insert}${cancel}</dialog>
    <dialog data-rich-panel="table"><div data-rich-group="new"><input data-rich-field="columns" type="number" required min="1" max="20" value="3"><input data-rich-field="rows" type="number" required min="1" max="20" value="2">${insert}</div>
    <div data-rich-group="in"><button data-rich-act="add-column">Column</button><button data-rich-act="delete-column">Remove</button><button data-rich-act="add-row">Add</button><button data-rich-act="align-center">Centre</button><button data-rich-act="delete-row">Delete</button></div>${cancel}</dialog>`;
  for (const toggle of "bold italic strike bullet-list ordered-list task-list quote code".split(
    " ",
  ))
    button(toggle).setAttribute("aria-pressed", "false");
  const form = document.querySelector("form");
  const area = document.querySelector<HTMLElement>("[data-rich-area]");
  if (!form || !area) throw new Error("Missing form");
  const browser = new FakeBrowser();
  const mount = mountOn({ area, form, browser, endpoint: () => "/blog/" });
  mount.setDoc(doc, maths);
  onTestFinished(() => {
    mount.destroy();
    document.body.replaceChildren();
  });
  const dom = area.querySelector<HTMLElement>(".ProseMirror");
  if (!dom || !("editor" in dom) || !(dom.editor instanceof Editor))
    throw new Error("Editor missing");
  const { editor } = dom;
  const type = (text: string) => {
    const { view } = editor;
    for (const ch of text) {
      const { from, to } = view.state.selection;
      const insertText = () => view.state.tr.insertText(ch, from, to);
      if (view.someProp("handleTextInput", (run) => run(view, from, to, ch, insertText)) !== true)
        view.dispatch(insertText());
    }
  };
  return { editor, dom, form, type, browser, mount, first: () => editor.state.doc.firstChild };
}

/** The pad's page as the server sends it, before any script has run. */
export function padPage() {
  document.body.innerHTML = `<form data-pad data-rich data-rich-version="1" data-rich-label="Words"
  data-rich-endpoint="/blogs/{blog}/editor/" data-rich-different="Different" data-rich-failed="Failed" data-rich-code-font="Code" data-rich-read-back="Read back" data-rich-typed="Typed" data-rich-stopped="Stopped">
  <textarea name="text" id="text">old
</textarea><p id="text-hint">Markdown</p><input type="hidden" name="wrote" value="pad">
  <div hidden data-rich-toolbar></div><div hidden data-rich-area></div><p id="hint" hidden data-rich-hint></p><p data-rich-note></p>
  <select name="blog"><option>a</option><option>b</option></select>
  <input name="lang" value="ar"><input type="radio" name="dir" value="rtl" checked>
  <input type="radio" name="font" value="sans" checked><input type="radio" name="font" value="code">
  </form>`;
}
