// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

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
