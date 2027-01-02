// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import { editing, post, press, button } from "./richfixture.ts";
import { schema } from "./schema.ts";

it.each([
  ["**a**", "bold"],
  ["*a*", "italic"],
  ["`a`", "code"],
  ["https://example.org ", "link"],
])("marks %s", (text: string, mark: string) => {
  const { first, type } = editing();
  type(text);
  expect(first()?.firstChild?.marks[0]?.type.name).toBe(mark);
});
it.each([
  ["# ", "heading"],
  ["- ", "bulletList"],
  ["1. ", "orderedList"],
  ["> ", "blockquote"],
  ["```js ", "codeBlock"],
])("converts %s", (text: string, block: string) => {
  const { first, type } = editing();
  type(text);
  expect(first()?.type.name).toBe(block);
});
it("reads the language of a code fence before it converts", () => {
  const { first, type } = editing();
  type("```c++");
  expect(first()?.type.name).toBe("paragraph");
  type(" ");
  expect(first()?.attrs["info"]).toBe("c++");
  expect(first()?.textContent).toBe("");
});
it("adds a task box to an item until the first block becomes code", () => {
  const { first, type } = editing();
  type("- [ ] ");
  expect(first()?.firstChild?.attrs["task"]).toBe("todo");
  button("code-block").click();
  expect(first()?.firstChild?.attrs["task"]).toBe("");
});
it("converts maths only where enabled", () => {
  const on = editing();
  on.type("$x$");
  expect(on.first()?.firstChild?.type.name).toBe("maths");
  const off = editing(undefined, false);
  off.type("$x$");
  expect(off.first()?.textContent).toBe("$x$");
});
it.each(["<b>", "[a](u)", "~~a~~", "---", "![a](u)", "a#tag "])(
  "leaves %s alone",
  (text: string) => {
    const { type, first } = editing();
    type(text);
    expect(first()?.textContent).toBe(text);
    expect(first()?.firstChild?.marks).toHaveLength(0);
  },
);
it.each(["space", "Enter", "move", "blur", "submit"])(
  "finishes only typed tags on %s",
  (end: string) => {
    const { editor, type, dom, first, form } = editing(post("#tag #ta"));
    editor.commands.setTextSelection(9);
    type("g #tag");
    expect(first()?.textContent).toBe("#tag #tag #tag");
    switch (end) {
      case "space":
        type(" ");
        break;
      case "Enter":
        press(dom, "Enter");
        break;
      case "move":
        editor.commands.setTextSelection(1);
        break;
      case "blur":
        dom.dispatchEvent(new FocusEvent("blur"));
        break;
      default:
        form.dispatchEvent(new Event("submit"));
    }
    expect(first()?.firstChild?.text).toBe("#tag #tag ");
    expect(first()?.child(1).type.name).toBe("hashtag");
  },
);
it("keeps tracking a tag returned to text", () => {
  const { type, editor, first } = editing();
  type("#tag ");
  editor.view.dispatch(editor.state.tr.delete(2, 3));
  type("s ");
  expect(first()?.firstChild?.attrs["text"]).toBe("tags");
});
it("finishes a mention before autolinking", () => {
  const { type, first } = editing();
  type("@a@e.example ");
  expect(first()?.firstChild?.type.name).toBe("mention");
});
it("recognises pasted text including its last word", () => {
  const { editor, first } = editing();
  editor.view.dispatch(editor.state.tr.insertText("#one @a@e.example").setMeta("paste", true));
  expect(first()?.firstChild?.type.name).toBe("hashtag");
  expect(first()?.lastChild?.type.name).toBe("mention");
});
it("leaves composition alone", () => {
  const { type, dom, first } = editing();
  dom.dispatchEvent(new CompositionEvent("compositionstart"));
  type("# **a** $x$ #tag https://example.org ");
  expect(first()?.childCount).toBe(1);
  expect(first()?.textContent).toBe("# **a** $x$ #tag https://example.org ");
});
it.each(["blur", "submit"])("leaves a word being composed alone on %s", (end: string) => {
  const { type, dom, form, first } = editing();
  dom.dispatchEvent(new CompositionEvent("compositionstart"));
  type("#tag");
  if (end === "blur") dom.dispatchEvent(new FocusEvent("blur"));
  else form.dispatchEvent(new Event("submit"));
  expect(first()?.childCount).toBe(1);
  expect(first()?.firstChild?.text).toBe("#tag");
});
it("immediately settles bold over a hashtag", () => {
  const { editor, type, first } = editing();
  type("#tag a");
  editor.commands.setTextSelection({ from: 1, to: 4 });
  editor.commands.toggleBold();
  expect(first()?.firstChild?.text).toBe("#tag a");
  expect(editor.state.selection.from).toBe(1);
  expect(editor.state.selection.to).toBe(7);
});
it("settles pasted maths in a cell and shows why", () => {
  const cell = schema.node("tableHeader");
  const { editor } = editing(
    schema.node("doc", null, schema.node("table", null, schema.node("tableRow", null, cell))),
  );
  editor.view.dispatch(
    editor.state.tr
      .replaceSelectionWith(editor.schema.node("maths", { tex: "a|b" }))
      .setMeta("paste", true),
  );
  expect(editor.state.doc.textContent).toBe("$a|b$");
  expect(document.querySelector("[data-rich-note]")?.textContent).toBe("cell");
});
it("keeps the cursor when two separate tags revert to text", () => {
  const { editor, type, dom } = editing();
  type("#one a");
  press(dom, "Enter");
  type("#two b");
  editor.commands.setTextSelection({ from: 1, to: 9 });
  editor.commands.toggleBold();
  expect(editor.state.selection.to).toBe(15);
  expect(editor.state.doc.textContent).toBe("#one a#two b");
});
it("does not finish a mention while the next host label is being typed", () => {
  const { type, first } = editing();
  type("@a@e.example.com ");
  expect(first()?.firstChild?.attrs["text"]).toBe("@a@e.example.com");
});
it("does not finish a tag while a Persian word goes on", () => {
  const { type, first } = editing();
  type("#می\u200C");
  expect(first()?.textContent).toBe("#می\u200C");
  type("خواهم ");
  expect(first()?.firstChild?.attrs["text"]).toBe("می\u200Cخواهم");
});
it("does not autolink a just typed mention when a real domain ends it", () => {
  const { type, first } = editing();
  type("@me@example.org ");
  expect(first()?.firstChild?.type.name).toBe("mention");
});
it("keeps a loaded tag as text when inserting a paragraph before it", () => {
  const { editor, first, dom } = editing(post("#tag"));
  press(dom, "Enter");
  editor.commands.setTextSelection(1);
  expect(first()?.textContent).toBe("");
  expect(editor.state.doc.lastChild?.textContent).toBe("#tag");
});
it("writes a finished tag before a bubbling submit listener", () => {
  const { type, form, first } = editing();
  let kind;
  form.addEventListener("submit", () => {
    kind = first()?.firstChild?.type.name;
  });
  type("#tag");
  form.dispatchEvent(new Event("submit", { bubbles: true }));
  expect(kind).toBe("hashtag");
});
it.each([
  ["#tag", "hashtag"],
  ["@a@e.example", "mention"],
])("finishes a typed %s after undo and redo", (text: string, kind: string) => {
  const { editor, type, form, first } = editing();
  type(text);
  expect(editor.commands.undo()).toBe(true);
  expect(first()?.textContent).toBe("");
  expect(editor.commands.redo()).toBe(true);
  form.dispatchEvent(new Event("submit"));
  expect(first()?.firstChild?.type.name).toBe(kind);
});
it("undoing a replacement restores opened text without claiming its triggers", () => {
  const { editor, type, form, first } = editing(post("#tag @a@e.example"));
  editor.commands.selectAll();
  type("#tag");
  expect(editor.commands.undo()).toBe(true);
  form.dispatchEvent(new Event("submit"));
  expect(first()?.textContent).toBe("#tag @a@e.example");
});
