// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { schema } from "./schema.ts";
import { expect, it } from "vite-plus/test";
import { editing, press } from "./richfixture.ts";
it("Tab indents in a list, Escape then Tab lets focus leave", () => {
  const { dom, type, editor } = editing();
  type("- a");
  press(dom, "Enter");
  type("b");

  press(dom, "Escape");
  expect(press(dom, "Tab")).toBe(true);
  expect(editor.state.selection.$from.depth).toBe(3);
  expect(press(dom, "Tab")).toBe(false);
  expect(editor.state.selection.$from.depth).toBe(5);
});
it("runs the usual shortcuts", () => {
  const { dom, editor, type } = editing();
  press(dom, "b", true);
  type("a");
  expect(editor.isActive("bold")).toBe(true);
  press(dom, "k", true);
  expect(document.querySelector("dialog")?.open).toBe(true);
});
it("Tab moves through a table, then adds an aligned row unless Escape came first", () => {
  const header = schema.node("tableHeader", { align: "center" });
  const row = schema.node("tableRow", null, [header, schema.node("tableHeader")]);
  const { dom, first, editor } = editing(schema.node("doc", null, schema.node("table", null, row)));
  expect(press(dom, "Tab")).toBe(false);
  expect(editor.state.selection.$from.index(-1)).toBe(1);
  press(dom, "Escape");
  expect(press(dom, "Tab")).toBe(true);
  expect(first()?.childCount).toBe(1);
  expect(press(dom, "Tab")).toBe(false);
  expect(first()?.childCount).toBe(2);
  expect(editor.state.selection.$from.parent.type.name).toBe("tableCell");
  expect(editor.state.selection.$from.parent.attrs["align"]).toBe("center");
  editor.state.doc.check();
});
