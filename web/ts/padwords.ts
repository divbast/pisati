// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad's word count: the words of the text, as the browser's own
// Intl.Segmenter finds them in the post's language, which counts words in
// scripts that put no space between them, such as Japanese, too. The
// text is the page's own, in each plural form its language has, in the
// form's data-words-<form> attributes, the count in place of {N}. The
// pad counts once the writer pauses, so the count, a live region, speaks
// then; it keeps the segmenter of the last language it counted in alone.

import { value } from "./padform.ts";

/** How many words text holds, as segmenter finds them. */
export function countWords(text: string, segmenter: Readonly<Intl.Segmenter>): number {
  let n = 0;
  for (const segment of segmenter.segment(text)) {
    if (segment.isWordLike === true) {
      n += 1;
    }
  }
  return n;
}

/** The word count of one pad, shown in its element. */
export class WordCount {
  private readonly shown: HTMLElement;
  private readonly form: HTMLFormElement;
  private readonly page: string;
  private readonly pause: number;
  private waiting: ReturnType<typeof setTimeout> | undefined;
  // The segmenter of the language last counted in, and that language.
  private cached: Readonly<{ lang: string; segmenter: Intl.Segmenter }> | undefined;

  /**
   * Shows the count of form's text in shown, the words in its page's
   * language; later counts once pause ms pass with no other call.
   */
  constructor(shown: HTMLElement, form: HTMLFormElement, pause: number) {
    this.shown = shown;
    this.form = form;
    this.page = form.ownerDocument.documentElement.lang;
    this.pause = pause;
    shown.hidden = false;
  }

  /** Counts the form's text, read as its language, once typing pauses. */
  later(): void {
    clearTimeout(this.waiting);
    this.waiting = setTimeout(() => {
      this.now();
    }, this.pause);
  }

  /** Counts the form's text now, read as its language. */
  now(): void {
    clearTimeout(this.waiting);
    this.update(value(this.form, "text"), value(this.form, "lang"));
  }

  /** Shows how many words text holds, read as the language lang. */
  private update(text: string, lang: string): void {
    const n = countWords(text, this.segmenter(lang));
    const form = new Intl.PluralRules(this.page).select(n);
    const name = `words${form.charAt(0).toUpperCase()}${form.slice(1)}`;
    const words = this.form.dataset[name] ?? this.form.dataset["wordsOther"] ?? "";
    this.shown.textContent = words.replace("{N}", new Intl.NumberFormat(this.page).format(n));
  }

  /** The word segmenter of lang, the page's for a tag the browser refuses. */
  private segmenter(lang: string): Intl.Segmenter {
    if (this.cached?.lang === lang) {
      return this.cached.segmenter;
    }
    let made: Intl.Segmenter;
    try {
      made = new Intl.Segmenter(lang === "" ? this.page : lang, { granularity: "word" });
    } catch {
      made = new Intl.Segmenter(this.page, { granularity: "word" });
    }
    this.cached = { lang, segmenter: made };
    return made;
  }
}
