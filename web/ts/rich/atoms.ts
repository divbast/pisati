// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Mark, type Node as PMNode } from "@tiptap/pm/model";
import { emphasis, letter } from "./marking.ts";

// Keep these boundaries and the rune count in sync with render's
// hashtagParser, mentionParser and MaxTagRunes.
const maxTagRunes = 100;
const tagRune = /[\p{L}\p{M}\p{Nd}_]/u;

function opens(prev: string): boolean {
  return prev === "" || /[\p{White_Space}([{"'“‘«「（]/u.test(prev);
}

/** Whether the renderer would read exactly this tag, without its #. */
export function isTagHere(prev: string, text: string, next: string): boolean {
  return (
    opens(prev) &&
    !tagRune.test(next) &&
    text.length <= maxTagRunes * 2 &&
    /^[\p{L}\p{M}\p{Nd}_]+$/u.test(text) &&
    /\p{L}/u.test(text) &&
    Array.from(text).length <= maxTagRunes
  );
}

/** Whether the renderer would read this whole mention at these boundaries. */
export function isMentionHere(prev: string, text: string, next: string): boolean {
  if (!opens(prev) || /[A-Za-z0-9_@-]/u.test(next)) return false;
  const hostStart = text.indexOf("@", 1);
  if (hostStart < 0 || !/^@[A-Za-z0-9_]+(?:[.-][A-Za-z0-9_]+)*$/u.test(text.slice(0, hostStart)))
    return false;
  const labels = text.slice(hostStart + 1).split(".");
  return (
    labels.length >= 2 &&
    labels.every((label) => /^[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?$/u.test(label))
  );
}

/** Return the tag ending here, without its #. */
export function tagAt(typed: string, next: string): string | undefined {
  const start = typed.lastIndexOf("#");
  if (start < 0) return undefined;
  const text = typed.slice(start + 1);
  return isTagHere(typed[start - 1] ?? "", text, next) ? text : undefined;
}

/** Return the mention ending here, including both @ signs. */
export function mentionAt(typed: string, next: string): string | undefined {
  const host = typed.lastIndexOf("@");
  if (host <= 0) return undefined;
  const start = typed.lastIndexOf("@", host - 1);
  if (start < 0) return undefined;
  const text = typed.slice(start);
  return isMentionHere(typed[start - 1] ?? "", text, next) ? text : undefined;
}

function boundary(node: PMNode, other: PMNode | undefined, previous: boolean): string {
  if (!Mark.sameSet(node.marks, other?.marks ?? [])) return "*";
  if (other === undefined || other.type.name === "hardBreak") return "";
  if (other.isText) return (previous ? /.$/u : /^./u).exec(other.textContent)?.[0] ?? "";
  if (previous) return "*";
  switch (other.type.name) {
    case "hashtag":
      return "#";
    case "mention":
      return "@";
    case "maths":
      return "$";
    case "image":
      return "!";
    case "footnoteMark":
      return "[";
    case "htmlInline":
      return "<";
    default:
      throw new RangeError("Unknown inline node");
  }
}

export function token(node: PMNode): boolean {
  return node.type.name === "hashtag" || node.type.name === "mention";
}

// A delimiter that opens after a letter needs a letter inside it, or the
// letter written as a reference. A token cannot be written as one.
function opensAfter(node: PMNode, after: PMNode): boolean {
  const opened = after.marks.filter((mark) => !mark.isInSet(node.marks));
  if (!opened.some((mark) => emphasis(mark))) return false;
  return opened.length > 1 || !after.isText || !letter(/^./u.exec(after.textContent)?.[0] ?? "");
}

export function readable(
  node: PMNode,
  before: PMNode | undefined,
  after: PMNode | undefined,
): boolean {
  if (after !== undefined && opensAfter(node, after)) return false;
  const accepts = node.type.name === "hashtag" ? isTagHere : isMentionHere;
  return accepts(
    boundary(node, before, true),
    String(node.attrs["text"]),
    boundary(node, after, false),
  );
}

export function plainToken(node: PMNode): PMNode {
  return node.type.schema.text(
    (node.type.name === "hashtag" ? "#" : "") + String(node.attrs["text"]),
    node.marks,
  );
}
