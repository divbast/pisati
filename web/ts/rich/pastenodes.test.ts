// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import { markdown } from "./open.ts";
import { cleanPasted } from "./paste.ts";
import { editing, post } from "./richfixture.ts";
import { schema } from "./schema.ts";

const para = (text: string, label = "") =>
  schema.node("paragraph", null, [
    ...(text ? [schema.text(text)] : []),
    ...(label ? [schema.node("footnoteMark", { label })] : []),
  ]);
const note = (label: string, text: string) => schema.node("footnoteText", { label }, para(text));

function pasted(html: string, into = post("")) {
  const { editor } = editing(into);
  editor.commands.setTextSelection(editor.state.doc.content.size - 1);
  editor.view.pasteHTML(html);
  return markdown(editor.state.doc, true);
}

it.each([
  ["an HTML block", schema.node("htmlBlock", null, schema.text("<div>x</div>"))],
  ["a footnote's text", note("1", "note")],
])("brings %s that was cut alone back as it was", (_, node) => {
  const { editor } = editing(schema.node("doc", null, [para("a", "1"), node, para("")]));
  const before = markdown(editor.state.doc, true);
  editor.commands.setNodeSelection(editor.state.doc.child(0).nodeSize);
  const { dom } = editor.view.serializeForClipboard(editor.state.selection.content());
  editor.commands.deleteSelection();
  editor.commands.setTextSelection(editor.state.doc.content.size - 1);
  editor.view.pasteHTML(dom.innerHTML);
  expect(markdown(editor.state.doc, true)).toBe(before);
});

it("gives a pasted footnote a label of its own beside one with the same label", () => {
  const from = editing(schema.node("doc", null, [para("q", "1"), note("1", "q note")]));
  from.editor.commands.selectAll();
  const { dom } = from.editor.view.serializeForClipboard(from.editor.state.selection.content());
  const into = schema.node("doc", null, [para("p", "1"), note("1", "p note"), para("")]);
  expect(pasted(dom.innerHTML, into)).toBe("p[^1]\n\n[^1]: p note\n\nq[^2]\n\n[^2]: q note");
});

it.each([
  [
    "row headings",
    "<table><tr><th>h</th><th>i</th></tr><tr><th>r1</th><td>1</td></tr></table>",
    "| h | i |\n| --- | --- |\n| r1 | 1 |",
  ],
  [
    "a tag left open in a cell",
    "<table><tr><td><p>a</td></tr></table><p>one</p><h2>two</h2>",
    "| a |\n| --- |\n\none\n\n## two",
  ],
  [
    "end tags left out",
    "<div><table><tr><td>a</div><td>b<tr><td>c<td>d</table><p>one</p></div><p>two</p>",
    "| a | b |\n| --- | --- |\n| c | d |\n\none\n\ntwo",
  ],
])("reads a pasted table with %s, and what follows it", (_, html, written) => {
  expect(pasted(html)).toBe(written);
});

it("reads forged TeX that is not one formula as text", () => {
  const forged = "a$ [l](https://evil.example) $b";
  expect(pasted(`<p>a <span data-rich-node="maths" data-rich-tex="${forged}">t</span></p>`)).toBe(
    "a t",
  );
});

it.each([
  ["a formula of two lines", schema.node("paragraph", null, schema.node("maths", { tex: "a\nb" }))],
  ["a maths block with an empty line", schema.node("mathsBlock", { tex: "a\n\nb" })],
])("carries %s, which the blog reads, through a copy and a paste", (_, node) => {
  const { editor } = editing(schema.node("doc", null, node));
  const before = markdown(editor.state.doc, true);
  editor.commands.selectAll();
  const { dom } = editor.view.serializeForClipboard(editor.state.selection.content());
  editor.view.pasteHTML(dom.innerHTML);
  expect(markdown(editor.state.doc, true)).toBe(before);
});

it("refuses forged TeX that hides a dollar behind a line break", () => {
  const forged = "a$ [l](https://evil.example) $b&#10;c";
  expect(pasted(`<p><span data-rich-node="maths" data-rich-tex="${forged}">t</span></p>`)).toBe(
    "t",
  );
});

it("ends emphasis it added from a style where the styled element ends", () => {
  expect(cleanPasted('<ul><li style="font-weight:bold">one<li>two</ul><p>after</p>')).toBe(
    "<ul><li><b>one<li>two</b></ul><p>after</p>",
  );
  expect(cleanPasted("<div><p>one<p>two</div><table><p>a<p>b</table>")).toBe(
    "<div><p>one<p>two</div><table><p>a<p>b</table>",
  );
});

it.each<readonly [string, boolean, readonly string[]]>([
  ["moved", true, ["1"]],
  ["copied", false, ["1", "2"]],
])("gives a footnote's text that a drag %s the label it then needs", (_, move, labels) => {
  const { editor } = editing(schema.node("doc", null, [para("p", "1"), note("1", "n"), para("")]));
  const from = editor.state.doc.child(0).nodeSize;
  const text = editor.state.doc.child(1);
  const tr = editor.state.tr.insert(editor.state.doc.content.size, text);
  if (move) tr.delete(from, from + text.nodeSize);
  editor.view.dispatch(tr.setMeta("uiEvent", "drop"));
  const found = editor.state.doc.children.filter((node) => node.type.name === "footnoteText");
  expect(found.map((node) => String(node.attrs["label"]))).toEqual(labels);
});

it("adds no emphasis around the parts of a table, and keeps an end tag in its table", () => {
  expect(cleanPasted('<table><tr style="font-weight:bold"><td>a</table><p>after</p>')).toBe(
    "<table><tr><td>a</table><p>after</p>",
  );
  const stray = "<div><table><tr><th>a</th></div><th>b</th></tr></table></div>";
  expect(cleanPasted(stray)).toBe(stray);
  expect(cleanPasted('<table><colgroup style="font-weight:bold"><col><tr><td>a</table>')).toBe(
    "<table><tr><td>a</table>",
  );
});

it("leaves one text under a label when a drag takes half of a footnote's text away", () => {
  const [first, second] = [para("a", "1"), para("para")];
  const blocks = [first, second, note("1", "NOTE"), para("last")];
  const { editor } = editing(schema.node("doc", null, blocks));
  const from = first.nodeSize + 1;
  editor.commands.setTextSelection({ from, to: from + second.nodeSize + 4 });
  const slice = editor.state.selection.content();
  const tr = editor.state.tr.deleteSelection();
  const end = tr.doc.content.size;
  editor.view.dispatch(tr.replaceRange(end, end, slice).setMeta("uiEvent", "drop"));
  const texts: string[] = [];
  editor.state.doc.descendants((node) => {
    if (node.type.name === "footnoteText") texts.push(`${node.attrs["label"]}:${node.textContent}`);
  });
  expect(texts).toEqual(["1:E", "2:NOT"]);
});

it("pastes what a table cell cannot hold as its text", () => {
  const table = "<table><tr><th>h</th></tr><tr><td>c</td></tr></table>";
  const { editor } = editing(post(""));
  editor.view.pasteHTML(table);
  editor.commands.setTextSelection(3);
  editor.view.pasteHTML(`${table}<p>x</p>`);
  expect(markdown(editor.state.doc, true)).toBe("| h c xh |\n| --- |\n| c |");
});
