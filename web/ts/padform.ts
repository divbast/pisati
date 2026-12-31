// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad's form's fields, as the pad's script reads and sets them.

import type { Copy } from "./padcopy.ts";

/** The field of form named name, a text input or the text box, or null. */
export function field(
  form: HTMLFormElement,
  name: string,
): HTMLInputElement | HTMLTextAreaElement | null {
  const found = form.elements.namedItem(name);
  return found instanceof HTMLInputElement || found instanceof HTMLTextAreaElement ? found : null;
}

/** The value of form's field name, "" for none. */
export function value(form: HTMLFormElement, name: string): string {
  return field(form, name)?.value ?? "";
}

/** Sets form's field name, when it has one, to v. */
export function setValue(form: HTMLFormElement, name: string, v: string): void {
  const found = field(form, name);
  if (found !== null) {
    found.value = v;
  }
}

/** Sets form's version, adding the field to a new post's form, which has none. */
export function setVersion(doc: Document, form: HTMLFormElement, version: string): void {
  let found = field(form, "version");
  if (found === null) {
    found = doc.createElement("input");
    found.type = "hidden";
    found.name = "version";
    form.prepend(found);
  }
  found.value = version;
}

/**
 * Holds each submit of form while busy says a save is in flight, and
 * sends it as the browser would, by the same button, once form gets the
 * event settled: so the form carries the version that save answered with.
 */
export function holdSubmits(form: HTMLFormElement, busy: () => boolean, settled: string): void {
  form.addEventListener("submit", (event) => {
    if (!busy()) {
      return;
    }
    event.preventDefault();
    const { submitter } = event;
    form.addEventListener(
      settled,
      () => {
        form.requestSubmit(submitter instanceof HTMLButtonElement ? submitter : null);
      },
      { once: true },
    );
  });
}

/** Moves a new post's form to the post post, as if its pad were loaded there. */
export function moveForm(form: HTMLFormElement, post: string): void {
  form.dataset["post"] = post;
  form.dataset["autosave"] = `/posts/${post}/autosave`;
  form.action = `/posts/${post}`;
  field(form, "draft")?.remove();
}

/** The version, title and text form holds, as a save sends them. */
export function copyOf(form: HTMLFormElement): Copy {
  return {
    version: value(form, "version"),
    title: value(form, "post-title"),
    text: value(form, "text"),
    ...(value(form, "wrote") === "rich" && { wrote: "rich" }),
  };
}

/** What form sends, as an autosave, URL-encoded: its fields, and do=autosave. */
export function formBody(form: HTMLFormElement): string {
  const body = new URLSearchParams();
  for (const [name, v] of new FormData(form)) {
    if (typeof v === "string") {
      body.append(name, v);
    }
  }
  body.set("do", "autosave");
  return body.toString();
}

/** Puts copy's title and text in form, and its version when it has one. */
export function fill(doc: Document, form: HTMLFormElement, copy: Copy): void {
  setValue(form, "post-title", copy.title);
  setValue(form, "text", copy.text);
  setValue(form, "wrote", copy.wrote ?? "pad");
  if (copy.version !== "") {
    setVersion(doc, form, copy.version);
  }
  form.dispatchEvent(new Event("pisati-pad-filled", { bubbles: true }));
}

/** Puts words in doc's element selector names, when it has one. */
export function say(doc: Document, selector: string, words: string): void {
  const found = doc.querySelector(selector);
  if (found !== null) {
    found.textContent = words;
  }
}

export function watchText(form: HTMLFormElement): void {
  // A kept rich copy may reopen on a plain page without the rich script.
  const box = field(form, "text");
  box?.addEventListener("input", () => {
    if (box.hidden === false) setValue(form, "wrote", "pad");
  });
}

/** Return to the mounted editor after a choice without replacing its history. */
export function focusText(form: HTMLFormElement): void {
  const box = field(form, "text");
  if (box?.hidden === true)
    form.querySelector<HTMLElement>('[data-rich-area] [role="textbox"]')?.focus();
  else box?.focus();
}
