// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { isHistoryTransaction, undoDepth, redoDepth } from "@tiptap/pm/history";
import type { Node as PMNode } from "@tiptap/pm/model";
import { Plugin, PluginKey, type EditorState, type Transaction } from "@tiptap/pm/state";
import { ReplaceStep } from "@tiptap/pm/transform";
import { tagAt, mentionAt, readable, plainToken, token } from "./atoms.ts";
import { oneExpression } from "./mathsrule.ts";
import { settled } from "./atrest.ts";

interface LiveView {
  readonly dom: Pick<HTMLElement, "addEventListener" | "removeEventListener">;
  readonly state: EditorState;
  readonly composing: boolean;
  readonly dispatch: (tr: Transaction) => void;
}

type Positions = readonly number[];
interface Triggers {
  readonly current: Positions;
  readonly past: readonly Positions[];
  readonly future: readonly Positions[];
}
const pending = new PluginKey<Triggers>("typedWords");

// Install after history so grouping and trimming follow its event counts.
// Restoring a deletion must distinguish loaded text from an identical
// word the writer typed. Neither the replacement step nor the text can.
export function triggers() {
  return new Plugin<Triggers>({
    key: pending,
    state: {
      init: () => ({ current: [], past: [], future: [] }),
      apply(tr, old, before, after) {
        if (!tr.docChanged) return old;
        const { past, future, current } = old;
        const depth = Number(undoDepth(after));
        if (isHistoryTransaction(tr)) {
          if (redoDepth(after) > redoDepth(before))
            return {
              past: past.slice(0, -1),
              current: past.at(-1) ?? [],
              future: [...future, current],
            };
          return {
            past: [...past, current].slice(-depth),
            current: future.at(-1) ?? [],
            future: future.slice(0, -1),
          };
        }
        return {
          current: tracked(tr, current),
          past: depth === undoDepth(before) ? past : [...past, current].slice(-depth),
          future: redoDepth(after) === 0 ? [] : future,
        };
      },
    },
  });
}

// Only newly inserted text owns a trigger. A mark or a change of
// block structure maps existing triggers without claiming loaded text.
function tracked(tr: Transaction, old: readonly number[]) {
  const positions = new Set<number>();
  for (const pos of old) {
    const mapped = tr.mapping.mapResult(pos);
    if (!mapped.deleted) positions.add(mapped.pos);
  }
  for (const [index, step] of tr.steps.entries()) {
    if (!(step instanceof ReplaceStep)) continue;
    const pasted = tr.getMeta("paste") === true;
    if (!pasted && step.slice.content.firstChild?.isInline !== true) continue;
    const rest = tr.mapping.slice(index + 1);
    step.slice.content.descendants((node, offset) => {
      if (!node.isText) return;
      for (const match of node.textContent.matchAll(/[#@]/gu)) {
        const mapped = rest.mapResult(step.from + offset - step.slice.openStart + match.index);
        if (!mapped.deleted) positions.add(mapped.pos);
      }
    });
  }
  return [...positions].toSorted((a, b) => b - a);
}

function candidate(state: EditorState, pos: number, finish: boolean) {
  const at = state.doc.resolve(pos);
  const node = at.nodeAfter;
  if (
    node?.isText !== true ||
    at.parent.type.spec.code === true ||
    node.marks.some((mark) => ["link", "code"].includes(mark.type.name))
  )
    return null;
  const source = node.textContent;
  const tag = source.startsWith("#");
  const word = (tag ? /^#[\p{L}\p{M}\p{Nd}_]+/u : /^@[\w.-]+@[\w.-]*[\w-]/u).exec(source)?.[0];
  if (word === undefined) return null;
  const end = pos + word.length;
  const { from, to } = state.selection;
  // A dot may start another host label, even after a valid address.
  const typingEnd = !tag && source[word.length] === "." ? end + 1 : end;
  if (!finish && from === to && from > pos && from <= typingEnd) return null;
  const text = (tag ? tagAt : mentionAt)(word, source.slice(word.length).match(/^./u)?.[0] ?? "");
  if (text === undefined) return null;
  const atom = state.schema.node(tag ? "hashtag" : "mention", { text }, undefined, node.marks);
  return readable(atom, at.nodeBefore ?? undefined, state.doc.resolve(end).nodeAfter ?? undefined)
    ? { atom, end }
    : null;
}

function convert(state: EditorState, finish: boolean) {
  const { tr } = state;
  for (const pos of pending.getState(state)?.current ?? []) {
    const found = candidate(state, pos, finish);
    if (found) tr.replaceWith(pos, found.end, found.atom);
  }
  return tr.docChanged ? tr : null;
}

export function words(form: HTMLFormElement, composing: () => boolean) {
  return new Plugin({
    appendTransaction(transactions, _, state) {
      if (composing() || transactions.some((tr) => tr.getMeta("settled") === true)) return null;
      return convert(
        state,
        transactions.some((tr) => tr.getMeta("paste") === true),
      );
    },
    view(view: LiveView) {
      const finish = () => {
        if (composing()) return;
        const tr = convert(view.state, true);
        if (tr) view.dispatch(tr);
      };
      form.addEventListener("submit", finish, true);
      view.dom.addEventListener("blur", finish);
      return {
        destroy() {
          form.removeEventListener("submit", finish, true);
          view.dom.removeEventListener("blur", finish);
        },
      };
    },
  });
}

// Every step must leave a table with one header row, the first, so rows
// which change kind change in one step, with their table.
function recast(table: PMNode, after: PMNode) {
  return (
    table.type.name === "table" &&
    table.children.some((row, i) => row.firstChild?.type !== after.maybeChild(i)?.firstChild?.type)
  );
}

// Settling never changes the order of blocks. Match each original
// node at its mapped position, preserving selections inside a list
// whose tightness or task attributes alone changed.
function patch(tr: Transaction, next: PMNode, form: HTMLFormElement) {
  tr.before.descendants((node, pos) => {
    if (node.isText) return false;
    const start = tr.mapping.map(pos);
    const after = next.nodeAt(start);
    if (after && node.eq(after)) return false;
    if (node.type === after?.type && !recast(node, after)) {
      if (!node.sameMarkup(after)) tr.setNodeMarkup(start, undefined, after.attrs);
      return true;
    }
    const end = start + node.nodeSize;
    if (token(node)) {
      if (node.type.name === "mention" && node.attrs["text"] === "") tr.delete(start, end);
      else tr.replaceWith(start, end, plainToken(node));
    } else if (node.type.name === "maths") {
      const delimiter = node.attrs["display"] === true ? "$$" : "$";
      tr.replaceWith(
        start,
        end,
        node.type.schema.text(delimiter + String(node.attrs["tex"]) + delimiter, node.marks),
      );
      const note = form.querySelector("[data-rich-note]");
      if (note && tr.doc.resolve(start).parent.type.name.startsWith("table"))
        note.textContent = form.dataset["richInTable"] ?? "";
    } else if (after) tr.replaceWith(start, end, after);
    return false;
  });
  return tr.setMeta("settled", true);
}

export function settleChanges(form: HTMLFormElement, maths: boolean) {
  return new Plugin({
    appendTransaction(transactions, _, state) {
      if (!transactions.some((tr) => tr.docChanged)) return null;
      const next = settled(state.doc, maths);
      return next === state.doc ? null : patch(state.tr, next, form);
    },
  });
}

export function typing(maths: boolean) {
  return new Plugin({
    props: {
      handleTextInput(view: LiveView, from, to, text) {
        const { state } = view;
        const at = state.doc.resolve(from);
        if (
          view.composing ||
          from !== to ||
          at.parent.type.spec.code === true ||
          at.marks().some((mark) => mark.type.name === "code")
        )
          return false;
        const before = at.nodeBefore?.textContent ?? "";
        const prefix = before + text;
        const start = at.start();
        const first = before.length === at.parentOffset && at.parent.type.name === "paragraph";
        const item = at.node(-1).type.name === "listItem" && at.index(-1) === 0;
        if (first && prefix === "```") {
          view.dispatch(
            state.tr
              .delete(start, from)
              .setBlockType(start, start, state.schema.node("codeBlock").type),
          );
          return true;
        }
        if (first && prefix === "[ ] " && item) {
          view.dispatch(
            state.tr.delete(start, from).setNodeAttribute(at.before(-1), "task", "todo"),
          );
          return true;
        }
        if (!maths || text !== "$" || at.nodeBefore?.isText !== true) return false;
        const tex = /(?<![\\$])\$((?:[^$\\]|\\.)+)$/u.exec(before)?.[1];
        const cell = at.parent.type.name.startsWith("table");
        if (tex === undefined || !oneExpression(tex, "inline", cell)) return false;
        view.dispatch(
          state.tr.replaceWith(
            from - tex.length - 1,
            to,
            state.schema.node("maths", { tex }, undefined, at.marks()),
          ),
        );
        return true;
      },
    },
  });
}
