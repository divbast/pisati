// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";
import every from "../../../internal/core/richdoc/testdata/every.json";
import { markdown } from "./open.ts";
import { schema } from "./schema.ts";
import { fileEvents } from "./files.ts";
import { editing, post } from "./richfixture.ts";
import { cleanPasted, hasFiles } from "./paste.ts";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

function pastedDoc(type: string, value: string, initial = post("")) {
  const view = editing(initial);
  const data = new DataTransfer();
  data.setData(type, value);
  const event = new ClipboardEvent("paste", {
    clipboardData: data,
    bubbles: true,
    cancelable: true,
  });
  view.dom.dispatchEvent(event);
  expect(event.defaultPrevented).toBe(true);
  return view.editor.state.doc;
}

function paste(type: string, value: string) {
  return pastedDoc(type, value).firstChild;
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
  expect(line?.textContent).toBe("ad");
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
  expect(pastedDoc("text/plain", "1. one\n2. two").toJSON()).toEqual(
    post("1. one", "2. two").toJSON(),
  );
});

it.each(["\n", "\r\n", "\r"])("keeps every line and literal numbering with %j", (eol) => {
  const lines = ["1. one", "", "2. two", "", "", "3. three", "4. four", ""];
  expect(pastedDoc("text/plain", lines.join(eol)).toJSON()).toEqual(post(...lines).toJSON());
});

it("keeps newlines inside code as text", () => {
  const doc = schema.node("doc", null, [schema.node("codeBlock")]);
  const line = pastedDoc("text/plain", "one\r\n\r\ntwo", doc).firstChild;
  expect(line?.type.name).toBe("codeBlock");
  expect(line?.textContent).toBe("one\n\ntwo");
});

it("ignores clipboard slice metadata while retaining ordinary formatting", () => {
  const source = '<p data-pm-slice="1 1 []"><strong>words</strong></p>';
  expect(cleanPasted(source)).toBe("<p><strong>words</strong></p>");
  const first = paste("text/html", source)?.firstChild;
  expect(first?.text).toBe("words");
  expect(first?.marks[0]?.type.name).toBe("bold");
});

it("keeps pasted addresses as links", () => {
  const line = paste("text/plain", "see https://example.org/");
  expect(line?.lastChild?.marks[0]?.attrs["href"]).toBe("https://example.org/");
});

it.each(["absent", "empty", "unsupported", "unreadable"])(
  "cancels %s clipboard data without opening a native target",
  (kind) => {
    const { dom, editor } = editing(post("original"));
    const data = new DataTransfer();
    if (kind === "unsupported") data.setData("application/json", "{}");
    if (kind === "unreadable")
      data.getData = () => {
        throw new Error("Unavailable");
      };
    const event = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(event, "clipboardData", { value: kind === "absent" ? null : data });
    expect(dom.dispatchEvent(event)).toBe(false);
    expect(dom.parentElement?.childElementCount).toBe(1);
    expect(editor.state.doc.textContent).toBe("original");
  },
);

it("pastes only after the input method commits its text", async () => {
  const { dom, editor, type } = editing();
  dom.dispatchEvent(new CompositionEvent("compositionstart"));
  const data = new DataTransfer();
  data.setData("text/plain", "river");
  data.setData("text/html", "<b>river</b>");
  const event = new ClipboardEvent("paste", {
    clipboardData: data,
    bubbles: true,
    cancelable: true,
  });
  expect(dom.dispatchEvent(event)).toBe(false);
  expect(dom.parentElement?.childElementCount).toBe(1);
  expect(editor.state.doc.textContent).toBe("");
  type("川");
  dom.dispatchEvent(new CompositionEvent("compositionend"));
  await vi.advanceTimersByTimeAsync(0);
  expect(editor.state.doc.textContent).toBe("川river");
  expect(editor.state.doc.firstChild?.lastChild?.marks[0]?.type.name).toBe("bold");
});

it("carries every kind of node through a cut and a paste", () => {
  const { editor } = editing(schema.nodeFromJSON(every.doc));
  const before = markdown(editor.state.doc, true);
  editor.commands.selectAll();
  const { dom } = editor.view.serializeForClipboard(editor.state.selection.content());
  editor.view.pasteHTML(dom.innerHTML);
  expect(markdown(editor.state.doc, true)).toBe(before);
  editor.state.doc.check();
});

it("takes no drawing from a paste", () => {
  const forged = '<img src=x onerror="alert(1)">';
  const doc = pastedDoc(
    "text/html",
    `<span data-rich-node="maths" data-rich-tex="x" html='${forged}' data-rich-html='${forged}'>x</span>` +
      `<pre html='${forged}' data-rich-info="go"><code>a</code></pre>`,
  );
  expect(doc.firstChild?.firstChild?.attrs).toEqual({ tex: "x", html: "", display: false });
  expect(doc.child(1).attrs).toEqual({ info: "go", html: "" });
});

it.each([
  ["a document editor's", "<td><p>Name</p><p>first</p></td><td><p>Age</p></td>", "Name first"],
  ["a spreadsheet's", "<td>Name</td><td>Age</td>", "Name"],
])("reads %s table as a table with one header row", (_, row, first) => {
  const doc = pastedDoc(
    "text/html",
    `<table><tr>${row}</tr><tr><td><div>Ann<br>B</div></td><td>30</td></tr><tr><th>c</th><th>d</th></tr></table>`,
  );
  doc.check();
  const rows = doc.firstChild?.children.map((line) =>
    line.children.map((cell) => cell.type.name + ":" + cell.textContent),
  );
  expect(rows).toStrictEqual([
    ["tableHeader:" + first, "tableHeader:Age"],
    ["tableCell:Ann B", "tableCell:30"],
    ["tableCell:c", "tableCell:d"],
  ]);
});

it("joins the lines of plain text pasted into a cell", () => {
  const cell = schema.node("tableHeader");
  const table = schema.node("table", null, schema.node("tableRow", null, cell));
  const doc = pastedDoc("text/plain", "one\r\ntwo\n\nthree", schema.node("doc", null, table));
  expect(doc.firstChild?.firstChild?.childCount).toBe(1);
  expect(doc.textContent).toBe("one two three");
});

it("pastes a spreadsheet's cells when a picture of them comes along", () => {
  const { dom, editor, form } = editing();
  form.dataset["richFiles"] = "files";
  const data = new DataTransfer();
  data.setData("text/plain", "Name\tAge\r\nAnn\t30\r\n");
  data.setData(
    "text/html",
    "<html><body><table><tr><td>Name</td><td>Age</td></tr><tr><td>Ann</td><td>30</td></tr></table></body></html>",
  );
  data.items.add(new File(["image"], "image.png", { type: "image/png" }));
  const event = Object.assign(new Event("paste", { bubbles: true, cancelable: true }), {
    clipboardData: data,
  });
  dom.dispatchEvent(event);
  expect(editor.state.doc.firstChild?.type.name).toBe("table");
  expect(editor.state.doc.textContent).toBe("NameAgeAnn30");
  expect(form.querySelector("[data-rich-note]")?.textContent).toBe("");
});

it("leaves the editor's own drag to the editor, file or not", () => {
  const { form } = editing();
  const data = new DataTransfer();
  data.setData("text/html", '<img src="https://i.example/a.png">');
  data.items.add(new File(["image"], "a.png", { type: "image/png" }));
  const event = Object.assign(new Event("drop", { cancelable: true }), { dataTransfer: data });
  expect(fileEvents(form).drop({ dragging: {} }, event)).toBe(false);
  expect(event.defaultPrevented).toBe(false);
});
