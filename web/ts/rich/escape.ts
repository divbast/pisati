// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Fragment, Mark, type Node as PMNode } from "@tiptap/pm/model";
import type { MarkdownSerializer, MarkdownSerializerState } from "prosemirror-markdown";

// Sort by start first, then stably by descending end. This keeps the
// earlier opening mark outside when both runs end together, and keeps
// schema order for identical intervals. Two passes avoid rescanning runs.
export function ordered(parent: PMNode): PMNode {
  const starts = new Map<string, number>();
  const nodes = parent.content.content.map((child, i) => {
    const previous = parent.maybeChild(i - 1);
    for (const mark of child.marks) {
      if (previous === null || !mark.isInSet(previous.marks)) starts.set(mark.type.name, i);
    }
    const start = (mark: Mark) => starts.get(mark.type.name) ?? i;
    return child.mark(child.marks.toSorted((a, b) => start(a) - start(b)));
  });
  const ends = new Map<string, number>();
  for (let i = nodes.length - 1; i >= 0; i--) {
    const child = nodes[i];
    if (child === undefined) continue;
    const next = parent.maybeChild(i + 1);
    for (const mark of child.marks) {
      if (next === null || !mark.isInSet(next.marks)) ends.set(mark.type.name, i);
    }
    const end = (mark: Mark) => (mark.type.name === "code" ? -1 : (ends.get(mark.type.name) ?? i));
    nodes[i] = child.mark(child.marks.toSorted((a, b) => end(b) - end(a)));
  }
  return parent.copy(Fragment.fromArray(nodes));
}

// CommonMark punctuation also includes Unicode symbols.
const punctuation = /[\p{P}\p{S}]/u;
const word = /[^\p{P}\p{S}\p{White_Space}]/u;
const emphasis = new Set(["bold", "italic", "strike"]);

// A link, code span or atom also begins and ends with punctuation.
export function punctuationEdge(node: PMNode, neighbour: PMNode, start: boolean): boolean {
  if (!node.marks.some((mark) => emphasis.has(mark.type.name) && !mark.isInSet(neighbour.marks)))
    return false;
  if (
    !node.isText ||
    node.marks.some(
      (mark) =>
        (mark.type.name === "link" || mark.type.name === "code") && !mark.isInSet(neighbour.marks),
    )
  )
    return true;
  const edge = start ? /^./u.exec(node.textContent) : /.$/u.exec(node.textContent);
  return punctuation.test(edge?.[0] ?? "");
}

const entity = /&(?=#(?:[0-9]{1,7}|[xX][a-fA-F0-9]{1,6});|[a-zA-Z][a-zA-Z0-9]+;)/gu;

// Escape the dialect's openers only after the serializer has protected
// ordinary Markdown, so those extra backslashes aren't doubled.
export function literal(
  state: Pick<MarkdownSerializerState, "esc">,
  text: string,
  maths: boolean,
  start = false,
): string {
  let escaped = state
    .esc(text)
    .replaceAll(entity, "\\$&")
    .replaceAll(/<(?=[a-zA-Z/!?])|[#@]/gu, "\\$&")
    .replaceAll(
      /(\b(?:https?|ftp)):(?=\/\/)|(\bwww)\./giu,
      (match) => match.slice(0, -1) + "\\" + match.slice(-1),
    );
  if (maths) escaped = escaped.replaceAll("$", "\\$");
  if (!start) return escaped;
  return escaped
    .replace(/^[+>=]|^-(?!-)|^-(?=[- \t|:]*$)|^(?=[|:])(?=[|: \t-]*-)[|:]/u, "\\$&")
    .replace(/^(\d+)([.)])(?=\s|$)/u, "$1\\$2");
}

function reference(ch: string): string {
  return "&#" + String(ch.codePointAt(0)) + ";";
}

// Mixable marks keep the earlier run outside until it ends. A crossing
// then closes both and reopens one. Change delimiter there to avoid
// joining all three markers into a single run of asterisks.
export function emphasisMarks() {
  let after: { parent: PMNode; index: number } | undefined;
  function run(stars: string): MarkdownSerializer["marks"][string] {
    let delimiter = stars;
    return {
      mixable: true,
      open(_state: unknown, mark, parent, index) {
        delimiter = mark.isInSet(parent.maybeChild(index - 1)?.marks ?? [])
          ? "_".repeat(stars.length)
          : stars;
        return delimiter;
      },
      close(_state: unknown, _mark, parent, index) {
        // An underscore cannot close within a word.
        if (delimiter !== stars) after = { parent, index };
        return delimiter;
      },
    };
  }
  return {
    bold: run("**"),
    italic: run("*"),
    afterUnderscore: (parent: PMNode, index: number) =>
      after?.parent === parent && after.index === index,
  };
}

// Backticks and dollars are valid in an email local part. A reference
// ends the preceding text before goldmark can link across the delimiter.
function mailbox(node: PMNode): boolean {
  if (node.type.name === "maths") return String(node.attrs["tex"]).includes("@");
  return node.marks.some((mark) => mark.type.name === "code") && node.textContent.includes("@");
}

export function textOf(
  state: Pick<MarkdownSerializerState, "esc">,
  node: PMNode,
  parent: PMNode,
  index: number,
  maths: boolean,
  afterUnderscore: boolean,
): string {
  const before = parent.maybeChild(index - 1);
  const after = parent.maybeChild(index + 1);
  const start =
    parent.type.name === "paragraph" && (index === 0 || before?.type.name === "hardBreak");
  const text = node.textContent;
  const first = /^./u.exec(text)?.[0] ?? "";
  const last = /.$/u.exec(text)?.[0] ?? "";
  // Punctuation on the inside edge needs punctuation or space on
  // the outside. A reference supplies punctuation without adding space.
  const left =
    before !== null &&
    ((before.type.name === "maths" && /\d/u.test(first)) ||
      (word.test(first) && (afterUnderscore || punctuationEdge(before, node, false))));
  const right =
    after !== null &&
    ((word.test(last) && punctuationEdge(after, node, true)) ||
      (/\S/u.test(last) && mailbox(after)));
  if (left && first === text) return reference(first);
  const body = text.slice(left ? first.length : 0, right ? -last.length : undefined);
  let escaped = literal(state, body, maths, start);
  if (index === 1 && before?.type.name === "footnoteMark") escaped = escaped.replace(/^:/u, "\\:");
  // A period followed by a label could extend a mention's host.
  if (before?.type.name === "mention" && Mark.sameSet(before.marks, node.marks))
    escaped = escaped.replace(/^\.(?=[a-zA-Z0-9])/u, "\\.");
  return (left ? reference(first) : "") + escaped + (right ? reference(last) : "");
}

function balanced(address: string): boolean {
  let depth = 0;
  for (const c of address) {
    if (c === "(") depth++;
    if (c === ")") depth--;
    if (depth < 0) return false;
  }
  return depth === 0;
}

export function destination(address: string, title: string): string {
  const escaped = address.replaceAll(/[\\<>]/gu, "\\$&").replaceAll(entity, "\\$&");
  const url = /[\s<>]/u.test(address) || !balanced(address) ? "<" + escaped + ">" : escaped;
  return title === ""
    ? url
    : url + ' "' + title.replaceAll(/["\\]/gu, "\\$&").replaceAll(entity, "\\$&") + '"';
}
