// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Node as PMNode } from "@tiptap/pm/model";
import type { EditorState, Transaction } from "@tiptap/pm/state";
import type { NodeView } from "@tiptap/pm/view";
import type { Drawer, Drawn } from "./draw.ts";
import { refusal } from "./mathsrule.ts";
import { after, exitKey, onCommittedInput } from "./keys.ts";
import { recolour } from "./runs.ts";

/** Only the document and drawing endpoints supply checked MathML. Check
 * that their fragment has one math root before changing the live page. */
export function setMathML(target: Pick<Element, "replaceChildren">, mathml: string): boolean {
  const template = document.createElement("template");
  template.innerHTML = mathml;
  const root = template.content.firstElementChild;
  if (!root || root.localName !== "math" || template.content.childNodes.length !== 1) return false;
  target.replaceChildren(root);
  return true;
}

export interface View {
  readonly state: EditorState;
  readonly dispatch: (tr: Transaction) => void;
  readonly focus: () => void;
}
interface Box {
  readonly view: View;
  readonly data: Readonly<DOMStringMap>;
  readonly pos: () => number | undefined;
  readonly drawer: Pick<Drawer, "ask" | "cancel">;
  readonly key: string;
  readonly opened: boolean;
  readonly saved: Pick<WeakMap<PMNode["attrs"], Accepted>, "get" | "set">;
}

function label(text: string | undefined, field: HTMLElement) {
  const el = document.createElement("label");
  el.contentEditable = "false";
  el.className = "rich-field";
  el.append(text ?? "", field);
  return el;
}

function message() {
  const el = document.createElement("span");
  el.className = "rich-note";
  el.setAttribute("role", "status");
  return el;
}

function expression(node: PMNode) {
  return { tex: String(node.attrs["tex"]), display: node.attrs["display"] === true };
}
type Expression = Readonly<ReturnType<typeof expression>>;
export interface Accepted extends Expression {
  readonly drawing: string;
}

function inputBox(inline: boolean, data: Box["data"]) {
  const box = document.createElement("span");
  const tex = document.createElement("textarea");
  const own = document.createElement("input");
  const error = message();
  own.type = "checkbox";
  box.className = "rich-expression";
  box.hidden = true;
  box.append(label(data["richTex"], tex));
  if (inline) box.append(label(data["richOwnLine"], own));
  const mark = (line: string | undefined) => {
    error.textContent = line ?? "";
    tex.setAttribute("aria-invalid", String(Boolean(line)));
    if (line !== undefined && line !== "") tex.setAttribute("aria-description", line);
    else tex.removeAttribute("aria-description");
  };
  return { tex, own, box, mark, error };
}

function selection(
  dom: HTMLElement,
  box: HTMLElement,
  tex: Pick<HTMLElement, "isConnected" | "focus">,
) {
  return {
    dom,
    stopEvent: (event: { readonly target: unknown }) =>
      event.target instanceof Node && box.contains(event.target),
    ignoreMutation: () => true,
    selectNode() {
      dom.classList.add("ProseMirror-selectednode");
      box.hidden = false;
      queueMicrotask(() => {
        if (box.hidden === false && tex.isConnected) tex.focus();
      });
    },
    deselectNode() {
      dom.classList.remove("ProseMirror-selectednode");
      box.hidden = true;
    },
  };
}

const reasons = { pipe: "richInTable", line: "richOneLine", "not-one": "richNotOne" } as const;

function controls(inline: boolean, { data, view, pos }: Box, write: (value: Expression) => void) {
  const dom = document.createElement(inline ? "span" : "div");
  dom.className = "rich-formula";
  const drawing = document.createElement(inline ? "span" : "div");
  drawing.className = "math-box";
  const note = message();
  const { tex, own, box, mark, error } = inputBox(inline, data);
  // The refusal stays beside the drawing after the box is left: the
  // text it refuses is in the box alone, and is not saved.
  dom.append(drawing, note, error, box);
  // Mouse selection focuses the editor again before delivering the click.
  drawing.addEventListener("click", () => {
    if (box.hidden === false) tex.focus();
  });
  const fields = (value: Expression) => {
    if (tex.value !== value.tex) tex.value = value.tex;
    own.checked = value.display;
  };
  const edit = () => {
    const at = pos();
    if (at === undefined) return;
    const cell = view.state.doc.resolve(at).parent.type.name.startsWith("table");
    // A space before a formula inside the text cannot be kept. Taking it
    // out of the box shows that, where a refusal would have no words.
    const source = inline && !own.checked ? tex.value.trimStart() : tex.value;
    const why = refusal(source, inline ? (own.checked ? "display" : "inline") : "block", cell);
    mark(why === "" || why === "unfinished" ? "" : data[reasons[why]]);
    if (why === "") write({ tex: source, display: own.checked });
  };
  onCommittedInput(tex, edit);
  own.addEventListener("change", edit);
  exitKey(box, after(view, pos));
  return { ...selection(dom, box, tex), drawing, note, fields, mark };
}

function paint(
  node: PMNode,
  { data, drawer, key, opened, saved }: Box,
  drawing: HTMLElement,
  note: HTMLElement,
  restore: (value: Accepted) => void,
) {
  const inline = node.isInline;
  let accepted = opened
    ? { ...expression(node), drawing: String(node.attrs["html"]) }
    : (saved.get(node.attrs) ?? { tex: "", display: false, drawing: "" });
  saved.set(node.attrs, accepted);
  let previous = "";
  const plain = (source: string) => {
    const fallback = document.createElement("code");
    fallback.className = "math-failed";
    fallback.textContent = source;
    drawing.replaceChildren(fallback);
    previous = source ? (data["richPlain"] ?? "") : "";
    note.textContent = previous;
  };
  if (!setMathML(drawing, accepted.drawing)) plain(accepted.tex);
  return (next: PMNode) => {
    const { tex: source, display } = expression(next);
    saved.set(next.attrs, accepted);
    if (!accepted.tex) drawing.textContent = source;
    note.textContent = data["richStale"] ?? "";
    const kind = inline ? (display ? "maths-display" : "maths") : "maths-block";
    drawer.ask(key, { kind, source, info: "" }, (result: Drawn) => {
      if (result.state === "failed") return;
      if (result.state === "not-one") {
        if (!accepted.tex) drawing.replaceChildren();
        restore(accepted);
        note.textContent = previous;
        return;
      }
      if (result.state === "plain") plain(source);
      else {
        if (!setMathML(drawing, result.html)) return;
        previous = "";
        note.textContent = "";
      }
      accepted = { tex: source, display, drawing: result.state === "drawn" ? result.html : "" };
      saved.set(next.attrs, accepted);
    });
  };
}

export function formula(node: PMNode, options: Box): NodeView {
  const { view, pos, data, drawer, key, opened } = options;
  const inline = node.isInline;
  let current = expression(node);
  let restoring: Accepted | undefined;
  const write = (value: Expression) => {
    const at = pos();
    if (at === undefined) return;
    const { tr } = view.state;
    if (current.tex !== value.tex) tr.setNodeAttribute(at, "tex", value.tex);
    if (inline && current.display !== value.display)
      tr.setNodeAttribute(at, "display", value.display);
    if (restoring) tr.setMeta("addToHistory", false);
    if (tr.docChanged) view.dispatch(tr);
  };
  const { drawing, note, fields, mark, ...ui } = controls(inline, options, write);
  fields(current);
  ui.dom.classList.toggle("rich-display", current.display);
  const draw = paint(node, options, drawing, note, (value) => {
    restoring = value;
    write(value);
    restoring = undefined;
    mark(data["richNotOne"]);
  });
  if (!opened && current.tex) draw(node);
  return {
    ...ui,
    update(next) {
      const value = expression(next);
      if (value.tex !== current.tex || value.display !== current.display) {
        current = value;
        ui.dom.classList.toggle("rich-display", value.display);
        if (restoring) options.saved.set(next.attrs, restoring);
        else {
          fields(value);
          mark("");
          draw(next);
        }
      }
      return true;
    },
    destroy() {
      drawer.cancel(key);
    },
  };
}

function languageField(info: string, view: View, pos: Box["pos"]) {
  const language = document.createElement("input");
  language.value = info;
  // A language is a whole word. Taken letter by letter, "mathematica"
  // would turn the code into a formula at its fourth letter.
  language.addEventListener("change", () => {
    const at = pos();
    if (at !== undefined && view.state.doc.nodeAt(at)?.attrs["info"] !== language.value)
      view.dispatch(view.state.tr.setNodeAttribute(at, "info", language.value));
  });
  exitKey(language, view);
  return language;
}

export function code(node: PMNode, { view, pos, data, drawer, key, opened }: Box): NodeView {
  const dom = document.createElement("div");
  const pre = document.createElement("pre");
  pre.classList.toggle("chroma", opened && node.attrs["html"] !== "");
  const contentDOM = document.createElement("code");
  pre.append(contentDOM);
  let source = node.textContent;
  let info = String(node.attrs["info"]);
  const language = languageField(info, view, pos);
  const title = label(data["richLanguage"], language);
  const note = message();
  note.contentEditable = "false";
  dom.append(title, note, pre);
  const draw = () => {
    note.textContent = (info || pre.className ? data["richCodeStale"] : "") ?? "";
    drawer.ask(key, { kind: "code", info, source }, (answer: Drawn) => {
      const at = pos();
      if (at === undefined) return;
      const tr = recolour(view.state, at + 1, source, answer);
      if (tr) {
        pre.classList.toggle("chroma", answer.state === "drawn");
        note.textContent = "";
        view.dispatch(tr);
      }
    });
  };
  if (!opened && info && source) draw();
  return {
    dom,
    contentDOM,
    stopEvent: (event: { readonly target: unknown }) => event.target === language,
    ignoreMutation: (mutation: { readonly target: unknown; readonly type: string }) =>
      mutation.type !== "selection" &&
      mutation.target instanceof Node &&
      !contentDOM.contains(mutation.target),
    update(next) {
      if (source !== next.textContent || info !== next.attrs["info"]) {
        source = next.textContent;
        info = String(next.attrs["info"]);
        if (language.value !== info) language.value = info;
        draw();
      }
      return true;
    },
    destroy() {
      drawer.cancel(key);
    },
  };
}
