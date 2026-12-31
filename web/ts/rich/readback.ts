// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Node as PMNode } from "@tiptap/pm/model";
import { atRest } from "./atrest.ts";
import type { Answer, RichBrowser } from "./browser.ts";
import { canonical } from "./shape.ts";

/** How long the writer must pause before the blog is asked. */
export const pause = 2000;

function object(value: unknown): value is Readonly<Record<string, unknown>> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

// The two sides list the same attributes in different orders.
function sorted(value: unknown): unknown {
  if (Array.isArray(value)) return value.map((item: unknown) => sorted(item));
  if (!object(value)) return value;
  const names = Object.keys(value).toSorted((a, b) => a.localeCompare(b, "en"));
  return Object.fromEntries(names.map((name) => [name, sorted(value[name])]));
}

function same(doc: PMNode, answer: unknown): boolean {
  return (
    JSON.stringify(sorted(canonical(doc.toJSON()))) === JSON.stringify(sorted(canonical(answer)))
  );
}

const nothing = (): void => undefined;

/**
 * After each pause in the writing, ask the blog to read the Markdown the
 * editor wrote, and tell whether it reads a different document from the
 * one shown. Only an answer about the latest text tells anything: a busy
 * blog or a failed request is no reason to alarm the writer.
 */
export function readBack(
  browser: Pick<RichBrowser, "later">,
  send: (written: string) => Promise<Answer>,
  maths: boolean,
  tell: (differs: boolean) => void,
): (written: string, doc: PMNode) => void {
  let latest = 0;
  let busy = false;
  let stop = nothing;
  const ask = async (version: number, written: string, doc: PMNode) => {
    if (busy) {
      // One request at a time: this text waits for the next pause.
      stop = browser.later(pause, () => void ask(version, written, doc));
      return;
    }
    busy = true;
    const { status, body } = await send(written);
    busy = false;
    if (version !== latest) return;
    // A text that is too long is the save's to refuse, in its own words.
    if (status === 400) tell(true);
    else if (status === 200 && object(body)) tell(!same(atRest(doc, maths), body["doc"]));
  };
  return (written, doc) => {
    latest += 1;
    const version = latest;
    stop();
    stop = browser.later(pause, () => void ask(version, written, doc));
  };
}
