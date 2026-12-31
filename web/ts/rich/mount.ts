// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Plugin } from "@tiptap/pm/state";
import { Editor } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";
import { Decoration, DecorationSet } from "@tiptap/pm/view";
import { code } from "./codeview.ts";
import { formula, type Accepted, type View } from "./views.ts";
import { Drawer } from "./draw.ts";
import { colours, codeRuns, decorations, remap } from "./runs.ts";
import { footnotes } from "./footnotes.ts";
import { keys } from "./keys.ts";
import { triggers, words, typing, settleChanges } from "./rules.ts";
import type { Editing } from "./panels.ts";
import { toolbar } from "./toolbar.ts";
import { fileEvents } from "./files.ts";
import type { Mount, MountParts } from "./page.ts";
import { cleanPasted, pasteText, plainPaste } from "./paste.ts";
import { extensions } from "./schema.ts";

// The page's policy allows no style element made by a script.
// web/css/editor.css holds the rules Tiptap would add: check them
// against Tiptap's own when it moves.
const injectCSS = false;
const pasting = { clipboardTextParser: plainPaste, transformPastedHTML: cleanPasted };

/** Each post gets its own editor, including selection and undo history. */
export function mountOn(parts: MountParts): Mount {
  const { form, area } = parts;
  let editor: Editor | undefined;
  let change: ((doc: PMNode) => void) | undefined;
  const destroy = () => {
    editor?.destroy();
    editor = undefined;
    area.replaceChildren();
  };
  return {
    setDoc(doc, maths) {
      destroy();
      const content: unknown = doc.toJSON();
      if (content === null || typeof content !== "object")
        throw new TypeError("Expected a document");
      const schemes = form.dataset["richSchemes"]?.split(" ") ?? [];
      editor = new Editor({
        element: area,
        extensions: extensions(schemes),
        injectCSS,
        // Keep pasted Markdown literal while recognising web addresses.
        enablePasteRules: ["link"],
        enableContentCheck: true,
        content,
        editorProps: {
          ...pasting,
          handleDOMEvents: fileEvents(form),
          attributes: {
            role: "textbox",
            "aria-multiline": "true",
            "aria-label": area.getAttribute("aria-label") ?? "",
            "aria-describedby": area.getAttribute("aria-describedby") ?? "",
          },
        },
        onUpdate: () => {
          if (editor) change?.(editor.state.doc);
        },
      });
      connect(editor, parts, maths, schemes);
    },
    onChange(run) {
      change = run;
    },
    focus() {
      editor?.view.focus();
    },
    destroy,
  };
}

function connect(
  editor: Editing & Pick<Editor, "registerPlugin">,
  parts: MountParts,
  maths: boolean,
  schemes: readonly string[],
) {
  const { form } = parts;
  // The order matters. keys comes before the list and table keymaps,
  // which would take Tab first. words comes before settleChanges: a
  // word made into a tag is then settled in the same round, and words
  // leaves alone what settling changed. triggers comes after history,
  // whose event counts it follows. pasteText comes after every plugin
  // that handles a paste.
  editor.registerPlugin(keys(form), (key, plugins: readonly Plugin[]) => [
    key,
    typing(maths),
    words(form, () => editor.view.composing),
    settleChanges(form, maths),
    footnotes(form),
    drawings(parts, maths),
    ...plugins,
    triggers(),
    pasteText(),
  ]);
  toolbar(form, editor, maths, schemes);
  const row = form.querySelector("[data-rich-toolbar]");
  const hint = form.querySelector<HTMLElement>("[data-rich-maths-hint]");
  if (!maths && row && hint) {
    hint.hidden = false;
    row.setAttribute("aria-describedby", hint.id);
    editor.on("destroy", () => {
      hint.hidden = true;
      row.removeAttribute("aria-describedby");
    });
  }
}

/** Keep colours mapped across typing. Only the original nodes can
 * supply a first drawing, even after deletion, undo or a paste. */
function drawings({ form, browser, endpoint }: MountParts, maths: boolean) {
  const drawer = new Drawer(browser, endpoint);
  const opened = new WeakSet<PMNode>();
  // A change of marks recreates the view but preserves the immutable
  // attributes. Keep the last server result separate from those fields,
  // whose html still describes the source the editor opened.
  const saved = new WeakMap<PMNode["attrs"], Accepted>();
  let count = 0;
  const box = (node: PMNode, view: View, pos: () => number | undefined) => ({
    view,
    pos,
    data: form.dataset,
    drawer,
    key: String(count++),
    opened: opened.has(node),
    saved,
  });
  const math = (node: PMNode, view: View, pos: () => number | undefined) =>
    formula(node, box(node, view, pos));
  return new Plugin<DecorationSet>({
    key: colours,
    state: {
      init: (_: unknown, state) => {
        const initial: Decoration[] = [];
        state.doc.descendants((node, pos) => {
          if (node.type.name === "codeBlock") {
            const runs = codeRuns(String(node.attrs["html"]), node.textContent);
            for (const token of decorations(runs, pos + 1)) initial.push(token);
          }
          if (["codeBlock", "maths", "mathsBlock"].includes(node.type.name)) opened.add(node);
        });
        return DecorationSet.create(state.doc, initial);
      },
      apply: remap,
    },
    props: {
      nodeViews: {
        ...(maths ? { maths: math, mathsBlock: math } : {}),
        codeBlock: (node, view: View, pos) => code(node, box(node, view, pos)),
      },
      decorations(state) {
        return this.getState(state);
      },
    },
  });
}
