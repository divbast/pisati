// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// What the autosave endpoint and the other tabs say to the pad's script,
// each checked before it is used.

import type { PadMessage } from "./padbrowser.ts";
import { isObject } from "./padcopy.ts";

/** A save the server confirmed: the version it made, when, and the post. */
export interface Saved {
  readonly version: number;
  readonly saved: string;
  readonly post: string;
}

export function isSaved(value: unknown): value is Saved {
  return (
    isObject(value) &&
    Number.isSafeInteger(value["version"]) &&
    typeof value["saved"] === "string" &&
    typeof value["post"] === "string" &&
    /^[a-z0-9]+$/u.test(value["post"])
  );
}

/** Whether value is a refusal, with the line the pad says of it. */
export function isRefusal(value: unknown): value is { problem: string } {
  return isObject(value) && typeof value["problem"] === "string";
}

export function isMessage(value: unknown): value is PadMessage {
  return (
    isObject(value) && typeof value["post"] === "string" && Number.isSafeInteger(value["version"])
  );
}

/** The body of response as JSON, or undefined when it is none. */
export async function bodyOf(response: Response): Promise<unknown> {
  if (response.headers.get("Content-Type") !== "application/json") {
    return undefined;
  }
  try {
    const body: unknown = await response.json();
    return body;
  } catch {
    return undefined;
  }
}
