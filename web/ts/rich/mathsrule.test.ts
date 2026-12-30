// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import { tex } from "./made.ts";
import { oneExpression } from "./mathsrule.ts";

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
    "",
  ])
    expect(oneExpression(source, "inline", false), source).toBe(false);
  for (const source of ["fail", "a\\$b", "x\\\\", "x\\ ", "x\u00A0", "a\nb"])
    expect(oneExpression(source, "inline", false), source).toBe(true);
  for (const source of ["a$$b", "  ", "a$", "a\n\t\nb", "x\\"])
    expect(oneExpression(source, "display", false), source).toBe(false);
  for (const source of ["a$b", " x ", "$", "x\\$"])
    expect(oneExpression(source, "display", false), source).toBe(true);
  for (const source of ["a\n\nb", "a\n~~~\nb", "$", "x\\"])
    expect(oneExpression(source, "block", false), source).toBe(true);
});
it("only refuses bare pipes in a cell", () => {
  expect(oneExpression("a|b", "inline", true)).toBe(false);
  for (const source of ["a\\|b", "\\vert", "a\\\\|b"])
    expect(oneExpression(source, "inline", true)).toBe(true);
});
