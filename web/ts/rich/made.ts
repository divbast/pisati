// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Mark, Node as PMNode } from "@tiptap/pm/model";
import { schema } from "./schema.ts";

export interface Made {
  readonly name: string;
  readonly maths: boolean;
  readonly doc: PMNode;
}

const bold = schema.mark("bold");
const italic = schema.mark("italic");
const strike = schema.mark("strike");
const code = schema.mark("code");
const link = (href = "u") => schema.mark("link", { href });
const t = (text: string, ...marks: readonly Mark[]) => schema.text(text, marks);
const p = (...content: readonly PMNode[]) => schema.node("paragraph", null, content);
const a = p(t("a"));
const b = p(t("b"));
const br = schema.node("hardBreak");
const rule = schema.node("horizontalRule");
const image = schema.node("image", { src: "https://e.org/x", alt: "a", title: "title" });
const tag = (text: string) => schema.node("hashtag", { text });
const math = (tex: string, display = false) => schema.node("maths", { tex, display });
const ref = (label: string) => schema.node("footnoteMark", { label });
const note = (label: string, ...content: readonly PMNode[]) =>
  schema.node("footnoteText", { label }, content);
const item = (task: string, ...content: readonly PMNode[]) =>
  schema.node("listItem", { task }, content);
const bullets = (...content: readonly PMNode[]) => schema.node("bulletList", null, content);
const numbered = schema.node("orderedList", null, item("", a));
const single = bullets(item("", a));
const source = (type: string, text: string, info = "") => schema.node(type, { info }, t(text));
const marker = (kind: string) => schema.node("marker", { kind });

function table(alignments: readonly string[], line: () => readonly PMNode[]) {
  return schema.node(
    "table",
    null,
    ["tableHeader", "tableCell"].map((type) =>
      schema.node(
        "tableRow",
        null,
        alignments.map((align) => schema.node(type, { align }, line())),
      ),
    ),
  );
}

function made(name: string, ...content: readonly PMNode[]): Made {
  return { name, maths: true, doc: schema.node("doc", null, content) };
}

const marks = [bold, italic, strike, link(), code];
const pairs = marks.flatMap((left, i) =>
  marks.slice(i + 1).map((right) => p(t("pair", left, right))),
);

/** Cases at the boundaries of Markdown syntax and editor structure. */
export const handMade: readonly Made[] = [
  made("tag text", p(t("<b>"))),
  made("entity", p(t("&copy;"))),
  made("dollars", p(t("$x$"))),
  made("hash", p(t("#tag"))),
  made(
    "pipe",
    table([""], () => [t("a|b")]),
  ),
  made("comment", p(t("<!--more-->"))),
  made("address", p(t("https://e.org/a"))),
  made("host", p(t("www.example.org"))),
  made("email", p(t("x@example.org"))),
  made("code mailbox", p(t("foo"), t("a@e.org", code), t("bar"))),
  made("formula mailbox", p(t("foo"), math("a@e.org"), t("bar"))),
  made("padded maths", source("codeBlock", "x", " math ")),
  made("maths suffix", source("codeBlock", "x", "math extra")),
  made("digit", p(math("x"), t("2"))),
  made("after letter", p(t("a"), tag("tag"))),
  made("bold tag", p(tag("tag").mark([bold]), t(" b", bold))),
  made("outer spaces", p(t(" a "))),
  made("bold spaces", p(t("a"), t(" b ", bold), t("c"))),
  made("punctuation", p(t("a"), t("!", bold), t("b"))),
  made("Persian", p(t("می\u200Cنویسم "), tag("فارسی"))),
  made("CJK", p(t("今日"), t("。", bold), t("明日。"))),
  made(
    "nested",
    bullets(
      item("", a, schema.node("orderedList", null, item("", source("codeBlock", "x", "go")))),
    ),
  ),
  made("tasks", bullets(item("done", a), item("todo", b), item("", a))),
  made("two paragraphs", bullets(item("", a, b))),
  made("shared", p(ref("1"), t(" and "), ref("1")), note("1", a)),
  made("missing", p(ref("2"))),
  made("colon", p(ref("1"), t(": note")), note("1", b)),
  made("empty formula", p(math(""))),
  made("ordinal", p(t("1) a"))),
  made("break", p(t("a"), br, t("- b")), p(t("a", link()), br.mark([link()]), t("b"))),
  made("space in link", p(t("x", link("a b")))),
  made(
    "first word",
    p(t("one", bold, link()), t(" two", link())),
    p(t("one ", link()), t("two", bold, link())),
  ),
  made(
    "alignments",
    table(["left", "center", "right", ""], () => [t("x")]),
  ),
  made("pairs", ...pairs),
  made("crossing", p(t("a", bold), t("b", bold, italic), t("c", italic))),
  made("opposite crossing", p(t("a", italic), t("b", bold, italic), t("c", bold))),
  made("linked formula", p(math("x").mark([link()]))),
  made("linked image", p(image.mark([link()]))),
  made("bulleted", single, single),
  made("ordered", numbered, numbered),
  made("rule", bullets(item("", rule))),
  made("more", marker("more")),
  made("nosig", marker("nosig")),
  made("emailsub", marker("emailsub")),
  made("mention", p(schema.node("mention", { text: "@a@e.org" }), t(".com"))),
  made("display", p(math("x", true), math("y"), math("z", true))),
];

export const tex = ["x", "x^2", "a+b", "a|b", "a\\|b"];
const words = [
  "one",
  "two",
  "فارسی",
  "漢字",
  "1) text",
  "@name",
  "x|y",
  "a*b",
  "&copy;",
  "<b>",
  "$x$",
];

function choices(seed: number) {
  let state = seed;
  function roll(limit: number) {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    return Math.floor((state / 2 ** 32) * limit);
  }
  function pick<T>(values: readonly T[]): T {
    const value = values[roll(values.length)];
    if (value === undefined) throw new RangeError("Empty choice");
    return value;
  }
  function repeat<T>(limit: number, build: () => T): T[] {
    return Array.from({ length: 1 + roll(limit) }, build);
  }
  return { repeat, roll, pick };
}
function lines({ repeat, roll, pick }: Readonly<ReturnType<typeof choices>>) {
  function atom(): PMNode {
    switch (roll(8)) {
      case 0:
        return tag(pick(["tag", "فارسی"]));
      case 1:
        return schema.node("mention", { text: pick(["@a@e.org", "@b@example.com"]) });
      case 2:
        return image;
      case 3:
        return math(pick(tex), roll(2) === 1);
      case 4:
        return ref(pick(["1", "2"]));
      case 5:
        return source("htmlInline", pick(["<i>", "<span>", "<br>"]));
      default:
        return t(pick(words));
    }
  }
  function line(paragraph = false): PMNode[] {
    const nodes: PMNode[] = [];
    for (const node of repeat(4, atom)) {
      if (nodes.length > 0) nodes.push(paragraph && roll(4) === 0 ? br : t(" "));
      const allowed = node.isText
        ? marks
        : marks.slice(0, ["hashtag", "mention"].includes(node.type.name) ? 3 : 4);
      nodes.push(node.mark(allowed.filter(() => roll(4) === 0)));
    }
    return nodes;
  }
  return line;
}

/** A reproducible grammar with bounded nesting and independent marks. */
export function generated(seed: number, count: number): readonly Made[] {
  const random = choices(seed);
  const { repeat, roll, pick } = random;
  const line = lines(random);
  function block(depth: number): PMNode {
    const children = () => repeat(2, () => block(depth + 1));
    switch (roll(depth >= 3 ? 8 : depth === 0 ? 14 : 12)) {
      case 0:
        return schema.node("heading", { level: 1 + roll(6) }, line());
      case 1:
        return rule;
      case 2:
        return source("codeBlock", pick(["x", "a\n\nb", "\tcode"]), pick(["", "go", "math"]));
      case 3:
        return table(
          repeat(3, () => pick(["", "left", "center", "right"])),
          line,
        );
      case 4:
        return source("htmlBlock", pick(["<div>hello</div>", "<!-- hello -->"]));
      case 5:
        return schema.node("mathsBlock", { tex: pick(tex) });
      case 8:
        return schema.node("blockquote", null, children());
      case 9:
      case 10:
        return schema.node(
          pick(["bulletList", "orderedList"]),
          { tight: roll(2) === 0, start: 1 + roll(3) },
          repeat(2, () => item(pick(["", "todo", "done"]), ...children())),
        );
      case 11:
        return note(pick(["1", "2"]), ...children());
      case 12:
        return marker(pick(["more", "nosig", "emailsub"]));
      case 13:
        return source("kept", pick(["[x]: /one", "[y]: /two"]));
      default:
        return p(...line(true));
    }
  }
  return Array.from({ length: count }, (_, i) => ({
    ...made("generated " + String(i + 1), ...repeat(4, () => block(0))),
    maths: roll(2) === 1,
  }));
}

// Exercise adjacent marked runs without perturbing the seeded corpus.
export function adjacentMarks(seed: number): Made {
  const { pick } = choices(seed);
  const left = pick([bold, italic]);
  const right = left === bold ? italic : bold;
  const word = () => pick(["water", "漢字", "فارسی"]);
  const adjacent = p(
    t(word()),
    t(word(), left),
    t(word(), left, right),
    t(word(), right),
    t(word()),
  );
  return made("adjacent marks", adjacent);
}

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
          p(t(before), t(one, ...first), t(two, ...second), t(three, ...third), t(after)),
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
    [link(), code].flatMap((other) =>
      runs(mark.type.name + " and " + other.type.name, [mark, other], letters),
    ),
  ),
];
