// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Editor } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";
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
    setDoc(doc) {
      destroy();
      const content: unknown = doc.toJSON();
      if (content === null || typeof content !== "object")
        throw new TypeError("Expected a document");
      editor = new Editor({
        element: area,
        extensions: extensions(form.dataset["richSchemes"]?.split(" ") ?? []),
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
