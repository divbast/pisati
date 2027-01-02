// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { GapCursor } from "@tiptap/pm/gapcursor";
import { CellSelection } from "@tiptap/pm/tables";
import { expect, it } from "vite-plus/test";
import { button, editing, post, press } from "./richfixture.ts";
import { schema } from "./schema.ts";

function row(kind: string, text: string) {
  const cell = schema.node(kind, null, schema.text(text));
  return schema.node("tableRow", null, [cell, cell]);
}
function table(rows: number) {
  const body = Array.from({ length: rows - 1 }, (_, index) => row("tableCell", String(index + 1)));
  return schema.node("doc", null, schema.node("table", null, [row("tableHeader", "h"), ...body]));
}
function act(name: string) {
  document.querySelector<HTMLButtonElement>(`dialog[open] [data-rich-act="${name}"]`)?.click();
}

it.each(["image", "table"])("%s is added after the selected words", (name: string) => {
  const { editor } = editing(post("keep this word here"));
  editor.commands.setTextSelection({ from: 6, to: 10 });
  button(name).click();
  const src = document.querySelector<HTMLInputElement>('dialog[open] [data-rich-field="src"]');
  if (src) src.value = "https://i.example/a.png";
  act("insert");
  const { doc } = editor.state;
  expect(doc.textBetween(0, doc.content.size)).toBe("keep this word here");
  let added = 0;
  doc.descendants((node) => {
    if (node.type.name === name) added++;
  });
  expect(added).toBe(1);
});

it.each(["footnote", "rule", "maths-block", "html-block", "more-line"])(
  "%s is added after the selected words and deletes none",
  (name: string) => {
    const { editor } = editing(post("keep this word here"));
    editor.commands.setTextSelection({ from: 6, to: 10 });
    button(name).click();
    expect(editor.state.doc.textBetween(0, editor.state.doc.content.size)).toBe(
      "keep this word here",
    );
    expect(editor.state.doc.nodeAt(10)?.type.name).not.toBe("text");
  },
);
it("changes a selected image where it is, with its link", () => {
  const link = schema.mark("link", { href: "https://site.example" });
  const image = schema.node("image", { src: "https://i.example/a.png", alt: "x" }, undefined, [
    link,
  ]);
  const { editor, first } = editing(
    schema.node("doc", null, schema.node("paragraph", null, image)),
  );
  editor.commands.setNodeSelection(1);
  button("image").click();
  const alt = document.querySelector<HTMLInputElement>('dialog[open] [data-rich-field="alt"]');
  if (!alt) throw new TypeError("No description");
  alt.value = "better";
  act("insert");
  expect(first()?.firstChild?.attrs["alt"]).toBe("better");
  expect(first()?.firstChild?.marks.map((mark) => mark.type.name)).toEqual(["link"]);
});
it("takes a code language when the field is left, not letter by letter", () => {
  const code = schema.node("codeBlock", null, schema.text("Plot[x]"));
  const { dom, first } = editing(schema.node("doc", null, code));
  const language = dom.querySelector("input");
  if (!language) throw new TypeError("No language");
  language.value = "math";
  language.dispatchEvent(new Event("input", { bubbles: true }));
  expect(first()?.type.name).toBe("codeBlock");
  language.value = "mathematica";
  language.dispatchEvent(new Event("change", { bubbles: true }));
  expect(first()?.type.name).toBe("codeBlock");
  expect(first()?.attrs["info"]).toBe("mathematica");
});
it.each(["Escape", "Enter"])("%s in a formula's box leaves the cursor after it", (key: string) => {
  const maths = schema.node("maths", { tex: "x", html: "<math><mi>x</mi></math>" });
  const { editor, dom, type, first } = editing(
    schema.node("doc", null, schema.node("paragraph", null, maths)),
  );
  editor.commands.setNodeSelection(1);
  const box = dom.querySelector(key === "Enter" ? 'input[type="checkbox"]' : "textarea");
  if (!(box instanceof HTMLElement)) throw new TypeError("No box");
  expect(press(box, key)).toBe(false);
  type("z");
  expect(first()?.childCount).toBe(2);
  expect(first()?.textContent).toBe("z");
});
it("offers formatting for a selection of the whole post", () => {
  const { editor } = editing(post("a", "b"));
  editor.commands.selectAll();
  expect([button("bold"), button("heading"), button("link")].map((item) => item.disabled)).toEqual([
    false,
    false,
    false,
  ]);
});
it("gives every selected paragraph a task box", () => {
  const { editor, first } = editing(post("one", "two", "three"));
  editor.commands.selectAll();
  button("task-list").click();
  expect(first()?.content.content.map((item) => String(item.attrs["task"]))).toEqual([
    "todo",
    "todo",
    "todo",
  ]);
});
it.each([
  [0, 1],
  [1, 0],
])("deletes rows selected from row %i to row %i, the header among them", (from, to) => {
  const { editor, first } = editing(table(3));
  const rows: number[] = [];
  editor.state.doc.descendants((node, pos) => {
    if (node.type.name === "tableRow") rows.push(pos + 1);
  });
  const [anchor, head] = [rows[from], rows[to]];
  if (anchor === undefined || head === undefined) throw new Error("Missing rows");
  editor.view.dispatch(
    editor.state.tr.setSelection(CellSelection.create(editor.state.doc, anchor, head)),
  );
  button("table").click();
  act("delete-row");
  expect(first()?.childCount).toBe(1);
  expect(first()?.textContent).toBe("22");
  editor.state.doc.check();
});
it("does nothing for a block shortcut in a table cell", () => {
  const { editor, first } = editing(table(2));
  editor.commands.setTextSelection(12);
  expect(editor.state.selection.$from.parent.type.name).toBe("tableCell");
  const before = first();
  expect(editor.commands.setNode("heading", { level: 2 })).toBe(false);
  expect(editor.commands.toggleCodeBlock()).toBe(false);
  expect(editor.commands.toggleBulletList()).toBe(false);
  expect(before && first()?.eq(before)).toBe(true);
});
it("takes a letter typed at the gap before a table", () => {
  const { editor, type, first } = editing(table(2));
  editor.view.dispatch(editor.state.tr.setSelection(new GapCursor(editor.state.doc.resolve(0))));
  type("a");
  expect(first()?.textContent).toBe("a");
});
it.each([
  ["a$b", "x", "one", "a$b"],
  ["a\n+ b", "x", "line", "a\n+ b"],
  ["y + \\", "x", "", "y + \\"],
  [" y", "y", "", "y"],
])("takes %j from a formula's box as %j, saying %j", (typed, tex, says, shown) => {
  const maths = schema.node("maths", { tex: "x", html: "<math><mi>x</mi></math>" });
  const { editor, dom, first } = editing(
    schema.node("doc", null, schema.node("paragraph", null, maths)),
  );
  editor.commands.setNodeSelection(1);
  const box = dom.querySelector("textarea");
  if (!box) throw new TypeError("No box");
  box.value = typed;
  box.dispatchEvent(new Event("input", { bubbles: true }));
  expect(first()?.firstChild?.attrs["tex"]).toBe(tex);
  expect(box.value).toBe(shown);
  // The reason is beside the drawing, outside the box that leaving hides.
  const [, reason] = dom.querySelectorAll(".rich-formula > [role=status]");
  expect(reason?.textContent).toBe(says);
  expect(box.getAttribute("aria-invalid")).toBe(String(says !== ""));
});
it("shows no note for code that has no language", () => {
  const code = schema.node("codeBlock", null, schema.text("x"));
  const { editor, dom } = editing(schema.node("doc", null, code));
  editor.view.dispatch(editor.state.tr.insertText("y", 2));
  expect(dom.textContent).not.toContain("colours");
  editor.view.dispatch(editor.state.tr.setNodeAttribute(0, "info", "go"));
  expect(dom.textContent).toContain("colours");
});

it("adds a block after a selected block, and keeps the block that follows", () => {
  const blocks = ["FIRST", "SECOND"].map((tex) => schema.node("mathsBlock", { tex }));
  const { editor } = editing(schema.node("doc", null, blocks));
  editor.commands.setNodeSelection(0);
  button("maths-block").click();
  const texs = editor.state.doc.children.map((node) => String(node.attrs["tex"]));
  expect(texs.slice(0, 3)).toEqual(["FIRST", "", "SECOND"]);
});
