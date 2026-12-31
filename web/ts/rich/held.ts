// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

/** What the pad's hidden text box should hold, and what it held, from
 * which editor, when the rich editor took over. That text may differ from
 * the Markdown the editor writes for the same document. */
export function holding(form: HTMLFormElement) {
  const box = form.querySelector<HTMLTextAreaElement>("#text");
  const wrote = form.querySelector<HTMLInputElement>("[name=wrote]");
  if (!box || !wrote) return null;
  let expected = box.value;
  let own = { text: box.value, wrote: wrote.value };
  const put = (text: string, from: string) => {
    box.value = text;
    expected = box.value;
    wrote.value = from;
    box.dispatchEvent(new Event("input", { bubbles: true }));
  };
  return {
    box,
    wrote,
    taken: () => {
      expected = box.value;
      own = { text: box.value, wrote: wrote.value };
    },
    /** Whether something other than the editor changed the hidden box. */
    replaced: () => box.hidden === true && box.value !== expected,
    write: (next: string) => {
      put(next, "rich");
    },
    /** Puts back the text the box held when the editor took over. */
    restore: () => {
      put(own.text, own.wrote);
    },
  };
}
