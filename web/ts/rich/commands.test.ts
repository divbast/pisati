// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { Editor } from "@tiptap/core";
import { expect, it } from "vite-plus/test";
import { extensions } from "./schema.ts";

function around(type: string): Editor {
  return new Editor({
    element: document.createElement("div"),
    injectCSS: false,
    extensions: extensions(["https"]),
    content: {
      type: "doc",
      content: [
        {
          type: "paragraph",
          content: [{ type: "text", text: "a" }, { type }, { type: "text", text: "b" }],
        },
      ],
    },
  });
}

it("declines code across a formula without changing the selection's content", () => {
  const editor = around("maths");
  try {
    const before = editor.state.doc;
    editor.commands.setTextSelection({ from: 1, to: 4 });
    expect(editor.commands.toggleCode()).toBe(false);
    expect(editor.commands.setCode()).toBe(false);
    expect(editor.can().toggleCode()).toBe(false);
    editor.commands.keyboardShortcut("Mod-e");
    expect(editor.state.doc.eq(before)).toBe(true);
    editor.commands.setTextSelection({ from: 1, to: 2 });
    expect(editor.commands.toggleCode()).toBe(true);
    expect(editor.isActive("code")).toBe(true);
    editor.state.doc.check();
  } finally {
    editor.destroy();
  }
});

it.each(["hashtag", "mention"])("declines a link across a %s", (type: string) => {
  const editor = around(type);
  const attrs = { href: "https://example.org" };
  try {
    const before = editor.state.doc;
    editor.commands.setTextSelection({ from: 1, to: 4 });
    expect(editor.commands.setLink(attrs)).toBe(false);
    expect(editor.commands.toggleLink(attrs)).toBe(false);
    expect(editor.can().setLink(attrs)).toBe(false);
    expect(editor.state.doc.eq(before)).toBe(true);
    editor.commands.setTextSelection({ from: 1, to: 2 });
    expect(editor.commands.setLink(attrs)).toBe(true);
    expect(editor.isActive("link")).toBe(true);
    editor.state.doc.check();
  } finally {
    editor.destroy();
  }
});

it("autolinks text beside a mention without linking the mention", () => {
  const editor = around("mention");
  try {
    editor.commands.setTextSelection({ from: 3, to: 4 });
    editor.commands.insertContent("https://example.org ");
    editor.state.doc.check();
    expect(editor.state.doc.firstChild?.child(1).marks).toHaveLength(0);
    expect(editor.state.doc.firstChild?.child(2).marks[0]?.type.name).toBe("link");
  } finally {
    editor.destroy();
  }
});

it("keeps autolinks after inline source in bounds", () => {
  const editor = around("mention");
  try {
    editor.commands.insertContentAt(1, {
      type: "htmlInline",
      content: [{ type: "text", text: "<br>" }],
    });
    editor.commands.setTextSelection({ from: 9, to: 10 });
    editor.commands.insertContent("https://example.org ");
    editor.state.doc.check();
    expect(editor.state.doc.firstChild?.firstChild?.textContent).toBe("<br>");
    expect(editor.state.doc.firstChild?.child(2).marks).toHaveLength(0);
    expect(editor.state.doc.firstChild?.child(3).marks[0]?.type.name).toBe("link");
  } finally {
    editor.destroy();
  }
});

it("aligns links in a retained paragraph inside a whole-document replacement", () => {
  const first = {
    type: "paragraph",
    content: [
      { type: "htmlInline", content: [{ type: "text", text: "<br>" }] },
      { type: "mention", attrs: { text: "@writer@example.org" } },
      { type: "text", text: "https://example.org " },
    ],
  };
  const editor = new Editor({
    element: document.createElement("div"),
    injectCSS: false,
    extensions: extensions(["https"]),
    content: { type: "doc", content: [first, { type: "paragraph" }] },
  });
  try {
    expect(editor.state.doc.firstChild?.child(2).marks).toHaveLength(0);
    editor.commands.setContent({
      type: "doc",
      content: [first, { type: "paragraph", content: [{ type: "text", text: "changed" }] }],
    });
    editor.state.doc.check();
    const paragraph = editor.state.doc.firstChild;
    expect(paragraph?.firstChild?.textContent).toBe("<br>");
    expect(paragraph?.child(1).marks).toHaveLength(0);
    expect(paragraph?.child(2).text).toBe("https://example.org");
    expect(paragraph?.child(2).marks[0]?.type.name).toBe("link");
    expect(editor.state.doc.lastChild?.textContent).toBe("changed");
  } finally {
    editor.destroy();
  }
});
