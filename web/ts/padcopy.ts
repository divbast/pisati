// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad's offline copy: the newest text a save could not get confirmed,
// kept in the browser's storage under pisati-pad:<post public ID>, or
// pisati-pad:new:<account public ID> for a post not yet made, until the
// server confirms a save of exactly that text. A new post's copy is kept
// by its account, so that the account's next new-post pad in this browser
// offers it back, and no other account's does. It is marked with the ID
// of the tab that kept it: the account keeps one, so two new-post tabs
// that both fail to save each keep their own text in turn, the newest
// failure's in the browser and the other's in its tab while that stays
// open. A tab whose first save names its post takes the copy under that
// post only when the copy is its own.

import type { Store } from "./padbrowser.ts";

/** The prefix of the offline copy's key, and of the post's lock. */
export const keyPrefix = "pisati-pad:";

/** The text a save sent: the version it was based on, the title and text. */
export interface Copy {
  readonly version: string;
  readonly title: string;
  readonly text: string;
  // Older and ordinary copies omit the marker.
  readonly wrote?: "rich";
}

/** Whether value is an object, so that its members can be read. */
export function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function isCopy(value: unknown): value is Omit<Copy, "wrote"> & Record<string, unknown> {
  return (
    isObject(value) &&
    typeof value["version"] === "string" &&
    typeof value["title"] === "string" &&
    typeof value["text"] === "string"
  );
}

/** Whether a and b hold the same title and text. */
export function sameText(a: Copy, b: Copy): boolean {
  return a.title === b.title && a.text === b.text;
}

/** The key of a pad's copy: by its post, else by its account. */
export function copyKey(post: string, account: string): string {
  return post === "" ? `${keyPrefix}new:${account}` : `${keyPrefix}${post}`;
}

/** The copy kept in store under key, or undefined for none. */
export function kept(store: Store, key: string): Copy | undefined {
  const raw = store.get(key);
  if (raw === null) {
    return undefined;
  }
  try {
    const copy: unknown = JSON.parse(raw);
    if (!isCopy(copy)) return undefined;
    const { version, title, text } = copy;
    return copy["wrote"] === "rich"
      ? { version, title, text, wrote: "rich" }
      : { version, title, text };
  } catch {
    return undefined;
  }
}

/** Keeps copy in store under key, marked as tab's when tab is given. */
export function keep(store: Store, key: string, copy: Copy, tab?: string): void {
  store.set(key, JSON.stringify(tab === undefined ? copy : { ...copy, tab }));
}

/** Whether the copy under key was kept by tab. */
function keptBy(store: Store, key: string, tab: string): boolean {
  const raw = store.get(key);
  if (raw === null) {
    return false;
  }
  try {
    const copy: unknown = JSON.parse(raw);
    return isObject(copy) && copy["tab"] === tab;
  } catch {
    return false;
  }
}

/** Removes the copy under key when it holds sent's text, which a save confirmed. */
export function confirmed(store: Store, key: string, sent: Copy): void {
  const copy = kept(store, key);
  if (copy !== undefined && sameText(copy, sent)) {
    store.remove(key);
  }
}

/**
 * Moves the copy under from to to when tab kept it; another tab's copy
 * stays under from, for the next pad that offers it.
 */
export function moveCopy(store: Store, from: string, to: string, tab: string): void {
  const raw = store.get(from);
  if (raw !== null && keptBy(store, from, tab)) {
    store.remove(from);
    store.set(to, raw);
  }
}
