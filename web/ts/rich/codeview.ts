// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Node as PMNode } from "@tiptap/pm/model";
import type { NodeView } from "@tiptap/pm/view";
import type { Drawn } from "./draw.ts";
import { exitKey } from "./keys.ts";
import { recolour } from "./runs.ts";
import { label, message, type Box, type View } from "./views.ts";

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
