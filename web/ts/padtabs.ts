// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad's notes of other tabs: the post's lock, pisati-pad:<post>,
// which the first tab holds and another is warned of while it waits for
// it, and the versions other tabs say they saved.

import { isMessage } from "./padanswer.ts";
import type { RequestLock } from "./padbrowser.ts";
import { keyPrefix } from "./padcopy.ts";

/** A promise that never settles, which keeps a lock for the page's life. */
function forever(): Promise<void> {
  return new Promise<void>(() => {
    // Never settled: the lock goes when the page does.
  });
}

/** Shows words among a pad's notes, or takes them away. */
export type Note = (words: string, shown: boolean) => void;

/** The notes of one pad, all of them shown together by say. */
export function notes(say: (words: string) => void): Note {
  const on = new Set<string>();
  return (words, shown) => {
    if (shown) {
      on.add(words);
    } else {
      on.delete(words);
    }
    say([...on].join(" "));
  };
}

/**
 * Holds the lock of post, noting otherTab while another tab holds it, and
 * taking it, and the note away, once that tab lets it go.
 */
export function holdLock(
  requestLock: RequestLock,
  post: string,
  note: Note,
  otherTab: string,
): void {
  const name = `${keyPrefix}${post}`;
  void requestLock(name, { ifAvailable: true }, (granted) => {
    if (granted) {
      return forever();
    }
    note(otherTab, true);
    void requestLock(name, {}, () => {
      note(otherTab, false);
      return forever();
    });
    return Promise.resolve();
  });
}

/** Whether message, from another tab, says post was saved past version. */
export function newerThan(message: unknown, post: string, version: number): boolean {
  return isMessage(message) && post !== "" && message.post === post && message.version > version;
}
