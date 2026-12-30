// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import { button, editing, post, press } from "./richfixture.ts";
import { schema } from "./schema.ts";
import { toolbarState } from "./toolbar.ts";
function field(name: string, value: string) {
  const item = document.querySelector<HTMLInputElement>(`dialog[open] [data-rich-field="${name}"]`);
  if (!item) throw new Error(name);
  item.value = value;
  return item;
}
function act(name: string) {
  const item = document.querySelector<HTMLButtonElement>(`dialog[open] [data-rich-act="${name}"]`);
  if (!item) throw new Error(name);
  item.click();
}
it("applies an allowed link with Enter and removes the whole link from the cursor", () => {
  const { editor, first } = editing(post("link"));
  editor.commands.setTextSelection({ from: 1, to: 5 });
  button("link").click();
  field("href", "ftp://e.example");
  act("apply");
  expect(first()?.firstChild?.marks).toHaveLength(0);
  field("href", "https://e.example");
  press(field("title", "a"), "Enter");
  expect(first()?.firstChild?.marks[0]?.attrs).toEqual({ href: "https://e.example", title: "a" });
  editor.commands.setTextSelection(2);
  button("link").click();
  act("remove");
  expect(first()?.firstChild?.marks).toHaveLength(0);
});
it("inserts only https images and Escape returns to editing", () => {
  const { first, dom } = editing();
  button("image").click();
  press(field("src", "http://e.example"), "Escape");
  expect(document.activeElement).toBe(dom);
  button("image").click();
  field("src", "http://e.example");
  act("insert");
  expect(first()?.firstChild).toBeNull();
  field("src", "https://e.example");
  field("alt", "a");
  act("insert");
  expect(first()?.firstChild?.attrs).toMatchObject({ src: "https://e.example", alt: "a" });
});
it("limits rows and columns and offers table operations inside", () => {
  const { editor, first } = editing();
  button("table").click();
  for (const name of ["columns", "rows"]) {
    field(name, "21");
    act("insert");
    expect(first()?.type.name).toBe("paragraph");
    field(name, "3");
  }
  field("rows", "2");
  act("insert");
  expect(first()?.childCount).toBe(2);
  expect(first()?.firstChild?.childCount).toBe(3);
  expect(toolbarState(editor.state, true).table.on).toBe(true);
  button("table").click();
  expect(document.querySelector<HTMLElement>("[data-rich-group=in]")?.hidden).toBe(false);
  act("align-center");
  expect(first()?.lastChild?.firstChild?.attrs["align"]).toBe("center");
  button("table").click();
  act("delete-row");
  editor.state.doc.check();
  expect(first()?.firstChild?.firstChild?.type.name).toBe("tableHeader");
});
it("appends a footnote with the first unused number", () => {
  const mark = schema.node("footnoteMark", { label: "1" });
  const { first, editor } = editing(schema.node("doc", null, schema.node("paragraph", null, mark)));
  button("footnote").click();
  expect(first()?.firstChild?.attrs["label"]).toBe("2");
  expect(
    editor.state.doc.content.content.find((node) => node.type.name === "footnoteText")?.attrs[
      "label"
    ],
  ).toBe("2");
});
it.each([
  ["code-block", "codeBlock"],
  ["maths-block", "mathsBlock"],
  ["html-block", "htmlBlock"],
  ["more-line", "more"],
  ["no-signature", "nosig"],
  ["email-sign-up", "emailsub"],
])("inserts %s", (name: string, kind: string) => {
  const { first } = editing();
  button(name).click();
  expect(first()?.attrs["kind"] ?? first()?.type.name).toBe(kind);
});
it.each(["x^2", ""])("selects the inserted formula containing %s", (tex: string) => {
  const { first, editor } = editing(post(tex));
  editor.commands.setTextSelection({ from: 1, to: tex.length + 1 });
  button("maths").click();
  expect(first()?.firstChild?.attrs["tex"]).toBe(tex);
  expect(editor.isActive("maths")).toBe(true);
});
it("selects a new maths block for editing", () => {
  const { editor } = editing();
  button("maths-block").click();
  expect(editor.isActive("mathsBlock")).toBe(true);
});
it("changes a heading to text and back", () => {
  const { first } = editing(post("x"));
  button("heading-2").click();
  expect(first()?.attrs["level"]).toBe(2);
  button("heading-0").click();
  expect(first()?.type.name).toBe("paragraph");
});
it("shows alignment and keeps it in new rows", () => {
  const { dom, first } = editing();
  button("table").click();
  act("insert");
  button("table").click();
  act("align-center");
  button("table").click();
  act("add-row");
  expect(first()?.child(1).firstChild?.attrs["align"]).toBe("center");
  expect(dom.querySelector("th")?.classList.contains("rich-center")).toBe(true);
});
it("adds and removes a column in a header-only table", () => {
  const { first, editor } = editing();
  button("table").click();
  field("rows", "1");
  field("columns", "1");
  act("insert");
  button("table").click();
  act("add-column");
  expect(first()?.firstChild?.childCount).toBe(2);
  button("table").click();
  act("delete-column");
  expect(first()?.firstChild?.childCount).toBe(1);
  editor.state.doc.check();
});

it.each([
  ["link", "href", "ftp://e.example", "/story"],
  ["image", "src", "http://e.example", "https://e.example/image"],
])(
  "explains a refused %s and clears the error on correction and reopening",
  (kind, name, bad, good) => {
    editing();
    button(kind).click();
    const input = field(name, bad);
    const problem = document.querySelector<HTMLElement>("dialog[open] [data-rich-address-problem]");
    press(input, "Enter");
    expect(document.activeElement).toBe(input);
    expect(problem?.hidden).toBe(false);
    expect(input.getAttribute("aria-describedby")).toBe(problem?.id);
    expect(input.getAttribute("aria-invalid")).toBe("true");
    field(name, good).dispatchEvent(new Event("input", { bubbles: true }));
    expect(problem?.hidden).toBe(true);
    expect(input.hasAttribute("aria-describedby")).toBe(false);
    expect(input.hasAttribute("aria-invalid")).toBe(false);
    press(field(name, bad), "Enter");
    press(input, "Escape");
    button(kind).click();
    expect(problem?.hidden).toBe(true);
    expect(input.hasAttribute("aria-describedby")).toBe(false);
    expect(input.hasAttribute("aria-invalid")).toBe(false);
  },
);
