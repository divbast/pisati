// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Node, type Attribute } from "@tiptap/core";
import type { Node as PMNode, TagParseRule } from "@tiptap/pm/model";
import { oneExpression } from "../mathsrule.ts";

export interface NodeProps {
  readonly node: PMNode;
}

export const textAttribute = { default: "", validate: "string", rendered: false };
/** A drawing comes from the blog alone, never from a clipboard. */
export const drawn = { ...textAttribute, parseHTML: () => null };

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

const prefix = "data-rich-";

// A copy leaves the editor as HTML. Each value only the editor knows goes
// with it under its own name, and paste.ts lets exactly these names in.
function carried(
  name: string,
  attribute: Readonly<Attribute>,
  read: (value: string) => unknown,
): Attribute {
  return {
    ...attribute,
    rendered: true,
    renderHTML: (attrs: Readonly<Record<string, unknown>>) => ({
      [prefix + name]: String(attrs[name]),
    }),
    parseHTML(element: Pick<HTMLElement, "getAttribute">) {
      const value = element.getAttribute(prefix + name);
      return value === null ? null : read(value);
    },
  };
}

export function carriedText(name: string): Attribute {
  return carried(name, textAttribute, (value) => value);
}

export function carriedFlag(name: string, initial: boolean): Attribute {
  return carried(name, { default: initial, validate: "boolean" }, (value) => value === "true");
}

/** A value outside the choices reads as the first one. */
export function carriedChoice(
  name: string,
  first: string,
  ...others: readonly string[]
): Attribute {
  return carried(name, choice(first, ...others), (value) =>
    others.includes(value) ? value : first,
  );
}

interface Drawn {
  readonly node: PMNode;
  readonly HTMLAttributes: Readonly<Record<string, unknown>>;
}

// Above the stock rules, so that a pre or code of the editor's own is
// not read as a code block or as the code mark.
function own(tag: string, name: string, more: Readonly<Partial<TagParseRule>> = {}) {
  return [{ tag: `${tag}[${prefix}node="${name}"]`, priority: 60, ...more }];
}

function named(name: string, attributes: Drawn["HTMLAttributes"] = {}) {
  return { [prefix + "node"]: name, ...attributes };
}

// HTML source belongs to the text content, never to the element itself.
function source(name: string, group: string, inline = false): Node {
  const tag = inline ? "code" : "pre";
  return Node.create({
    name,
    group,
    inline,
    content: "text*",
    marks: "",
    code: true,
    // A block pasted alone stays the block it was.
    defining: !inline,
    parseHTML: () => own(tag, name, { preserveWhitespace: "full" }),
    renderHTML: () => [tag, named(name), 0],
  });
}

function literal(name: string, attribute: string, before = ""): Node {
  return Node.create({
    name,
    group: "inline",
    inline: true,
    addAttributes: () => ({ [attribute]: carriedText(attribute) }),
    parseHTML: () => own("span", name),
    renderHTML: ({ node, HTMLAttributes }: Drawn) => [
      "span",
      named(name, HTMLAttributes),
      before + String(node.attrs[attribute]),
    ],
  });
}

function form(inline: boolean, display: boolean) {
  if (!inline) return "block";
  return display ? "display" : "inline";
}

// TeX from a clipboard that is not one formula stays the text it is. A
// formula of several lines is one the blog may read, so its lines are
// judged as one. An empty line ends a formula inside the text: a maths
// block is written between fences, which hold any TeX.
function pastable(tex: string, kind: "inline" | "display" | "block"): boolean {
  if (kind === "block") return true;
  const lines = tex.replaceAll("\r\n", "\n");
  return !/\n\s*\n/u.test(lines) && oneExpression(lines.replaceAll("\n", " "), kind, false);
}

function maths(name: string, inline: boolean): Node {
  const tag = inline ? "span" : "div";
  return Node.create({
    name,
    inline,
    group: inline ? "inline" : "block",
    addAttributes: () => ({
      tex: carriedText("tex"),
      html: drawn,
      ...(inline ? { display: carriedFlag("display", false) } : {}),
    }),
    parseHTML: () =>
      own(tag, name, {
        getAttrs: (element: Pick<HTMLElement, "getAttribute">) =>
          pastable(
            element.getAttribute(prefix + "tex") ?? "",
            form(inline, element.getAttribute(prefix + "display") === "true"),
          ) && null,
      }),
    renderHTML: ({ node, HTMLAttributes }: Drawn) => [
      tag,
      named(name, HTMLAttributes),
      String(node.attrs["tex"]),
    ],
  });
}

export const customNodes = [
  Node.create({
    name: "footnoteText",
    group: "block",
    content: "block+",
    defining: true,
    addAttributes: () => ({ label: carriedText("label") }),
    parseHTML: () => own("div", "footnoteText"),
    renderHTML: ({ HTMLAttributes }: Drawn) => ["div", named("footnoteText", HTMLAttributes), 0],
  }),
  Node.create({
    name: "marker",
    addAttributes: () => ({ kind: carriedChoice("kind", "more", "nosig", "emailsub") }),
    parseHTML: () => own("div", "marker"),
    renderHTML: ({ node, HTMLAttributes }: Drawn) => [
      "div",
      named("marker", HTMLAttributes),
      String(node.attrs["kind"]),
    ],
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
