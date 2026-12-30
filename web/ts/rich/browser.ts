// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

export interface Answer {
  readonly status: number;
  readonly body: unknown;
  /** Seconds to wait, or zero without a Retry-After header. */
  readonly retryAfter: number;
}

export interface RichBrowser {
  /** Returns status zero if the form cannot be sent or the response read. */
  readonly post: (url: string, fields: Readonly<Record<string, string>>) => Promise<Answer>;
  readonly later: (ms: number, run: () => void) => () => void;
}

const timeout = 15_000;

export const browser: RichBrowser = {
  async post(url, fields) {
    try {
      const response = await fetch(url, {
        method: "POST",
        mode: "same-origin",
        redirect: "error",
        body: new URLSearchParams(fields),
        signal: AbortSignal.timeout(timeout),
      });
      const { status, headers } = response;
      const seconds = headers.get("Retry-After") ?? "";
      const retryAfter =
        /^\d+$/u.test(seconds) && Number.isSafeInteger(Number(seconds)) ? Number(seconds) : 0;
      const json =
        headers.get("Content-Type")?.split(";")[0]?.trim().toLowerCase() === "application/json";
      const body: unknown = status === 200 && json ? await response.json() : null;
      return { status, body, retryAfter };
    } catch {
      return { status: 0, body: null, retryAfter: 0 };
    }
  },
  later(ms, run) {
    const id = window.setTimeout(run, ms);
    return () => {
      window.clearTimeout(id);
    };
  },
};
