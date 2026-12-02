// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The pad's panel of two versions: when a save was based on a version
// that is no longer the post's, the server's copy and the writer's own,
// each in a box that is read only, and a button for each. Its words are
// the page's own, from the form's data- attributes. It is built with the
// DOM's own methods, and every text goes in as text.

import { isObject } from "./padcopy.ts";

/** One setting as the page of two versions shows it: its label and value. */
export interface Shown {
  readonly label: string;
  readonly value: string;
}

/**
 * The server's copy, which a save based on an older version gets back,
 * with its title and settings, and the writer's as sent, each as the page
 * of two versions shows them.
 */
export interface Theirs {
  readonly version: number;
  readonly title: string;
  readonly text: string;
  readonly saved: string;
  readonly settings: readonly Shown[];
  readonly yours: readonly Shown[];
}

function isShownList(value: unknown): value is readonly Shown[] {
  return (
    Array.isArray(value) &&
    value.every(
      (s: unknown) =>
        isObject(s) && typeof s["label"] === "string" && typeof s["value"] === "string",
    )
  );
}

export function isTheirs(value: unknown): value is Theirs {
  return (
    isObject(value) &&
    Number.isSafeInteger(value["version"]) &&
    typeof value["title"] === "string" &&
    typeof value["text"] === "string" &&
    typeof value["saved"] === "string" &&
    isShownList(value["settings"]) &&
    isShownList(value["yours"])
  );
}

/** Which text the writer keeps. */
export type Choice = "mine" | "theirs";

/** The panel's words, by the name of the form's data- attribute. */
type Words = (name: string) => string;

/**
 * A box, read only, holding text, labelled label, with settings after it,
 * each its label and value, which the box is described by.
 */
function box(
  doc: Document,
  id: string,
  label: string,
  text: string,
  settings: readonly Shown[],
): HTMLDivElement {
  const div = doc.createElement("div");
  const l = doc.createElement("label");
  l.htmlFor = id;
  l.textContent = label;
  const area = doc.createElement("textarea");
  area.id = id;
  area.rows = 12;
  area.readOnly = true;
  area.value = text;
  const list = doc.createElement("dl");
  list.id = `${id}-settings`;
  for (const s of settings) {
    const dt = doc.createElement("dt");
    dt.textContent = s.label;
    const dd = doc.createElement("dd");
    dd.textContent = s.value;
    list.append(dt, dd);
  }
  area.setAttribute("aria-describedby", list.id);
  div.append(l, area, list);
  return div;
}

/** A button that keeps choice, labelled label. */
function button(
  doc: Document,
  choice: Choice,
  label: string,
  choose: (choice: Choice) => void,
): HTMLButtonElement {
  const b = doc.createElement("button");
  b.type = "button";
  b.value = choice;
  b.textContent = label;
  b.addEventListener("click", () => {
    choose(choice);
  });
  return b;
}

/**
 * Fills panel with theirs and mine, the writer's text, each with its
 * title and settings, shows it, and moves the focus to its heading; each
 * button calls choose.
 */
export function showConflict(
  doc: Document,
  panel: HTMLElement,
  words: Words,
  theirs: Theirs,
  mine: string,
  choose: (choice: Choice) => void,
): void {
  const heading = doc.createElement("h2");
  heading.id = "pad-conflict-title";
  heading.tabIndex = -1;
  heading.textContent = words("twoVersionsTitle");
  const intro = doc.createElement("p");
  intro.textContent = words("twoVersionsIntro");
  panel.replaceChildren(
    heading,
    intro,
    box(
      doc,
      "pad-theirs",
      words("conflictTheirs").replace("{date}", theirs.saved),
      theirs.text,
      theirs.settings,
    ),
    box(doc, "pad-mine", words("conflictYours"), mine, theirs.yours),
    button(doc, "mine", words("keepMine"), choose),
    button(doc, "theirs", words("keepTheirs"), choose),
  );
  panel.setAttribute("aria-labelledby", heading.id);
  panel.hidden = false;
  heading.focus();
}

/**
 * Shows doc's panel of two versions, as showConflict does, and reports
 * whether it has one; the writer's choice hides it, then calls choose.
 */
export function askWhichToKeep(
  doc: Document,
  words: Words,
  theirs: Theirs,
  mine: string,
  choose: (choice: Choice) => void,
): boolean {
  const panel = doc.querySelector<HTMLElement>("[data-pad-conflict]");
  if (panel === null) {
    return false;
  }
  showConflict(doc, panel, words, theirs, mine, (choice) => {
    hideConflict(panel);
    choose(choice);
  });
  return true;
}

/** Hides panel, and empties it. */
export function hideConflict(panel: HTMLElement): void {
  panel.hidden = true;
  panel.removeAttribute("aria-labelledby");
  panel.replaceChildren();
}
