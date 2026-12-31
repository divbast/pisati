// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import { codeRuns } from "./runs.ts";

const html =
  '<pre class="chroma"><code><span class="line"><span class="cl"><span class="kn">go</span><span class="w"> </span><span class="p">&lt;</span><span class="w">\n</span></span></span></code></pre>';
it("maps Chroma tokens to the block with or without the closing fence newline", () => {
  const runs = [
    { from: 0, to: 2, classes: "kn" },
    { from: 2, to: 3, classes: "w" },
    { from: 3, to: 4, classes: "p" },
  ];
  expect(codeRuns(html, "go <")).toEqual(runs);
  expect(codeRuns(html, "go <\n")).toEqual([...runs, { from: 4, to: 5, classes: "w" }]);
  for (const wrong of ["no <", "go ", "go <\n\n"]) expect(codeRuns(html, wrong)).toEqual([]);
});
it("only accepts token classes", () => {
  expect(
    codeRuns(html.replace("kn", "rich-on"), "go <").some((run) => run.classes.includes("rich-on")),
  ).toBe(false);
});
