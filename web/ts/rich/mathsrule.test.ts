// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import { tex } from "./made.ts";
import { oneExpression, refusal } from "./mathsrule.ts";

it("follows the post parser at the expression's delimiters", () => {
  for (const form of ["inline", "display", "block"] as const) {
    for (const source of tex) expect(oneExpression(source, form, false), source).toBe(true);
  }
  for (const source of [
    "a$b",
    "a\n\nb",
    " x",
    "x ",
    "$x$",
    "a\\\\$b",
    "x\\",
    "\u00A0x",
    "a\n b",
    "a\nb",
    "",
  ])
    expect(oneExpression(source, "inline", false), source).toBe(false);
  for (const source of ["fail", "a\\$b", "x\\\\", "x\\ ", "x\u00A0"])
    expect(oneExpression(source, "inline", false), source).toBe(true);
  for (const source of ["a$$b", "  ", "a$", "$", "$$a", "a\n\t\nb", "x\\"])
    expect(oneExpression(source, "display", false), source).toBe(false);
  for (const source of ["a$b", " x ", "$a", "x\\$"])
    expect(oneExpression(source, "display", false), source).toBe(true);
  for (const source of ["a\n\nb", "a\n~~~\nb", "$", "x\\"])
    expect(oneExpression(source, "block", false), source).toBe(true);
});
it.each([
  ["", "unfinished"],
  ["x\\", "unfinished"],
  ["x ", "unfinished"],
  ["a\n+ b", "line"],
  ["a$b", "not-one"],
])("says why %j is refused inside the text", (source: string, why: string) => {
  expect(refusal(source, "inline", false)).toBe(why);
  expect(refusal("a\n+ b", "display", false)).toBe("line");
  expect(refusal("a\n+ b", "block", false)).toBe("");
});
it("only refuses bare pipes in a cell", () => {
  expect(oneExpression("a|b", "inline", true)).toBe(false);
  for (const source of ["a\\|b", "\\vert", "a\\\\|b"])
    expect(oneExpression(source, "inline", true)).toBe(true);
});
