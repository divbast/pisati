// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Fragment, Node as PMNode, Schema } from "@tiptap/pm/model";

function validMarks(node: PMNode): boolean {
  return node.marks.every((mark) => {
    if (mark.type.name === "code") return node.isText;
    if (mark.type.name === "link")
      return node.type.name !== "hashtag" && node.type.name !== "mention";
    return true;
  });
}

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
