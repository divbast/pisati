// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Answer, RichBrowser } from "./browser.ts";
import { schema } from "./schema.ts";

export function post(...lines: readonly string[]) {
  return schema.node(
    "doc",
    null,
    lines.map((line) => schema.node("paragraph", null, line ? schema.text(line) : undefined)),
  );
}

export function ok(body: unknown): Answer {
  return { status: 200, body, retryAfter: 0 };
}

export function article(text: string) {
  return ok({ version: 1, maths: true, doc: post(text, "").toJSON() as unknown });
}

export const kept = ok({ kept: true });

export class FakeBrowser implements RichBrowser {
  readonly sent: { url: string; fields: Readonly<Record<string, string>> }[] = [];
  readonly answers: (Answer | Promise<Answer>)[] = [];

  post(url: string, fields: Readonly<Record<string, string>>) {
    this.sent.push({ url, fields });
    return Promise.resolve(this.answers.shift() ?? { status: 0, body: null, retryAfter: 0 });
  }

  later(ms: number, run: () => void) {
    const id = window.setTimeout(run, ms);
    return () => {
      window.clearTimeout(id);
    };
  }
}
