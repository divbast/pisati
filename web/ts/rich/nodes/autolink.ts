// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import {
  combineTransactionSteps,
  createChainableState,
  findChildrenInRange,
  getChangedRanges,
} from "@tiptap/core";
import { Plugin, type EditorState, type Transaction } from "@tiptap/pm/state";

// The link detector uses offsets in textBetween as document positions.
// An inline source node has two more positions than its text. Present
// it as a separator of its full size, only in the blocks being edited.
// The detector still adds marks to the real transaction. This follows
// how Tiptap's link detector reads a change: when Tiptap moves, see that
// "keeps autolinks after inline source in bounds" (commands.test.ts)
// still fails without it.
function linkState(
  transactions: readonly Transaction[],
  previous: EditorState,
  state: EditorState,
): EditorState {
  if (
    !transactions.some((tr) => tr.docChanged) ||
    previous.doc.eq(state.doc) ||
    transactions.some((tr) => Boolean(tr.getMeta("preventAutolink")))
  ) {
    return state;
  }

  // Link examines the first text block in each mapped step range. A
  // replacement can cover a paragraph even when its text did not change.
  const transform = combineTransactionSteps(previous.doc, [...transactions]);
  const scan = state.tr;
  const seen = new Set<number>();
  for (const { newRange } of getChangedRanges(transform)) {
    const [block] = findChildrenInRange(state.doc, newRange, (node) => node.isTextblock);
    if (block === undefined || seen.has(block.pos)) continue;
    const { node, pos } = block;
    seen.add(pos);
    if (node.content.content.some((child) => child.type.name === "htmlInline")) {
      const children = node.content.content.map((child) =>
        child.type.name === "htmlInline" ? state.schema.text(" ".repeat(child.nodeSize)) : child,
      );
      scan.replaceWith(pos + 1, pos + 1 + node.content.size, children);
    }
  }
  if (!scan.docChanged) return state;
  const view = createChainableState({ state, transaction: state.tr });
  return Object.defineProperty(view, "doc", { value: scan.doc });
}

// Only Link's autolink plugin appends a transaction. Leave its click
// and paste handlers alone.
export function alignLinks(plugin: Plugin, composing: () => boolean): Plugin {
  const append = plugin.spec.appendTransaction;
  if (!append) return plugin;
  return new Plugin({
    ...plugin.spec,
    appendTransaction(transactions, previous, state) {
      if (composing()) return null;
      return append(transactions, previous, linkState(transactions, previous, state));
    },
  });
}
