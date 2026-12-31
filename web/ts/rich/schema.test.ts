// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Editor, getSchema } from "@tiptap/core";
import { DOMSerializer, DOMParser as PMParser } from "@tiptap/pm/model";
import { expect, it } from "vite-plus/test";

import every from "../../../internal/core/richdoc/testdata/every.json";
import { extensions, schema } from "./schema.ts";
import { canonical, docVersion } from "./shape.ts";

const paragraph = { type: "paragraph" };
const code = { type: "code" };
const link = { type: "link", attrs: { href: "/post" } };
const marks = [{ type: "bold" }, link];
const hardBreak = { type: "hardBreak" };
const header = { type: "tableHeader" };
const cell = { type: "tableCell" };
const badMaths = { type: "maths", marks: [code] };

it("accepts one of every node", () => {
  expect(every.version).toBe(docVersion);
  const doc = schema.nodeFromJSON(every.doc);
  doc.check();
  expect(canonical(doc.toJSON())).toStrictEqual(every.doc);
});

it("holds what Pisati's Markdown says", () => {
  schema
    .nodeFromJSON({
      type: "doc",
      content: [
        {
          type: "orderedList",
          content: [
            { type: "listItem", attrs: { task: "done" }, content: [{ type: "codeBlock" }] },
            { type: "listItem", content: [paragraph] },
          ],
        },
        {
          type: "paragraph",
          content: [
            { type: "text", text: "word", marks: [...marks, code] },
            { type: "maths", marks },
            { type: "image", marks },
            { ...hardBreak, marks },
          ],
        },
      ],
    })
    .check();
});

it("refuses what Markdown cannot say", () => {
  for (const invalid of [
    { ...cell, content: [paragraph] },
    {
      ...cell,
      content: [{ type: "bulletList", content: [{ type: "listItem", content: [paragraph] }] }],
    },
    { ...header, content: [hardBreak] },
    { ...cell, content: [hardBreak] },
    { type: "heading", content: [hardBreak] },
    { type: "heading", attrs: { level: 7 } },
    { ...cell, attrs: { align: "justify" } },
    { type: "listItem", attrs: { task: "other" }, content: [paragraph] },
    { type: "blockquote", content: [{ type: "kept" }] },
    { type: "footnoteText", content: [{ type: "marker" }] },
    { type: "table", content: [{ type: "tableRow", content: [cell] }] },
    {
      type: "table",
      content: [
        { type: "tableRow", content: [header] },
        { type: "tableRow", content: [header] },
      ],
    },
    { type: "tableRow", content: [header, cell] },
    ...["codeBlock", "htmlBlock", "htmlInline", "kept"].map((type) => ({
      type,
      content: [{ type: "text", text: "code", marks: [code] }],
    })),
    ...["paragraph", "tableHeader", "tableCell", "heading"].flatMap((type) =>
      [badMaths, { type: "hashtag", marks: [link] }, { type: "mention", marks: [link] }].map(
        (child: unknown) => ({ type, content: [child] }),
      ),
    ),
  ]) {
    expect(() => {
      schema.nodeFromJSON(invalid).check();
    }, JSON.stringify(invalid)).toThrow();
  }
});

it("checks the marks in the editor too", () => {
  const editor = new Editor({ extensions: extensions([]), injectCSS: false, element: null });
  try {
    expect(() => {
      editor.schema.nodeFromJSON({ ...paragraph, content: [badMaths] }).check();
    }).toThrow();
  } finally {
    editor.destroy();
  }
});

it("has no underline and no task list", () => {
  expect(schema.marks).not.toHaveProperty("underline");
  expect(schema.nodes).not.toHaveProperty("taskList");
});

it("orders marks as the server writes them", () => {
  expect(Object.keys(schema.marks)).toEqual(["bold", "italic", "strike", "link", "code"]);
});

it("gives a new node the defaults", () => {
  for (const [type, attrs] of Object.entries({
    bulletList: { tight: true },
    orderedList: { tight: true, start: 1 },
    listItem: { task: "" },
    tableCell: { align: "" },
    tableHeader: { align: "" },
    codeBlock: { info: "", html: "" },
    image: { title: "" },
    maths: { display: false, html: "" },
  })) {
    expect(schema.nodes[type]?.createAndFill()?.attrs).toMatchObject(attrs);
  }
});

it("draws no style attribute and treats source as text", () => {
  const fragment = DOMSerializer.fromSchema(schema).serializeFragment(
    schema.nodeFromJSON(every.doc).content,
  );
  expect(fragment.querySelector("[style]")).toBeNull();
  expect(fragment.textContent).toContain("<span>raw</span>");
  expect(fragment.textContent).toContain("<div>raw</div>");
});

it("draws no address the renderer removes", () => {
  const configured = getSchema(extensions(["http", "https", "mailto"]));
  const serializer = DOMSerializer.fromSchema(configured);
  for (const [address, href, src] of [
    ["javascript:x", false, false],
    ["JaVa\tScript:x", false, false],
    ["data:image/png,abc", false, false],
    ["http://e.example/i.png", true, false],
    ["https://e.example", true, true],
    ["/post", true, false],
    ["https://", false, false],
    ["https://e.example/%zz", false, false],
    ["https://%65.example/i", false, false],
    ["//%65.example/i", false, false],
    ["https://example.org/a b", false, false],
    ["https://example.org/a\tb", false, false],
    ["https://example.org/a\nb", false, false],
    ["http\u017F://example.org/i", false, false],
    ["HTTPS://example.org/a%20b", true, true],
  ] as const) {
    const node = configured.nodeFromJSON({
      ...paragraph,
      content: [
        { type: "text", text: "link", marks: [{ type: "link", attrs: { href: address } }] },
        { type: "image", attrs: { src: address, alt: "description" } },
      ],
    });
    const fragment = serializer.serializeFragment(node.content);
    expect(fragment.querySelector("a")?.getAttribute("href"), address).toBe(href ? address : null);
    expect(fragment.querySelector("img")?.getAttribute("src"), address).toBe(src ? address : null);
    expect(fragment.querySelector("img")?.getAttribute("alt")).toBe("description");
    expect(node.toJSON()).toMatchObject({
      content: [{ marks: [{ attrs: { href: address } }] }, { attrs: { src: address } }],
    });
  }
});

it("compares only shared attributes and clears drawn HTML", () => {
  expect(
    canonical({ type: "maths", attrs: { tex: "a", display: false, html: "<math/>", extra: 1 } }),
  ).toStrictEqual({ type: "maths", attrs: { tex: "a", display: false, html: "" } });
});

it("draws the full document in an editor without inline styles", () => {
  const element = document.createElement("div");
  const editor = new Editor({
    element,
    content: every.doc,
    extensions: extensions(["https"]),
    injectCSS: false,
  });
  try {
    editor.state.doc.check();
    expect(element.querySelector("table")).not.toBeNull();
    expect(element.querySelector("[style]")).toBeNull();
  } finally {
    editor.destroy();
  }
});

it("refuses merged and resized cells in JSON", () => {
  for (const type of ["tableCell", "tableHeader"]) {
    for (const attrs of [{ colspan: 2 }, { rowspan: 2 }, { colwidth: [123] }]) {
      expect(() => {
        schema.nodeFromJSON({ type, attrs }).check();
      }).toThrow();
    }
  }
});

it("discards spans and widths when reading a pasted table", () => {
  const table = document.createElement("table");
  for (const tag of ["th", "td"] as const) {
    const element = document.createElement(tag);
    element.textContent = tag;
    element.colSpan = 2;
    element.rowSpan = 2;
    element.setAttribute("colwidth", "123");
    table.insertRow().append(element);
  }
  const container = document.createElement("div");
  container.append(table);
  const parsed = PMParser.fromSchema(schema).parse(container);
  parsed.check();
  const single = { colspan: 1, rowspan: 1, colwidth: null };
  expect(parsed.toJSON()).toMatchObject({
    content: [
      {
        type: "table",
        content: [
          { content: [{ type: "tableHeader", attrs: single }] },
          { content: [{ type: "tableCell", attrs: single }] },
        ],
      },
    ],
  });
});
