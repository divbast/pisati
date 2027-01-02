// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The server's richdoc.Version (internal/core/richdoc/doc.go). Raise the
// two together, with the table below and the server's json.go: a page
// whose script and server disagree stays on the plain editor.
export const docVersion = 1;

// Attributes shared with the server. Tiptap also keeps editing details
// such as the column width of a cell.
export const shape: Readonly<Record<string, readonly string[]>> = {
  doc: [],
  paragraph: [],
  heading: ["level"],
  blockquote: [],
  horizontalRule: [],
  bulletList: ["tight"],
  orderedList: ["start", "tight"],
  listItem: ["task"],
  codeBlock: ["info", "html"],
  table: [],
  tableRow: [],
  tableHeader: ["align"],
  tableCell: ["align"],
  footnoteText: ["label"],
  mathsBlock: ["tex", "html"],
  marker: ["kind"],
  htmlBlock: [],
  kept: [],
  text: [],
  hardBreak: [],
  image: ["src", "alt", "title"],
  footnoteMark: ["label"],
  maths: ["tex", "display", "html"],
  hashtag: ["text"],
  mention: ["text"],
  htmlInline: [],
  bold: [],
  italic: [],
  strike: [],
  link: ["href", "title"],
  code: [],
};

function object(value: unknown): value is Readonly<Record<string, unknown>> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

// Compare the document, leaving out editor attributes and rendered HTML.
export function canonical(json: unknown): unknown {
  if (Array.isArray(json)) return json.map((item: unknown) => canonical(item));
  if (!object(json)) return json;
  const result: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(json)) {
    if (key !== "attrs") result[key] = canonical(value);
  }
  const { type, attrs } = json;
  if (typeof type === "string" && Object.hasOwn(shape, type) && object(attrs)) {
    const names = shape[type] ?? [];
    if (names.length > 0) {
      result["attrs"] = Object.fromEntries(
        names.map((name) => [name, name === "html" ? "" : attrs[name]]),
      );
    }
  }
  return result;
}
