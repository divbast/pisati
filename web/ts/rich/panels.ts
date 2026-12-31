// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Editor } from "@tiptap/core";
import { selectedRect, selectionCell } from "@tiptap/pm/tables";
import { NodeSelection, type EditorState } from "@tiptap/pm/state";
import { imageAllowed, linkAllowed } from "./nodes/stock.ts";
import { oneExpression } from "./mathsrule.ts";

export interface Editing extends Pick<Editor, "isActive" | "getAttributes" | "chain" | "on"> {
  readonly state: EditorState;
  readonly commands: Readonly<Editor["commands"]>;
  readonly view: Pick<Editor["view"], "dispatch" | "focus" | "composing">;
}
interface Panel extends Pick<
  HTMLDialogElement,
  "querySelector" | "querySelectorAll" | "showModal" | "close" | "addEventListener" | "open"
> {
  readonly dataset: Readonly<DOMStringMap>;
}

function field(panel: Panel, name: string) {
  const input = panel.querySelector<HTMLInputElement>(`[data-rich-field="${name}"]`);
  if (!input) throw new Error("Missing field");
  return input;
}

function show(panel: Panel, editor: Editing) {
  const inside = editor.isActive("table");
  for (const group of panel.querySelectorAll<HTMLElement>("[data-rich-group]")) {
    group.hidden = (group.dataset["richGroup"] === "in") !== inside;
  }
  const kind = panel.dataset["richPanel"];
  if (kind === "link" || kind === "image") {
    const values = editor.getAttributes(kind);
    for (const input of panel.querySelectorAll<HTMLInputElement>("input")) {
      input.value = String(values[input.dataset["richField"] ?? ""] ?? "");
    }
    clearAddressProblem(panel);
  }
  panel.showModal();
  panel.querySelector<HTMLElement>("input:not([hidden] *), button:not([hidden] *)")?.focus();
}

function clearAddressProblem(panel: Panel) {
  const problem = panel.querySelector<HTMLElement>("[data-rich-address-problem]");
  if (problem) problem.hidden = true;
  const input = panel.querySelector("input[aria-invalid]");
  input?.removeAttribute("aria-invalid");
  input?.removeAttribute("aria-describedby");
}

function allowed(
  input: { readonly value: string; readonly dataset: Readonly<DOMStringMap> },
  schemes: readonly string[],
) {
  const value = input.value.trim();
  return input.dataset["richField"] === "href" ? linkAllowed(value, schemes) : imageAllowed(value);
}

function address(panel: Panel, editor: Editing, schemes: readonly string[]) {
  const link = panel.dataset["richPanel"] === "link";
  const input = field(panel, link ? "href" : "src");
  const value = input.value.trim();
  if (!allowed(input, schemes)) {
    const problem = panel.querySelector<HTMLElement>("[data-rich-address-problem]");
    if (problem) {
      problem.hidden = false;
      input.setAttribute("aria-describedby", problem.id);
    }
    input.setAttribute("aria-invalid", "true");
    input.focus();
    return false;
  }
  const title = field(panel, "title").value;
  if (!link) {
    const image = { src: value, alt: field(panel, "alt").value, title };
    // A selected image is changed where it is, so a link on it stays.
    return editor.isActive("image")
      ? editor.commands.updateAttributes("image", image)
      : editor.commands.setImage(image);
  }
  const attrs = { href: value, title };
  if (editor.state.selection.empty && !editor.isActive("link")) {
    return editor.commands.insertContent({
      type: "text",
      text: value,
      marks: [{ type: "link", attrs }],
    });
  }
  return editor.chain().extendMarkRange("link").setLink(attrs).run();
}

function size(panel: Panel, name: string) {
  const input = field(panel, name);
  const count = input.valueAsNumber;
  if (Number.isInteger(count) && count >= Number(input.min) && count <= Number(input.max))
    return count;
  input.focus();
  input.reportValidity();
  return 0;
}

// A header is mandatory. When the rows to delete include it, promote the
// row after them in the same step, so no invalid table enters the document.
function deleteRow(editor: Editing) {
  const { state } = editor;
  const { top, bottom, table, tableStart } = selectedRect(state);
  if (bottom - top >= table.childCount) return editor.commands.deleteTable();
  if (top > 0) return editor.commands.deleteRow();
  let end = tableStart;
  for (let row = 0; row <= bottom; row++) end += table.child(row).nodeSize;
  const cells = table
    .child(bottom)
    .content.content.map((cell) => state.schema.node("tableHeader", cell.attrs, cell.content));
  const row = state.schema.node("tableRow", null, cells);
  editor.view.dispatch(state.tr.replaceWith(tableStart, end, row));
  return true;
}

function align(editor: Editing, choice: string) {
  const { tr, selection } = editor.state;
  const { $from } = selection;
  const start = $from.start(-2);
  const column = $from.index(-1);
  $from.node(-2).forEach((row, offset) => {
    row.forEach((_, cell, index) => {
      if (index === column)
        tr.setNodeAttribute(start + offset + cell + 1, "align", choice === "none" ? "" : choice);
    });
  });
  editor.view.dispatch(tr);
  return true;
}

export function addRow(state: EditorState) {
  const { schema, tr } = state;
  const cellPos = selectionCell(state);
  const at = cellPos.after();
  const header = cellPos.node(-1).child(0);
  const cells = header.content.content.map((cell) =>
    schema.node("tableCell", { align: cell.attrs["align"] as unknown }),
  );
  return { tr: tr.insert(at, schema.node("tableRow", null, cells)), at };
}

// A single row has only headers, including its new last column.
function addColumn(editor: Editing) {
  const { schema, tr, selection } = editor.state;
  const { $from } = selection;
  if ($from.node(-2).childCount > 1) return editor.commands.addColumnAfter();
  editor.view.dispatch(tr.insert($from.after(), schema.node("tableHeader")));
  return true;
}

function tableAction(panel: Panel, editor: Editing, action: string) {
  const { commands } = editor;
  switch (action) {
    case "insert": {
      const cols = size(panel, "columns");
      const rows = size(panel, "rows");
      return cols > 0 && rows > 0 && commands.insertTable({ rows, cols });
    }
    case "add-row":
      editor.view.dispatch(addRow(editor.state).tr);
      return true;
    case "add-column":
      return addColumn(editor);
    case "delete-row":
      return deleteRow(editor);
    case "delete-column":
      return editor.state.selection.$from.node(-1).childCount === 1
        ? commands.deleteTable()
        : commands.deleteColumn();
    case "delete-table":
      return commands.deleteTable();
    default:
      return action.startsWith("align-") && align(editor, action.slice("align-".length));
  }
}

function apply(
  panel: Panel,
  editor: Editing,
  schemes: readonly string[],
  action: string,
  close: () => void,
) {
  if (action === "cancel") {
    close();
    return;
  }
  if (action === "remove") {
    editor.chain().extendMarkRange("link").unsetLink().run();
    close();
    return;
  }
  if (
    panel.dataset["richPanel"] === "table"
      ? tableAction(panel, editor, action)
      : address(panel, editor, schemes)
  )
    close();
}

function watchAddress(panel: Panel, schemes: readonly string[], signal: AbortSignal) {
  panel.addEventListener(
    "input",
    (event: { readonly target: unknown }) => {
      const input = event.target;
      if (
        input instanceof HTMLInputElement &&
        input.hasAttribute("aria-invalid") &&
        allowed(input, schemes)
      )
        clearAddressProblem(panel);
    },
    { signal },
  );
}

function bind(panel: Panel, editor: Editing, signal: AbortSignal, schemes: readonly string[]) {
  const close = () => {
    panel.close();
    editor.view.focus();
  };
  watchAddress(panel, schemes, signal);
  panel.addEventListener(
    "click",
    (event: { readonly target: unknown }) => {
      if (event.target instanceof HTMLButtonElement)
        apply(panel, editor, schemes, event.target.dataset["richAct"] ?? "", close);
    },
    { signal },
  );
  panel.addEventListener(
    "keydown",
    (
      event: Pick<KeyboardEvent, "key" | "preventDefault" | "isComposing"> & {
        readonly target: unknown;
      },
    ) => {
      if (event.isComposing) return;
      if (event.key === "Escape") {
        event.preventDefault();
        close();
      }
      if (event.key === "Enter" && event.target instanceof HTMLInputElement) {
        event.preventDefault();
        apply(panel, editor, schemes, "insert", close);
      }
    },
    { signal },
  );
  panel.addEventListener(
    "cancel",
    (event: Pick<Event, "preventDefault">) => {
      event.preventDefault();
      close();
    },
    { signal },
  );
  signal.addEventListener("abort", () => {
    if (panel.open) panel.close();
  });
}

export function panels(
  doc: Document,
  editor: Editing,
  signal: AbortSignal,
  schemes: readonly string[],
) {
  const dialogs = [...doc.querySelectorAll<HTMLDialogElement>("dialog[data-rich-panel]")];
  for (const dialog of dialogs) bind(dialog, editor, signal, schemes);
  return (name: string) => {
    const panel = dialogs.find((dialog: Panel) => dialog.dataset["richPanel"] === name);
    if (panel) show(panel, editor);
  };
}

export function formula(state: EditorState) {
  const { selection, schema, tr } = state;
  const { $from, from, to } = selection;
  if (!$from.sameParent(selection.$to)) return null;
  const tex = state.doc.textBetween(from, to);
  if (
    !selection.empty &&
    (tex.length !== to - from ||
      !oneExpression(tex, "inline", $from.parent.type.name.startsWith("table")))
  )
    return null;
  tr.replaceSelectionWith(schema.node("maths", { tex }), false);
  return tr.setSelection(NodeSelection.create(tr.doc, from));
}
