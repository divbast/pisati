// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { commands, type RawCommands } from "@tiptap/core";
import type { Fragment, MarkType, Node as PMNode, Schema } from "@tiptap/pm/model";

function allowsMark(node: PMNode, name: string): boolean {
  if (name === "code") return node.isText;
  if (name === "link") return node.type.name !== "hashtag" && node.type.name !== "mention";
  return true;
}

function validMarks(node: PMNode): boolean {
  return node.marks.every((mark) => allowsMark(node, mark.type.name));
}

// The stock commands check the parent alone. Refuse the entire selection
// before a chained command can add a mark to part of it and then throw.
export const setMark: RawCommands["setMark"] =
  (type: string | MarkType, attrs?: Readonly<Record<string, unknown>>) => (props) => {
    const name = typeof type === "string" ? type : type.name;
    if (name === "code" || name === "link") {
      const { doc, selection } = props.tr;
      for (const { $from, $to } of selection.ranges) {
        let allowed = true;
        doc.nodesBetween($from.pos, $to.pos, (node) => {
          if (node.isInline && !allowsMark(node, name)) allowed = false;
          return allowed;
        });
        if (!allowed) return false;
      }
    }
    return commands.setMark(type, attrs)(props);
  };

function validRows(content: Fragment): boolean {
  return content.content.every(
    (row, index) => row.firstChild?.type.name === (index === 0 ? "tableHeader" : "tableCell"),
  );
}

// ProseMirror's marks expression applies to every child alike. Its
// content expressions cannot distinguish two rows by the cells in them
// either. Narrow the parent types' checks on this schema alone.
export function constrain(schema: Schema): Schema {
  for (const name of ["paragraph", "heading", "tableHeader", "tableCell", "table"]) {
    const type = schema.nodes[name];
    if (type === undefined) throw new RangeError(`Missing node ${name}`);
    const valid = type.validContent.bind(type);
    type.validContent = (content: Fragment) =>
      valid(content) && (name === "table" ? validRows(content) : content.content.every(validMarks));
  }
  return schema;
}
