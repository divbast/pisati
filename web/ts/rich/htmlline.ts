// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Node as PMNode } from "@tiptap/pm/model";

// CommonMark HTML blocks that may interrupt a paragraph.
const blockTags = new Set(
  "address article aside base basefont blockquote body caption center col colgroup dd details dialog dir div dl dt fieldset figcaption figure footer form frame frameset h1 h2 h3 h4 h5 h6 head header hr html iframe legend li link main menu menuitem meta nav noframes ol optgroup option p param search section summary table tbody td tfoot th thead title tr track ul".split(
    " ",
  ),
);

// Whether a line that starts with this source starts an HTML block
// which may interrupt a paragraph.
function interrupts(html: string): boolean {
  if (/^<(?:!--|\?|![a-zA-Z]|!\[CDATA\[|(?:script|pre|style|textarea)(?=[\s>]|$))/iu.test(html))
    return true;
  const name = /^<\/?([a-zA-Z0-9]+)(?=[\s>]|\/>|$)/u.exec(html)?.[1];
  return name !== undefined && blockTags.has(name.toLowerCase());
}

export function opensHTML(parent: PMNode): boolean {
  const first = parent.firstChild;
  if (first?.type.name !== "htmlInline" || first.marks.length > 0) return false;
  // A complete open or closing tag alone on its line starts a type 7
  // HTML block, even for an inline element such as <br>.
  const html = first.textContent;
  if (parent.childCount === 1 && /^<\/?[a-zA-Z][a-zA-Z0-9-]*(?:[\t ][^<>\r\n]*)?\/?>$/u.test(html))
    return true;
  return interrupts(html);
}

// A line break before such HTML would end the paragraph there and leave
// its backslash in the text. A space keeps the line going.
export function unbroken(nodes: readonly PMNode[]): PMNode[] {
  return nodes.map((node, i) => {
    const next = nodes[i + 1];
    return node.type.name === "hardBreak" &&
      next?.type.name === "htmlInline" &&
      interrupts(next.textContent)
      ? node.type.schema.text(" ", node.marks)
      : node;
  });
}
