// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Fragment, type Mark, type Node as PMNode } from "@tiptap/pm/model";
import { token, readable, plainToken } from "./atoms.ts";
import { emphasis, marking, ordered } from "./marking.ts";
import { opensHTML, unbroken } from "./htmlline.ts";
import { headed } from "./nodes/checks.ts";
import { barePipe } from "./mathsrule.ts";
import { needsBlank, write } from "./write.ts";

const lines = new Set(["paragraph", "heading", "tableHeader", "tableCell"]);

function carries(node: PMNode, name: string): boolean {
  return node.marks.some((mark) => mark.type.name === name);
}

function singleLine(source: string): string {
  return source.replaceAll(/[\r\n]+/gu, " ");
}

// HTML is kept as its source, and a cell's source escapes each pipe.
function flatten(node: PMNode, parent: PMNode): PMNode {
  const { schema } = node.type;
  if (node.isText) return schema.text(singleLine(node.textContent), node.marks);
  if (parent.type.name === "paragraph") return node;
  if (node.type.name === "htmlInline" && node.childCount > 0) {
    const line = singleLine(node.textContent);
    const source = parent.type.name === "heading" ? line : line.replaceAll(/(?<!\\)\|/gu, "\\|");
    return node.copy(Fragment.from(schema.text(source)));
  }
  if (node.type.name === "maths") {
    const tex = singleLine(String(node.attrs["tex"]));
    if (tex !== node.attrs["tex"])
      return node.type.create({ ...node.attrs, tex, html: "" }, null, node.marks);
  }
  return node;
}

function without(node: PMNode, marks: readonly Mark[]): PMNode {
  return node.mark(node.marks.filter((mark) => !mark.isInSet(marks)));
}

function loosened(node: PMNode, opened: readonly Mark[], closed: readonly Mark[]): PMNode[] {
  if (node.type.name === "hardBreak") return [without(node, [...opened, ...closed])];
  if (!node.isText || carries(node, "code")) return [node];
  const text = node.textContent;
  const lead = opened.length > 0 ? (/^\p{White_Space}+/u.exec(text)?.[0].length ?? 0) : 0;
  if (lead === text.length) return [without(node, [...opened, ...closed])];
  const trail = closed.length > 0 ? (/\p{White_Space}+$/u.exec(text)?.[0].length ?? 0) : 0;
  const end = text.length - trail;
  const result = end > lead ? [node.cut(lead, end)] : [];
  if (lead > 0) result.unshift(without(node.cut(0, lead), opened));
  if (trail > 0) result.push(without(node.cut(end), closed));
  return result;
}

// White space beside a delimiter keeps it from opening or closing. It
// loses every emphasis mark written next to it, also one which a
// crossing run closes and opens again. That can leave a delimiter
// beside the next white space, so repeat until none moves.
function expel(parent: PMNode): PMNode {
  let line = parent;
  for (;;) {
    const { closed, opened } = marking(ordered(line));
    const nodes = line.content.content.flatMap((node, i) =>
      loosened(
        node,
        (opened[i] ?? []).filter((mark) => emphasis(mark)),
        (closed[i + 1] ?? []).filter((mark) => emphasis(mark)),
      ),
    );
    const next = line.copy(Fragment.fromArray(nodes));
    if (next.eq(line)) return line;
    line = next;
  }
}

function trim(nodes: readonly PMNode[], left: boolean): PMNode[] {
  const result: PMNode[] = [];
  let edge = true;
  for (const node of nodes) {
    if (edge && node.isText && !carries(node, "code") && !carries(node, "link")) {
      const text = node.textContent.replace(left ? /^[ \t]+/u : /[ \t]+$/u, "");
      if (text === "") continue;
      result.push(node.type.schema.text(text, node.marks));
    } else if (left || result.length > 0 || node.type.name !== "hardBreak") {
      result.push(node);
    }
    edge = node.type.name === "hardBreak";
  }
  return result;
}

function edges(parent: PMNode): PMNode[] {
  const plain = expel(parent).content.content.map((node) => flatten(node, parent));
  return trim(trim(plain, true).toReversed(), false).toReversed();
}

// Token positions in the block survive moving white space and trimming
// edges, even when the corresponding text node indices change.
function tokens(parent: PMNode, rest: boolean): readonly PMNode[] {
  if (!parent.content.content.some((node) => token(node))) return parent.content.content;
  // An unfilled mention has no text at all. ProseMirror cannot
  // represent it with a text node.
  const nodes = parent.content.content.filter(
    (node) => node.type.name !== "mention" || node.attrs["text"] !== "",
  );
  const visible = rest ? [...nodes] : edges(parent.copy(Fragment.fromArray(nodes)));
  const keep: boolean[] = [];
  for (const [i, node] of visible.entries()) {
    if (!token(node)) continue;
    // A fragment joins texts that share their marks, so the token's
    // place in the line is found by where it starts, not by i.
    const line = parent.copy(Fragment.fromArray(visible));
    const start = visible.slice(0, i).reduce((size, before) => size + before.nodeSize, 0);
    const ok = readable(line, line.resolve(start).index());
    keep.push(ok);
    if (!ok) visible[i] = plainToken(node);
  }
  let i = 0;
  return nodes.map((node) => (token(node) && keep[i++] === false ? plainToken(node) : node));
}

function formula(node: PMNode, maths: boolean, cell: boolean): PMNode {
  if (node.type.name !== "maths") return node;
  const tex = String(node.attrs["tex"]);
  if (maths && (!cell || !barePipe(tex))) return node;
  const dollar = node.attrs["display"] === true ? "$$" : "$";
  return node.type.schema.text(dollar + tex + dollar, node.marks);
}

function references(doc: PMNode): Pick<ReadonlySet<string>, "has"> {
  const labels = new Set<string>();
  doc.descendants((node) => {
    if (node.type.name === "footnoteText") labels.add(String(node.attrs["label"]));
    if (node.type.name === "kept") {
      for (const match of node.textContent.matchAll(/\[\^([^\]\r\n]+)\]:/gu))
        labels.add(String(match[1]));
    }
    return !node.inlineContent;
  });
  return labels;
}

function restLine(parent: PMNode, labels: Pick<ReadonlySet<string>, "has">): PMNode {
  const content = edges(parent)
    .filter((node) => !blank(node))
    .map((node) => {
      if (node.type.name !== "footnoteMark") return node;
      const label = String(node.attrs["label"]);
      return labels.has(label) ? node : node.type.schema.text("[^" + label + "]", node.marks);
    });
  return parent.copy(Fragment.fromArray(content));
}

function blank(node: PMNode): boolean {
  return (
    (node.type.name === "maths" || node.type.name === "mathsBlock") &&
    !/\P{White_Space}/u.test(String(node.attrs["tex"]))
  );
}

function inline(parent: PMNode, maths: boolean, rest: boolean): PMNode {
  const cell = parent.type.name === "tableHeader" || parent.type.name === "tableCell";
  const nodes = tokens(parent, rest).map((node) => formula(node, maths, cell));
  if (parent.type.name !== "paragraph") return parent.copy(Fragment.fromArray(nodes));
  const result = parent.copy(Fragment.fromArray(unbroken(nodes)));
  if (!opensHTML(result)) return result;
  const { schema } = parent.type;
  const source = write(schema.node("doc", null, result), maths);
  return schema.node("htmlBlock", null, schema.text(source));
}

function list(node: PMNode, rest: boolean): PMNode {
  // Goldmark replaces a table's paragraph without carrying over
  // its blank-line flag. A separator before a table cannot loosen a list.
  const single =
    node.childCount === 1 &&
    node
      .child(0)
      .content.content.every((child, index) => index === 0 || child.type.name === "table");
  const tight =
    single ||
    (node.attrs["tight"] === true &&
      !node.content.content.some((item) =>
        item.content.content.some((after, index) => {
          if (index === 0 || after.type.name === "table") return false;
          const before = item.child(index - 1);
          // A new nested item is about to get its first word.
          if (
            !rest &&
            before.type.name === "paragraph" &&
            (after.type.name === "bulletList" ||
              (after.type.name === "orderedList" && after.attrs["start"] === 1))
          )
            return false;
          return needsBlank(before, after);
        }),
      ));
  return node.type.create({ ...node.attrs, tight }, node.content);
}

function adjust(node: PMNode, maths: boolean, rest: boolean): PMNode {
  const { schema } = node.type;
  switch (node.type.name) {
    case "codeBlock":
      // Goldmark trims ASCII spaces, tabs and line endings from fence info.
      if (maths && /^[ \t\r\n]*math[ \t\r\n]*$/u.test(String(node.attrs["info"])))
        return schema.node("mathsBlock", { tex: node.textContent });
      break;
    case "mathsBlock": {
      const tex = String(node.attrs["tex"]);
      if (!maths)
        return schema.node(
          "codeBlock",
          { info: "math" },
          tex === "" ? undefined : schema.text(tex),
        );
      break;
    }
    case "bulletList":
    case "orderedList":
      return list(node, rest);
    case "table":
      return headed(node);
    case "listItem":
      if (node.firstChild?.type.name !== "paragraph")
        return node.type.create({ ...node.attrs, task: "" }, node.content);
      break;
  }
  return node;
}

function listed(node: PMNode): boolean {
  return node.type.name === "bulletList" || node.type.name === "orderedList";
}

function emptyItem(item: PMNode): boolean {
  const only = item.childCount === 1 ? item.firstChild : null;
  return item.attrs["task"] === "" && only?.type.name === "paragraph" && only.childCount === 0;
}

// Goldmark ends every open list after an empty item and a blank line, so
// a block that follows the list in the same item would leave that item.
// Drop the empty item, also at the end of a list nested in the last one.
function ended(node: PMNode): PMNode[] {
  const last = node.lastChild;
  if (last === null) return [node];
  const before = node.content.content.slice(0, -1);
  if (emptyItem(last)) return before.length > 0 ? [node.copy(Fragment.fromArray(before))] : [];
  const inner = last.lastChild;
  if (inner === null || !listed(inner)) return [node];
  const blocks = [...last.content.content.slice(0, -1), ...ended(inner)];
  return [node.copy(Fragment.fromArray([...before, last.copy(Fragment.fromArray(blocks))]))];
}

// Trim before testing sibling counts. A container always retains
// one paragraph when everything inside has disappeared.
function clean(node: PMNode, labels: Pick<ReadonlySet<string>, "has">): PMNode {
  if (lines.has(node.type.name)) return restLine(node, labels);
  if (node.inlineContent || node.isLeaf) return node;
  const children = node.content.content
    .filter((child) => !blank(child))
    .map((child) => clean(child, labels))
    .filter((child) => child.type.name !== "paragraph" || child.childCount > 0);
  if (children.length === 0) children.push(node.type.schema.node("paragraph"));
  if (node.type.name !== "listItem") return node.copy(Fragment.fromArray(children));
  const blocks = children.flatMap((child, i) =>
    i + 1 < children.length && listed(child) ? ended(child) : [child],
  );
  return node.copy(Fragment.fromArray(blocks));
}

function settle(node: PMNode, maths: boolean, rest: boolean): PMNode {
  if (lines.has(node.type.name)) return inline(node, maths, rest);
  if (node.inlineContent || node.isLeaf) return adjust(node, maths, rest);
  const children = node.content.content.map((child) => settle(child, maths, rest));
  return adjust(node.copy(Fragment.fromArray(children)), maths, rest);
}

function fixed(doc: PMNode, maths: boolean, rest: boolean): PMNode {
  let current = doc;
  for (;;) {
    const base = rest ? clean(current, references(current)) : current;
    const next = settle(base, maths, rest);
    if (next.eq(current)) return current;
    current = next;
  }
}

/** Keep editing spaces and empty paragraphs while settling unsupported structures. */
export function settled(doc: PMNode, maths: boolean): PMNode {
  return fixed(doc, maths, false);
}

/** Return the document as Markdown can preserve it on save. */
export function atRest(doc: PMNode, maths: boolean): PMNode {
  return fixed(doc, maths, true);
}
