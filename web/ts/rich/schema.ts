// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Extension, getSchema, type Extensions } from "@tiptap/core";
import { clearNodes, constrain, setMark } from "./nodes/checks.ts";
import { customNodes } from "./nodes/custom.ts";
import { image, kit, table } from "./nodes/stock.ts";

// Each editor builds its own schema. Apply the same checks before
// Tiptap reads its initial document as for documents read on their own.
export function extensions(schemes: readonly string[]): Extensions {
  return [
    kit(schemes),
    image,
    ...table,
    ...customNodes,
    Extension.create({
      name: "documentChecks",
      addCommands: () => ({ setMark, clearNodes }),
      onBeforeCreate() {
        constrain(this.editor.schema);
      },
    }),
  ];
}

export const schema = constrain(getSchema(extensions([])));
