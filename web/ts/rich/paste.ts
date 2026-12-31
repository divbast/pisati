// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Fragment, Slice, type ResolvedPos } from "@tiptap/pm/model";
import { Plugin } from "@tiptap/pm/state";
import type { EditorView } from "@tiptap/pm/view";

/** Keep one paragraph per line, including empty ones. ProseMirror handles
 * code as a single text node before it invokes this parser. */
export function plainPaste(text: string, context: Pick<ResolvedPos, "parent" | "marks">): Slice {
  const { schema } = context.parent.type;
  const marks = context.marks();
  // A table cell holds one line.
  if (context.parent.type.name.startsWith("table")) {
    const line = text.split(/[\r\n]+/u).join(" ");
    return line ? new Slice(Fragment.from(schema.text(line, marks)), 0, 0) : Slice.empty;
  }
  const lines = text
    .split(/\r\n?|\n/u)
    .map((line) => schema.node("paragraph", null, line ? schema.text(line, marks) : undefined));
  return Slice.maxOpen(Fragment.fromArray(lines));
}

/** Also recognise transfers where the browser only advertises the file type. */
export function hasFiles(
  data: { readonly files: { readonly length: number }; readonly types: readonly string[] } | null,
): boolean {
  return data !== null && (data.files.length > 0 || data.types.includes("Files"));
}

// Only emit markup the editor reads. Quoting each value anew keeps a stray
// delimiter from turning part of a clipboard attribute into another one.
const elements = new Set(
  "article aside section main address header footer figure figcaption nav dl dt dd p div span a b strong i em s strike del blockquote pre code h1 h2 h3 h4 h5 h6 ol ul li table caption thead tbody tfoot tr th td br hr img".split(
    " ",
  ),
);
const empty = new Set(
  "area base br col embed hr img input link meta param source track wbr".split(" "),
);
// ProseMirror reads data-pm-slice separately to reconstruct node context.
// Only the ordinary HTML should determine the pasted document.
// The data-rich names are the values nodes/custom.ts sends with a copy. The
// drawing of a formula or of code is not among them.
const attributes = new Set(
  "href title alt src start class data-rich-node data-rich-tex data-rich-display data-rich-label data-rich-text data-rich-kind data-rich-task data-rich-info data-rich-align data-rich-tight".split(
    " ",
  ),
);
// A cell holds text alone: these become a space inside one.
const blocks = new Set(
  "article aside section main address header footer figure figcaption nav dl dt dd p div blockquote pre h1 h2 h3 h4 h5 h6 ol ul li br hr".split(
    " ",
  ),
);

function readTag(html: string, start: number) {
  const tag = /<(\/?)([a-z][^\t\n\f\r /<>]*)/iuy;
  tag.lastIndex = start;
  const match = tag.exec(html);
  if (match?.[2] === undefined) return null;
  const name = match[2].toLowerCase();
  const end = match[1] === "/";
  let style = "";
  let attrs = "";
  const part =
    /[\t\n\f\r /]*(?:>|([^\t\n\f\r /=<>]+)(?:[\t\n\f\r ]*=[\t\n\f\r ]*(?:"([^"]*)"|'([^']*)'|([^\t\n\f\r <>]*)))?)/uy;
  part.lastIndex = tag.lastIndex;
  for (;;) {
    const item = part.exec(html);
    if (!item) return null;
    if (item[1] === undefined) return { name, end, style, attrs, next: part.lastIndex };
    const key = item[1].toLowerCase();
    const value = item[2] ?? item[3] ?? item[4] ?? "";
    if (key === "style") style = value.toLowerCase();
    else if (attributes.has(key))
      attrs += ` ${key}="${value.replaceAll('"', "&quot;").replaceAll("<", "&lt;")}"`;
  }
}

function formatting(name: string, style: string) {
  const styles = new Map<string, string>();
  for (const declaration of style.split(";")) {
    const colon = declaration.indexOf(":");
    if (colon < 0) continue;
    styles.set(
      declaration.slice(0, colon).trim(),
      declaration
        .slice(colon + 1)
        .replace(/!\s*important\s*$/u, "")
        .trim(),
    );
  }
  const weight = styles.get("font-weight") ?? "";
  // Google Docs uses a normal-weight b around the entire selection.
  const tag = name === "b" && weight === "normal" ? "span" : name;
  const marks = [];
  if (/^(?:bold(?:er)?|[5-9]\d{2})$/u.test(weight)) marks.push("b");
  if (styles.get("font-style") === "italic") marks.push("i");
  const line = styles.get("text-decoration-line") ?? styles.get("text-decoration") ?? "";
  if (line.split(/\s+/u).includes("line-through")) marks.push("s");
  return {
    tag,
    open: marks.map((m) => `<${m}>`).join(""),
    close: marks
      .toReversed()
      .map((m) => `</${m}>`)
      .join(""),
  };
}

function skipContent(html: string, name: string, start: number) {
  const end = /<\/(style|script|iframe|title)(?=[\t\n\f\r />])/giu;
  end.lastIndex = start;
  for (let match = end.exec(html); match; match = end.exec(html)) {
    if (match[1]?.toLowerCase() === name) return readTag(html, match.index)?.next ?? html.length;
  }
  return html.length;
}

function afterComment(html: string, start: number): number {
  if (!html.startsWith("<!", start) && !html.startsWith("<?", start)) return -1;
  const comment = html.startsWith("<!--", start);
  const delimiter = comment ? "-->" : ">";
  const end = html.indexOf(delimiter, start + (comment ? 4 : 2));
  return end < 0 ? html.length : end + delimiter.length;
}

const unread = new Set(["style", "script", "iframe", "title"]);
const cells = new Set(["td", "th"]);
const tableParts = new Set(["table", "thead", "tbody", "tfoot", "tr", "td", "th"]);
const around = new Set(["table", "thead", "tbody", "tfoot", "tr", "colgroup", "col"]);

interface Open {
  readonly name: string;
  /** The end tags of the emphasis its style added. */
  readonly marks: string;
  /** Its own end tag, or "" for an element that is left out. */
  readonly tag: string;
}

/** The elements still open while a paste is cleaned. */
class Opened {
  private readonly stack: Open[] = [];
  /** Where the open elements of each name are in the stack. */
  private readonly places = new Map<string, number[]>();
  private readonly rows = new Map<Open, string>();

  private last(name: string): number {
    return this.places.get(name)?.at(-1) ?? -1;
  }

  private push(open: Open): void {
    const places = this.places.get(open.name) ?? [];
    this.places.set(open.name, places);
    places.push(this.stack.length);
    this.stack.push(open);
  }

  // End the element at to. What is still open inside it is the
  // browser's parser's to end: an end tag of its own could end
  // something twice. Only the emphasis added here must end with it.
  private closed(to: number): string {
    let result = "";
    while (this.stack.length > to) {
      const open = this.stack.pop();
      this.places.get(open?.name ?? "")?.pop();
      result += (open?.marks ?? "") + (this.stack.length === to ? (open?.tag ?? "") : "");
    }
    return result;
  }

  // The editor's rows are all headings or all cells. A row's first
  // cell decides, and the other cells of the row take its kind.
  private kind(name: string): string {
    const row = cells.has(name) ? this.stack[this.last("tr")] : undefined;
    if (!row) return name;
    const first = this.rows.get(row) ?? name;
    this.rows.set(row, first);
    return first;
  }

  /** What one tag adds to the cleaned HTML. */
  tag({ name, end, style, attrs }: Readonly<NonNullable<ReturnType<typeof readTag>>>): string {
    const cell = Math.max(this.last("td"), this.last("th"));
    const flat = blocks.has(name) && cell >= 0;
    const emit = elements.has(name) && !flat;
    let result = flat ? " " : "";
    if (end) {
      // A table's own end tag ends its element from anywhere inside it:
      // one tag left open in a cell must not take in what follows the
      // table. Any other end tag stays inside its cell and its table.
      const at = this.last(name);
      const reach = Math.max(cell, this.last("table"));
      if (at >= 0 && (tableParts.has(name) || at > reach)) return result + this.closed(at);
      return result + (emit ? `</${name}>` : "");
    }
    // A cell or a row ends the cell before it, whose end tag can be left
    // out, unless a table inside that cell is its own.
    if (cell > this.last("table") && (cells.has(name) || name === "tr"))
      result += this.closed(cell);
    // Emphasis fits in a cell, not around a row or a table's other parts.
    const styled = around.has(name) ? "" : style;
    const { tag, open, close } = formatting(this.kind(name), styled);
    if (emit) result += `<${tag}${attrs}>`;
    if (empty.has(name)) return result;
    this.push({ name, marks: close, tag: emit ? `</${tag}>` : "" });
    return result + open;
  }
}

/** Strip styles before the clipboard parser can apply them, keeping
 * supported emphasis as ordinary elements. */
export function cleanPasted(html: string): string {
  const opened = new Opened();
  let result = "";
  let pos = 0;
  while (pos < html.length) {
    const start = html.indexOf("<", pos);
    if (start < 0) return result + html.slice(pos);
    result += html.slice(pos, start);
    const comment = afterComment(html, start);
    const token = comment < 0 ? readTag(html, start) : null;
    if (comment >= 0) pos = comment;
    else if (!token) {
      result += "&lt;";
      pos = start + 1;
    } else if (!token.end && unread.has(token.name)) {
      pos = skipContent(html, token.name, token.next);
    } else {
      pos = token.next;
      result += opened.tag(token);
    }
  }
  return result;
}

// Let the editor read ordinary transfers. Never let it fall back to a
// live paste target when the transfer has no usable content.
export function usablePaste(
  view: { readonly composing: boolean; readonly dom: HTMLElement },
  data: Pick<DataTransfer, "getData">,
) {
  const text =
    data.getData("text/plain") ||
    data.getData("Text") ||
    data.getData("text/uri-list").replaceAll(/\r?\n/gu, " ");
  const html = data.getData("text/html");
  if (!text && !html) return false;
  if (!view.composing) return true;

  // Clipboard access ends with the event. Replay through the same filters
  // after the input method commits, provided this editor is still mounted.
  const { dom } = view;
  const saved = new DataTransfer();
  if (text) saved.setData("text/plain", text);
  if (html) saved.setData("text/html", html);
  dom.addEventListener(
    "compositionend",
    () => {
      queueMicrotask(() => {
        if (!dom.isConnected) return;
        const paste = new Event("paste", { bubbles: true, cancelable: true });
        Object.defineProperty(paste, "clipboardData", { value: saved });
        dom.dispatchEvent(paste);
      });
    },
    { once: true },
  );
  return false;
}

/** Paste as its text what the place cannot hold. ProseMirror throws on
 * some of these, a table with a paragraph into a table cell among them,
 * and the browser would then paste by itself, uncleaned. This comes
 * after every other paste handler. */
export function pasteText(): Plugin {
  return new Plugin({
    props: {
      handlePaste(
        view: Pick<EditorView, "state" | "dispatch">,
        _: unknown,
        slice: Readonly<Slice>,
      ) {
        try {
          view.state.tr.replaceSelection(slice);
          return false;
        } catch {
          const text = slice.content.textBetween(0, slice.content.size, " ");
          const tr = view.state.tr.insertText(text).scrollIntoView();
          view.dispatch(tr.setMeta("paste", true).setMeta("uiEvent", "paste"));
          return true;
        }
      },
    },
  });
}
