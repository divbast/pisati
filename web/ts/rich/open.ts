// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Node as PMNode } from "@tiptap/pm/model";
import { atRest } from "./atrest.ts";
import type { RichBrowser } from "./browser.ts";
import { schema } from "./schema.ts";
import { docVersion } from "./shape.ts";
import { write } from "./write.ts";

export type Opened =
  | {
      readonly kind: "opened";
      readonly doc: PMNode;
      readonly maths: boolean;
      readonly written: string;
    }
  | { readonly kind: "different" }
  | { readonly kind: "failed" };

function refusal(status: number): Opened {
  return status === 400 || status === 413 ? { kind: "different" } : { kind: "failed" };
}

function object(value: unknown): value is Readonly<Record<string, unknown>> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

/** Use the same spelling for the check and every subsequent edit. */
export function markdown(doc: PMNode, maths: boolean): string {
  return write(atRest(doc, maths), maths);
}

/** Ask the blog to read the post and check that writing it keeps the same page. */
export async function open(
  browser: RichBrowser,
  endpoint: string,
  text: string,
  font: string,
): Promise<Opened> {
  try {
    const { status, body } = await browser.post(endpoint + "document", { text, font });
    if (status !== 200) return refusal(status);
    if (!object(body) || body["version"] !== docVersion || typeof body["maths"] !== "boolean")
      return { kind: "failed" };
    const maths = body["maths"];
    const doc = schema.nodeFromJSON(body["doc"]);
    if (doc.type !== schema.topNodeType) return { kind: "failed" };
    doc.check();
    const written = markdown(doc, maths);
    const check = await browser.post(endpoint + "check", { text, written, font });
    if (check.status !== 200) return refusal(check.status);
    if (!object(check.body) || typeof check.body["kept"] !== "boolean") return { kind: "failed" };
    return check.body["kept"] ? { kind: "opened", doc, maths, written } : { kind: "different" };
  } catch (error) {
    // A lost connection is an answer, not an exception. What arrives
    // here is a fault in the editor, which a report needs to show.
    console.error(error);
    return { kind: "failed" };
  }
}
