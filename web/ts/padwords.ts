// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad's word count: the words of the text, as the browser's own
// Intl.Segmenter finds them in the post's language, which counts words in
// scripts that put no space between them, such as Japanese, too. The
// text is the page's own, in each plural form its language has, in the
// form's data-words-<form> attributes, the count in place of {N}.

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
  private readonly segmenters = new Map<string, Intl.Segmenter>();

  /** Shows the count in shown, the words in the page's language, page. */
  constructor(shown: HTMLElement, form: HTMLFormElement, page: string) {
    this.shown = shown;
    this.form = form;
    this.page = page;
    shown.hidden = false;
  }

  /** Shows how many words text holds, read as the language lang. */
  update(text: string, lang: string): void {
    const n = countWords(text, this.segmenter(lang));
    const form = new Intl.PluralRules(this.page).select(n);
    const name = `words${form.charAt(0).toUpperCase()}${form.slice(1)}`;
    const words = this.form.dataset[name] ?? this.form.dataset["wordsOther"] ?? "";
    this.shown.textContent = words.replace("{N}", new Intl.NumberFormat(this.page).format(n));
  }

  /** The word segmenter of lang, the page's for a tag the browser refuses. */
  private segmenter(lang: string): Intl.Segmenter {
    const known = this.segmenters.get(lang);
    if (known !== undefined) {
      return known;
    }
    let made: Intl.Segmenter;
    try {
      made = new Intl.Segmenter(lang === "" ? this.page : lang, { granularity: "word" });
    } catch {
      made = new Intl.Segmenter(this.page, { granularity: "word" });
    }
    this.segmenters.set(lang, made);
    return made;
  }
}
