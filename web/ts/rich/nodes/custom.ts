// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Node, type Attribute } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";

export interface NodeProps {
  readonly node: PMNode;
}

export const textAttribute = { default: "", validate: "string", rendered: false };

export function choice(first: string | number, ...others: readonly (string | number)[]): Attribute {
  return {
    default: first,
    rendered: false,
    validate(value: unknown) {
      if (value !== first && !others.some((other) => other === value))
        throw new RangeError("Unknown attribute value");
    },
  };
}

// HTML source belongs to the text content, never to the element itself.
function source(name: string, group: string, inline = false): Node {
  return Node.create({
    name,
    group,
    inline,
    content: "text*",
    marks: "",
    code: true,
    renderHTML: () => [inline ? "code" : "pre", 0],
  });
}

function literal(name: string, attribute: string, prefix = ""): Node {
  return Node.create({
    name,
    group: "inline",
    inline: true,
    addAttributes: () => ({ [attribute]: textAttribute }),
    renderHTML: ({ node }: NodeProps) => ["span", prefix + String(node.attrs[attribute])],
  });
}

function maths(name: string, inline: boolean): Node {
  return Node.create({
    name,
    inline,
    group: inline ? "inline" : "block",
    addAttributes: () => ({
      tex: textAttribute,
      html: textAttribute,
      ...(inline ? { display: { default: false, validate: "boolean", rendered: false } } : {}),
    }),
    renderHTML: ({ node }: NodeProps) => [inline ? "span" : "div", String(node.attrs["tex"])],
  });
}

export const customNodes = [
  Node.create({
    name: "footnoteText",
    group: "block",
    content: "block+",
    addAttributes: () => ({ label: textAttribute }),
    renderHTML: () => ["div", 0],
  }),
  Node.create({
    name: "marker",
    addAttributes: () => ({ kind: choice("more", "nosig", "emailsub") }),
    renderHTML: ({ node }: NodeProps) => ["div", String(node.attrs["kind"])],
  }),
  source("htmlBlock", "block"),
  source("kept", ""),
  source("htmlInline", "inline", true),
  literal("hashtag", "text", "#"),
  literal("mention", "text"),
  literal("footnoteMark", "label"),
  maths("maths", true),
  maths("mathsBlock", false),
];
