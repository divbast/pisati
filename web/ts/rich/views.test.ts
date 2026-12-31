// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { undoDepth } from "@tiptap/pm/history";
import { afterEach, beforeEach, expect, it, vi } from "vite-plus/test";
import { markdown } from "./open.ts";
import { button, editing, ok, press } from "./richfixture.ts";
import { schema } from "./schema.ts";
import { setMathML } from "./views.ts";

const html = "<math><mi>x</mi></math>";
const y = "<math><mi>y</mi></math>";
beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

function formula() {
  const node = schema.node("maths", { tex: "x", html });
  return schema.node("doc", null, schema.node("paragraph", null, node));
}
function field() {
  const box = document.querySelector("[data-rich-area] textarea");
  if (!(box instanceof HTMLTextAreaElement)) throw new TypeError("No TeX field");
  return box;
}
function enter(box: HTMLElement, value: string) {
  if (!(box instanceof HTMLInputElement || box instanceof HTMLTextAreaElement))
    throw new TypeError("No field");
  box.value = value;
  box.dispatchEvent(new Event("input", { bubbles: true }));
}

it("accepts one math root and leaves the last drawing on refusal", () => {
  const dom = document.createElement("span");
  expect(setMathML(dom, html)).toBe(true);
  for (const wrong of ["<span></span>", html + "<img>", "extra" + html, ""]) {
    expect(setMathML(dom, wrong)).toBe(false);
    expect(dom.querySelector("mi")?.textContent).toBe("x");
  }
});
it("opens a selected formula and keeps the last TeX through invalid input", async () => {
  const { editor, dom, first, browser } = editing(formula());
  editor.commands.setNodeSelection(1);
  await vi.advanceTimersByTimeAsync(0);
  const box = field();
  expect(box.value).toBe("x");
  expect(document.activeElement).toBe(box);
  enter(box, "x$");
  expect(first()?.firstChild?.attrs["tex"]).toBe("x");
  expect(box.getAttribute("aria-invalid")).toBe("true");
  expect(dom.textContent).toContain("one");
  await vi.advanceTimersByTimeAsync(400);
  expect(browser.sent).toEqual([]);
  enter(box, "z");
  expect(first()?.firstChild?.attrs["tex"]).toBe("z");
  expect(box.getAttribute("aria-invalid")).not.toBe("true");
  press(box, "Escape");
  expect(editor.view.hasFocus()).toBe(true);
});
it("marks a bare pipe in a cell with its own line", () => {
  const header = schema.node("tableHeader", null, schema.node("maths", { tex: "x", html }));
  const table = schema.node("table", null, schema.node("tableRow", null, header));
  const { editor, dom } = editing(schema.node("doc", null, table));
  editor.commands.setNodeSelection(3);
  enter(field(), "a|b");
  expect(dom.textContent).toContain("cell");
  expect(editor.state.doc.nodeAt(3)?.attrs["tex"]).toBe("x");
  enter(field(), "a\\|b");
  expect(editor.state.doc.nodeAt(3)?.attrs["tex"]).toBe("a\\|b");
});
it("a new drawing changes no document", async () => {
  const { editor, dom, browser, mount } = editing(formula());
  let changes = 0;
  mount.onChange(() => {
    changes++;
  });
  editor.commands.setNodeSelection(1);
  browser.answers.push(ok({ state: "drawn", html: y }));
  enter(field(), "y");
  const { doc } = editor.state;
  const before = Number(undoDepth(editor.state));
  expect(dom.querySelector("math")?.textContent).toBe("x");
  expect(dom.textContent).toContain("stale");
  await vi.advanceTimersByTimeAsync(400);
  expect(dom.querySelector("math")?.textContent).toBe("y");
  expect(dom.textContent).not.toContain("stale");
  expect(editor.state.doc).toBe(doc);
  expect(doc.nodeAt(1)?.attrs["html"]).toBe(html);
  expect(undoDepth(editor.state)).toBe(before);
  expect(changes).toBe(1);
});
it("an emptied box leaves no formula in the text, and undo brings it back", async () => {
  const { editor, dom, browser } = editing(formula());
  editor.commands.setNodeSelection(1);
  enter(field(), " ");
  expect(editor.state.doc.nodeAt(1)?.attrs["tex"]).toBe("");
  expect(dom.querySelector("math")).toBeNull();
  expect(dom.textContent).not.toContain("stale");
  expect(markdown(editor.state.doc, true)).toBe("");
  await vi.advanceTimersByTimeAsync(400);
  expect(browser.sent).toEqual([]);
  editor.commands.undo();
  expect(editor.state.doc.nodeAt(1)?.attrs["tex"]).toBe("x");
  expect(field().value).toBe("x");
});
it("not-one restores the last server-accepted expression while keeping the draft", async () => {
  const { editor, browser, dom } = editing(formula());
  editor.commands.setNodeSelection(1);
  browser.answers.push(ok({ state: "plain", html: "" }), ok({ state: "not-one", html: "" }));
  enter(field(), "y");
  await vi.advanceTimersByTimeAsync(400);
  expect(dom.textContent).toContain("plain");
  enter(field(), "z");
  await vi.advanceTimersByTimeAsync(400);
  expect(editor.state.doc.nodeAt(1)?.attrs["tex"]).toBe("y");
  expect(field().value).toBe("z");
  expect(dom.textContent).toContain("one");
  await vi.advanceTimersByTimeAsync(400);
  expect(browser.sent).toHaveLength(2);
});
it("keeps failed drawings marked until success and stops retries on destruction", async () => {
  const { editor, browser, dom, mount } = editing(formula());
  editor.commands.setNodeSelection(1);
  const busy = { status: 503, retryAfter: 5, body: null };
  browser.answers.push(busy, { ...busy, status: 403 }, busy);
  enter(field(), "y");
  await vi.advanceTimersByTimeAsync(10400);
  expect(dom.querySelector("math")?.textContent).toBe("x");
  expect(dom.textContent).toContain("stale");
  expect(browser.sent).toHaveLength(2);
  enter(field(), "z");
  await vi.advanceTimersByTimeAsync(400);
  mount.destroy();
  await vi.advanceTimersByTimeAsync(5000);
  expect(browser.sent).toHaveLength(3);
});
it("requests drawings of inserted inline, display and fenced maths", async () => {
  const { browser, dom, editor } = editing();
  button("maths").click();
  enter(field(), "a");
  await vi.advanceTimersByTimeAsync(400);
  dom.querySelector<HTMLInputElement>('input[type="checkbox"]')?.click();
  await vi.advanceTimersByTimeAsync(400);
  expect(editor.state.doc.nodeAt(1)?.attrs["display"]).toBe(true);
  button("maths-block").click();
  const block = [...dom.querySelectorAll("textarea")].at(-1);
  if (!block) throw new TypeError("No maths block");
  enter(block, "x\n\ny");
  await vi.advanceTimersByTimeAsync(400);
  expect(browser.sent.map((call) => call.fields["kind"])).toEqual([
    "maths",
    "maths-display",
    "maths-block",
  ]);
});
it("does not draw maths when it is off", async () => {
  const { browser, editor } = editing(undefined, false);
  editor.commands.insertContent({ type: "maths", attrs: { tex: "x" } });
  await vi.advanceTimersByTimeAsync(400);
  expect(browser.sent).toEqual([]);
});
it("keeps colours through edits and draws code even with maths off", async () => {
  const initial = '<pre class="chroma"><code><span class="kn">go\n</span></code></pre>';
  const code = schema.node("codeBlock", { info: "go", html: initial }, schema.text("go"));
  const { browser, editor, dom } = editing(schema.node("doc", null, code), false);
  expect(dom.querySelector(".chroma .kn")?.textContent).toBe("go");
  const language = dom.querySelector("input");
  if (!(language instanceof HTMLInputElement)) throw new TypeError("No language");
  language.value = "js";
  language.dispatchEvent(new Event("change", { bubbles: true }));
  editor.view.dispatch(editor.state.tr.insertText("a", 3));
  expect(dom.querySelector(".kn")?.textContent).toBe("go");
  const { doc } = editor.state;
  browser.answers.push(
    ok({
      state: "drawn",
      html: '<pre class="chroma"><code><span class="nx">goa</span></code></pre>',
    }),
  );
  await vi.advanceTimersByTimeAsync(400);
  expect(browser.sent).toEqual([
    { url: "/blog/draw", fields: { source: "goa", kind: "code", info: "js" } },
  ]);
  expect(dom.querySelector(".nx")?.textContent).toBe("goa");
  expect(editor.state.doc).toBe(doc);
  expect(dom.textContent).not.toContain("stale");
});

it("uses the published maths container and plain TeX fallback", async () => {
  const { editor, dom, browser } = editing(formula());
  expect(dom.querySelector(".math-box > math")?.textContent).toBe("x");
  editor.commands.setNodeSelection(1);
  browser.answers.push(ok({ state: "plain", html: "" }));
  enter(field(), "<b>");
  await vi.advanceTimersByTimeAsync(400);
  expect(dom.querySelector("code.math-failed")?.textContent).toBe("<b>");
  expect(dom.querySelector("b")).toBeNull();
});
it("shows new TeX as text until its first drawing and never trusts inserted html", async () => {
  const { dom, editor } = editing();
  editor.commands.insertContent({ type: "maths", attrs: { tex: "x", html: y } });
  await vi.advanceTimersByTimeAsync(400);
  expect(dom.querySelector("math")).toBeNull();
  expect(dom.textContent).toContain("x");
});
it("reverts the written form and retains the marked draft if the server rejects a display", async () => {
  const { editor, browser, dom } = editing(formula());
  editor.commands.setNodeSelection(1);
  browser.answers.push(ok({ state: "not-one", html: "" }));
  dom.querySelector<HTMLInputElement>('input[type="checkbox"]')?.click();
  await vi.advanceTimersByTimeAsync(400);
  expect(editor.state.doc.nodeAt(1)?.attrs["display"]).toBe(false);
  expect(dom.querySelector(".rich-display")).toBeNull();
  expect(field().getAttribute("aria-invalid")).toBe("true");
});

it("keeps the previous code colours on mismatch and clears them on plain", async () => {
  const initial = '<pre class="chroma"><code><span class="kn">go</span></code></pre>';
  const code = schema.node("codeBlock", { info: "go", html: initial }, schema.text("go"));
  const { browser, editor, dom } = editing(schema.node("doc", null, code));
  browser.answers.push(ok({ state: "drawn", html: initial }), ok({ state: "plain", html: "" }));
  editor.view.dispatch(editor.state.tr.insertText("x", 3));
  await vi.advanceTimersByTimeAsync(400);
  expect(dom.querySelector(".kn")?.textContent).toBe("go");
  expect(dom.textContent).toContain("colours");
  editor.view.dispatch(editor.state.tr.setNodeAttribute(0, "info", ""));
  await vi.advanceTimersByTimeAsync(400);
  expect(dom.querySelector(".kn")).toBeNull();
  expect(dom.querySelector(".chroma")).toBeNull();
  expect(dom.querySelector("pre code")?.textContent).toBe("gox");
  expect(dom.textContent).not.toContain("colours");
});
it("undo after rejection never restores the rejected source and reaches earlier edits", async () => {
  const { editor, browser, mount } = editing(formula());
  editor.view.dispatch(editor.state.tr.insertText("older", 2));
  editor.commands.setNodeSelection(1);
  browser.answers.push(ok({ state: "not-one", html: "" }), ok({ state: "not-one", html: "" }));
  enter(field(), "z");
  const before = Number(undoDepth(editor.state));
  await vi.advanceTimersByTimeAsync(400);
  expect(editor.state.doc.nodeAt(1)?.attrs["tex"]).toBe("x");
  const changed: string[] = [];
  mount.onChange((doc) => {
    changed.push(String(doc.nodeAt(1)?.attrs["tex"]));
  });
  editor.commands.undo();
  expect(editor.state.doc.nodeAt(1)?.attrs["tex"]).toBe("x");
  await vi.advanceTimersByTimeAsync(400);
  expect(browser.sent).toHaveLength(1);
  expect(undoDepth(editor.state)).toBeLessThan(before);
  if (editor.state.doc.textContent) editor.commands.undo();
  expect(editor.state.doc.textContent).toBe("");
  expect(changed).not.toContain("z");
});

it("keeps the accepted TeX and form through a mark that recreates the view", async () => {
  const { editor, dom, browser } = editing(formula());
  editor.commands.setNodeSelection(1);
  browser.answers.push(ok({ state: "drawn", html: y }), ok({ state: "not-one", html: "" }));
  enter(field(), "y");
  dom.querySelector<HTMLInputElement>('input[type="checkbox"]')?.click();
  await vi.advanceTimersByTimeAsync(400);
  const previous = field();
  editor.commands.toggleBold();
  expect(field()).not.toBe(previous);
  enter(field(), "z");
  dom.querySelector<HTMLInputElement>('input[type="checkbox"]')?.click();
  await vi.advanceTimersByTimeAsync(400);
  expect(editor.state.doc.nodeAt(1)?.attrs).toMatchObject({ tex: "y", display: true, html });
  expect(field().value).toBe("z");
  expect(dom.querySelector("math")?.textContent).toBe("y");
});

it("defers TeX changes while composing", async () => {
  const { editor, browser, mount } = editing(formula());
  editor.commands.setNodeSelection(1);
  const box = field();
  const { doc } = editor.state;
  let updates = 0;
  mount.onChange(() => {
    updates++;
  });
  box.dispatchEvent(new Event("compositionstart", { bubbles: true }));
  enter(box, "intermediate");
  await vi.advanceTimersByTimeAsync(400);
  expect(editor.state.doc).toBe(doc);
  expect(browser.sent).toEqual([]);
  expect(box.isConnected).toBe(true);
  enter(box, "甲");
  box.dispatchEvent(new Event("compositionend", { bubbles: true }));
  await vi.advanceTimersByTimeAsync(400);
  expect(updates).toBe(1);
  expect(browser.sent).toHaveLength(1);
  expect(browser.sent[0]?.fields["source"]).toBe("甲");
});
