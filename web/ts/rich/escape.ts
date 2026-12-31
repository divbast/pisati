// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Mark, type Node as PMNode } from "@tiptap/pm/model";
import type { MarkdownSerializerState } from "prosemirror-markdown";
import { marking } from "./marking.ts";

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

/** A character as a reference, which starts and ends no Markdown. */
export function reference(ch: string): string {
  return ch === "" ? "" : "&#" + String(ch.codePointAt(0)) + ";";
}

export function textOf(
  state: Pick<MarkdownSerializerState, "esc">,
  node: PMNode,
  parent: PMNode,
  index: number,
  maths: boolean,
): string {
  const before = parent.maybeChild(index - 1);
  const start =
    parent.type.name === "paragraph" && (index === 0 || before?.type.name === "hardBreak");
  const text = node.textContent;
  const first = /^./u.exec(text)?.[0] ?? "";
  const last = /.$/u.exec(text)?.[0] ?? "";
  const edges = marking(parent);
  const left = edges.first[index] === true;
  const right = edges.last[index] === true;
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
  if (title === "") return url;
  // Without brackets, the title would be read as the address.
  return (
    (url === "" ? "<>" : url) +
    ' "' +
    title.replaceAll(/["\\]/gu, "\\$&").replaceAll(entity, "\\$&") +
    '"'
  );
}

// CommonMark's two autolinks. Goldmark shows any other text between
// angle brackets as it is, so that link is written with its address.
const uri = /^[a-z][a-z0-9+.-]{1,31}:[^\s<>]*$/iu;
const email =
  /^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$/u;

function cell(parent: PMNode): boolean {
  return parent.type.name === "tableCell" || parent.type.name === "tableHeader";
}

/** Whether a link is written between angle brackets, as its own address. */
export function auto(mark: Mark, parent: PMNode, index: number): boolean {
  const node = parent.child(index);
  if (
    mark.attrs["title"] !== "" ||
    !node.isText ||
    node.marks.at(-1) !== mark ||
    mark.isInSet(parent.maybeChild(index - 1)?.marks ?? []) ||
    mark.isInSet(parent.maybeChild(index + 1)?.marks ?? [])
  )
    return false;
  const text = node.textContent;
  const href = String(mark.attrs["href"]);
  // A backslash cannot escape the cell separator inside an autolink.
  if (text.includes("|") && cell(parent)) return false;
  return (href === text && uri.test(text)) || (href === "mailto:" + text && email.test(text));
}

export function inCell(parent: PMNode, value: string): string {
  return cell(parent) ? value.replaceAll("|", "\\|") : value;
}
