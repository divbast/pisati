// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { commands, type RawCommands } from "@tiptap/core";
import { Fragment, type MarkType, type Node as PMNode, type Schema } from "@tiptap/pm/model";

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

// A cell holds text directly, so the stock command takes it for a
// paragraph to reset and throws. Every stock block shortcut that cannot
// apply as it is goes through here: in a table, none does anything.
export const clearNodes: RawCommands["clearNodes"] = () => (props) => {
  const { doc, selection } = props.tr;
  let table = false;
  doc.nodesBetween(selection.from, selection.to, (node) => {
    table ||= node.type.name === "table";
    return !table;
  });
  return !table && commands.clearNodes()(props);
};

function validRows(content: Fragment): boolean {
  return content.content.every(
    (row, index) => row.firstChild?.type.name === (index === 0 ? "tableHeader" : "tableCell"),
  );
}

/** Give a table one header row, the first. A paste can bring any other. */
export function headed(table: PMNode): PMNode {
  const { tableHeader, tableCell } = table.type.schema.nodes;
  const rows = table.content.content.map((row, index) => {
    const type = index === 0 ? tableHeader : tableCell;
    if (type === undefined || row.content.content.every((cell) => cell.type === type)) return row;
    const cells = row.content.content.map((cell) => type.create(cell.attrs, cell.content));
    return row.copy(Fragment.fromArray(cells));
  });
  return validRows(table.content) ? table : table.copy(Fragment.fromArray(rows));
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
