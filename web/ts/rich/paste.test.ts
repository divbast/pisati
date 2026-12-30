// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";
import { editing, post } from "./richfixture.ts";
import { cleanPasted, hasFiles } from "./paste.ts";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

function paste(type: string, value: string) {
  const view = editing();
  const data = new DataTransfer();
  data.setData(type, value);
  const event = new ClipboardEvent("paste", {
    clipboardData: data,
    bubbles: true,
    cancelable: true,
  });
  view.dom.dispatchEvent(event);
  expect(event.defaultPrevented).toBe(true);
  return view.first();
}

it.each([
  ["font-weight:700", "b", "bold"],
  ["font-weight: bold", "b", "bold"],
  ["font-style: italic", "i", "italic"],
  ["text-decoration: line-through", "s", "strike"],
  ["text-decoration-line: line-through", "s", "strike"],
])("reads %s before dropping the style", (style, tag, mark) => {
  const html = `<span style="${style}">a</span>`;
  expect(cleanPasted(html)).toContain(`<${tag}>a</${tag}>`);
  expect(paste("text/html", html)?.firstChild?.marks.map((m) => m.type.name)).toEqual([mark]);
});

it("keeps combined formatting without making the Google Docs wrapper bold", () => {
  const line = paste(
    "text/html",
    '<b style="font-weight:normal;" id="docs-internal-guid-1"><span style="font-weight:700; font-style: italic">a</span> b</b>',
  );
  expect(line?.firstChild?.marks.map((m) => m.type.name)).toEqual(["bold", "italic"]);
  expect(line?.lastChild?.text).toBe(" b");
  expect(line?.lastChild?.marks).toEqual([]);
});

it("removes style elements, their contents and every style attribute", () => {
  const html = `<STYLE media="a>b">p { color: red }</STYLE><p STYLE = "color:red"><span style='color:blue'>one</span><span style=color:red>two</span></p>`;
  expect(cleanPasted(html)).toBe("<p><span>one</span><span>two</span></p>");
});

it("keeps text and attributes that only look like styles", () => {
  const html = '<a title="style=x">text</a><p>style="a"</p>';
  expect(cleanPasted(html)).toBe(html);
  expect(cleanPasted('<a title="x > y" style="color:red">a</a>')).toBe('<a title="x > y">a</a>');
});

it.each(["javascript:x", "data:text/html,x", "https://e.example/", "mailto:a@e.example"])(
  "applies the renderer's link rule to %s",
  (href) => {
    const node = paste("text/html", `<a href="${href}">a</a>`)?.firstChild;
    expect(node?.text).toBe("a");
    expect(node?.marks.map((m) => m.attrs["href"] as unknown)).toEqual(
      /^(?:https|mailto):/u.test(href) ? [href] : [],
    );
  },
);

it("leaves unsupported elements out of the editor", () => {
  const line = paste("text/html", "<p>a<script>b</script><iframe>c</iframe><form>d</form></p>");
  expect(line?.firstChild?.isText).toBe(true);
  expect(line?.firstChild?.marks).toEqual([]);
});

it.each([
  ["text/plain", "a #tag b", "hashtag"],
  ["text/html", "<p>a @a@e.example</p>", "mention"],
  ["text/plain", "a#tag", "text"],
])("recognises only standalone pasted words in %s %s", (type, source, kind) => {
  const line = paste(type, source);
  expect(line?.maybeChild(1)?.type.name ?? line?.firstChild?.type.name).toBe(kind);
});

it.each(["paste", "drop"])("ignores files on %s and shows the form's message", (type) => {
  const { dom, editor, form } = editing(post("original"));
  const message =
    "Files can't be pasted or dropped here. Add an image by its address, with the Image button.";
  form.dataset["richFiles"] = message;
  const data = new DataTransfer();
  data.setData("text/plain", "replacement");
  data.items.add(new File(["image"], "photo.png", { type: "image/png" }));
  const event = Object.assign(
    new Event(type, { bubbles: true, cancelable: true }),
    type === "paste" ? { clipboardData: data } : { dataTransfer: data },
  );
  const { doc } = editor.state;
  dom.dispatchEvent(event);
  expect(event.defaultPrevented).toBe(true);
  expect(editor.state.doc).toBe(doc);
  expect(form.querySelector("[data-rich-note]")?.textContent).toBe(message);
});

it("accepts a missing transfer", () => {
  expect(hasFiles(null)).toBe(false);
});

it("retains supported emphasis on unfamiliar wrappers and stops it at the closing tag", () => {
  const line = paste("text/html", '<p><font STYLE="FONT-WEIGHT: bold"><font>x</font>y</font>z</p>');
  expect(line?.firstChild?.text).toBe("xy");
  expect(line?.firstChild?.marks[0]?.type.name).toBe("bold");
  expect(line?.lastChild?.text).toBe("z");
  expect(line?.lastChild?.marks).toEqual([]);
});

it("keeps paragraph breaks in a section copied from a page", () => {
  expect(cleanPasted("<section>one</section><section>two</section>")).toBe(
    "<section>one</section><section>two</section>",
  );
});

it("recognises a transfer that advertises files before exposing them", () => {
  expect(hasFiles({ files: { length: 0 }, types: ["Files"] })).toBe(true);
});

it("keeps visible text when the clipboard includes document metadata", () => {
  const html =
    "<!DOCTYPE html><html><head><title>Source page</title><style>p{color:red}</style></head><body><p>Words</p></body></html>";
  expect(paste("text/html", html)?.textContent).toBe("Words");
});

it("keeps Markdown punctuation in pasted plain text", () => {
  const text = "a **bold** and *italic*";
  expect(paste("text/plain", text)?.textContent).toBe(text);
});

it("keeps numbered plain text literal", () => {
  const line = paste("text/plain", "1. one\n2. two");
  expect(line?.type.name).toBe("paragraph");
  expect(line?.textContent).toBe("1. one");
});

it("keeps pasted addresses as links", () => {
  const line = paste("text/plain", "see https://example.org/");
  expect(line?.lastChild?.marks[0]?.attrs["href"]).toBe("https://example.org/");
});
