// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import { schema } from "./schema.ts";
import { write } from "./write.ts";

const bold = { type: "bold" };
const italic = { type: "italic" };
const strike = { type: "strike" };
const code = { type: "code" };
const link = (href = "u", title = "") => ({ type: "link", attrs: { href, title } });
const t = (text: string, ...marks: readonly unknown[]) => ({ type: "text", text, marks });
const p = (...content: readonly unknown[]) => ({ type: "paragraph", content });
const br = { type: "hardBreak" };
const rule = { type: "horizontalRule" };
const item = (...content: readonly unknown[]) => ({ type: "listItem", content });
const bullet = (...content: readonly unknown[]) => ({ type: "bulletList", content });
const ordered = (...content: readonly unknown[]) => ({ type: "orderedList", content });
const a = p(t("a"));
const b = p(t("b"));
const list = bullet(item(a));
const numbered = ordered(item(a));
const done = { ...item(a), attrs: { task: "done" } };
const source = (type: string, text: string) => ({ type, content: [t(text)] });
const image = (alt: string, src = "u", title = "") => ({
  type: "image",
  attrs: { alt, src, title },
});
const fence = (info: string, text: string) => ({ ...source("codeBlock", text), attrs: { info } });
const heading = (text: string) => ({ type: "heading", attrs: { level: 2 }, content: [t(text)] });

function check(content: readonly unknown[], markdown: string, maths = true) {
  const doc = schema.nodeFromJSON({ type: "doc", content });
  doc.check();
  expect(write(doc, maths)).toBe(markdown);
}

it("writes task items and alternates adjacent list markers", () => {
  check(
    [bullet({ ...item(a), attrs: { task: "todo" } }, { ...done, content: [b] }, item(p(t("c"))))],
    "- [ ] a\n- [x] b\n- c",
  );
  check([ordered(done)], "1. [x] a");
  check([{ ...numbered, attrs: { start: 3 } }], "3. a");
  check([{ ...bullet(item(a), item(b)), attrs: { tight: false } }], "- a\n\n- b");
  check([list, list, numbered, numbered], "- a\n\n* a\n\n1. a\n\n1) a");
  check([bullet(item(b, list))], "- b\n  - a");
  check([rule, bullet(item(a, rule), item(rule))], "___\n\n- a\n  ___\n- ___");
  check([{ type: "blockquote", content: [a, b] }], "> a\n>\n> b");
});

it("delimits aligned cells without splitting text, code, addresses or descriptions", () => {
  check(
    [
      {
        type: "table",
        content: [
          { type: "tableRow", content: [{ type: "tableHeader", content: [t("| --- |")] }] },
        ],
      },
    ],
    "| \\| --- \\| |\n| --- |",
  );
  const cells = [t("a|b"), t("|", code), t("x", link("a|b")), image("a|b")];
  const row = (type: string) => ({
    type: "tableRow",
    content: ["left", "right", "center", ""].map((align, i) => ({
      type,
      attrs: { align },
      content: [cells[i]],
    })),
  });
  const line = "| a\\|b | `\\|` | [x](a\\|b) | ![a\\|b](u) |";
  check(
    [{ type: "table", content: [row("tableHeader"), row("tableCell")] }],
    line + "\n| :-- | --: | :-: | --- |\n" + line,
  );
});

it("distinguishes a footnote reference from its definition", () => {
  const attrs = { label: "1" };
  check(
    [
      p({ type: "footnoteMark", attrs }, t(": x")),
      { type: "footnoteText", attrs, content: [a, b] },
    ],
    "[^1]\\: x\n\n[^1]: a\n\n    b",
  );
});

it("writes all forms of maths, including before a digit", () => {
  const x = { type: "maths", attrs: { tex: "x" } };
  check(
    [
      p(x, t("2 "), { ...x, attrs: { tex: "x", display: true } }),
      { type: "mathsBlock", attrs: x.attrs },
    ],
    "$x$&#50; $$x$$\n\n```math\nx\n```",
  );
});

it("preserves tokens, markers and source bytes", () => {
  check(
    [
      p(
        { type: "hashtag", attrs: { text: "Tag" } },
        t(" "),
        { type: "mention", attrs: { text: "@a@e.org" } },
        source("htmlInline", "<i>"),
      ),
      ...["more", "nosig", "emailsub"].map((kind) => ({ type: "marker", attrs: { kind } })),
      source("htmlBlock", "<div>\nx</div>"),
      source("kept", "a\r\nb"),
    ],
    "#Tag @a@e.org<i>\n\n<!--more-->\n\n<!--nosig-->\n\n<!--emailsub-->\n\n<div>\nx</div>\n\na\r\nb",
  );
});

it("protects code delimiters, spaces and tabs", () => {
  check(
    [fence("go hello", "\t```\n"), fence("a`", "~~~~"), { type: "codeBlock" }],
    "````go hello\n\t```\n\n````\n\n~~~~~a`\n~~~~\n~~~~~\n\n```\n```",
  );
  check(
    [p(t("a`b", code), t(" "), t(" a ", code), t(" "), t("b", bold, code))],
    "``a`b`` `  a  ` **`b`**",
  );
});

it("keeps an address from starting before code and going on through it", () => {
  check([p(t("foo"), t("b", code), t("a@e.org", code, bold))], "fo&#111;`b`**`a@e.org`**");
});

it("uses autolinks only for a matching scheme or mailbox without a title", () => {
  const url = "https://e.org";
  check(
    [
      p(t("a", link("u", "t"))),
      p(t(url, link(url))),
      p(t("a@e.example", link("mailto:a@e.example"))),
      p(t("u", link())),
      p(t(url, link(url, "t"))),
    ],
    '[a](u "t")\n\n<https://e.org>\n\n<a@e.example>\n\n[u](u)\n\n[https\\://e.org](https://e.org "t")',
  );
  check(
    [p(t("a", link("a \\<>", 'a"\\'))), p(image("a*b", "a(", "t"))],
    '[a](<a \\\\\\<\\>> "a\\"\\\\")\n\n![a\\*b](<a(> "t")',
  );
});

it("keeps the longest mark outside and breaks ties in schema order", () => {
  check(
    [
      p(t("a", bold, link())),
      p(t("a ", link()), t("b", bold, link()), t(" c", link())),
      p(t("a", bold, link()), t(" b", link())),
      p(t("a", bold, italic), t(" b", italic)),
      p(t("a", bold, strike), t(" b", strike)),
      p(t("a", bold, italic)),
    ],
    "**[a](u)**\n\n[a **b** c](u)\n\n[**a** b](u)\n\n***a** b*\n\n~~**a** b~~\n\n***a***",
  );
});

it("keeps punctuation flanking emphasis inside words", () => {
  check(
    [p(t("a"), t("(b)", bold), t("c")), p(t("3"), t("(b)", italic), t("日"))],
    "&#97;**(b)**&#99;\n\n&#51;*(b)*&#26085;",
  );
});

it("escapes block openers on every line", () => {
  for (const [input, expected] of [
    ["1) a", "1\\) a"],
    ["1.", "1\\."],
    ["+", "\\+"],
    ["- b", "\\- b"],
    ["# b", "\\# b"],
    ["---", "\\---"],
    [">", "\\>"],
    ["=", "\\="],
    ["*", "\\*"],
    ["| --- |", "\\| --- |"],
  ] as const) {
    check([p(t(input)), p(t("a"), br, t(input))], expected + "\n\na\\\n" + expected);
  }
});

it("leaves ordinary punctuation alone and protects Markdown text", () => {
  const input =
    "a <b> &copy; 5 < 6 << b >> AT&T $x$ #tag @a@e.example https://e.example www.e.example <!--nosig--> * _ [x]";
  const expected =
    "a \\<b> \\&copy; 5 < 6 << b >> AT&T \\$x\\$ \\#tag \\@a\\@e.example https\\://e.example www\\.e.example \\<!--nosig--> \\* \\_ \\[x\\]";
  check([p(t(input))], expected);
  check([p(t(input))], expected.replaceAll("\\$", "$"), false);
  check([heading("a #")], "## a \\#");
});

it("keeps later list markers within nine digits", () => {
  check(
    [{ ...ordered(item(a), item(b)), attrs: { start: 999999999 } }],
    "999999999. a\n999999999. b",
  );
});

it("protects literal references in destinations and titles", () => {
  check([p(t("a", link("x&amp;", "&#65;")))], '[a](x\\&amp; "\\&#65;")');
});

it("separates tilde info from the opening fence and closes before the next block", () => {
  check([fence("~a`", "x"), a], "~~~ ~a`\nx\n~~~\n\na");
});

it("keeps a hard break at the end of a link", () => {
  check([p(t("a", link()), { ...br, marks: [link()] }, t("c"))], "[a\\\n](u)c");
});

it("keeps a literal host suffix separate from a mention", () => {
  const mention = { type: "mention", attrs: { text: "@a@e.org" } };
  check([p(mention, t(".com"))], "@a@e.org\\.com");
  check([p(mention, t("."))], "@a@e.org.");
  check([p(mention, t(".com", link()))], "@a@e.org[.com](u)");
  check([p(t("a ", bold), { ...mention, marks: [bold] }, t(".com", bold))], "**a @a@e.org\\.com**");
});

it("keeps a link open when emphasis starts later and ends with it", () => {
  check([p(t("a ", link()), t("b", bold, link()))], "[a **b**](u)");
  check(
    [p(t("a ", link()), t("b ", italic, link()), t("c", bold, italic, link()))],
    "[a *b **c***](u)",
  );
});

it("terminates a final HTML block so the page keeps its last line break", () => {
  check([source("htmlBlock", "<img>")], "<img>\n");
});

it("keeps a fenced block after a quote in a tight item", () => {
  check(
    [bullet(item(a, { type: "blockquote", content: [b] }, fence("", "c")), item(a))],
    "- a\n  > b\n  ```\n  c\n  ```\n- a",
  );
});

it("starts a footnote's leading block at the continuation indent", () => {
  for (const [first, body] of [
    [source("htmlBlock", "<div>x</div>"), "<div>x</div>"],
    [fence("", "\tcode"), "```\n    \tcode\n    ```"],
    [bullet(item(a), item(b)), "- a\n    - b"],
  ] as const) {
    check(
      [{ type: "footnoteText", attrs: { label: "1" }, content: [first] }],
      "[^1]:\n    " + body,
    );
  }
});

it("leaves dash runs that cannot open blocks for the page's typography", () => {
  check([p(t("-- text")), p(t("---a---")), p(t("- - -"))], "-- text\n\n---a---\n\n\\- - -");
});
