// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { isMarkActive, isNodeActive } from "@tiptap/core";
import { undoDepth, redoDepth } from "@tiptap/pm/history";
import { NodeSelection, type EditorState } from "@tiptap/pm/state";
import { footnote } from "./footnotes.ts";
import { rove } from "./keys.ts";
import { panels, type Editing } from "./panels.ts";
import { atEnd, formula, item, line as lineOf, task } from "./selected.ts";

export type Command =
  | "bold"
  | "italic"
  | "strike"
  | "heading"
  | "bullet-list"
  | "ordered-list"
  | "task-list"
  | "quote"
  | "code"
  | "maths"
  | "link"
  | "image"
  | "table"
  | "footnote"
  | "rule"
  | "more"
  | "undo"
  | "redo";
type Status = Readonly<Record<Command, { readonly on: boolean; readonly can: boolean }>>;
function allows(state: EditorState, name: string) {
  for (const { $from, $to } of state.selection.ranges) {
    let allowed = true;
    state.doc.nodesBetween($from.pos, $to.pos, (node) => {
      if (
        node.isInline &&
        (name === "code" ? !node.isText : ["hashtag", "mention"].includes(node.type.name))
      )
        allowed = false;
    });
    if (!allowed) return false;
  }
  return true;
}

export function toolbarState(state: EditorState, maths: boolean): Status {
  const line = lineOf(state);
  const inline = ["paragraph", "heading", "tableHeader", "tableCell"].includes(line);
  const block = line === "paragraph" || line === "heading";
  const mark = (name: string) => ({ on: isMarkActive(state, name), can: inline });
  const node = (name: string, can = block) => ({ on: isNodeActive(state, name), can });
  const current = item(state);
  return {
    bold: mark("bold"),
    italic: mark("italic"),
    strike: mark("strike"),
    heading: node("heading", block || line === "codeBlock"),
    "bullet-list": node("bulletList"),
    "ordered-list": node("orderedList"),
    "task-list": {
      on: current !== null && current.node.attrs["task"] !== "",
      can: block && (!current || current.node.firstChild?.type.name === "paragraph"),
    },
    quote: node("blockquote"),
    code: { on: isMarkActive(state, "code"), can: inline && allows(state, "code") },
    maths: node("maths", maths && inline),
    link: { on: isMarkActive(state, "link"), can: inline && allows(state, "link") },
    image: node("image", inline),
    table: node("table", block || isNodeActive(state, "table")),
    footnote: node("footnoteMark", inline),
    rule: node("horizontalRule"),
    more: { on: false, can: block || line === "codeBlock" },
    undo: { on: false, can: undoDepth(state) > 0 },
    redo: { on: false, can: redoDepth(state) > 0 },
  };
}

// The line that says why the button did nothing goes once it works. It
// never takes the place of the warning that the editor stopped saving.
function addMaths(form: HTMLFormElement, editor: Editing) {
  const note = form.querySelector("[data-rich-note]") ?? form.ownerDocument.createElement("p");
  const { richMathsSelection, richInTable, richStopped } = form.dataset;
  const made = formula(editor.state);
  if (typeof made === "string") {
    if (note.textContent !== richStopped) note.textContent = form.dataset[made] ?? "";
    return;
  }
  if ([richMathsSelection, richInTable].includes(note.textContent)) note.textContent = "";
  editor.view.dispatch(made);
}

function more(editor: Editing, name: string) {
  const { commands } = editor;
  switch (name) {
    case "footnote": {
      const tr = footnote(editor.state);
      if (tr) editor.view.dispatch(tr);
      return tr !== null;
    }
    case "code-block":
      return commands.toggleCodeBlock();
    case "html-block":
      return commands.insertContent({ type: "htmlBlock" });
    case "maths-block": {
      const { tr, schema } = editor.state;
      const block = schema.node("mathsBlock");
      tr.replaceSelectionWith(block);
      tr.mapping.maps[0]?.forEach((_, __, from, to) => {
        tr.doc.nodesBetween(from, to, (node, pos) => {
          if (node.type === block.type) tr.setSelection(NodeSelection.create(tr.doc, pos));
        });
      });
      editor.view.dispatch(tr);
      return true;
    }
    case "more-line":
      return commands.insertContent({ type: "marker", attrs: { kind: "more" } });
    case "no-signature":
      return commands.insertContent({ type: "marker", attrs: { kind: "nosig" } });
    case "email-sign-up":
      return commands.insertContent({ type: "marker", attrs: { kind: "emailsub" } });
    default:
      return false;
  }
}

const adds = "footnote rule maths-block html-block more-line no-signature email-sign-up";

function execute(editor: Editing, name: string) {
  // Let the selected formula take focus in its own view.
  if (name !== "maths-block") editor.view.focus();
  if (adds.split(" ").includes(name) && !editor.state.selection.empty)
    editor.view.dispatch(atEnd(editor.state));
  const { commands } = editor;
  switch (name) {
    case "bold":
      commands.toggleBold();
      break;
    case "italic":
      commands.toggleItalic();
      break;
    case "strike":
      commands.toggleStrike();
      break;
    case "bullet-list":
      commands.toggleBulletList();
      break;
    case "ordered-list":
      commands.toggleOrderedList();
      break;
    case "task-list":
      task(editor);
      break;
    case "quote":
      commands.toggleBlockquote();
      break;
    case "code":
      commands.toggleCode();
      break;
    case "rule":
      commands.setHorizontalRule();
      break;
    case "undo":
      commands.undo();
      break;
    case "redo":
      commands.redo();
      break;

    default:
      if (name === "heading-0") commands.setParagraph();
      else if (/^heading-[1-6]$/u.test(name))
        commands.setNode("heading", { level: Number(name.at(-1)) });
      else more(editor, name);
  }
}

function menu(element: HTMLElement, editor: Editing, signal: AbortSignal) {
  const move = rove(element, signal);
  const trigger = element.ownerDocument.querySelector<HTMLButtonElement>(
    `[popovertarget="${element.id}"]`,
  );
  signal.addEventListener("abort", () => {
    if (element.isConnected) element.hidePopover?.();
    trigger?.setAttribute("aria-expanded", "false");
  });
  element.addEventListener(
    "toggle",
    () => {
      const open = element.matches(":popover-open");
      trigger?.setAttribute("aria-expanded", String(open));
      if (open) {
        move();
        element.querySelector<HTMLButtonElement>('[tabindex="0"]')?.focus();
      }
    },
    { signal },
  );
  element.addEventListener(
    "keydown",
    (event: Pick<KeyboardEvent, "key" | "preventDefault">) => {
      if (event.key === "Escape") {
        event.preventDefault();
        element.hidePopover();
        trigger?.focus();
      }
    },
    { signal },
  );
  element.addEventListener(
    "click",
    (event: { readonly target: unknown }) => {
      if (!(event.target instanceof HTMLButtonElement)) return;
      element.hidePopover?.();
      execute(editor, event.target.dataset["richDo"] ?? "");
    },
    { signal },
  );
}

function update(form: HTMLFormElement, row: HTMLElement, state: EditorState, maths: boolean) {
  const status = toolbarState(state, maths);
  // A post can open inside source with no available command. Leave
  // the first button reachable, but still announce and enforce its state.
  const fallback = Object.values(status).some(({ can }) => can)
    ? null
    : row.querySelector("button");
  for (const [name, { on, can }] of Object.entries(status)) {
    const button = row.querySelector<HTMLButtonElement>(`[data-rich-do="${name}"]`);
    if (!button) continue;
    button.disabled = !can && button !== fallback;
    if (button === fallback) button.setAttribute("aria-disabled", "true");
    else button.removeAttribute("aria-disabled");
    button.classList.toggle("rich-on", on);
    if (button.hasAttribute("aria-pressed")) button.setAttribute("aria-pressed", String(on));
    if (name === "maths")
      button.title =
        (maths ? button.getAttribute("aria-label") : form.dataset["richMathsOff"]) ?? "";
  }
  const block = form.querySelector<HTMLButtonElement>('[data-rich-do="maths-block"]');
  if (block) block.disabled = !maths;
  const level: unknown = state.selection.$from.parent.attrs["level"] ?? 0;
  for (const button of form.querySelectorAll<HTMLButtonElement>(
    '[data-rich-menu="heading"] button',
  )) {
    button.setAttribute("role", "menuitemradio");
    button.setAttribute(
      "aria-checked",
      String(button.dataset["richDo"] === "heading-" + String(level)),
    );
  }
}

export function toolbar(
  form: HTMLFormElement,
  editor: Editing,
  maths: boolean,
  schemes: readonly string[],
) {
  const row = form.querySelector<HTMLElement>("[data-rich-toolbar]");
  if (!row) return;
  const controller = new AbortController();
  const { signal } = controller;
  editor.on("destroy", () => {
    controller.abort();
  });
  const move = rove(row, signal);
  const open = panels(form.ownerDocument, editor, signal, schemes);
  for (const element of form.querySelectorAll<HTMLElement>("[data-rich-menu]"))
    menu(element, editor, signal);
  row.addEventListener(
    "click",
    (event: { readonly target: unknown }) => {
      if (!(event.target instanceof Element)) return;
      const button = event.target.closest("button");
      if (button?.getAttribute("aria-disabled") === "true") return;
      const name = button?.dataset["richDo"];
      if (name === undefined || name === "heading" || name === "more") return;
      if (name === "image" || name === "link" || name === "table") open(name);
      else if (name === "maths") addMaths(form, editor);
      else execute(editor, name);
    },
    { signal },
  );
  const refresh = () => {
    update(form, row, editor.state, maths);
    move();
  };
  editor.on("transaction", refresh);
  refresh();
}
