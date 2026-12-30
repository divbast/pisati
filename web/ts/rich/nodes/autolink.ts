// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { createChainableState } from "@tiptap/core";
import { Plugin, type EditorState } from "@tiptap/pm/state";

// The link detector uses offsets in textBetween as document positions.
// An inline source node has two more positions than its text. Present
// it as a separator of its full size, only in the blocks being edited.
// The detector still adds marks to the real transaction.
function linkState(previous: EditorState, state: EditorState): EditorState {
  if (previous.doc === state.doc) return state;
  const start = previous.doc.content.findDiffStart(state.doc.content);
  if (start === null) return state;
  const end = previous.doc.content.findDiffEnd(state.doc.content);
  if (end === null) return state;
  const scan = state.tr;
  state.doc.nodesBetween(start, Math.max(start, end.b), (node, pos) => {
    if (!node.isTextblock) return true;
    if (node.content.content.some((child) => child.type.name === "htmlInline")) {
      const children = node.content.content.map((child) =>
        child.type.name === "htmlInline" ? state.schema.text(" ".repeat(child.nodeSize)) : child,
      );
      scan.replaceWith(pos + 1, pos + 1 + node.content.size, children);
    }
    return false;
  });
  if (!scan.docChanged) return state;
  const view = createChainableState({ state, transaction: state.tr });
  return Object.defineProperty(view, "doc", { value: scan.doc });
}

// Only Link's autolink plugin appends a transaction. Leave its click
// and paste handlers alone.
export function alignLinks(plugin: Plugin): Plugin {
  const append = plugin.spec.appendTransaction;
  if (!append) return plugin;
  return new Plugin({
    ...plugin.spec,
    appendTransaction(transactions, previous, state) {
      return append(transactions, previous, linkState(previous, state));
    },
  });
}
