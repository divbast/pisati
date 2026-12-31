// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Mark } from "@tiptap/pm/model";
import { made, type Made } from "./made.ts";
import { schema } from "./schema.ts";

const bold = schema.mark("bold");
const italic = schema.mark("italic");
const strike = schema.mark("strike");
const others = [schema.mark("link", { href: "u" }), schema.mark("code")];
const t = (text: string, marks: readonly Mark[] = []) => schema.text(text, marks);

function subsets(of: readonly Mark[]): readonly (readonly Mark[])[] {
  return Array.from({ length: 2 ** of.length }, (_, chosen) =>
    of.filter((_mark, i) => Math.floor(chosen / 2 ** i) % 2 === 1),
  );
}

// Three runs between two plain texts, with every choice of these marks
// on each run: nested, adjacent and crossing, in every order.
function runs(name: string, of: readonly Mark[], texts: readonly string[]): Made[] {
  const [before = "", one = "", two = "", three = "", after = ""] = texts;
  const sets = subsets(of);
  return sets.flatMap((first, i) =>
    sets.flatMap((second, j) =>
      sets.map((third, k) =>
        made(
          [name, i, j, k].join(" "),
          schema.node("paragraph", null, [
            t(before),
            t(one, first),
            t(two, second),
            t(three, third),
            t(after),
          ]),
        ),
      ),
    ),
  );
}

const letters = ["a", "b", "c", "d", "e"];

/** Every pairing of delimiters the writer can produce beside letters,
 * white space and punctuation. */
export const markedRuns: readonly Made[] = [
  ...runs("letters", [bold, italic, strike], letters),
  ...runs("spaces", [bold, italic, strike], ["a", "b ", " c ", " d", "e"]),
  ...runs("punctuation", [bold, italic, strike], ["a", "b", "(c)", "d", "e"]),
  ...runs("Chinese", [bold, italic, strike], ["漢", "字", "「文」", "書", "語"]),
  ...[bold, italic, strike].flatMap((mark) =>
    others.flatMap((other) =>
      runs(mark.type.name + " and " + other.type.name, [mark, other], letters),
    ),
  ),
];
