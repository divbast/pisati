// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Mark, Node as PMNode } from "@tiptap/pm/model";
import { MarkdownSerializer, type MarkdownSerializerState } from "prosemirror-markdown";
import { destination, literal, textOf } from "./escape.ts";
import { marking, ordered } from "./marking.ts";

const fenceBlocks = new Set(["codeBlock", "mathsBlock", "heading", "horizontalRule"]);

/** Whether a tight item's two blocks need a blank line to stay separate. */
export function needsBlank(before: PMNode, after: PMNode): boolean {
  if (fenceBlocks.has(before.type.name)) return false;
  if (
    before.type.name === "blockquote" &&
    (after.type.name === "codeBlock" || after.type.name === "mathsBlock")
  )
    return false;
  if (before.type.name !== "paragraph") return true;
  if (fenceBlocks.has(after.type.name) || after.type.name === "blockquote") return false;
  if (
    after.type.name === "bulletList" ||
    (after.type.name === "orderedList" && after.attrs["start"] === 1)
  ) {
    const first = after.firstChild?.firstChild;
    return first?.type.name === "paragraph" && first.childCount === 0;
  }
  return true;
}

function auto(mark: Mark, parent: PMNode, index: number): boolean {
  const node = parent.child(index);
  if (
    mark.attrs["title"] !== "" ||
    !node.isText ||
    node.marks.at(-1) !== mark ||
    mark.isInSet(parent.maybeChild(index - 1)?.marks ?? []) ||
    mark.isInSet(parent.maybeChild(index + 1)?.marks ?? [])
  )
    return false;
  const text = node.textContent;
  const href = String(mark.attrs["href"]);
  return (
    (href === text && /^[a-z][a-z0-9+.-]+:[^\s<>]*$/iu.test(text)) ||
    (href === "mailto:" + text && /^[^\s<>@]+@[^\s<>@]+$/u.test(text))
  );
}

function fence(text: string, symbol: string, min: number): string {
  let length = min;
  for (const run of text.matchAll(symbol === "`" ? /`+/gu : /~+/gu))
    length = Math.max(length, run[0].length + 1);
  return symbol.repeat(length);
}

function fenced(text: string, info: string): string {
  const delim = fence(text, info.includes("`") ? "~" : "`", 3);
  const separator = info.startsWith("~") && delim.startsWith("~") ? " " : "";
  return delim + separator + info + "\n" + (text === "" ? "" : text + "\n") + delim;
}

function ticks(text: string, open: boolean): string {
  const delim = fence(text, "`", 1);
  const pad =
    text.startsWith("`") ||
    text.endsWith("`") ||
    (text.startsWith(" ") && text.endsWith(" ") && /[^ ]/u.test(text));
  if (!pad) return delim;
  return open ? delim + " " : " " + delim;
}

function inCell(parent: PMNode, value: string): string {
  return parent.type.name === "tableCell" || parent.type.name === "tableHeader"
    ? value.replaceAll("|", "\\|")
    : value;
}

type State = Pick<
  MarkdownSerializerState,
  "esc" | "write" | "render" | "renderInline" | "renderContent"
> & {
  readonly options: { readonly tightLists?: boolean };
};
type Render = (state: State, node: PMNode, parent: PMNode, index: number) => void;
type Renderers = Readonly<Record<string, Render>>;

// Control block separators here because renderList cannot vary the
// separator between two blocks within an item.
function block(render: Render): Render {
  return (state, node, parent, index) => {
    if (index > 0) {
      const tight = state.options.tightLists === true && !needsBlank(parent.child(index - 1), node);
      state.write(tight ? "\n" : "\n\n");
    }
    render(state, node, parent, index);
  };
}

function listMarker(parent: PMNode, index: number, orderedList: boolean): string {
  let alternate = false;
  for (let i = index - 1; i >= 0 && parent.child(i).type === parent.child(index).type; i--)
    alternate = !alternate;
  if (orderedList) return alternate ? ")" : ".";
  return alternate ? "*" : "-";
}

// Only the first number sets the start. Keep every marker within
// CommonMark's nine digits, including the continuation indent.
function ordinal(node: PMNode, index: number): string {
  return String(Math.min(999_999_999, Number(node.attrs["start"]) + index));
}

function list(state: State, node: PMNode, parent: PMNode, index: number): void {
  const numbered = node.type.name === "orderedList";
  const marker = listMarker(parent, index, numbered);
  node.forEach((item, _, i) => {
    const prefix = (numbered ? ordinal(node, i) : "") + marker + " ";
    if (i > 0) state.write(node.attrs["tight"] === true ? "\n" : "\n\n");
    state.write(prefix);
    state.render(item, node, i);
  });
}

function indent(markdown: string, width: number): string {
  return markdown.replaceAll(/\n(?=[^\n])/gu, "\n" + " ".repeat(width));
}

function cell(state: State, node: PMNode): void {
  state.write(" ");
  state.renderInline(ordered(node));
  state.write(" |");
}

function delimiter(cellNode: PMNode): string {
  switch (cellNode.attrs["align"]) {
    case "left":
      return ":--";
    case "right":
      return "--:";
    case "center":
      return ":-:";
    default:
      return "---";
  }
}

function source(state: State, node: PMNode): void {
  state.write(node.textContent);
}

const blocks: Renderers = {
  paragraph: block((state, node) => {
    state.renderInline(ordered(node));
  }),
  heading: block((state, node) => {
    state.write("#".repeat(Number(node.attrs["level"])) + " ");
    state.renderInline(ordered(node), false);
  }),
  horizontalRule: block((state) => {
    state.write("___");
  }),
  codeBlock: block((state, node) => {
    state.write(fenced(node.textContent, String(node.attrs["info"])));
  }),
  mathsBlock: block((state, node) => {
    state.write(fenced(String(node.attrs["tex"]), "math"));
  }),
  table: block((state, node) => {
    state.renderContent(node);
  }),
  tableRow(state, row, _parent, index) {
    state.write(index === 0 ? "|" : "\n|");
    state.renderContent(row);
    if (index === 0) state.write("\n| " + row.content.content.map(delimiter).join(" | ") + " |");
  },
  tableCell: cell,
  tableHeader: cell,
  marker: block((state, node) => {
    state.write("<!--" + String(node.attrs["kind"]) + "-->");
  }),
  htmlBlock: block(source),
  kept: block(source),
};

const star: MarkdownSerializer["marks"][string] = {
  open: (_state: State, mark, parent, index) => marking(parent).delimiter(mark, index, true),
  close: (_state: State, mark, parent, index) => marking(parent).delimiter(mark, index, false),
};

const marks: MarkdownSerializer["marks"] = {
  bold: star,
  italic: star,
  strike: { open: "~~", close: "~~" },
  link: {
    open(_state: State, mark, parent, index) {
      return auto(mark, parent, index) ? "<" : "[";
    },
    close(_state: State, mark, parent, index) {
      return auto(mark, parent, index - 1)
        ? ">"
        : "](" +
            inCell(parent, destination(String(mark.attrs["href"]), String(mark.attrs["title"]))) +
            ")";
    },
  },
  code: {
    open(_state: State, _mark, parent, index) {
      return ticks(parent.child(index).textContent, true);
    },
    close(_state: State, _mark, parent, index) {
      return ticks(parent.child(index - 1).textContent, false);
    },
  },
};

function inlines(maths: boolean): Renderers {
  return {
    htmlInline: source,
    hardBreak(state) {
      state.write("\\\n");
    },
    footnoteMark(state, node) {
      state.write("[^" + String(node.attrs["label"]) + "]");
    },
    hashtag(state, node) {
      state.write("#" + String(node.attrs["text"]));
    },
    mention(state, node) {
      state.write(String(node.attrs["text"]));
    },
    maths(state, node) {
      const dollar = node.attrs["display"] === true ? "$$" : "$";
      state.write(dollar + String(node.attrs["tex"]) + dollar);
    },
    image(state, node, parent) {
      const alt = literal(state, String(node.attrs["alt"]), maths);
      state.write(
        inCell(
          parent,
          "![" +
            alt +
            "](" +
            destination(String(node.attrs["src"]), String(node.attrs["title"])) +
            ")",
        ),
      );
    },
    text(state, node, parent, index) {
      const inner = node.marks.at(-1);
      const raw =
        inner?.type.name === "code" || (inner?.type.name === "link" && auto(inner, parent, index));
      state.write(
        inCell(parent, raw ? node.textContent : textOf(state, node, parent, index, maths)),
      );
    },
  };
}

/** Serialize a document at rest in Pisati's Markdown dialect. */
export function write(doc: PMNode, maths: boolean): string {
  const nodes: Renderers = {
    ...blocks,
    ...inlines(maths),
    blockquote: block((state, node) => {
      state.write(
        serializer
          .serialize(node)
          .split("\n")
          .map((line) => (line === "" ? ">" : "> " + line))
          .join("\n"),
      );
    }),
    bulletList: block(list),
    orderedList: block(list),
    listItem(state, item, parent, index) {
      const width = parent.type.name === "orderedList" ? ordinal(parent, index).length + 2 : 2;
      const task = String(item.attrs["task"]);
      if (task === "done" || task === "todo") state.write(task === "done" ? "[x] " : "[ ] ");
      state.write(
        indent(serializer.serialize(item, { tightLists: Boolean(parent.attrs["tight"]) }), width),
      );
    },
    footnoteText: block((state, node) => {
      // A leading space before a fence, list or raw HTML becomes part
      // of the block indentation, changing the source on later lines.
      const gap = node.firstChild?.type.name === "paragraph" ? " " : "\n    ";
      state.write(
        "[^" + String(node.attrs["label"]) + "]:" + gap + indent(serializer.serialize(node), 4),
      );
    }),
  };
  // atRest already trims emphasis around breaks. The serializer's
  // hardBreakNodeName filter would also strip a link ending on a break.
  const serializer = new MarkdownSerializer(nodes, marks);
  const markdown = serializer.serialize(doc);
  // A raw HTML block includes its line ending in the published markup.
  return doc.lastChild?.type.name === "htmlBlock" ? markdown + "\n" : markdown;
}
