// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { PluginKey, type EditorState, type Transaction } from "@tiptap/pm/state";
import { Decoration, DecorationSet } from "@tiptap/pm/view";
import type { Drawn } from "./draw.ts";

export interface Run {
  readonly from: number;
  readonly to: number;
  readonly classes: string;
}

// Only Chroma token types, never line wrappers or arbitrary page classes.
const tokens = new Set(
  (
    "w err x k kc kd kn kp kr kt n na nb bp nc no nd ni ne nf fm py nl nn nx nt nv vc vg vi vm " +
    "l ld s sa sb sc dl sd s2 se sh si sx sr s1 ss m mb mf mh mi il mo o ow or p " +
    "c ch cm cp cpf c1 cs g gd ge gr gh gi go gp gs gu gt gl"
  ).split(" "),
);

/** Read only offsets and token names from the inert fragment. The
 * document omits the final line break that closed a fenced block. */
export function codeRuns(html: string, text: string): readonly Run[] {
  if (!html || !text) return [];
  const template = document.createElement("template");
  template.innerHTML = html;
  const code = template.content.querySelector("pre.chroma > code");
  if (!code || (code.textContent !== text && code.textContent !== text + "\n")) return [];
  const walker = document.createTreeWalker(code, NodeFilter.SHOW_TEXT);
  const runs: Run[] = [];
  let from = 0;
  for (let child = walker.nextNode(); child; child = walker.nextNode()) {
    const to = Math.min(text.length, from + (child.textContent?.length ?? 0));
    const parent = child.parentElement;
    const classes =
      parent?.localName === "span" && tokens.has(parent.className) ? parent.className : "";
    if (to > from) runs.push({ from, to, classes });
    from = to;
  }
  return runs;
}

export const colours = new PluginKey<DecorationSet>("colours");

export function decorations(runs: readonly Run[], start: number) {
  return runs.flatMap(({ from, to, classes }) =>
    classes ? [Decoration.inline(start + from, start + to, { class: classes })] : [],
  );
}

export function remap(tr: Transaction, old: unknown) {
  const result: unknown = tr.getMeta(colours);
  if (result instanceof DecorationSet) return result;
  if (!(old instanceof DecorationSet)) return DecorationSet.empty;
  if (!tr.docChanged) return old;
  const mapped = old.map(tr.mapping, tr.doc, {});
  return mapped.remove(
    mapped.find().filter((run) => tr.doc.resolve(run.from).parent.type.name !== "codeBlock"),
  );
}

export function recolour(state: EditorState, start: number, source: string, answer: Drawn) {
  const old = colours.getState(state);
  if (!old || answer.state === "failed" || answer.state === "not-one") return null;
  const runs = answer.state === "plain" ? [] : codeRuns(answer.html, source);
  if (answer.state === "drawn" && source && runs.length === 0) return null;
  const next = old
    .remove(old.find(start, start + source.length, () => true))
    .add(state.doc, decorations(runs, start));
  return state.tr.setMeta(colours, next).setMeta("addToHistory", false);
}
