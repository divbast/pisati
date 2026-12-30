// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Plugin } from "@tiptap/pm/state";
import { Editor } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";
import { footnotes } from "./footnotes.ts";
import { keys } from "./keys.ts";
import { triggers, words, typing, settleChanges } from "./rules.ts";
import type { Editing } from "./panels.ts";
import { toolbar } from "./toolbar.ts";
import type { Mount, MountParts } from "./page.ts";
import { extensions } from "./schema.ts";

/** Each post gets its own editor, including selection and undo history. */
export function mountOn({ form, area }: MountParts): Mount {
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
        injectCSS: false,
        enableContentCheck: true,
        content,
        editorProps: {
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
      connect(editor, form, maths, schemes);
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
  form: HTMLFormElement,
  maths: boolean,
  schemes: readonly string[],
) {
  editor.registerPlugin(keys(form), (key, plugins: readonly Plugin[]) => [
    key,
    typing(maths),
    words(form, () => editor.view.composing),
    settleChanges(form, maths),
    footnotes(form),
    ...plugins,
    triggers(),
  ]);
  toolbar(form, editor, maths, schemes);
}
