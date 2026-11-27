// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

import { beforeEach, expect, it } from "vite-plus/test";

import { enhanceStrengthLines, levelAttribute, zxcvbnScorer, type Score } from "./strength.ts";

// The words the server writes for each score, as the catalogue words
// them.
const levels = [
  "Strength: very weak",
  "Strength: weak",
  "Strength: fair",
  "Strength: strong",
  "Strength: very strong",
] as const;

// A new-password field and its strength line, as the server renders
// them: the line hidden and empty, holding the words of every score.
beforeEach(() => {
  document.body.innerHTML = `
    <input id="new-password" type="password" autocomplete="new-password">
    <p id="new-password-strength" data-password-strength="new-password" aria-live="polite" hidden
      ${levels.map((words, score) => `data-strength-${score}="${words}"`).join(" ")}></p>`;
});

function field(): HTMLInputElement {
  const found = document.querySelector<HTMLInputElement>("#new-password");
  if (found === null) {
    throw new Error("the fixture has no field");
  }
  return found;
}

function line(): HTMLElement {
  const found = document.querySelector<HTMLElement>("#new-password-strength");
  if (found === null) {
    throw new Error("the fixture has no strength line");
  }
  return found;
}

function type(value: string): void {
  field().value = value;
  field().dispatchEvent(new Event("input", { bubbles: true }));
}

// A scorer that gives each password the score its length says, modulo 5.
function byLength(password: string): Score {
  const scores: readonly Score[] = [0, 1, 2, 3, 4];
  return scores[password.length % 5] ?? 0;
}

it("names each score's attribute after it", () => {
  const scores: readonly Score[] = [0, 1, 2, 3, 4];
  expect(scores.map((score) => levelAttribute(score))).toEqual([
    "data-strength-0",
    "data-strength-1",
    "data-strength-2",
    "data-strength-3",
    "data-strength-4",
  ]);
});

it("shows the line, empty until something is typed", () => {
  enhanceStrengthLines(document, byLength);
  expect(line().hidden).toBe(false);
  expect(line().textContent).toBe("");
});

it.each([0, 1, 2, 3, 4] as const)(
  "says the words of score %i for a password that scores it",
  (score) => {
    enhanceStrengthLines(document, byLength);
    type("x".repeat(score + 15));
    expect(line().textContent).toBe(levels[score]);
  },
);

it("follows each change, and empties the line once the field is empty", () => {
  enhanceStrengthLines(document, byLength);
  type("x".repeat(16));
  expect(line().textContent).toBe("Strength: weak");
  type("x".repeat(19));
  expect(line().textContent).toBe("Strength: very strong");
  type("");
  expect(line().textContent).toBe("");
});

it("leaves a line hidden whose field is not on the page", () => {
  field().remove();
  enhanceStrengthLines(document, byLength);
  expect(line().hidden).toBe(true);
});

it("leaves a line hidden whose id names no input", () => {
  field().replaceWith(Object.assign(document.createElement("div"), { id: "new-password" }));
  enhanceStrengthLines(document, byLength);
  expect(line().hidden).toBe(true);
});

it.each<[string, Score]>([
  ["password", 0],
  ["sunshinesunshine", 0],
  ["letmein123", 1],
  ["Summer2019!", 2],
  ["correct horse", 3],
  ["k8#Qz!v2Lp@w9Rm$", 4],
])("scores %s %i with zxcvbn's dictionaries", (password, score) => {
  expect(zxcvbnScorer()(password)).toBe(score);
});

it("shows zxcvbn's score in the page's words", () => {
  enhanceStrengthLines(document, zxcvbnScorer());
  type("password");
  expect(line().textContent).toBe("Strength: very weak");
  type("k8#Qz!v2Lp@w9Rm$");
  expect(line().textContent).toBe("Strength: very strong");
});
