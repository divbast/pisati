// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

export function barePipe(tex: string): boolean {
  return /(?<!\\)\|/u.test(tex);
}

/** Why TeX cannot be written in a form: "" for TeX that can. "unfinished"
 * is what a writer passes through while typing, such as the backslash
 * that starts a command, and deserves no complaint. */
export type Refusal = "" | "unfinished" | "line" | "pipe" | "not-one";

/** Mirror the dollar scanner. A formula inside the text takes no line
 * break at all: whether the next line would start another block is the
 * post parser's to say, and the Markdown must not wait for its answer. */
export function refusal(
  tex: string,
  form: "inline" | "display" | "block",
  inCell: boolean,
): Refusal {
  if (inCell && barePipe(tex)) return "pipe";
  if (form === "block") return "";
  const inline = form === "inline";
  if (!/\P{White_Space}/u.test(tex)) return "unfinished";
  if (/[\r\n]/u.test(tex)) return "line";
  if (inline && /^\p{White_Space}/u.test(tex)) return "not-one";
  // Scan through the first dollar of the proposed closer. A trailing
  // backslash would escape it, a trailing dollar might close too soon.
  for (let i = 0; i < tex.length; i++) {
    const c = tex[i];
    if (c === "\\") {
      i++;
      if (i === tex.length) return "unfinished";
    } else if (c === "$") {
      if (inline || (i > 0 && (tex[i + 1] === "$" || i + 1 === tex.length))) return "not-one";
    } else if (inline && i + 1 === tex.length && /[ \t]/u.test(c ?? "")) return "unfinished";
  }
  return "";
}

export function oneExpression(
  tex: string,
  form: "inline" | "display" | "block",
  inCell: boolean,
): boolean {
  return refusal(tex, form, inCell) === "";
}
