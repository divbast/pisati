// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// A copy an earlier visit of a pad kept in the browser, and never saw
// saved: a post's pad sends it at once; a new post's, which keeps it by
// the account, first shows a notice, the page's line saying so, then Use
// it and Discard it. Its words are the page's own, from the form's data-
// attributes, and it is built with the DOM's own methods.

import type { Store } from "./padbrowser.ts";
import { kept, sameText, type Copy } from "./padcopy.ts";
import { copyOf, field } from "./padform.ts";

/** What restoreKept does with a copy: the notice's words, and each choice. */
export interface Restore {
  readonly words: (name: string) => string;
  readonly use: (copy: Copy) => void;
  readonly discard: () => void;
}

/**
 * Reads the copy kept in store under key and, when it holds another text
 * than doc's pad, uses it at once, or, on a new post's pad (isNew), asks:
 * Use it, with no version, as the pad has none, or Discard it, which
 * removes it. A copy of the pad's own text is removed. It reports whether
 * the writer is asked, when no save may go.
 */
export function restoreKept(
  doc: Document,
  store: Store,
  key: string,
  isNew: boolean,
  then: Restore,
): boolean {
  const form = doc.querySelector<HTMLFormElement>("form[data-pad]");
  const copy = kept(store, key);
  if (form === null || copy === undefined || sameText(copy, copyOf(form))) {
    store.remove(key);
    return false;
  }
  if (!isNew) {
    then.use(copy);
    return false;
  }
  return offerKept(
    doc,
    then.words,
    () => {
      then.use({ ...copy, version: "" });
      field(form, "text")?.focus();
    },
    () => {
      store.remove(key);
      then.discard();
    },
  );
}

/**
 * Shows doc's notice of a kept new post, its words by the form's data-
 * attribute names, and reports whether it has one; Use it calls use,
 * Discard it calls discard, and either hides the notice first.
 */
export function offerKept(
  doc: Document,
  words: (name: string) => string,
  use: () => void,
  discard: () => void,
): boolean {
  const notice = doc.querySelector<HTMLElement>("[data-pad-kept]");
  if (notice === null) {
    return false;
  }
  const line = doc.createElement("p");
  line.id = "pad-kept-line";
  line.textContent = words("newKept");
  const answer = (name: string, label: string, then: () => void): HTMLButtonElement => {
    const b = doc.createElement("button");
    b.type = "button";
    b.value = name;
    b.textContent = label;
    b.addEventListener("click", () => {
      notice.hidden = true;
      notice.removeAttribute("aria-labelledby");
      notice.replaceChildren();
      then();
    });
    return b;
  };
  notice.replaceChildren(
    line,
    answer("use", words("useIt"), use),
    answer("discard", words("discardIt"), discard),
  );
  notice.setAttribute("aria-labelledby", line.id);
  notice.hidden = false;
  return true;
}
