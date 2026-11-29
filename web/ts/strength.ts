// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The line under a new password's field that says how strong the
// password is, as it is typed. It only advises: the server enforces the
// password's rules, and the page works without it. Its words are the
// page's own, in data- attributes the server writes from its catalogue,
// one for each score; the scoring library's own words never reach the
// page.

import { ZxcvbnFactory } from "@zxcvbn-ts/core";
import { adjacencyGraphs, dictionary as commonWords } from "@zxcvbn-ts/language-common";
import { dictionary as englishWords } from "@zxcvbn-ts/language-en";

/** A password's score, as zxcvbn gives it: 0, too guessable, to 4, very unguessable. */
export type Score = 0 | 1 | 2 | 3 | 4;

/** Scores a password; the tests give one of their own. */
export type Scorer = (password: string) => Score;

/** The attribute that marks a strength line, holding the id of its field. */
const marker = "data-password-strength";

/** The attribute of a line that holds the words of score, as data-strength-2. */
export function levelAttribute(score: Score): string {
  return `data-strength-${score}`;
}

/**
 * Enhances each strength line in doc: an element marked
 * data-password-strength, whose value is the id of the password field it
 * tells of, which the server renders hidden and empty. It shows the line,
 * and whenever the field's value changes sets the line's text to the
 * words the line holds for the score that score gives the value, in its
 * data-strength-{score} attribute, or empties it while the field is
 * empty. The line is a polite live region, as the server renders it, so
 * that a screen reader tells of each new level once the reader pauses. A
 * line whose field is not an input on the page stays hidden.
 */
export function enhanceStrengthLines(doc: Document, score: Scorer): void {
  for (const line of doc.querySelectorAll<HTMLElement>(`[${marker}]`)) {
    const field = doc.querySelector(`#${CSS.escape(line.getAttribute(marker) ?? "")}`);
    if (!(field instanceof HTMLInputElement)) {
      continue;
    }
    const show = (): void => {
      line.textContent =
        field.value === "" ? "" : (line.getAttribute(levelAttribute(score(field.value))) ?? "");
    };
    line.hidden = false;
    field.addEventListener("input", show);
    show();
  }
}

/**
 * The scorer of zxcvbn-ts, with its common and English dictionaries and
 * keyboard layouts: the score alone, never its feedback, whose words are
 * the library's.
 */
export function zxcvbnScorer(): Scorer {
  const zxcvbn = new ZxcvbnFactory({
    graphs: adjacencyGraphs,
    dictionary: { ...commonWords, ...englishWords },
  });
  return (password) => zxcvbn.check(password).score;
}
