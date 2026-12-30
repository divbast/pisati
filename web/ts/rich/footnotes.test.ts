// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import { editing } from "./richfixture.ts";
import { schema } from "./schema.ts";
const mark = schema.node("footnoteMark", { label: "1" });
const note = schema.node("footnoteText", { label: "1" }, schema.node("paragraph"));
it("marks an unused text", () => {
  const { dom } = editing(schema.node("doc", null, note));
  expect(dom.textContent).toContain("Footnote 1");
  expect(dom.textContent).toContain("unused");
});
it("marks a citation with no text", () => {
  const { dom } = editing(schema.node("doc", null, schema.node("paragraph", null, mark)));
  expect(dom.querySelector('[aria-label="Footnote 1"]')?.getAttribute("aria-description")).toBe(
    "missing",
  );
  expect(dom.textContent).toContain("missing");
});
it("lets two marks share one text", () => {
  const { dom } = editing(
    schema.node("doc", null, [schema.node("paragraph", null, [mark, mark]), note]),
  );
  expect(dom.textContent).not.toMatch(/missing|unused/u);
});
