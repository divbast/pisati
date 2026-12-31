// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { combineTransactionSteps, getChangedRanges } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";
import { Plugin, type EditorState, type Transaction } from "@tiptap/pm/state";
import { Decoration, DecorationSet } from "@tiptap/pm/view";

function labels(doc: PMNode) {
  const marks = new Set<string>();
  const texts = new Set<string>();
  /** The texts inside blocks kept as source, which can take no other label. */
  const sources = new Set<string>();
  doc.descendants((node) => {
    const label = String(node.attrs["label"]);
    if (node.type.name === "footnoteMark") marks.add(label);
    if (node.type.name === "footnoteText") texts.add(label);
    if (node.type.name === "kept") {
      for (const match of node.textContent.matchAll(/\[\^([^\]\r\n]+)\]:/gu)) {
        texts.add(String(match[1]));
        sources.add(String(match[1]));
      }
    }
  });
  return { marks, texts, sources };
}

// Whatever a paste or a drop brings, one label takes one text: a second
// text under it would replace the first on the page. A text that came
// with the paste takes a free number, and the marks that came with it
// follow. This looks at the post after the change, so it holds however
// the text arrived and whether or not the paste replaced something.
function distinct(transactions: readonly Transaction[], old: EditorState, state: EditorState) {
  const ranges: (readonly [number, number])[] = [];
  for (const { newRange } of getChangedRanges(combineTransactionSteps(old.doc, [...transactions])))
    ranges.push([newRange.from, newRange.to]);
  const came: { readonly pos: number; readonly label: string; readonly text: boolean }[] = [];
  const here = labels(state.doc);
  const stayed = new Set<string>();
  state.doc.descendants((node, pos) => {
    const text = node.type.name === "footnoteText";
    if (!text && node.type.name !== "footnoteMark") return;
    const label = String(node.attrs["label"]);
    if (ranges.some(([from, to]) => pos >= from && pos < to)) came.push({ pos, label, text });
    else if (text) stayed.add(label);
  });
  const names = new Map<string, string>();
  let number = 1;
  for (const { label, text } of came) {
    const taken = stayed.has(label) || here.sources.has(label);
    if (!text || !taken || names.has(label)) continue;
    while (here.marks.has(String(number)) || here.texts.has(String(number))) number++;
    here.texts.add(String(number));
    names.set(label, String(number));
  }
  const { tr } = state;
  for (const { pos, label } of came) {
    const name = names.get(label);
    if (name !== undefined) tr.setNodeAttribute(pos, "label", name);
  }
  return names.size === 0 ? null : tr;
}

export function footnote(state: EditorState) {
  const { marks, texts } = labels(state.doc);
  let number = 1;
  while (marks.has(String(number)) || texts.has(String(number))) number++;
  const attrs = { label: String(number) };
  const { schema, tr } = state;
  const mark = schema.node("footnoteMark", attrs);
  const { $from } = state.selection;
  if (!$from.parent.canReplaceWith($from.index(), $from.index(), mark.type)) return null;
  tr.replaceSelectionWith(mark, false);
  return tr.insert(
    tr.doc.content.size,
    schema.node("footnoteText", attrs, schema.node("paragraph")),
  );
}

function caption(pos: number, text: string) {
  return Decoration.widget(
    pos,
    () => {
      const label = document.createElement("span");
      label.className = "rich-caption";
      label.textContent = text;
      return label;
    },
    { side: -1 },
  );
}

interface TaskView {
  readonly state: EditorState;
  readonly dispatch: (tr: EditorState["tr"]) => void;
}

function checkbox(pos: number, node: PMNode, form: HTMLFormElement) {
  const label =
    (node.firstChild?.textContent ?? "").trim() ||
    (form.querySelector('[data-rich-do="task-list"]')?.getAttribute("aria-label") ?? "");
  return Decoration.widget(
    pos + 2,
    (view: TaskView, getPos: () => number | undefined) => {
      const input = document.createElement("input");
      input.type = "checkbox";
      input.checked = node.attrs["task"] === "done";
      input.setAttribute("aria-label", label);
      // Enter on a box inside a form would send the form.
      input.addEventListener("keydown", (event: Pick<KeyboardEvent, "key" | "preventDefault">) => {
        if (event.key === "Enter") event.preventDefault();
      });
      input.addEventListener("change", () => {
        const at = getPos();
        if (at !== undefined)
          view.dispatch(
            view.state.tr.setNodeAttribute(at - 2, "task", input.checked ? "done" : "todo"),
          );
      });
      return input;
    },
    { side: -1, stopEvent: () => true },
  );
}

function marker(form: HTMLFormElement, node: PMNode) {
  const dom = document.createElement("div");
  const kind: unknown = node.attrs["kind"];
  const attr =
    kind === "more"
      ? "richMarkerMore"
      : kind === "nosig"
        ? "richMarkerNosig"
        : "richMarkerEmailsub";
  dom.textContent = form.dataset[attr] ?? "";
  dom.className = "rich-caption";
  return { dom };
}

function annotations(doc: PMNode, form: HTMLFormElement) {
  const { marks, texts } = labels(doc);
  const result: Decoration[] = [];
  const data = form.dataset;
  doc.descendants((node, pos) => {
    const kind = node.type.name;
    if (
      kind === "listItem" &&
      node.attrs["task"] !== "" &&
      node.firstChild?.type.name === "paragraph"
    )
      result.push(checkbox(pos, node, form));
    if (kind === "htmlBlock" || kind === "kept")
      result.push(caption(pos, data[kind === "kept" ? "richKept" : "richHtml"] ?? ""));
    if (kind === "htmlInline")
      result.push(Decoration.node(pos, pos + node.nodeSize, { title: data["richHtml"] ?? "" }));
    if (kind === "hashtag" || kind === "mention")
      result.push(Decoration.node(pos, pos + node.nodeSize, { class: "rich-token" }));
    if ((kind === "tableHeader" || kind === "tableCell") && node.attrs["align"] !== "")
      result.push(
        Decoration.node(pos, pos + node.nodeSize, { class: "rich-" + String(node.attrs["align"]) }),
      );
    const mark = kind === "footnoteMark";
    if (!mark && kind !== "footnoteText") return;
    const label = String(node.attrs["label"]);
    const title = (data["richFootnote"] ?? "").replace("{label}", () => label);
    const missing = mark ? !texts.has(label) : !marks.has(label);
    const warning = data[mark ? "richFootnoteMissing" : "richFootnoteUnused"] ?? "";
    result.push(
      Decoration.node(pos, pos + node.nodeSize, {
        role: mark ? "img" : "group",
        "aria-label": title,
        class: mark ? "rich-mark" : "rich-note",
        ...(missing ? { "aria-description": warning } : {}),
      }),
    );
    if (!mark) result.push(caption(pos + 1, title));
    if (missing) result.push(caption(mark ? pos + node.nodeSize : pos + 1, warning));
  });
  return DecorationSet.create(doc, result);
}

export function footnotes(form: HTMLFormElement) {
  return new Plugin<DecorationSet>({
    state: {
      init: (_: unknown, state) => annotations(state.doc, form),
      apply: (tr, old: unknown) =>
        tr.docChanged || !(old instanceof DecorationSet) ? annotations(tr.doc, form) : old,
    },
    props: {
      nodeViews: { marker: (node) => marker(form, node) },
      decorations(state) {
        return this.getState(state);
      },
    },
    appendTransaction: (transactions, old, state) =>
      transactions.some((tr) => ["paste", "drop"].includes(String(tr.getMeta("uiEvent"))))
        ? distinct(transactions, old, state)
        : null,
  });
}
