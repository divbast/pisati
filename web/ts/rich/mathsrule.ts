// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

export function barePipe(tex: string): boolean {
  return /(?<!\\)\|/u.test(tex);
}

/** Mirror the dollar scanner. The post parser still decides whether a
 * continuation line starts another block instead of staying in the span. */
export function oneExpression(
  tex: string,
  form: "inline" | "display" | "block",
  inCell: boolean,
): boolean {
  if (inCell && barePipe(tex)) return false;
  if (form === "block") return true;
  const inline = form === "inline";
  if (
    !/\P{White_Space}/u.test(tex) ||
    (inline && /^\p{White_Space}/u.test(tex)) ||
    /\n[ \t\r\n]/u.test(tex)
  )
    return false;
  // Scan through the first dollar of the proposed closer. A trailing
  // backslash would escape it, a trailing dollar might close too soon.
  for (let i = 0; i < tex.length; i++) {
    const c = tex[i];
    if (c === "\\") {
      i++;
      if (i === tex.length) return false;
    } else if (c === "$") {
      if (inline || (i > 0 && (tex[i + 1] === "$" || i + 1 === tex.length))) return false;
    } else if (inline && i + 1 === tex.length && /[ \t\r\n]/u.test(c ?? "")) return false;
  }
  return true;
}
