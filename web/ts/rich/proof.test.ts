// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { readFileSync, writeFileSync } from "node:fs";
import { tests } from "commonmark-spec";
import { expect, it } from "vite-plus/test";
import { atRest } from "./atrest.ts";
import { adjacentMarks, generated, handMade, type Made } from "./made.ts";
import { markedRuns } from "./marked.ts";
import { schema } from "./schema.ts";
import { canonical, shape } from "./shape.ts";
import { write } from "./write.ts";

const dir = "internal/core/render/testdata/editor/";

// Long generated lists take one line for each entry.
function fixture(file: string, data: unknown, lines: readonly unknown[] = []) {
  const path = dir + file;
  if (process.env["UPDATE_FIXTURES"] === "1") {
    const text =
      lines.length > 0
        ? "[\n" + lines.map((line) => JSON.stringify(line)).join(",\n") + "\n]"
        : JSON.stringify(data, null, 2);
    // Leave invisible direction and joining characters visible in reviews.
    const json = text.replaceAll(
      /[\u200B-\u200F\u2028-\u202E\u2066-\u2069\uFEFF]/gu,
      (ch) => "\\u" + Number(ch.codePointAt(0)).toString(16),
    );
    writeFileSync(path, json + "\n");
  }
  expect(JSON.parse(readFileSync(path, "utf8"))).toStrictEqual(data);
}

function proof({ name, maths, doc }: Made) {
  doc.check();
  const rest = atRest(doc, maths);
  rest.check();
  return { name, maths, markdown: write(rest, maths), doc: canonical(rest.toJSON()) };
}

interface Entry {
  readonly name: string;
  readonly maths: boolean;
  readonly doc: unknown;
}

function documents(): readonly Entry[] {
  const data: unknown = JSON.parse(readFileSync(dir + "documents.json", "utf8"));
  if (!Array.isArray(data)) throw new TypeError("Expected documents");
  return data.map((entry: unknown) => {
    if (
      typeof entry !== "object" ||
      entry === null ||
      !("name" in entry) ||
      typeof entry.name !== "string" ||
      !("maths" in entry) ||
      typeof entry.maths !== "boolean" ||
      !("doc" in entry)
    )
      throw new TypeError("Invalid document");
    return { name: entry.name, maths: entry.maths, doc: entry.doc };
  });
}

it("the examples are the specification's", () => {
  expect(tests.length).toBeGreaterThan(0);
  fixture(
    "commonmark.json",
    tests.map(({ number: example, section, markdown }) => ({ example, section, markdown })),
  );
});

it("the schema accepts every document the server builds", () => {
  for (const { doc, name } of documents())
    expect(() => {
      schema.nodeFromJSON(doc).check();
    }, name).not.toThrow();
});

it("the server's documents are at rest", () => {
  for (const { doc, name, maths } of documents())
    expect
      .soft(canonical(atRest(schema.nodeFromJSON(doc), maths).toJSON()), name)
      .toStrictEqual(doc);
});

it("each is written as committed", () => {
  fixture(
    "written.json",
    Object.fromEntries(
      documents().map(({ doc, name, maths }) => [
        name,
        write(atRest(schema.nodeFromJSON(doc), maths), maths),
      ]),
    ),
  );
});

it("the made documents are as committed", () => {
  expect(handMade).toHaveLength(56);
  const random = generated(8, 200);
  expect(random).toHaveLength(200);
  const covered = new Set<string>();
  for (const { doc } of random) {
    covered.add(doc.type.name);
    doc.descendants((node) => {
      covered.add(node.type.name);
      for (const mark of node.marks) covered.add(mark.type.name);
    });
  }
  expect(covered).toStrictEqual(new Set(Object.keys(shape)));
  fixture(
    "made.json",
    [...handMade, ...random, adjacentMarks(8)].map((entry) => proof(entry)),
  );
});

it("the marked runs are as committed", () => {
  const proofs = markedRuns.map((entry) => proof(entry));
  fixture("marks.json", proofs, proofs);
});
