// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Fragment, type Mark, type Node as PMNode } from "@tiptap/pm/model";

// Sort by start first, then stably by descending end. This keeps the
// earlier opening mark outside when both runs end together, and keeps
// schema order for identical intervals. Two passes avoid rescanning runs.
// A parent gives the same node each time, so that marking knows it again:
// a line is asked about once for every token in it.
const orderings = new WeakMap<PMNode, PMNode>();

export function ordered(parent: PMNode): PMNode {
  const known = orderings.get(parent);
  if (known) return known;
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
  const result = parent.copy(Fragment.fromArray(nodes));
  orderings.set(parent, result);
  return result;
}

// CommonMark punctuation also includes Unicode symbols.
const punctuation = /[\p{P}\p{S}]/u;
const space = /\p{White_Space}/u;
const stars = new Set(["bold", "italic"]);

/** Whether a delimiter of this mark fails beside white space. */
export function emphasis(mark: Mark): boolean {
  return stars.has(mark.type.name) || mark.type.name === "strike";
}

/** Whether goldmark reads ch as neither white space nor punctuation. */
export function letter(ch: string): boolean {
  return ch !== "" && !space.test(ch) && !punctuation.test(ch);
}

interface Written {
  readonly mark: Mark;
  /** The boundary which closes this run of the mark. */
  readonly to: number;
  /** The delimiter of an emphasis mark. A link or code writes its own. */
  readonly text: string;
  /** The length of the run of one character the delimiter opened in. */
  readonly run: number;
}

interface Boundary {
  /** Innermost first, as the serializer closes them. */
  readonly closed: readonly Written[];
  /** Outermost first, as the serializer opens them. */
  readonly opened: readonly Written[];
}

export interface Marking {
  /** The marks closed and opened before each child and after the last. */
  readonly closed: readonly (readonly Mark[])[];
  readonly opened: readonly (readonly Mark[])[];
  /** Whether a child's first or last character must be a reference. */
  readonly first: readonly boolean[];
  readonly last: readonly boolean[];
  readonly delimiter: (mark: Mark, boundary: number, open: boolean) => string;
}

function starred(written: Written | undefined, ch: string): boolean {
  return written !== undefined && stars.has(written.mark.type.name) && written.text.startsWith(ch);
}

// Goldmark pairs a run that closes with the nearest run of the same
// character that opens. Two things keep each pair as written. A run
// never both closes one mark and opens another: the one that opens
// takes the other character. And a run inside a word, which could do
// either, never closes an open mark: CommonMark refuses the pair when
// the two lengths add up to three, and any other run that opens there
// takes the other character. An asterisk is first choice, since an
// underscore needs a reference beside every letter.
function star(length: number, closer: Written | undefined, kept: readonly Written[]): string {
  const pairs = kept.some((other) => starred(other, "*") && (other.run + length) % 3 !== 0);
  return (starred(closer, "*") || pairs ? "_" : "*").repeat(length);
}

function opening(
  marks: readonly Mark[],
  to: (depth: number) => number,
  closer: Written | undefined,
  kept: readonly Written[],
): Written[] {
  const result: Written[] = [];
  for (const [depth, mark] of marks.entries()) {
    const { name } = mark.type;
    const length = name === "bold" ? 2 : 1;
    let text = name === "strike" ? "~~" : "";
    if (stars.has(name)) text = star(length, depth === 0 ? closer : undefined, kept);
    // Bold and italic that open together in asterisks share one run.
    const together =
      text.startsWith("*") &&
      (starred(result.at(-1), "*") || stars.has(marks[depth + 1]?.type.name ?? ""));
    result.push({ mark, to: to(depth), text, run: together ? 3 : length });
  }
  return result;
}

function shared(before: readonly Mark[], after: readonly Mark[]): number {
  const differs = before.findIndex((mark, i) => after[i]?.eq(mark) !== true);
  return differs === -1 ? before.length : differs;
}

// The serializer keeps the marks a child shares with the one before it,
// closes that one's other marks and opens the rest of the child's own.
function boundaries(parent: PMNode): Boundary[] {
  const marks = (index: number) => parent.maybeChild(index)?.marks ?? [];
  const keeps = Array.from({ length: parent.childCount + 1 }, (_, i) =>
    shared(marks(i - 1), marks(i)),
  );
  const result: Boundary[] = [];
  let open: readonly Written[] = [];
  for (const [i, keep] of keeps.entries()) {
    const closed = open.slice(keep).toReversed();
    const kept = open.slice(0, keep);
    const to = (depth: number) => keeps.findIndex((other, j) => j > i && other <= keep + depth);
    const opened = opening(marks(i).slice(keep), to, closed.at(-1), kept);
    open = [...kept, ...opened];
    result.push({ closed, opened });
  }
  return result;
}

// The character a child puts beside a delimiter, as goldmark classes it.
function edge(node: PMNode | null, start: boolean): string {
  if (node === null) return " ";
  if (node.isText) return (start ? /^./u : /.$/u).exec(node.textContent)?.[0] ?? " ";
  if (node.type.name === "hardBreak") return start ? "\\" : " ";
  if (!start && (node.type.name === "hashtag" || node.type.name === "mention"))
    return /.$/u.exec(String(node.attrs["text"]))?.[0] ?? "#";
  return "!";
}

interface Run {
  readonly open: boolean;
  /** One of *, _ and ~, or "" for the delimiter of a link or code. */
  readonly char: string;
}

function runs({ closed, opened }: Boundary): Run[] {
  const result: Run[] = [];
  const add = (open: boolean, text: string) => {
    const char = text.slice(0, 1);
    const last = result.at(-1);
    if (char === "" || last?.open !== open || last.char !== char) result.push({ open, char });
  };
  for (const { text } of closed) add(false, text);
  for (const { text } of opened) add(true, text);
  return result;
}

// A run that opens must be able to open, and a run that closes must be
// able to close. Every delimiter is punctuation, so only the first and
// the last run of a boundary can fail: punctuation inside a run needs
// punctuation or white space outside it, and an underscore refuses a
// letter outside it. A reference is punctuation which adds no space.
function flanks(sequence: readonly Run[], left: string, right: string): readonly boolean[] {
  const start = sequence[0];
  const end = sequence.at(-1);
  if (start === undefined || end === undefined) return [false, false];
  const alone = sequence.length === 1;
  // Goldmark reads no strikethrough directly after a tilde.
  const tilde = start.char === "~" && left === "~";
  const opens = start.open && start.char !== "" && letter(left);
  const closes = !end.open && end.char !== "" && letter(right);
  return [
    tilde || (opens && (!alone || start.char === "_" || !letter(right))),
    closes && (!alone || end.char === "_" || !letter(left)),
  ];
}

// Backticks, dollars and stars are valid in an email local part, so an
// address can start in the text before index and go on through all the
// code and maths there. A reference ends the text before goldmark links.
function mailbox(parent: PMNode, index: number): boolean {
  for (let i = index; i < parent.childCount; i++) {
    const { type, attrs, marks, textContent } = parent.child(i);
    const maths = type.name === "maths";
    if (!maths && !marks.some((mark) => mark.type.name === "code")) return false;
    if ((maths ? String(attrs["tex"]) : textContent).includes("@")) return true;
  }
  return false;
}

// A digit after a formula would stop its last dollar from closing it.
// Goldmark reads a backslash, its escape and the backslash of a line
// break as two backslashes and no break.
function needed(parent: PMNode, start: boolean): boolean[] {
  return parent.content.content.map((node, i) => {
    if (!node.isText) return false;
    const other = parent.maybeChild(start ? i - 1 : i + 1);
    if (start) return other?.type.name === "maths" && /^\d/u.test(node.textContent);
    if (other?.type.name === "hardBreak") return node.textContent.endsWith("\\");
    return /\S$/u.test(node.textContent) && mailbox(parent, i + 1);
  });
}

function references(parent: PMNode, all: readonly Boundary[]): Pick<Marking, "first" | "last"> {
  const first = needed(parent, true);
  const last = needed(parent, false);
  // A reference makes both edges of a text of one character punctuation.
  const at = (index: number, start: boolean): string => {
    const node = parent.maybeChild(index);
    const ch = edge(node, start);
    const [near, far] = start ? [first, last] : [last, first];
    return near[index] === true || (node?.textContent === ch && far[index] === true) ? "&" : ch;
  };
  const sequences = all.map((boundary) => runs(boundary));
  for (let changed = true; changed;) {
    changed = false;
    for (const [i, sequence] of sequences.entries()) {
      const [before, after] = flanks(sequence, at(i - 1, false), at(i, true));
      if (before === true && last[i - 1] === false && parent.child(i - 1).isText) {
        last[i - 1] = true;
        changed = true;
      }
      if (after === true && first[i] === false && parent.child(i).isText) {
        first[i] = true;
        changed = true;
      }
    }
  }
  return { first, last };
}

const markings = new WeakMap<PMNode, Marking>();

/**
 * Follow the serializer through parent, which must be ordered, and say
 * what it writes at each boundary between two children. White space
 * inside a delimiter is for atRest to move out first.
 */
export function marking(parent: PMNode): Marking {
  const known = markings.get(parent);
  if (known) return known;
  const all = boundaries(parent);
  const texts = new Map<string, string>();
  for (const [i, { opened }] of all.entries()) {
    for (const { mark, to, text } of opened) {
      texts.set(String(i) + " open " + mark.type.name, text);
      texts.set(String(to) + " close " + mark.type.name, text);
    }
  }
  const result: Marking = {
    closed: all.map(({ closed }) => closed.map(({ mark }) => mark)),
    opened: all.map(({ opened }) => opened.map(({ mark }) => mark)),
    ...references(parent, all),
    delimiter: (mark, boundary, open) =>
      texts.get(String(boundary) + (open ? " open " : " close ") + mark.type.name) ?? "",
  };
  markings.set(parent, result);
  return result;
}
