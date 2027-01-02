// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import { atRest, settled } from "./atrest.ts";
import { markdown } from "./open.ts";
import { schema } from "./schema.ts";

const bold = { type: "bold" };
const code = { type: "code" };
const link = { type: "link", attrs: { href: "u" } };
const br = { type: "hardBreak" };
const t = (text: string, ...marks: readonly unknown[]) => ({ type: "text", text, marks });
const p = (...content: readonly unknown[]) => ({ type: "paragraph", content });
const a = p(t("a"));
const tag = { type: "hashtag", attrs: { text: "tag" } };
const marked = { ...tag, marks: [bold] };
const mention = { type: "mention", attrs: { text: "@a@e.org" } };
const math = (tex: string) => ({ type: "maths", attrs: { tex } });
const table = (...content: readonly unknown[]) => ({
  type: "table",
  content: [{ type: "tableRow", content: [{ type: "tableHeader", content }] }],
});
const list = (tight: boolean, ...content: readonly unknown[]) => ({
  type: "bulletList",
  attrs: { tight },
  content: [{ type: "listItem", content }],
});
const source = (type: string, text: string) => ({ type, content: [t(text)] });
const doc = (content: readonly unknown[]) => schema.nodeFromJSON({ type: "doc", content });

function check(
  input: readonly unknown[],
  editing: readonly unknown[],
  rest: readonly unknown[] = editing,
  maths = true,
) {
  const before = doc(input);
  before.check();
  const current = settled(before, maths);
  const saved = atRest(before, maths);
  current.check();
  saved.check();
  expect(current.toJSON()).toStrictEqual(doc(editing).toJSON());
  expect(saved.toJSON()).toStrictEqual(doc(rest).toJSON());
  expect(settled(current, maths).eq(current)).toBe(true);
  expect(atRest(saved, maths).eq(saved)).toBe(true);
}

it("drops only redundant paragraphs and blank formulae at rest", () => {
  const input = [p(t("  ")), a, p(math(" \t")), { type: "mathsBlock", attrs: { tex: " " } }];
  check(input, input, [a]);
  check([p(), p()], [p(), p()], [p()]);
});

it("trims plain edges and moves emphasis off spaces and breaks at rest", () => {
  const edges = p(t("\u00A0a\nb "), br, t(" c\t"), br);
  check([edges], [edges], [p(t("\u00A0a b"), br, t("c"))]);
  const inside = p(t(" a ", link), t(" b ", code));
  check([inside], [inside]);
  const marks = p(t("a", bold), { ...br, marks: [bold] }, t("b"));
  check([marks], [marks], [p(t("a", bold), br, t("b"))]);
  const unicode = p(t("\u00A0a\u00A0", bold));
  check([unicode], [unicode], [p(t("\u00A0"), t("a", bold), t("\u00A0"))]);
  const cell = table(math("x\ny"), source("htmlInline", "<a\nb>"));
  check([cell], [cell], [table(math("x y"), source("htmlInline", "<a b>"))]);
});

it("keeps a reference only if its text exists or is kept", () => {
  const attrs = { label: "1" };
  const ref = p({ type: "footnoteMark", attrs });
  check([ref], [ref], [p(t("[^1]"))]);
  for (const definition of [
    source("kept", "[^1]: abc"),
    { type: "footnoteText", attrs, content: [a] },
  ]) {
    check([ref, definition], [ref, definition]);
  }
});

it("tests tokens against the delimiters and spaces the writer will use", () => {
  check([p(marked)], [p(t("#tag", bold))]);
  check([p(marked, t(" b", bold))], [p(t("#tag b", bold))]);
  check([p(t("("), marked)], [p(t("("), t("#tag", bold))]);
  check([p(tag, t("(b)", bold))], [p(t("#tag"), t("(b)", bold))]);
  const input = [p(t("a ", bold), tag)];
  check(input, input, [p(t("a", bold), t(" "), tag)]);
  check([p(mention, mention)], [p(t("@a@e.org@a@e.org"))]);
  check([p(tag, t("s"))], [p(t("#tags"))]);
  const persian = [p({ type: "hashtag", attrs: { text: "می" } }, t("\u200Cروم"))];
  check(persian, [p(t("#می\u200Cروم"))]);
});

it("keeps only formulae the blog and cell allow", () => {
  check([table(math("a|b"), math("a\\|b"))], [table(t("$a|b$"), math("a\\|b"))]);
  const off = [p(t("$x$$$y$$"))];
  check([p(math("x"), { type: "maths", attrs: { tex: "y", display: true } })], off, off, false);
});

it("keeps tight items while their nested list is being started", () => {
  check([list(false, a)], [list(true, a)]);
  check([list(true, a, a)], [list(false, a, a)]);
  const nested = list(true, p());
  check([list(true, a, nested)], [list(true, a, nested)], [list(false, a, nested)]);
});

it("requires a paragraph before a task box", () => {
  const block = { type: "codeBlock" };
  check(
    [
      {
        ...list(true, block),
        content: [{ type: "listItem", attrs: { task: "todo" }, content: [block] }],
      },
    ],
    [list(true, block)],
  );
});

it("promotes raw block openers and keeps inline tags inline", () => {
  for (const html of ["<!--nosig-->", "<div>", "<?test?>", "<script>"]) {
    check([p(source("htmlInline", html), t(" y"))], [source("htmlBlock", html + " y")]);
  }
  const inline = [p(source("htmlInline", "<b>"), t(" y"))];
  check(inline, inline);
});

it("reads only the exact math fence as maths when enabled", () => {
  const fence = { ...source("codeBlock", "x"), attrs: { info: "math" } };
  const block = { type: "mathsBlock", attrs: { tex: "x" } };
  for (const info of ["math ", " math", "\tmath\t"]) {
    const padded = { ...fence, attrs: { info } };
    check([padded], [block]);
    check([padded], [padded], [padded], false);
  }
  for (const info of ["math extra", "math\u00A0"]) {
    const other = { ...fence, attrs: { info } };
    check([other], [other]);
  }
  check([fence], [block]);
  check([fence], [fence], [fence], false);
  check([block], [fence], [fence], false);
});

it("settles empty token attributes without creating an empty text node", () => {
  check([p({ type: "mention" }, { type: "hashtag" })], [p(t("#"))]);
});

it("settles a lone HTML tag as a block, keeping a tag beside text inline", () => {
  const tagNode = source("htmlInline", "<br>");
  check([p(tagNode)], [source("htmlBlock", "<br>")]);
  check([p(tagNode, t("a"))], [p(tagNode, t("a"))]);
});

it("settles a single item whose only separator precedes a table as tight", () => {
  const cells = table(t("x"));
  for (const tight of [true, false]) check([list(tight, a, cells)], [list(true, a, cells)]);
});

it("keeps a tag spanning two lines inline", () => {
  const tagLine = p(source("htmlInline", '<a href="foo  \nbar">'));
  check([tagLine], [tagLine]);
});

it("keeps a tag only where the delimiter after it cannot join it", () => {
  const italic = { type: "italic" };
  const line = (first: unknown) => doc([p(first, t("see ", italic), { ...tag, marks: [italic] })]);
  // Italic that opens directly after bold closes is written in underscores.
  expect(markdown(line(t("bold", bold)), true)).toBe("**bold**_see \\#tag_");
  expect(markdown(line(t("plain ")), true)).toBe("plain *see #tag*");
});

it("writes a backslash before a line break so that the break is still read", () => {
  expect(markdown(doc([p(t("a\\"), br, t("b"))]), true)).toBe("a&#92;\\\nb");
});

it("judges each tag of a line by its own neighbours, after one before it is refused", () => {
  const other = { type: "hashtag", attrs: { text: "b" } };
  const line = doc([p(t("see x"), tag, t(" and "), other, t(" m"))]);
  expect(markdown(line, true)).toBe("see x\\#tag and #b m");
});
