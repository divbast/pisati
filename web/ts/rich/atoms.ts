// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Mark, type Node as PMNode } from "@tiptap/pm/model";
import { emphasis, letter, marking, ordered } from "./marking.ts";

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

// The first character of what the writer puts after child index, where
// its marks change. Only an underscore matters: it would join a tag.
function closing(parent: PMNode, index: number): string {
  const line = ordered(parent);
  const { closed, opened, delimiter } = marking(line);
  const [close] = closed[index + 1] ?? [];
  const [open] = opened[index + 1] ?? [];
  const text = close
    ? delimiter(close, index + 1, false)
    : open && delimiter(open, index + 1, true);
  return text?.startsWith("_") === true ? "_" : "*";
}

function boundary(parent: PMNode, index: number, previous: boolean): string {
  const node = parent.child(index);
  const other = parent.maybeChild(previous ? index - 1 : index + 1) ?? undefined;
  if (!Mark.sameSet(node.marks, other?.marks ?? [])) return previous ? "*" : closing(parent, index);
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

/** Whether the renderer would read the token at index of parent, as the
 * writer writes the line. */
export function readable(parent: PMNode, index: number): boolean {
  const node = parent.child(index);
  const after = parent.maybeChild(index + 1);
  if (after !== null && opensAfter(node, after)) return false;
  const accepts = node.type.name === "hashtag" ? isTagHere : isMentionHere;
  return accepts(
    boundary(parent, index, true),
    String(node.attrs["text"]),
    boundary(parent, index, false),
  );
}

export function plainToken(node: PMNode): PMNode {
  return node.type.schema.text(
    (node.type.name === "hashtag" ? "#" : "") + String(node.attrs["text"]),
    node.marks,
  );
}
