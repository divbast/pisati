// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { schema } from "./schema.ts";
import { expect, it } from "vite-plus/test";
import { editing, button, post, press } from "./richfixture.ts";
import { toolbarState } from "./toolbar.ts";

it("shows the heading level, link and bold", () => {
  const { editor, type } = editing();
  type("## **a**");
  editor.commands.setTextSelection({ from: 1, to: 2 });
  editor.commands.setLink({ href: "https://e.example" });
  const state = toolbarState(editor.state, true);
  expect([state.bold.on, state.link.on, state.heading.on]).toEqual([true, true, true]);
  expect(button("heading-2").getAttribute("aria-checked")).toBe("true");
});
it("says why maths can't use a selection, until one works", () => {
  const { editor, form } = editing(post("a$b", "c"));
  const note = form.querySelector("[data-rich-note]");
  const before = editor.state.doc;
  for (const to of [4, 7]) {
    editor.commands.setTextSelection({ from: 1, to });
    button("maths").click();
    expect(editor.state.doc.eq(before)).toBe(true);
    expect(note?.textContent).toBe("selection");
  }
  editor.commands.setTextSelection({ from: 6, to: 7 });
  button("maths").click();
  expect(editor.isActive("maths")).toBe(true);
  expect(note?.textContent).toBe("");
});
it.each(["bold", "italic", "strike", "code", "quote", "bullet-list", "ordered-list", "task-list"])(
  "reports %s as pressed",
  (name: string) => {
    editing();
    button(name).click();
    expect(button(name).getAttribute("aria-pressed")).toBe("true");
  },
);
it("shows why maths is disabled and enables undo after typing", () => {
  const { type } = editing(undefined, false);
  expect(button("maths").disabled).toBe(true);
  expect(button("maths").title).toBe("off");
  expect(button("maths-block").disabled).toBe(true);
  expect(button("undo").disabled).toBe(true);
  type("a");
  expect(button("undo").disabled).toBe(false);
});
const stops = () => [...document.querySelectorAll("[data-rich-toolbar] button[tabindex='0']")];
it("has one tab stop and moves it", () => {
  editing();

  expect(stops()).toEqual([button("bold")]);
  press(button("bold"), "ArrowRight");
  expect(stops()).toEqual([button("italic")]);
  press(button("italic"), "End");
  expect(document.activeElement).toBe(button("more"));
  press(button("more"), "Home");
  expect(document.activeElement).toBe(button("bold"));
});
it("shows a task checkbox and changes its state", () => {
  const { dom, first } = editing();
  button("task-list").click();
  const task = dom.querySelector<HTMLInputElement>('input[type="checkbox"]');
  expect(task?.checked).toBe(false);
  if (task) expect(press(task, "Enter")).toBe(false);
  task?.click();
  expect(first()?.firstChild?.attrs["task"]).toBe("done");
});
it("uses the catalogue for source and marker labels", () => {
  const { dom } = editing();
  button("more-line").click();
  expect(dom.textContent).toContain("excerpt");
});
it("shows HTML as labelled source", () => {
  const { dom } = editing();
  button("html-block").click();
  expect(dom.textContent).toContain("source");
});
it("can turn a heading into a task", () => {
  const { first } = editing();
  button("heading-2").click();
  button("task-list").click();
  expect(first()?.firstChild?.attrs["task"]).toBe("todo");
});
it("retains one unavailable but focusable stop when no command applies", () => {
  const { editor } = editing(
    schema.node("doc", null, schema.node("htmlBlock", null, schema.text("<div>"))),
  );
  const [stop] = stops();
  expect(stops()).toHaveLength(1);
  expect(stop).toBeInstanceOf(HTMLButtonElement);
  if (!(stop instanceof HTMLButtonElement)) throw new TypeError("Missing toolbar stop");
  expect(stop.disabled).toBe(false);
  expect(stop.getAttribute("aria-disabled")).toBe("true");
  stop.focus();
  expect(document.activeElement).toBe(stop);
  const before = editor.state;
  stop.click();
  expect(editor.state).toBe(before);
  editor.commands.insertContent("x");
  expect(stops()).toEqual([button("undo")]);
  expect(stop.disabled).toBe(true);
});

it("changes the visible maths explanation with the blog", () => {
  const { form, mount } = editing(undefined, false);
  const row = form.querySelector("[data-rich-toolbar]");
  const hint = form.querySelector<HTMLElement>("[data-rich-maths-hint]");
  expect(hint?.hidden).toBe(false);
  expect(hint?.textContent).toBe("off");
  expect(row?.getAttribute("aria-describedby")).toBe(hint?.id);
  mount.setDoc(post(""), true);
  expect(hint?.hidden).toBe(true);
  expect(row?.hasAttribute("aria-describedby")).toBe(false);
  expect(button("maths").disabled).toBe(false);
  mount.setDoc(post(""), false);
  expect(hint?.hidden).toBe(false);
  mount.destroy();
  expect(hint?.hidden).toBe(true);
});
