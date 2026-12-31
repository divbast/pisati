// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Mark, Node, textblockTypeInputRule, type AnyExtension } from "@tiptap/core";
import { Image } from "@tiptap/extension-image";
import { Table, TableCell, TableHeader, TableRow } from "@tiptap/extension-table";
import { StarterKit } from "@tiptap/starter-kit";
import type { Mark as PMMark } from "@tiptap/pm/model";
import { alignLinks } from "./autolink.ts";
import {
  carriedChoice,
  carriedFlag,
  carriedText,
  choice,
  drawn,
  textAttribute,
  type NodeProps,
} from "./custom.ts";

const line = "(text | image | footnoteMark | maths | hashtag | mention | htmlInline)*";
const tight = carriedFlag("tight", true);

function block(node: Node): Node {
  switch (node.name) {
    case "doc":
      return node.extend({ content: "(block | kept | marker)+" });
    case "heading":
      return node.extend({
        content: line,
        addAttributes: () => ({ level: choice(1, 2, 3, 4, 5, 6) }),
      });
    case "horizontalRule":
      return node.extend({ addInputRules: () => [] });
    case "bulletList":
      return node.extend({ addAttributes: () => ({ tight }) });
    case "orderedList":
      return node.extend({
        // The stock paste handler removes literal numbering from plain text.
        addProseMirrorPlugins: () => [],
        addAttributes: () => ({
          tight,
          start: {
            default: 1,
            validate(value: unknown) {
              if (!Number.isSafeInteger(value) || Number(value) < 0)
                throw new RangeError("Invalid list start");
            },
          },
        }),
      });
    case "listItem":
      return node.extend({
        content: "block+",
        addAttributes: () => ({ task: carriedChoice("task", "", "todo", "done") }),
      });
    case "codeBlock":
      return node.extend({
        addAttributes: () => ({ info: carriedText("info"), html: drawn }),
        addInputRules() {
          return [
            textblockTypeInputRule({
              find: /^(?:`{3}|~{3})([^\s`]+)?\s$/u,
              type: this.type,
              getAttributes: (match: readonly string[]) => ({ info: match[1] ?? "" }),
            }),
          ];
        },
      });
    default:
      return node;
  }
}

// Keep the original address in the document, even when it cannot be
// used in the page. URL alone repairs some malformed addresses.
function parseable(value: string): boolean {
  if (/[ \p{Cc}\\]|%(?![\da-f]{2})/iu.test(value)) return false;
  // Go rejects percent escapes for ASCII bytes in the host. Browsers
  // decode them, so check the original authority before parsing it.
  const authority = /^(?:[A-Za-z][A-Za-z0-9+.-]*:)?\/\/([^/?#]*)/u.exec(value)?.[1];
  if (authority !== undefined) {
    const host = authority.slice(authority.lastIndexOf("@") + 1);
    if (/%[0-7]/u.test(host)) return false;
  }
  return URL.canParse(value, "https://example.org/");
}

export function linkAllowed(value: string, schemes: readonly string[]): boolean {
  const address = value.trim();
  if (!address || !parseable(address)) return false;
  const scheme = /^([^/?#:]*):/u.exec(address)?.[1];
  return scheme === undefined || schemes.includes(scheme.toLowerCase());
}

export function imageAllowed(src: string): boolean {
  return /^[Hh][Tt][Tt][Pp][Ss]:\/\/[^/?#\\\s\p{Z}\p{Cc}]/u.test(src) && parseable(src);
}

export const image = Image.configure({ inline: true }).extend({
  addInputRules: () => [],
  addAttributes: () => ({ src: textAttribute, alt: textAttribute, title: textAttribute }),
  renderHTML({ node }: NodeProps) {
    const src = String(node.attrs["src"]);
    const allowed = imageAllowed(src);
    return [
      "img",
      {
        src: allowed ? src : null,
        alt: String(node.attrs["alt"]),
        title: String(node.attrs["title"]),
      },
    ];
  },
});

// Leave the span attributes the table commands need, but never emit
// column widths or inline styling, even for an aligned cell.
const span = { ...choice(1), parseHTML: () => null };
const singleCell = {
  content: line,
  addAttributes: () => ({
    colspan: span,
    rowspan: span,
    colwidth: { default: null, validate: "null", parseHTML: () => null, rendered: false },
    align: carriedChoice("align", "", "left", "center", "right"),
  }),
};
export const table = [
  Table.configure({ View: null }).extend({ renderHTML: () => ["table", ["tbody", 0]] }),
  TableRow.extend({ content: "tableHeader+ | tableCell+" }),
  TableCell.extend(singleCell),
  TableHeader.extend(singleCell),
];

export function kit(schemes: readonly string[]): AnyExtension {
  const allowed = (url: string): boolean => linkAllowed(url, schemes);
  return StarterKit.configure({
    underline: false,
    link: { openOnClick: false, autolink: true, isAllowedUri: allowed },
  }).extend({
    addExtensions() {
      return (this.parent?.() ?? []).map((part: AnyExtension) => {
        if (part instanceof Node) return block(part);
        if (part instanceof Mark) {
          switch (part.name) {
            case "strike":
              return part.extend({ addInputRules: () => [] });
            // After the three emphasis marks, before code.
            case "link":
              return part.extend({
                priority: 99,
                addProseMirrorPlugins() {
                  return (this.parent?.() ?? []).map((plugin) =>
                    alignLinks(plugin, () => this.editor.view.composing),
                  );
                },
                addInputRules: () => [],
                addAttributes: () => ({ href: textAttribute, title: textAttribute }),
                renderHTML({ mark }: { readonly mark: PMMark }) {
                  const href = String(mark.attrs["href"]);
                  return [
                    "a",
                    { href: allowed(href) ? href : null, title: String(mark.attrs["title"]) },
                    0,
                  ];
                },
              });
            case "code":
              return part.extend({ priority: 98, excludes: "code" });
            default:
              return part;
          }
        }
        return part;
      });
    },
  });
}
