// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import type { Answer, RichBrowser } from "./browser.ts";

export type Drawn =
  | { readonly state: "drawn" | "plain" | "not-one"; readonly html: string }
  | { readonly state: "failed"; readonly retryAfter: number };

function answer({ status, body, retryAfter }: Answer): Drawn {
  if (
    status === 200 &&
    body !== null &&
    typeof body === "object" &&
    "state" in body &&
    "html" in body
  ) {
    const { state, html } = body;
    if ((state === "drawn" || state === "plain" || state === "not-one") && typeof html === "string")
      return { state, html };
  }
  return { state: "failed", retryAfter: status === 503 ? retryAfter : 0 };
}
const pause = 400;
const milliseconds = 1000;

export class Drawer {
  private readonly pending = new Map<string, () => void>();
  private readonly browser: RichBrowser;
  private readonly endpoint: () => string;

  constructor(browser: RichBrowser, endpoint: () => string) {
    this.browser = browser;
    this.endpoint = endpoint;
  }

  cancel(key: string) {
    this.pending.get(key)?.();
    this.pending.delete(key);
  }

  /** A newer ask or a destroyed view also invalidates replies already in flight. */
  ask(key: string, fields: Readonly<Record<string, string>>, done: (answer: Drawn) => void): void {
    this.cancel(key);
    const schedule = (ms: number) => {
      const cancel = this.browser.later(ms, () => {
        void request(cancel);
      });
      this.pending.set(key, cancel);
    };
    const request = async (cancel: () => void) => {
      const result = answer(await this.browser.post(this.endpoint() + "draw", fields));
      if (this.pending.get(key) !== cancel) return;
      this.pending.delete(key);
      if (result.state === "failed" && result.retryAfter > 0)
        schedule(result.retryAfter * milliseconds);
      done(result);
    };
    schedule(pause);
  }
}
