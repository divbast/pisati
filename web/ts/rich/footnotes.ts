// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Fragment, Slice, type Node as PMNode } from "@tiptap/pm/model";
import { Plugin, type EditorState } from "@tiptap/pm/state";
import { Decoration, DecorationSet } from "@tiptap/pm/view";

function labels(doc: Pick<PMNode, "descendants">) {
  const marks = new Set<string>();
  const texts = new Set<string>();
  /** The texts that are nodes of their own, which can take another label. */
  const nodes = new Set<string>();
  doc.descendants((node) => {
    const label = String(node.attrs["label"]);
    if (node.type.name === "footnoteMark") marks.add(label);
    if (node.type.name === "footnoteText") {
      texts.add(label);
      nodes.add(label);
    }
    if (node.type.name === "kept") {
      for (const match of node.textContent.matchAll(/\[\^([^\]\r\n]+)\]:/gu))
        texts.add(String(match[1]));
    }
  });
  return { marks, texts, nodes };
}

function relabelled(fragment: Fragment, names: ReadonlyMap<string, string>): Fragment {
  return Fragment.fromArray(
    fragment.content.map((node) => {
      const name = names.get(String(node.attrs["label"]));
      const content = relabelled(node.content, names);
      return name !== undefined && node.type.name.startsWith("footnote")
        ? node.type.create({ ...node.attrs, label: name }, content, node.marks)
        : node.copy(content);
    }),
  );
}

/** Give a pasted footnote text a label of its own, with its marks, when
 * the post already has a text under its label: one label takes one
 * text, so the pasted one would replace the other on the page. */
export function relabel(
  slice: Readonly<Pick<Slice, "content" | "openStart" | "openEnd">>,
  view: {
    readonly state: Pick<EditorState, "doc" | "tr">;
    readonly dragging: { readonly move: boolean } | null;
  },
): Slice {
  // A paste replaces the selection and a drag moves it, so its labels
  // are free again. A drag that copies leaves it where it is.
  const stays = view.dragging?.move === false;
  const here = labels(stays ? view.state.doc : view.state.tr.deleteSelection().doc);
  const pasted = labels(slice.content);
  const names = new Map<string, string>();
  const used = new Set([...here.marks, ...here.texts, ...pasted.marks, ...pasted.texts]);
  let number = 1;
  for (const label of pasted.nodes) {
    if (!here.texts.has(label)) continue;
    while (used.has(String(number))) number++;
    used.add(String(number));
    names.set(label, String(number));
  }
  const content = names.size === 0 ? slice.content : relabelled(slice.content, names);
  return new Slice(content, slice.openStart, slice.openEnd);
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
  });
}
