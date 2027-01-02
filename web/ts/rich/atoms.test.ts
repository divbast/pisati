// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import { tagAt, mentionAt, isTagHere, isMentionHere } from "./atoms.ts";

it("reads only the hashtags in the renderer's golden paragraph", () => {
  for (const text of ["tag", "Tag", "日本", "a_b", "Straße", "paren"]) {
    expect(tagAt(text === "paren" ? "(#paren" : " #" + text, text === "paren" ? ")" : " ")).toBe(
      text,
    );
  }
  for (const typed of ["#123", "a#b", "&#35;x", "`#code", "https://e.org/#frag"])
    expect(tagAt(typed, " ")).toBeUndefined();
  // The server turns atoms back to text inside a link. Its brackets
  // alone can also be ordinary opening punctuation.
  expect(tagAt("[#link", "]")).toBe("link");
  expect(tagAt("[#link](https://e.org)", "")).toBeUndefined();
  expect(tagAt("a #tag", " ")).toBe("tag");
  expect(tagAt("a#tag", " ")).toBeUndefined();
});

it("checks the whole tag in Unicode code points", () => {
  const longest = "𐐀".repeat(100);
  expect(tagAt("#" + longest, "")).toBe(longest);
  expect(tagAt("#" + longest + "b", "")).toBeUndefined();
  expect(isTagHere("*", "tag", "")).toBe(false);
  expect(isTagHere(" ", "tag", "s")).toBe(false);
  expect(isTagHere("(", "tag", ")")).toBe(true);
  expect(isTagHere(" ", "می", "\u200C")).toBe(true);
  expect(isTagHere(" ", "می\u200Cروم", "")).toBe(true);
  expect(isTagHere(" ", "می", "\u200Cر")).toBe(false);
  for (const text of ["می\u200C", "\u200Cمی", "می\u200C\u200Cروم"])
    expect(isTagHere(" ", text, "")).toBe(false);
});

it("reads the mentions in the renderer's golden paragraph", () => {
  expect(mentionAt("Hello @alice@example.org", " ")).toBe("@alice@example.org");
  expect(mentionAt("and @Bob@Example.org", ".")).toBe("@Bob@Example.org");
  for (const typed of [
    "@alice",
    "alice@example.org",
    "[@c@e.org](https://e.org)",
    "@a.-b@e.org",
    "@a@-e.org",
    "@a@e.org-",
    "@a@localhost",
    "@a@e..org",
  ])
    expect(mentionAt(typed, "")).toBeUndefined();
  expect(mentionAt("«@a-b.c_d@a--b.e.org", "")).toBe("@a-b.c_d@a--b.e.org");
  for (const next of ["-", "@", "_", "9", "a"])
    expect(isMentionHere(" ", "@a@e.example", next)).toBe(false);
});
