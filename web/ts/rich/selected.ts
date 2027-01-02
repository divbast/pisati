// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { GapCursor } from "@tiptap/pm/gapcursor";
import {
  NodeSelection,
  Selection,
  TextSelection,
  type EditorState,
  type Transaction,
} from "@tiptap/pm/state";
import { refusal } from "./mathsrule.ts";
import type { Editing } from "./panels.ts";

export function item(state: EditorState) {
  const { $from } = state.selection;
  for (let depth = $from.depth; depth > 0; depth--) {
    const node = $from.node(depth);
    if (node.type.name === "listItem") return { node, pos: $from.before(depth) };
  }
  return null;
}

const lines = ["paragraph", "heading", "tableHeader", "tableCell"];

/** The kind of text block the toolbar answers for. A selection of the
 * whole post starts in the document itself, so the blocks inside it
 * decide: one that takes formatting before one that takes none. */
export function line(state: EditorState) {
  const { $from, to } = state.selection;
  if ($from.depth > 0) return $from.parent.type.name;
  const found = new Set<string>();
  state.doc.nodesBetween($from.pos, to, (node) => {
    if (node.isTextblock) found.add(node.type.name);
  });
  return lines.find((name) => found.has(name)) ?? [...found][0] ?? $from.parent.type.name;
}

/** Move the selection to its own end, with nothing selected. The
 * buttons that add a footnote or a block add it there: a writer who
 * selects the words a footnote is about means to keep them. */
function atEnd(state: EditorState) {
  const { $to } = state.selection;
  const near = $to.parent.inlineContent
    ? TextSelection.create(state.doc, $to.pos)
    : Selection.near($to, 1);
  // After a selected block, the nearest selection can be the whole of
  // the next block, which an added block would replace. A gap adds it
  // between the two.
  return state.tr.setSelection(near instanceof TextSelection ? near : new GapCursor($to));
}

/** The editor's commands, for one that adds something: after what is
 * selected, which the command would replace. They are read after the move,
 * as they are made for the state at that time. */
export function adding(editor: Editing) {
  if (!editor.state.selection.empty) editor.view.dispatch(atEnd(editor.state));
  return editor.commands;
}

/** Give every selected item a task box, or take it from each: as the
 * item the selection starts in changes, so do the others. */
export function task(editor: Editing) {
  if (!item(editor.state)) editor.chain().setParagraph().toggleBulletList().run();
  const { state } = editor;
  const current = item(state);
  if (!current) return;
  const value = current.node.attrs["task"] === "" ? "todo" : "";
  const { from, to } = state.selection;
  const tr = state.tr.setNodeAttribute(current.pos, "task", value);
  state.doc.nodesBetween(from, to, (node, pos) => {
    const first = node.firstChild;
    if (
      node.type.name === "listItem" &&
      first?.type.name === "paragraph" &&
      from < pos + 1 + first.nodeSize &&
      to > pos + 1
    )
      tr.setNodeAttribute(pos, "task", value);
  });
  editor.view.dispatch(tr);
}

/** Make a formula of the selected text, or an empty one where nothing is
 * selected. A selection no formula can be made of gives the name of the
 * line that says why. */
export function formula(state: EditorState): Transaction | "richMathsSelection" | "richInTable" {
  const { selection, schema, tr } = state;
  const { $from, $to, from, to } = selection;
  const tex = $from.sameParent($to) ? state.doc.textBetween(from, to) : "";
  if (!selection.empty) {
    if (tex.length !== to - from) return "richMathsSelection";
    const why = refusal(tex, "inline", $from.parent.type.name.startsWith("table"));
    if (why !== "") return why === "pipe" ? "richInTable" : "richMathsSelection";
  }
  tr.replaceSelectionWith(schema.node("maths", { tex }), false);
  return tr.setSelection(NodeSelection.create(tr.doc, from));
}
