// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { expect, it } from "vite-plus/test";
import type { Answer } from "./browser.ts";
import { open } from "./open.ts";
import { article, FakeBrowser, kept, ok, post } from "./richfixture.ts";

const endpoint = "/blogs/a/editor/";
const doc = article("hello");

it("asks for the document, then the check and opens a kept text", async () => {
  const browser = new FakeBrowser();
  browser.answers.push(doc, kept);
  const result = await open(browser, endpoint, "hello\n", "sans");
  expect(browser.sent).toEqual([
    { url: endpoint + "document", fields: { text: "hello\n", font: "sans" } },
    { url: endpoint + "check", fields: { text: "hello\n", written: "hello", font: "sans" } },
  ]);
  expect(result.kind).toBe("opened");
  if (result.kind === "opened") {
    expect(result.written).toBe("hello");
    expect(result.maths).toBe(true);
    expect(result.doc.eq(post("hello", ""))).toBe(true);
  }
});

it("a text that is not kept is different", async () => {
  const browser = new FakeBrowser();
  browser.answers.push(doc, ok({ kept: false }));
  expect(await open(browser, endpoint, "hello", "sans")).toEqual({ kind: "different" });
});

for (const call of ["document", "check"]) {
  it.each([400, 413, 503, 429, 403, 404, 500, 0])(call + " returns %i", async (status) => {
    const browser = new FakeBrowser();
    if (call === "check") browser.answers.push(doc);
    browser.answers.push({ status, body: null, retryAfter: 0 });
    expect(await open(browser, endpoint, "hello", "sans")).toEqual({
      kind: status === 400 || status === 413 ? "different" : "failed",
    });
    expect(browser.sent).toHaveLength(call === "check" ? 2 : 1);
  });
}

it.each([
  [ok(null)],
  [ok({ version: 2, maths: true, doc: post("hello").toJSON() as unknown })],
  [ok({ version: 1, maths: "true", doc: post("hello").toJSON() as unknown })],
  [ok({ version: 1, maths: true, doc: { type: "unknown" } })],
  [ok({ version: 1, maths: true, doc: { type: "paragraph" } })],
  [ok({ version: 1, maths: true, doc: { type: "doc" } })],
  [doc, ok({ kept: "true" })],
  [doc, ok(null)],
])("an answer that is not ours leaves the text box (%#)", async (...answers: readonly Answer[]) => {
  const browser = new FakeBrowser();
  browser.answers.push(...answers);
  expect(await open(browser, endpoint, "hello", "sans")).toEqual({ kind: "failed" });
  expect(browser.sent).toHaveLength(answers.length);
});
